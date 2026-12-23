package worker

import (
	"testing"
	"time"

	"takt.now/takt/internal/model"
	"takt.now/takt/internal/power"
)

func TestAStaleStaticProbeIsServedWhileANewOneIsTaken(t *testing.T) {
	static.Lock()
	old := time.Now().Add(-StaticProbeTTL - time.Minute)
	static.probe, static.at, static.refreshing = staticProbe{Features: []string{"remembered"}}, old, false
	static.Unlock()

	if got := loadStaticProbe(); len(got.Features) != 1 || got.Features[0] != "remembered" {
		t.Fatalf("a stale reading should be served while refreshing, got %+v", got)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		static.Lock()
		at := static.at
		static.Unlock()
		if at.After(old) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the stale reading was never taken again")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestParsePSSnapshot(t *testing.T) {
	rows := parsePSSnapshot("  12.5  2048 /Applications/Google Chrome.app/Contents/MacOS/Google Chrome\n 0.0 100 launchd\nbad line\n")
	if len(rows) != 2 {
		t.Fatalf("rows: %+v", rows)
	}
	if rows[0].CPUPct != 12.5 || rows[0].RSSKB != 2048 || rows[0].Comm != "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" {
		t.Fatalf("row 0: %+v", rows[0])
	}
}

// Installing the polkit rule on a joined machine must show up without
// restarting its worker: power is read again once its reading is
// PowerProbeTTL (2 minutes) old, and at once when the coordinator asks to
// check again.
func TestPowerIsDetectedAgainAfterItsTTLAndOnCheckAgain(t *testing.T) {
	if PowerProbeTTL > 2*time.Minute {
		t.Fatalf("power is reused for %v; read it again at least every 2 minutes", PowerProbeTTL)
	}
	lastPower.Lock()
	lastPower.info = nil
	lastPower.Unlock()
	canSuspend, calls := false, 0
	defer func(orig func() *power.Info) { detectPower = orig }(detectPower)
	detectPower = func() *power.Info {
		calls++
		return &power.Info{Wakeable: true, MAC: "30:c5:99:a8:ed:44", CanSuspend: canSuspend}
	}
	if p := loadPower(false); p.CanSuspend || calls != 1 {
		t.Fatalf("first reading: %+v after %d detections", p, calls)
	}
	canSuspend = true // the polkit rule went in
	if p := loadPower(false); p.CanSuspend || calls != 1 {
		t.Fatalf("a fresh reading wasn't reused: %+v after %d detections", p, calls)
	}
	if p := loadPower(true); !p.CanSuspend || calls != 2 {
		t.Fatalf("check again didn't detect again: %+v after %d detections", p, calls)
	}
	canSuspend = false
	defer func(orig time.Duration) { PowerProbeTTL = orig }(PowerProbeTTL)
	PowerProbeTTL = 0
	if p := loadPower(false); p.CanSuspend || calls != 3 {
		t.Fatalf("a reading past its TTL was reused: %+v after %d detections", p, calls)
	}
}

// A running Colima made Takt size a Mac's container jobs by Colima's VM,
// though they run in Takt's own (#38).
func TestAMacsOwnDockerIsNotWhereItsJobsRun(t *testing.T) {
	colima := func() *model.DockerEngine { return &model.DockerEngine{CPUs: 4, MemMB: 6144} }
	if got := ownDocker("darwin", colima); got != nil {
		t.Fatalf("a Mac reports %+v, want only its Linux VM", got)
	}
	if got := ownDocker("linux", colima); got == nil || got.CPUs != 4 {
		t.Fatalf("a Linux machine reports %+v, want its own Docker", got)
	}
}
