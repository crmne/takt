package sched

import (
	"strings"
	"testing"
	"time"

	"takt.now/takt/internal/model"
)

// A preview starts beside whatever runs on the machine, as long as the
// machine itself has the memory for it: someone is waiting to look.
func TestAPreviewNeedsNoRoom(t *testing.T) {
	now := time.Now()
	full := linuxMachine(20000, 15) // under pressure enough to hold jobs back
	full.MemMeasured, full.JobsUseMB = true, 40000
	full.CPUPSIMeasured, full.CPUUsePct, full.CPUPSI = true, 100, 95
	on := true
	full.Interactive = &on
	full.Features = []string{"linux", "on:chalk"}
	running := []model.Job{{ID: "suite", Kind: "suite", Machine: "chalk", State: model.StateRunning, StartedAt: now, Needs: model.Needs{Cores: 24, MemMB: 61000}}}
	job := model.Job{ID: "site", Here: true, State: model.StateQueued, CreatedAt: now, Needs: model.Needs{Features: []string{"on:chalk"}}}
	starts := func(m model.Machine, j model.Job) bool {
		for _, a := range Plan(Snapshot{Now: now, Machines: []model.Machine{m}, Running: running, Queued: []model.Job{j}}) {
			if a.JobID == j.ID && a.Kind == ActionStart {
				return true
			}
		}
		return false
	}
	if starts(full, job) {
		t.Fatal("an ordinary job started on a machine without room")
	}
	job.Preview = true
	if !starts(full, job) {
		t.Fatal("a preview waits for room")
	}
	short := full
	short.MemAvailMB = 1000
	if starts(short, job) {
		t.Fatal("a preview started on a machine that is out of memory")
	}
	if r := Refuse(short, Usage{}, job, EffectiveNeeds(job, nil), now); !r.Busy || !strings.Contains(r.String(), "kept for the system") {
		t.Fatalf("it says %q", r)
	}
	// A setting of the person's still holds.
	off := full
	off.PausedSince = now
	if starts(off, job) {
		t.Fatal("a preview started on a machine with jobs off")
	}
}

func TestAPreviewIsTheLastToMakeRoom(t *testing.T) {
	t0 := time.Now()
	running := []model.Job{
		{ID: "site", Machine: "chalk", Priority: model.PriorityIdle, Preview: true, StartedAt: t0.Add(time.Hour)},
		{ID: "release", Machine: "chalk", Priority: model.PriorityShip, StartedAt: t0},
	}
	for range 2 {
		if j, _ := ShedVictim("chalk", running, nil); j.ID != "release" {
			t.Fatalf("victim %s, want release", j.ID)
		}
		running[0], running[1] = running[1], running[0]
	}
	if j, ok := ShedVictim("chalk", running, map[string]string{"release": "going back"}); !ok || j.ID != "site" {
		t.Fatalf("victim %q, want site", j.ID)
	}
}
