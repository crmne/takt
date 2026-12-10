package coord

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"takt.now/takt/internal/model"
)

// Draining one machine keeps its running jobs untouched, refuses new
// placements, and (with remove) removes the machine as soon as its last
// running job finishes.
func TestDrainMachineGracefulAndAutoRemove(t *testing.T) {
	c, err := New(Config{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	now := time.Now()
	m := model.Machine{Name: "worker-1", OS: "linux", Arch: "amd64", Cores: 8, MemTotalMB: 16384, MemAvailMB: 15000, Online: true}
	if err := c.store.UpsertMachine(m); err != nil {
		t.Fatal(err)
	}
	// A running job on worker-1 must NOT be interrupted by drain.
	running := model.Job{
		ID: "j-run", Command: "sleep 60", State: model.StateRunning, Machine: "worker-1",
		Needs: model.Needs{Cores: 2, MemMB: 1024}, CreatedAt: now, StartedAt: now,
	}
	if err := c.store.SaveJob(running); err != nil {
		t.Fatal(err)
	}

	res, err := c.DrainMachine("worker-1", true, true)
	if err != nil {
		t.Fatalf("DrainMachine: %v", err)
	}
	if res.Removed || res.Running != 1 || !res.Machine.Draining() || !res.Machine.DrainRemove {
		t.Fatalf("unexpected drain result while busy: %+v", res)
	}
	// Running job is still running, not requeued.
	if j, _, _ := c.store.GetJob("j-run"); j.State != model.StateRunning || j.Machine != "worker-1" {
		t.Fatalf("drain interrupted running job: %+v", j)
	}
	// Machine state reports draining, and survives a probe field merge.
	if got := res.Machine.MachineState(); got != model.StateDraining {
		t.Fatalf("MachineState = %q, want %q", got, model.StateDraining)
	}
	probed := m
	keepCoordinatorFields(&probed, res.Machine)
	if !probed.Draining() || !probed.DrainRemove {
		t.Fatalf("keepCoordinatorFields dropped drain fields: %+v", probed)
	}

	// A tick while j-run is still running keeps worker-1 in the fleet.
	c.scheduleTick()
	if _, ok, _ := c.store.GetMachine("worker-1"); !ok {
		t.Fatal("worker-1 was removed while a job was still running")
	}

	// Once j-run finishes, the next tick removes worker-1 automatically.
	running.State = model.StateDone
	running.EndedAt = time.Now()
	if err := c.store.SaveJob(running); err != nil {
		t.Fatal(err)
	}
	c.scheduleTick()
	if _, ok, _ := c.store.GetMachine("worker-1"); ok {
		t.Fatal("worker-1 should have been removed after its last job finished")
	}

	// Draining an already-idle machine with remove deletes it immediately.
	idle := model.Machine{Name: "worker-idle", OS: "linux", Arch: "amd64", Cores: 8, MemTotalMB: 16384, MemAvailMB: 15000, Online: true}
	if err := c.store.UpsertMachine(idle); err != nil {
		t.Fatal(err)
	}
	res, err = c.DrainMachine("worker-idle", true, true)
	if err != nil {
		t.Fatalf("DrainMachine idle --remove: %v", err)
	}
	if !res.Removed {
		t.Fatalf("expected immediate removal for idle machine, got %+v", res)
	}
	if _, ok, _ := c.store.GetMachine("worker-idle"); ok {
		t.Fatal("worker-idle still present after immediate drain --remove")
	}

	// Drain can be cancelled, and the coordinator's own machine refuses --remove.
	keep := model.Machine{Name: "worker-keep", OS: "linux", Arch: "amd64", Cores: 8, MemTotalMB: 16384, MemAvailMB: 15000, Online: true}
	coordBox := model.Machine{Name: "coord-box", Coordinator: true, OS: "linux", Arch: "amd64", Cores: 8, MemTotalMB: 16384, MemAvailMB: 15000, Online: true}
	_ = c.store.UpsertMachine(keep)
	_ = c.store.UpsertMachine(coordBox)
	if _, err := c.DrainMachine("coord-box", true, true); err == nil {
		t.Fatal("expected error when draining coordinator machine with --remove")
	}
	if res, err := c.DrainMachine("worker-keep", true, false); err != nil || !res.Machine.Draining() {
		t.Fatalf("drain worker-keep: %+v %v", res, err)
	}
	if res, err := c.DrainMachine("worker-keep", false, false); err != nil || res.Machine.Draining() {
		t.Fatalf("cancel drain worker-keep: %+v %v", res, err)
	}
}

// DrainMachine works over the coordinator socket client API.
func TestClientDrainMachineHTTP(t *testing.T) {
	dir := socketDir(t)
	srv, err := New(Config{StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	if err := srv.store.UpsertMachine(model.Machine{Name: "box", OS: "linux", Arch: "amd64", Cores: 8, MemTotalMB: 16384, Online: true}); err != nil {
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
	res, err := cl.DrainMachine(ctx, "box", false, false)
	if err != nil || !res.Machine.Draining() {
		t.Fatalf("client DrainMachine: %+v %v", res, err)
	}
	res, err = cl.DrainMachine(ctx, "box", true, false)
	if err != nil || res.Machine.Draining() {
		t.Fatalf("client DrainMachine cancel: %+v %v", res, err)
	}
}

// A machine joined with --ephemeral is marked ephemeral on first connect and
// automatically removed if it stays offline past EphemeralOfflineRemove with
// no running jobs left.
func TestEphemeralMachineAutoRemovesAfterOfflineWindow(t *testing.T) {
	oldWindow := EphemeralOfflineRemove
	EphemeralOfflineRemove = 50 * time.Millisecond
	defer func() { EphemeralOfflineRemove = oldWindow }()

	c, err := New(Config{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.probeFn = idleProbe
	serveLink(t, c)

	lines, tok, err := c.joinLine(JoinOptions{Ephemeral: true})
	if err != nil || !strings.Contains(lines.Sh, tok) {
		t.Fatalf("join line: %+v %v", lines, err)
	}
	joinWith(t, c, "eph-1", tok)

	m, ok, _ := c.store.GetMachine("eph-1")
	if !ok || !m.Ephemeral {
		t.Fatalf("expected eph-1 Ephemeral=true on join: ok=%v m=%+v", ok, m)
	}

	// Test offline retirement on a separate disconnected fixture so background
	// connection-setup writes (applyInteractive) cannot overwrite its state.
	offline := model.Machine{
		Name: "eph-offline", OS: "linux", Arch: "amd64", Cores: 8, MemTotalMB: 16384,
		Online: false, Ephemeral: true, OfflineSince: time.Now(),
	}
	if err := c.store.UpsertMachine(offline); err != nil {
		t.Fatal(err)
	}
	// Within the reconnect window: must stay.
	c.scheduleTick()
	if _, ok, _ := c.store.GetMachine("eph-offline"); !ok {
		t.Fatal("eph-offline removed before reconnect window elapsed")
	}

	// Past EphemeralOfflineRemove with no running jobs: removed automatically.
	offline.OfflineSince = time.Now().Add(-time.Second)
	_ = c.store.UpsertMachine(offline)
	c.scheduleTick()
	if _, ok, _ := c.store.GetMachine("eph-offline"); ok {
		t.Fatal("eph-offline should have been auto-removed after staying offline past reconnect window")
	}
}

// A draining machine is excluded from Available capabilities and routes with
// the command to cancel its drain.
func TestDrainingMachineExcludedFromCapabilities(t *testing.T) {
	c, err := New(Config{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	m := model.Machine{
		Name: "drain-box", OS: "linux", Arch: "amd64", Cores: 8, MemTotalMB: 16384,
		Online: true, Features: []string{"linux", "amd64", "docker"},
		Docker: &model.DockerEngine{Platform: "linux/amd64", CPUs: 8, MemMB: 16384},
	}
	if err := c.store.UpsertMachine(m); err != nil {
		t.Fatal(err)
	}
	if _, err := c.DrainMachine("drain-box", true, false); err != nil {
		t.Fatal(err)
	}

	caps, err := c.Capabilities()
	if err != nil {
		t.Fatal(err)
	}
	for _, avail := range caps.Any.Available {
		if avail.Machine == "drain-box" {
			t.Fatalf("draining machine listed as Available: %+v", avail)
		}
	}
	found := false
	for _, r := range caps.Any.Possible {
		if r.Machine == "drain-box" && strings.Contains(r.Reason, "draining") && strings.Contains(r.Command, "takt machine drain drain-box --cancel") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected draining route with cancel command in caps.Any.Possible, got %+v", caps.Any.Possible)
	}
}

// A failed auto-sleep attempt throttles further sleep retries without
// resetting the idle_since timestamp exposed by Status.
func TestFailedAutoSleepDoesNotResetIdleSince(t *testing.T) {
	c, _, _ := powerCoord(t)
	now := time.Now()
	idleAt := now.Add(-AutoSleepAfter - 10*time.Minute).Truncate(time.Second)
	m := model.Machine{
		Name: "sleepy", OS: "linux", Arch: "amd64", Cores: 8, MemTotalMB: 16384,
		Online: true, AutoSleep: true, Power: ready(),
	}
	if err := c.store.UpsertMachine(m); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.lastBusy = map[string]time.Time{"sleepy": idleAt}
	c.powerTickLocked([]model.Machine{m}, nil, nil, nil, now)
	c.mu.Unlock()

	st, err := c.Status()
	if err != nil {
		t.Fatal(err)
	}
	for _, ms := range st.Machines {
		if ms.Name == "sleepy" && !ms.IdleSince.Equal(idleAt) {
			t.Fatalf("auto-sleep attempt reset IdleSince to %v, want %v", ms.IdleSince, idleAt)
		}
	}
}

// Status exposes idle_since for online idle machines and leaves it zero when
// a machine is busy or offline.
func TestStatusReportsIdleSince(t *testing.T) {
	c, err := New(Config{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	idleAt := time.Now().Add(-5 * time.Minute).Truncate(time.Second)
	_ = c.store.UpsertMachine(model.Machine{Name: "idle-box", OS: "linux", Arch: "amd64", Cores: 8, MemTotalMB: 16384, Online: true})
	_ = c.store.UpsertMachine(model.Machine{Name: "busy-box", OS: "linux", Arch: "amd64", Cores: 8, MemTotalMB: 16384, Online: true})
	_ = c.store.UpsertMachine(model.Machine{Name: "off-box", OS: "linux", Arch: "amd64", Cores: 8, MemTotalMB: 16384, Online: false})
	_ = c.store.SaveJob(model.Job{ID: "j-busy", State: model.StateRunning, Machine: "busy-box", Needs: model.Needs{Cores: 1, MemMB: 512}, CreatedAt: idleAt})

	c.mu.Lock()
	c.lastBusy = map[string]time.Time{"idle-box": idleAt, "busy-box": idleAt, "off-box": idleAt}
	c.mu.Unlock()

	st, err := c.Status()
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]model.MachineStatus{}
	for _, m := range st.Machines {
		byName[m.Name] = m
	}
	if !byName["idle-box"].IdleSince.Equal(idleAt) {
		t.Fatalf("idle-box IdleSince = %v, want %v", byName["idle-box"].IdleSince, idleAt)
	}
	if !byName["busy-box"].IdleSince.IsZero() {
		t.Fatalf("busy-box IdleSince = %v, want zero while busy", byName["busy-box"].IdleSince)
	}
	if !byName["off-box"].IdleSince.IsZero() {
		t.Fatalf("off-box IdleSince = %v, want zero while offline", byName["off-box"].IdleSince)
	}
}

// An older coordinator ignores --ephemeral: the client refuses its line.
func TestJoinEphemeralNeedsACoordinatorThatKnowsIt(t *testing.T) {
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
	if _, _, err := cl.JoinCommand(context.Background(), JoinOptions{Ephemeral: true}); err == nil || !strings.Contains(err.Error(), "update it") {
		t.Fatalf("expected older-coordinator error for --ephemeral, got %v", err)
	}
}
