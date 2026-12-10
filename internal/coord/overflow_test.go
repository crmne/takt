package coord

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"takt.now/takt/internal/link"
	"takt.now/takt/internal/model"
)

// A machine joined with --overflow is marked overflow on first connect,
// keeps that setting across heartbeats and renames, and can be switched
// back to normal with SetOverflow without a reconnect overriding it.
func TestAMachineJoinsAsOverflowAndToggles(t *testing.T) {
	c, err := New(Config{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.probeFn = idleProbe
	serveLink(t, c)
	c.StartLoops()

	lines, tok, err := c.joinLine(JoinOptions{Overflow: true})
	if err != nil || !strings.Contains(lines.Sh, tok) {
		t.Fatalf("join line: %+v %v", lines, err)
	}
	joinWith(t, c, "burst-1", tok)

	m, ok, err := c.store.GetMachine("burst-1")
	if err != nil || !ok {
		t.Fatalf("get burst-1: ok=%v err=%v", ok, err)
	}
	if !m.Overflow {
		t.Fatalf("burst-1 joined with --overflow, expected Overflow=true: %+v", m)
	}

	// Coordinator fields survive a probe refresh.
	if err := c.probeRemote(m, false); err != nil {
		t.Fatalf("probeRemote: %v", err)
	}
	if m, _, _ := c.store.GetMachine("burst-1"); !m.Overflow {
		t.Fatalf("probe cleared Overflow on burst-1: %+v", m)
	}

	// Turning overflow off persists across reconnect (the join flag applies once).
	if err := c.SetOverflow("burst-1", false, ""); err != nil {
		t.Fatal(err)
	}
	c.linkConnected("burst-1", link.Hello{Machine: "burst-1", OS: runtime.GOOS, Arch: runtime.GOARCH, Version: model.BuildVersion})
	if m, _, _ := c.store.GetMachine("burst-1"); m.Overflow {
		t.Fatalf("reconnect re-enabled Overflow on burst-1: %+v", m)
	}

	// Turning overflow back on via the HTTP client API works and survives rename.
	dir := socketDir(t)
	srv, err := New(Config{StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	if err := srv.store.UpsertMachine(model.Machine{Name: "burst-2", OS: "linux", Arch: "amd64", Cores: 8, MemTotalMB: 16384, Online: true}); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", SocketPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: srv.routes()}
	go func() { _ = hs.Serve(ln) }()
	defer hs.Close()

	cl := NewClient(dir)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := cl.SetOverflow(ctx, "burst-2", true); err != nil {
		t.Fatalf("client SetOverflow: %v", err)
	}
	if m, _, _ := srv.store.GetMachine("burst-2"); !m.Overflow {
		t.Fatalf("expected burst-2 Overflow=true after client call: %+v", m)
	}
	if err := srv.store.RenameMachine("burst-2", "burst-2b"); err != nil {
		t.Fatal(err)
	}
	if m, _, _ := srv.store.GetMachine("burst-2b"); !m.Overflow {
		t.Fatalf("RenameMachine lost Overflow: %+v", m)
	}
}

// An older coordinator ignores --overflow: the client refuses its line
// rather than joining an overflow box as a normal machine.
func TestJoinOverflowNeedsACoordinatorThatKnowsIt(t *testing.T) {
	dir := socketDir(t)
	ln, err := net.Listen("unix", SocketPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Takt-Version", model.BuildVersion)
		_ = json.NewEncoder(w).Encode(map[string]any{"line": "curl … | sh -s -- --token tkj_x", "hosts": []string{"workstation.local"}})
	})}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	cl := NewClient(dir)
	if _, _, err := cl.JoinCommand(context.Background(), JoinOptions{Overflow: true}); err == nil || !strings.Contains(err.Error(), "update it") {
		t.Fatalf("expected older-coordinator error for --overflow, got %v", err)
	}
}
