//go:build !windows

package worker

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"takt.now/takt/internal/container"
	"takt.now/takt/internal/link"
	"takt.now/takt/internal/model"
	"takt.now/takt/internal/registry"
)

// TestRealDockerPushesAndPullsThroughTheProxy builds a tiny image, pushes it
// through the loopback proxy to a registry served over pinned TLS, removes
// it, and gets it back by pulling instead of building.
func TestRealDockerPushesAndPullsThroughTheProxy(t *testing.T) {
	dir := dockerTest(t)
	acc, _ := realRegistry(t)

	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM busybox:stable\nRUN echo built > /built\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	tag := "takt/registry-e2e:" + hex.EncodeToString(b)
	ctx := context.Background()
	defer func() { _, _ = docker(context.Background(), "image", "rm", "-f", tag) }()
	build := func(string) error {
		return dockerStream(ctx, os.Stderr, "build", "-q", "-t", tag, dir)
	}
	// With TAKT_WORKER_BIN set to a takt build, the push runs as the real
	// detached `takt worker push-image`; else in this process.
	real := os.Getenv("TAKT_WORKER_BIN") != ""
	var pushes []pushRequest
	if !real {
		oldPush := startPush
		startPush = func(p pushRequest) error { pushes = append(pushes, p); return nil }
		defer func() { startPush = oldPush }()
	}
	var log bytes.Buffer
	if err := builtImage(ctx, dockerImages{}, acc, tag, "takt/registry-e2e", "", build, &log); err != nil {
		t.Fatal(err)
	}
	t.Log(log.String())
	if !strings.Contains(log.String(), "in the background") {
		t.Fatalf("no push started:\n%s", log.String())
	}
	if !real {
		if err := pushBuilt(ctx, dockerImages{}, pushes[0]); err != nil {
			t.Fatal(err)
		}
	}
	_, hash, _ := strings.Cut(tag, ":")
	p, err := registry.OpenProxy(ctx, *acc)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	pushed := false
	for i := 0; i < 240 && !pushed; i++ {
		resp, err := http.Head("http://" + p.Addr + "/v2/takt/registry-e2e/manifests/" + hash + "-amd64")
		if err == nil {
			resp.Body.Close()
			pushed = resp.StatusCode == http.StatusOK
		}
		if !pushed {
			time.Sleep(500 * time.Millisecond)
		}
	}
	if !pushed {
		t.Fatal("the background push never reached the registry")
	}
	if _, err := docker(ctx, "image", "rm", tag); err != nil {
		t.Fatal(err)
	}
	log.Reset()
	err = builtImage(ctx, dockerImages{}, acc, tag, "takt/registry-e2e", "", func(string) error {
		t.Fatal("built again instead of pulling")
		return nil
	}, &log)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(log.String())
	if !(dockerImages{}).Has(ctx, tag) || !strings.Contains(log.String(), "pulled "+tag) {
		t.Fatalf("not pulled:\n%s", log.String())
	}
	if out, err := docker(ctx, "run", "--rm", tag, "cat", "/built"); err != nil || out != "built" {
		t.Fatalf("the pulled image doesn't run: %q %v", out, err)
	}
}

// realRegistry serves a registry over pinned TLS, as the coordinator does,
// and lists the paths of the requests it gets.
func realRegistry(t *testing.T) (*registry.Access, func() []string) {
	t.Helper()
	cert, pin, err := link.LoadOrCreateCert(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	reg := &registry.Server{
		Dir: t.TempDir(),
		Auth: func(r *http.Request) string {
			return map[bool]string{true: "gpubox"}[r.Header.Get("Authorization") == "Bearer tok"]
		},
		FreeBytes: func(string) (uint64, bool) { return 1 << 40, true },
	}
	var mu sync.Mutex
	var paths []string
	mux := http.NewServeMux()
	mux.Handle("/v2/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.Method+" "+r.URL.Path)
		mu.Unlock()
		reg.ServeHTTP(w, r)
	}))
	srv := httptest.NewUnstartedServer(mux)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return &registry.Access{URLs: []string{srv.URL}, Pin: pin, Token: "tok"}, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(paths)
	}
}

// TestRealDockerBuildAsksTheRegistryForTheLastBuildsLayers builds an image
// whose cache isn't in the registry yet, which must not fail the build,
// pushes it under its build's tag and its cache name, then builds the next
// version, which reads the cache from the registry through the proxy.
func TestRealDockerBuildAsksTheRegistryForTheLastBuildsLayers(t *testing.T) {
	dir := dockerTest(t)
	t.Setenv("TAKT_CACHE_DIR", t.TempDir())
	acc, requests := realRegistry(t)
	oldPush := startPush
	var pushes []pushRequest
	startPush = func(p pushRequest) error { pushes = append(pushes, p); return nil }
	defer func() { startPush = oldPush }()

	b := make([]byte, 8)
	_, _ = rand.Read(b)
	nonce := hex.EncodeToString(b)
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM busybox:stable\nRUN echo "+nonce+" > /early\nCOPY late.txt /late.txt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &model.Container{Dockerfile: "Dockerfile", Context: "."}
	repo := "takt/registry-e2e"
	cacheManifest := "/v2/" + repo + "/manifests/" + registry.CacheTag(container.CacheKey(c), registryArch((dockerImages{}).Platform(context.Background())))
	ctx := context.Background()
	for i, late := range []string{"v1", "v2"} {
		if err := os.WriteFile(filepath.Join(dir, "late.txt"), []byte(late), 0o644); err != nil {
			t.Fatal(err)
		}
		tag := imageTag(dir, "registry-e2e", c)
		t.Cleanup(func() { _, _ = docker(context.Background(), "image", "rm", "-f", tag) })
		var log bytes.Buffer
		err := builtImage(ctx, dockerImages{}, acc, tag, repo, container.CacheKey(c), func(cacheFrom string) error {
			return buildImage(ctx, dir, "registry-e2e", c, tag, cacheFrom, nil, &log)
		}, &log)
		if err != nil {
			t.Fatalf("build %s: %v\n%s", late, err, log.String())
		}
		asked, blobs := false, 0
		for _, r := range requests() {
			_, path, _ := strings.Cut(r, " ")
			asked = asked || path == cacheManifest
			if strings.HasPrefix(r, "GET /v2/"+repo+"/blobs/") {
				blobs++
			}
		}
		if !asked {
			t.Fatalf("build %s didn't ask the registry for %s: %v", late, cacheManifest, requests())
		}
		// Only the second build finds a cache, and reads its image config.
		if (blobs > 0) != (i == 1) {
			t.Fatalf("build %s read %d blobs: %v", late, blobs, requests())
		}
		if err := pushBuilt(ctx, dockerImages{}, pushes[i]); err != nil {
			t.Fatal(err)
		}
	}
	if pushes[1].Cache != pushes[0].Cache || pushes[1].Remote == pushes[0].Remote {
		t.Fatalf("two versions of one Dockerfile need one cache name and two tags: %+v", pushes)
	}
}
