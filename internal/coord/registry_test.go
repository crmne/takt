package coord

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"takt.now/takt/internal/link"
	"takt.now/takt/internal/registry"
)

func TestTheRegistryTakesWorkerTokensOnTheLinkPort(t *testing.T) {
	state := t.TempDir()
	c, err := New(Config{StateDir: state, RegistryFreeBytes: func(string) (uint64, bool) { return 1 << 40, true }})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if got := registryDir(state); got != filepath.Join(state, "registry") {
		t.Fatalf("a test state dir put the registry at %s", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	urls := []string{"https://127.0.0.1:" + serveLink(t, c)}
	token := func(machine string) string {
		tok, _ := c.tokens.mint()
		if _, err := c.tokens.auth(tok, link.Hello{Machine: machine}); err != nil {
			t.Fatal(err)
		}
		return tok
	}
	tok, own := token("gpubox"), token("workstation")

	if _, err := registry.OpenProxy(ctx, registry.Access{URLs: urls, Pin: c.linkPin, Token: "tkj_unknown"}); err == nil {
		t.Fatal("an unknown token reached the registry")
	}

	// gpubox pushes an image; the workstation pulls it.
	p, err := registry.OpenProxy(ctx, registry.Access{URLs: urls, Pin: c.linkPin, Token: tok})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	cfg := []byte(`{"architecture":"amd64","os":"linux"}`)
	sum := sha256.Sum256(cfg)
	d := "sha256:" + hex.EncodeToString(sum[:])
	resp, err := http.Post("http://"+p.Addr+"/v2/takt/chatwithwork/blobs/uploads/?digest="+d, "application/octet-stream", bytes.NewReader(cfg))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("monolithic upload: %v %v", err, resp)
	}
	m := fmt.Sprintf(`{"schemaVersion":2,"mediaType":"application/vnd.docker.distribution.manifest.v2+json","config":{"digest":%q},"layers":[]}`, d)
	req, _ := http.NewRequest(http.MethodPut, "http://"+p.Addr+"/v2/takt/chatwithwork/manifests/abc-amd64", strings.NewReader(m))
	if resp, err = http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("manifest: %v %v", err, resp)
	}

	lp, err := registry.OpenProxy(ctx, registry.Access{URLs: urls, Pin: c.linkPin, Token: own})
	if err != nil {
		t.Fatal(err)
	}
	defer lp.Close()
	if resp, err = http.Get("http://" + lp.Addr + "/v2/takt/chatwithwork/manifests/abc-amd64"); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("pull: %v %v", err, resp)
	}
	warm, _ := c.store.WarmImages()
	if fmt.Sprint(warm["takt/chatwithwork"]) != "map[gpubox:true workstation:true]" {
		t.Fatalf("warm = %v", warm)
	}
}

// A machine that stops coordinating keeps none of its fleet's images, and
// everything beside them.
func TestRemoveRegistry(t *testing.T) {
	state := t.TempDir()
	blob := filepath.Join(state, "registry", "blobs", "sha256", "ab")
	if err := os.MkdirAll(blob, 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(state, "takt.db")
	if err := os.WriteFile(other, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RemoveRegistry(state); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(state, "registry")); !os.IsNotExist(err) {
		t.Fatal("left the images")
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal(err)
	}
	if err := RemoveRegistry(state); err != nil {
		t.Fatalf("with none there: %v", err)
	}
}
