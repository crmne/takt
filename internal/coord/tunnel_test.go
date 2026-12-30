package coord

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"takt.now/takt/internal/model"
)

// The coordinator keeps a machine's reverse tunnel open with its own key,
// reconnects when ssh exits, shows it on the machine's card, and closes it
// a little after takt remove.
func TestTunnelKeptOpenAndClosed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake ssh is a shell script")
	}
	bin := t.TempDir()
	log := filepath.Join(bin, "log")
	// ssh: logs its arguments and exits at once, so the coordinator reconnects.
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("ssh", `echo "$*" >>`+log+"\n")
	write("ssh-keygen", `while [ $# -gt 0 ]; do [ "$1" = -f ] && f=$2; shift; done; echo private >"$f"; echo "ssh-ed25519 AAAAtest takt-tunnel" >"$f.pub"`+"\n")
	t.Setenv("TAKT_SSH", filepath.Join(bin, "ssh"))
	t.Setenv("TAKT_SSH_KEYGEN", filepath.Join(bin, "ssh-keygen"))
	oldB, oldL := tunnelBackoff, tunnelLinger
	tunnelBackoff, tunnelLinger = 50*time.Millisecond, 100*time.Millisecond
	defer func() { tunnelBackoff, tunnelLinger = oldB, oldL }()

	c, err := New(Config{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.linkPort = "7743"
	key, err := c.TunnelKey()
	if err != nil || key != "ssh-ed25519 AAAAtest takt-tunnel" {
		t.Fatal(key, err)
	}
	if err := c.store.UpsertMachine(model.Machine{Name: "vps-1", OS: "linux", Online: true}); err != nil {
		t.Fatal(err)
	}
	if err := c.AddTunnel(Tunnel{Machine: "vps-1", Host: "203.0.113.5", User: "carmine", Port: 2222, Remote: 17743}); err != nil {
		t.Fatal(err)
	}
	if c.AddTunnel(Tunnel{Machine: "x", Host: "-oProxyCommand=evil", Remote: 1}) == nil {
		t.Error("took a host ssh would read as an option")
	}
	deadline := time.Now().Add(5 * time.Second)
	var calls []string
	for time.Now().Before(deadline) {
		b, _ := os.ReadFile(log)
		if calls = strings.Split(strings.TrimSpace(string(b)), "\n"); len(calls) >= 2 && calls[0] != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(calls) < 2 {
		t.Fatalf("ssh ran %d times; a tunnel that closes reconnects", len(calls))
	}
	for _, want := range []string{"-N", "ExitOnForwardFailure=yes", "ServerAliveInterval=15", "BatchMode=yes", "-R 127.0.0.1:17743:127.0.0.1:7743", "-p 2222", "-l carmine", "-- 203.0.113.5", "tunnel_ed25519"} {
		if !strings.Contains(calls[0], want) {
			t.Errorf("ssh %s: no %q", calls[0], want)
		}
	}

	st, _ := c.Status()
	note := ""
	for _, m := range st.Machines {
		for _, r := range m.Readiness {
			if r.What == "SSH tunnel" {
				note = r.Detail
			}
		}
	}
	if !strings.Contains(note, "reached through an SSH tunnel from") {
		t.Errorf("the card says %q", note)
	}

	if err := c.RemoveMachine("vps-1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.TunnelFor("vps-1"); !ok {
		t.Error("the tunnel closed before the worker could hear it was removed")
	}
	time.Sleep(300 * time.Millisecond)
	if _, ok := c.TunnelFor("vps-1"); ok {
		t.Error("the tunnel outlived takt remove")
	}
	b1, _ := os.ReadFile(log)
	time.Sleep(300 * time.Millisecond)
	if b2, _ := os.ReadFile(log); len(b2) != len(b1) {
		t.Error("ssh still runs after the tunnel closed")
	}
}

func TestStartTunnelsPrunesRemovedMachines(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake ssh is a shell script")
	}
	bin := t.TempDir()
	log1 := filepath.Join(bin, "log1")
	log2 := filepath.Join(bin, "log2")
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("ssh1", `echo "$*" >>`+log1+"\n")
	write("ssh2", `echo "$*" >>`+log2+"\n")
	write("ssh-keygen", `while [ $# -gt 0 ]; do [ "$1" = -f ] && f=$2; shift; done; echo private >"$f"; echo "ssh-ed25519 AAAAtest takt-tunnel" >"$f.pub"`+"\n")
	t.Setenv("TAKT_SSH", filepath.Join(bin, "ssh1"))
	t.Setenv("TAKT_SSH_KEYGEN", filepath.Join(bin, "ssh-keygen"))
	oldB, oldL := tunnelBackoff, tunnelLinger
	tunnelBackoff, tunnelLinger = 50*time.Millisecond, time.Hour
	defer func() { tunnelBackoff, tunnelLinger = oldB, oldL }()

	stateDir := t.TempDir()
	c1, err := New(Config{StateDir: stateDir})
	if err != nil {
		t.Fatal(err)
	}
	c1.linkPort = "7743"
	for _, name := range []string{"kept", "lingering", "expired"} {
		if err := c1.store.UpsertMachine(model.Machine{Name: name, OS: "linux", Online: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := c1.AddTunnel(Tunnel{Machine: "kept", Host: "203.0.113.10", Remote: 17743}); err != nil {
		t.Fatal(err)
	}
	// pending has not joined yet (no machine record in store, fresh AddedAt).
	if err := c1.AddTunnel(Tunnel{Machine: "pending", Host: "203.0.113.11", Remote: 17743}); err != nil {
		t.Fatal(err)
	}
	if err := c1.AddTunnel(Tunnel{Machine: "lingering", Host: "203.0.113.12", Remote: 17743}); err != nil {
		t.Fatal(err)
	}
	if err := c1.AddTunnel(Tunnel{Machine: "expired", Host: "203.0.113.13", Remote: 17743}); err != nil {
		t.Fatal(err)
	}
	// Remove "lingering" (RemoveAt in the future) and "expired" (RemoveAt in the past),
	// and write a legacy revoked orphan entry (revoked token, no RemoveAt, no machine row).
	if err := c1.RemoveMachine("lingering"); err != nil {
		t.Fatal(err)
	}
	if err := c1.RemoveMachine("expired"); err != nil {
		t.Fatal(err)
	}
	// Simulate a same-name rejoin before a new join token is minted: the old
	// token for "rejoin" is revoked, then AddTunnel records a fresh tunnel.
	c1.tokens.mu.Lock()
	toks := c1.tokens.load()
	toks = append(toks,
		joinToken{Hash: "legacy-revoked-hash", Machine: "legacy-orphan", Created: time.Now().UTC().Add(-time.Hour), Revoked: true},
		joinToken{Hash: "rejoin-revoked-hash", Machine: "rejoin", Created: time.Now().UTC().Add(-time.Hour), Revoked: true},
	)
	if err := c1.tokens.save(toks); err != nil {
		c1.tokens.mu.Unlock()
		t.Fatal(err)
	}
	c1.tokens.mu.Unlock()
	if err := c1.AddTunnel(Tunnel{Machine: "rejoin", Host: "203.0.113.16", Remote: 17743}); err != nil {
		t.Fatal(err)
	}
	c1.tunnels.mu.Lock()
	for m, timer := range c1.tunnels.linger {
		timer.Stop()
		delete(c1.tunnels.linger, m)
	}
	for m, cancel := range c1.tunnels.running {
		cancel()
		delete(c1.tunnels.running, m)
	}
	ts := c1.loadTunnels()
	for i := range ts {
		if ts[i].Machine == "expired" {
			ts[i].RemoveAt = time.Now().UTC().Add(-time.Minute)
		}
	}
	// Also verify a legacy pending join (no RemoveAt, no revoked token) is preserved.
	ts = append(ts,
		Tunnel{Machine: "legacy-orphan", Host: "203.0.113.14", Remote: 17743},
		Tunnel{Machine: "legacy-pending", Host: "203.0.113.15", Remote: 17743},
	)
	if err := c1.saveTunnels(ts); err != nil {
		c1.tunnels.mu.Unlock()
		t.Fatal(err)
	}
	c1.tunnels.mu.Unlock()
	c1.Close()

	// Use an isolated ssh binary/log for c2 so exiting c1 processes cannot pollute c2.
	t.Setenv("TAKT_SSH", filepath.Join(bin, "ssh2"))
	c2, err := New(Config{StateDir: stateDir})
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	c2.linkPort = "7743"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var restored []func()
	c2.tunnels.afterFunc = func(d time.Duration, fn func()) *time.Timer {
		restored = append(restored, fn)
		return time.NewTimer(time.Hour)
	}
	c2.StartTunnels(ctx)

	if _, ok := c2.TunnelFor("expired"); ok {
		t.Error("StartTunnels kept a tunnel whose RemoveAt had already expired")
	}
	if _, ok := c2.TunnelFor("legacy-orphan"); ok {
		t.Error("StartTunnels kept a legacy revoked orphan tunnel")
	}
	if _, ok := c2.TunnelFor("kept"); !ok {
		t.Error("StartTunnels dropped a live machine's tunnel")
	}
	if _, ok := c2.TunnelFor("pending"); !ok {
		t.Error("StartTunnels dropped a pending join tunnel")
	}
	if _, ok := c2.TunnelFor("legacy-pending"); !ok {
		t.Error("StartTunnels dropped a pending join tunnel without AddedAt")
	}
	if _, ok := c2.TunnelFor("rejoin"); !ok {
		t.Error("StartTunnels dropped a same-name rejoin tunnel before token minting")
	}
	if _, ok := c2.TunnelFor("lingering"); !ok {
		t.Error("StartTunnels dropped a mid-linger tunnel before RemoveAt")
	}
	waitFor(t, "kept and pending ssh", 5*time.Second, func() bool {
		b, _ := os.ReadFile(log2)
		s := string(b)
		return strings.Contains(s, "203.0.113.10") && strings.Contains(s, "203.0.113.11") && strings.Contains(s, "203.0.113.15") && strings.Contains(s, "203.0.113.16")
	})
	if b, _ := os.ReadFile(log2); strings.Contains(string(b), "203.0.113.13") || strings.Contains(string(b), "203.0.113.14") {
		t.Errorf("StartTunnels started ssh for pruned tunnels: %s", b)
	}
	// Mid-linger tunnel finishes removing itself once its restored timer fires.
	if len(restored) != 1 {
		t.Fatalf("expected 1 restored removal callback, got %d", len(restored))
	}
	restored[0]()
	if _, ok := c2.TunnelFor("lingering"); ok {
		t.Error("restored removal callback did not remove the mid-linger tunnel")
	}
}

func TestAddTunnelCancelsPendingRemoveLinger(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake ssh is a shell script")
	}
	bin := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("ssh", "sleep 5\n")
	write("ssh-keygen", `while [ $# -gt 0 ]; do [ "$1" = -f ] && f=$2; shift; done; echo private >"$f"; echo "ssh-ed25519 AAAAtest takt-tunnel" >"$f.pub"`+"\n")
	t.Setenv("TAKT_SSH", filepath.Join(bin, "ssh"))
	t.Setenv("TAKT_SSH_KEYGEN", filepath.Join(bin, "ssh-keygen"))
	oldB, oldL := tunnelBackoff, tunnelLinger
	tunnelBackoff, tunnelLinger = 50*time.Millisecond, 100*time.Millisecond
	defer func() { tunnelBackoff, tunnelLinger = oldB, oldL }()

	c, err := New(Config{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.linkPort = "7743"
	// Capture the actual production callbacks scheduled by scheduleRemoveLocked
	// so we can invoke a stale callback deterministically after AddTunnel.
	var scheduled []func()
	c.tunnels.afterFunc = func(d time.Duration, fn func()) *time.Timer {
		scheduled = append(scheduled, fn)
		return time.NewTimer(time.Hour)
	}
	if err := c.AddTunnel(Tunnel{Machine: "vps-1", Host: "203.0.113.5", Remote: 17743}); err != nil {
		t.Fatal(err)
	}
	if !c.RemoveTunnel("vps-1", time.Hour) {
		t.Fatal("RemoveTunnel returned false")
	}
	if len(scheduled) != 1 {
		t.Fatalf("expected 1 scheduled removal callback, got %d", len(scheduled))
	}
	staleCallback := scheduled[0]

	if err := c.AddTunnel(Tunnel{Machine: "vps-1", Host: "203.0.113.6", Remote: 17743}); err != nil {
		t.Fatal(err)
	}
	// Run the actual stale production callback captured before AddTunnel.
	staleCallback()
	got, ok := c.TunnelFor("vps-1")
	if !ok || got.Host != "203.0.113.6" || !got.RemoveAt.IsZero() {
		t.Fatalf("stale removal callback affected the replaced tunnel: ok=%v got=%+v", ok, got)
	}

	// Verify a non-stale scheduled callback removes a non-replaced tunnel cleanly.
	if !c.RemoveTunnel("vps-1", time.Hour) {
		t.Fatal("second RemoveTunnel returned false")
	}
	if len(scheduled) != 2 {
		t.Fatalf("expected 2 scheduled removal callbacks, got %d", len(scheduled))
	}
	scheduled[1]()
	if _, ok := c.TunnelFor("vps-1"); ok {
		t.Fatal("active removal callback did not remove the tunnel")
	}
}
