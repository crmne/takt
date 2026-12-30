package worker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"takt.now/takt/internal/link"
)

// A worker sent to another coordinator goes only once it has reached that
// one and seen its key; else it stays with the one it has.
func TestAWorkerMovesOnlyToACoordinatorItReaches(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("APPDATA", filepath.Join(home, ".config"))
	path := linkConfigPath()
	if !strings.HasPrefix(path, home) {
		t.Skip("Takt is installed for the whole machine here")
	}
	ended := 0
	was := endWorker
	endWorker = func() { ended++ }
	defer func() { endWorker = was }()

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/discover" {
			_, _ = w.Write([]byte(`{"name":"nuc"}`))
		}
	}))
	defer srv.Close()
	pin := link.PinOf(srv.Certificate())

	old := link.WorkerConfig{URL: "https://chalk.local:7743", Token: "old", Pin: "sha256//old=", Name: "flow", Coordinator: "chalk"}
	data, _ := json.Marshal(old)
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	send := func(cfg link.WorkerConfig) error {
		b, _ := json.Marshal(cfg)
		return moveTo(context.Background(), strings.NewReader(string(b)))
	}
	for _, bad := range []link.WorkerConfig{
		{URL: srv.URL, Token: "new", Pin: "sha256//another="},
		{URL: "https://127.0.0.1:1", Token: "new", Pin: pin},
		{URL: srv.URL, Pin: pin},
	} {
		if err := send(bad); err == nil {
			t.Fatalf("moved to %+v", bad)
		}
	}
	if got, _ := loadLinkConfig(); got.Token != "old" || ended != 0 {
		t.Fatalf("a move that failed changed it: %+v, ended %d", got, ended)
	}
	if err := send(link.WorkerConfig{URL: "https://127.0.0.1:1", URLs: []string{"https://127.0.0.1:1", srv.URL}, Token: "new", Pin: pin, Name: "other"}); err != nil {
		t.Fatal(err)
	}
	got, err := loadLinkConfig()
	if err != nil || got.Token != "new" || got.Pin != pin || got.URL != srv.URL || got.Name != "flow" || got.Coordinator != "" || ended != 1 {
		t.Fatalf("after the move: %+v, %v, ended %d", got, err, ended)
	}
}
