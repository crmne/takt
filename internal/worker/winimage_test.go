//go:build !windows

package worker

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fedorapeople.org answered a browser's user agent with its bot check: the
// "virtio-win.iso" was a 4 KB web page. Only Microsoft gets a browser's
// agent, and a web page is never taken for a download.
func TestDownloadsRefuseWebPagesAndResume(t *testing.T) {
	if userAgentFor("https://fedorapeople.org/x.iso") != winPlainAgent || userAgentFor("https://go.microsoft.com/fwlink/?x") != winBrowserAgent ||
		userAgentFor("https://software-static.download.prss.microsoft.com/a.iso") != winBrowserAgent || userAgentFor("https://evilmicrosoft.com/") != winPlainAgent {
		t.Fatal("wrong user agents")
	}
	body := bytes.Repeat([]byte("x"), 10000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/page" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, "<!doctype html><title>Making sure you're not a bot!</title>")
			return
		}
		http.ServeContent(w, r, "f.iso", time.Time{}, bytes.NewReader(body))
	}))
	defer srv.Close()
	dir := t.TempDir()
	if err := download(context.Background(), srv.URL+"/page", filepath.Join(dir, "virtio-win.iso"), nil); err == nil || !strings.Contains(err.Error(), "web page") {
		t.Fatalf("took a web page: %v", err)
	}
	dst := filepath.Join(dir, "f.iso")
	_ = os.WriteFile(dst+".part", body[:4000], 0o644) // an interrupted download
	var last int64
	if err := download(context.Background(), srv.URL+"/f.iso", dst, func(done, total int64) { last = done }); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dst); !bytes.Equal(got, body) || last != int64(len(body)) {
		t.Fatalf("got %d bytes, progress %d", len(got), last)
	}
}

type noopWinHV struct{}

func (noopWinHV) Start(context.Context, winDomain, string) error { return nil }
func (noopWinHV) Destroy(context.Context, string) error          { return nil }
func (noopWinHV) List(context.Context) ([]string, error)         { return nil, nil }
func (noopWinHV) SendKey(context.Context, string, string) error  { return nil }
func (noopWinHV) Usable() bool                                   { return true }
func (noopWinHV) LogHint(string) string                          { return "" }

// When Takt's cache directory sits behind a symlink (for example a migrated
// scratch disk), currentWindowsImage resolves current through EvalSymlinks.
// pruneWindowsImages must still recognize the current image and not delete it.
func TestPruneWindowsImagesThroughSymlink(t *testing.T) {
	prev := winHV
	winHV = noopWinHV{}
	t.Cleanup(func() { winHV = prev })

	base := t.TempDir()
	realDir := filepath.Join(base, "real", "windows")
	linkRoot := filepath.Join(base, "link")
	if err := os.MkdirAll(filepath.Join(realDir, "images", "20261231-170000"), 0o755); err != nil {
		t.Fatal(err)
	}
	curDir := filepath.Join(realDir, "images", "20261231-173000")
	if err := os.MkdirAll(curDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(curDir, "disk.qcow2"), []byte("img"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(curDir, "image.json"), []byte(`{"format":2,"built_at":"2026-12-31T17:30:00Z"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := pointCurrent(realDir, "20261231-173000"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "real"), linkRoot); err != nil {
		t.Fatal(err)
	}

	linkDir := filepath.Join(linkRoot, "windows")
	pruneWindowsImages(linkDir)

	if cur := currentWindowsImage(linkDir); cur == nil || !cur.usable() {
		t.Fatalf("pruneWindowsImages deleted the current image through symlink: %+v", cur)
	}
	if _, err := os.Stat(filepath.Join(realDir, "images", "20261231-170000")); !os.IsNotExist(err) {
		t.Fatalf("old image was not pruned: %v", err)
	}
}
