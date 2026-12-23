package registry

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"takt.now/takt/internal/link"
)

const workerToken = "gpubox-token"

type uses struct {
	mu   sync.Mutex
	list []string
}

func (u *uses) add(s string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.list = append(u.list, s)
}

func (u *uses) all() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.list...)
}

// coordinator serves the registry over TLS with a pinned key, as the
// coordinator does on :7743, and returns what a worker needs to reach it.
func coordinator(t *testing.T) (*Server, Access, *uses) {
	t.Helper()
	cert, pin, err := link.LoadOrCreateCert(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u := &uses{}
	s := &Server{
		Dir: t.TempDir(),
		Auth: func(r *http.Request) string {
			if r.Header.Get("Authorization") == "Bearer "+workerToken {
				return "gpubox"
			}
			return ""
		},
		OnUse: func(machine, repo, tag string, pushed bool) {
			u.add(fmt.Sprintf("%s %s:%s pushed=%v", machine, repo, tag, pushed))
		},
		FreeBytes: func(string) (uint64, bool) { return 1 << 40, true },
	}
	mux := http.NewServeMux()
	mux.Handle("/v2/", s)
	srv := httptest.NewUnstartedServer(mux)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return s, Access{URLs: []string{"https://127.0.0.1:1", srv.URL}, Pin: pin, Token: workerToken}, u
}

func openProxy(t *testing.T, acc Access) string {
	t.Helper()
	p, err := OpenProxy(context.Background(), acc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return "http://" + p.Addr
}

func digestOf(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// pushBlob uploads like docker push: POST, PATCH the data, PUT the digest.
func pushBlob(t *testing.T, base, repo string, data []byte) string {
	t.Helper()
	resp, err := http.Post(base+"/v2/"+repo+"/blobs/uploads/", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST upload: %s", resp.Status)
	}
	loc := resp.Header.Get("Location")
	if strings.HasPrefix(loc, "http") {
		t.Fatalf("Location must be relative to pass through the proxy: %s", loc)
	}
	half := len(data) / 2
	for i, chunk := range [][]byte{data[:half], data[half:]} {
		req, _ := http.NewRequest(http.MethodPatch, base+loc, bytes.NewReader(chunk))
		if i == 1 {
			req.Header.Set("Content-Range", fmt.Sprintf("%d-%d", half, len(data)-1))
		}
		resp, err = http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("PATCH: %s", resp.Status)
		}
		loc = resp.Header.Get("Location")
	}
	d := digestOf(data)
	req, _ := http.NewRequest(http.MethodPut, base+loc+"?digest="+d, nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("PUT upload: %s", resp.Status)
	}
	return d
}

func putManifest(t *testing.T, base, repo, ref string, body []byte) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPut, base+"/v2/"+repo+"/manifests/"+ref, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/vnd.docker.distribution.manifest.v2+json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

// image pushes a config for arch and one layer, returning its manifest.
func image(t *testing.T, base, repo, arch string, salt ...string) []byte {
	t.Helper()
	cfg := pushBlob(t, base, repo, []byte(`{"architecture":"`+arch+`","os":"linux","rootfs":{"type":"layers"}}`))
	layer := pushBlob(t, base, repo, bytes.Repeat([]byte("layer-"+arch+strings.Join(salt, "")), 1000))
	m, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.docker.distribution.manifest.v2+json",
		"config":        map[string]any{"mediaType": "application/vnd.docker.container.image.v1+json", "digest": cfg},
		"layers":        []map[string]any{{"mediaType": "application/vnd.docker.image.rootfs.diff.tar.gzip", "digest": layer}},
	})
	return m
}

func TestPushThenPullThroughTheProxy(t *testing.T) {
	_, acc, u := coordinator(t)
	base := openProxy(t, acc) // the first address is dead: it moves on to the next
	repo := "takt/chatwithwork"
	m := image(t, base, repo, "amd64")
	if resp := putManifest(t, base, repo, "0123abcd-amd64", m); resp.StatusCode != http.StatusCreated {
		t.Fatalf("PUT manifest: %s", resp.Status)
	}

	// Another worker pulls it.
	base2 := openProxy(t, acc)
	resp, err := http.Get(base2 + "/v2/" + repo + "/manifests/0123abcd-amd64")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Equal(got, m) {
		t.Fatalf("GET manifest: %s %s", resp.Status, got)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/vnd.docker.distribution.manifest.v2+json" {
		t.Fatalf("Content-Type %q", ct)
	}
	if resp.Header.Get("Docker-Content-Digest") != digestOf(m) {
		t.Fatalf("digest header %q", resp.Header.Get("Docker-Content-Digest"))
	}
	var doc manifestDoc
	_ = json.Unmarshal(m, &doc)
	resp, err = http.Get(base2 + "/v2/" + repo + "/blobs/" + doc.Layers[0].Digest)
	if err != nil {
		t.Fatal(err)
	}
	layer, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if digestOf(layer) != doc.Layers[0].Digest {
		t.Fatal("pulled layer doesn't match its digest")
	}
	want := []string{"gpubox takt/chatwithwork:0123abcd-amd64 pushed=true", "gpubox takt/chatwithwork:0123abcd-amd64 pushed=false"}
	if fmt.Sprint(u.all()) != fmt.Sprint(want) {
		t.Fatalf("uses = %q, want %q", u.all(), want)
	}
}

func TestATagNamesTheArchitectureOfItsImage(t *testing.T) {
	_, acc, _ := coordinator(t)
	base := openProxy(t, acc)
	repo := "takt/rubyllm"
	m := image(t, base, repo, "arm64")
	if resp := putManifest(t, base, repo, "feed-amd64", m); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("an arm64 image tagged amd64 was accepted: %s", resp.Status)
	}
	if resp := putManifest(t, base, repo, "feed-arm64", m); resp.StatusCode != http.StatusCreated {
		t.Fatalf("PUT arm64: %s", resp.Status)
	}
	resp, _ := http.Get(base + "/v2/" + repo + "/manifests/feed-amd64")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("amd64 tag of an arm64-only image: %s", resp.Status)
	}

	// An index (docker's containerd store pushes one) must list the arch.
	child := digestOf(m)
	idx, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.index.v1+json",
		"manifests": []map[string]any{{"mediaType": "application/vnd.docker.distribution.manifest.v2+json", "digest": child,
			"platform": map[string]string{"os": "linux", "architecture": "arm64"}}},
	})
	if resp := putManifest(t, base, repo, "beef-amd64", idx); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("an arm64 index tagged amd64 was accepted: %s", resp.Status)
	}
	if resp := putManifest(t, base, repo, "beef-arm64", idx); resp.StatusCode != http.StatusCreated {
		t.Fatalf("PUT index: %s", resp.Status)
	}
}

func TestUnknownTokensAndBadDigestsAreRefused(t *testing.T) {
	s, acc, _ := coordinator(t)
	bad := acc
	bad.Token = "nope"
	if _, err := OpenProxy(context.Background(), bad); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("OpenProxy with an unknown token: %v", err)
	}
	wrongPin := acc
	wrongPin.Pin = "sha256//AAAA"
	if _, err := OpenProxy(context.Background(), wrongPin); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("OpenProxy with the wrong pin: %v", err)
	}

	base := openProxy(t, acc)
	resp, _ := http.Post(base+"/v2/takt/x/blobs/uploads/", "", nil)
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	req, _ := http.NewRequest(http.MethodPut, base+loc+"?digest="+digestOf([]byte("other")), strings.NewReader("data"))
	resp, _ = http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("mismatched digest: %s", resp.Status)
	}
	if _, err := os.Stat(s.blobPath(digestOf([]byte("data")))); err == nil {
		t.Fatal("a blob that failed its digest was kept")
	}
	// A manifest whose layers were never uploaded.
	m := []byte(`{"schemaVersion":2,"config":{"digest":"` + digestOf([]byte("x")) + `"},"layers":[]}`)
	if resp := putManifest(t, base, "takt/x", "t1", m); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("manifest with missing blobs: %s", resp.Status)
	}
	// Path traversal in a name.
	resp, _ = http.Get(base + "/v2/takt/../../etc/manifests/latest")
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		t.Fatal("a traversal name was served")
	}
}

func TestUploadsAreRefusedWhenTheDiskIsNearlyFull(t *testing.T) {
	s, acc, _ := coordinator(t)
	s.FreeBytes = func(string) (uint64, bool) { return 10 << 30, true }
	s.SizeBytes = func(string) (uint64, bool) { return 1 << 40, true }
	base := openProxy(t, acc)
	resp, _ := http.Post(base+"/v2/takt/x/blobs/uploads/", "", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("upload with 10 GB of 1 TB free: %s", resp.Status)
	}
	// A small disk keeps a tenth of itself, not 50 GB: on a 20 GB server
	// every push was refused, so no other machine could pull the image.
	s.SizeBytes = func(string) (uint64, bool) { return 20 << 30, true }
	resp, _ = http.Post(base+"/v2/takt/x/blobs/uploads/", "", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("upload with 10 GB of 20 GB free: %s", resp.Status)
	}
	s.FreeBytes = func(string) (uint64, bool) { return 1 << 30, true }
	resp, _ = http.Post(base+"/v2/takt/x/blobs/uploads/", "", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("upload with 1 GB of 20 GB free: %s", resp.Status)
	}
}

func TestGCKeepsTheNewestTagsPerArchitecture(t *testing.T) {
	s, acc, _ := coordinator(t)
	var removed []string
	s.OnRemove = func(repo, tag string) { removed = append(removed, tag) }
	s.KeepPerArch = 1
	base := openProxy(t, acc)
	repo := "takt/fastframe"
	old := image(t, base, repo, "amd64")
	putManifest(t, base, repo, "aaaa-amd64", old)
	arm := image(t, base, repo, "arm64")
	putManifest(t, base, repo, "aaaa-arm64", arm)
	past := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(s.tagPath(repo, "aaaa-amd64"), past, past)
	// The old image's blobs are past the in-flight grace too.
	var doc manifestDoc
	_ = json.Unmarshal(old, &doc)
	for _, d := range doc.blobs() {
		_ = os.Chtimes(s.blobPath(d), past, past)
	}
	_ = os.Chtimes(s.manifestPath(digestOf(old)), past, past)

	newer := image(t, base, repo, "amd64", "v2")
	putManifest(t, base, repo, "bbbb-amd64", newer)
	s.GC()

	if fmt.Sprint(removed) != "[aaaa-amd64]" {
		t.Fatalf("removed %v, want only the older amd64 tag", removed)
	}
	if _, err := os.Stat(s.tagPath(repo, "aaaa-arm64")); err != nil {
		t.Fatal("the only arm64 tag was dropped")
	}
	if _, err := os.Stat(s.manifestPath(digestOf(old))); err == nil {
		t.Fatal("the dropped tag's manifest was kept")
	}
	for _, d := range doc.blobs() {
		if _, err := os.Stat(s.blobPath(d)); err == nil && d != doc.Config.Digest {
			t.Fatalf("blob %s of the dropped tag was kept", d)
		}
	}
	// The config both amd64 images share stays.
	if _, err := os.Stat(s.blobPath(doc.Config.Digest)); err != nil {
		t.Fatal("a blob the kept tag still uses was removed")
	}
}

// With its disk short of the workers' free-space rule, GC keeps only the
// newest tag of each architecture.
func TestGCKeepsOnlyTheNewestWhenTheDiskIsShort(t *testing.T) {
	s, acc, _ := coordinator(t)
	var removed []string
	s.OnRemove = func(repo, tag string) { removed = append(removed, tag) }
	s.SizeBytes = func(string) (uint64, bool) { return 100 << 30, true }
	s.FreeBytes = func(string) (uint64, bool) { return 40 << 30, true }
	base := openProxy(t, acc)
	repo := "takt/app"
	putManifest(t, base, repo, "aaaa-amd64", image(t, base, repo, "amd64"))
	past := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(s.tagPath(repo, "aaaa-amd64"), past, past)
	putManifest(t, base, repo, "bbbb-amd64", image(t, base, repo, "amd64", "v2"))

	s.GC()
	if len(removed) != 0 {
		t.Fatalf("removed %v with 40%% free", removed)
	}
	s.FreeBytes = func(string) (uint64, bool) { return 10 << 30, true }
	s.GC()
	if fmt.Sprint(removed) != "[aaaa-amd64]" {
		t.Fatalf("removed %v with 10%% free, want the older tag", removed)
	}
}

// A Linux VM on Windows tried each coordinator address in turn, waiting
// out every one its firewall dropped before the one that answered: they
// are tried at once, so a dropped address costs no wait.
func TestOpenProxyDoesNotWaitForADroppedAddress(t *testing.T) {
	_, acc, _ := coordinator(t)
	// A listener that accepts and never answers, as a dropped address does.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { c.Close() })
		}
	}()
	acc.URLs = append([]string{"https://" + ln.Addr().String()}, acc.URLs...)
	start := time.Now()
	p, err := OpenProxy(context.Background(), acc)
	if err != nil {
		t.Fatal(err)
	}
	p.Close()
	if d := time.Since(start); d > ProbeTimeout/2 {
		t.Fatalf("took %s behind an address that never answers", d)
	}
}

// Downloads sat for the better part of an hour on a link that had gone
// quiet: a silent coordinator ends the request, a slow client does not.
func TestAStalledDownloadEnds(t *testing.T) {
	old := StallTimeout
	StallTimeout = 200 * time.Millisecond
	t.Cleanup(func() { StallTimeout = old })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/headers" {
			<-r.Context().Done()
			return
		}
		_, _ = w.Write([]byte("some"))
		w.(http.Flusher).Flush()
		if r.URL.Path == "/body" {
			<-r.Context().Done()
			return
		}
		_, _ = w.Write([]byte("thing"))
	}))
	t.Cleanup(srv.Close)
	get := func(path string, pause time.Duration) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+path, nil)
		resp, err := stallTransport{http.DefaultTransport}.RoundTrip(req)
		if err == nil {
			defer resp.Body.Close()
			time.Sleep(pause)
			var b []byte
			b, err = io.ReadAll(resp.Body)
			if err == nil {
				return string(b), nil
			}
		}
		if ctx.Err() != nil {
			t.Fatalf("%s was still waiting after 5 seconds", path)
		}
		return "", err
	}
	for _, path := range []string{"/headers", "/body"} {
		if _, err := get(path, 0); err == nil {
			t.Fatalf("%s: a stalled download succeeded", path)
		}
	}
	if got, err := get("/whole", 2*StallTimeout); err != nil || got != "something" {
		t.Fatalf("a slow client got %q, %v", got, err)
	}
}
