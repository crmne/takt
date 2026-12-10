package sched

import (
	"strings"
	"testing"
	"time"

	"takt.now/takt/internal/model"
	"takt.now/takt/internal/power"
)

// A draining machine takes no new jobs (even pinned ones), while another
// healthy machine takes the work and the wait reason says it is draining.
func TestDrainingMachineRefusesNewJobs(t *testing.T) {
	now := time.Now()
	draining := model.Machine{
		Name: "burst-1", OS: "linux", Cores: 16, MemTotalMB: 32768, MemAvailMB: 30000,
		Online: true, DrainingSince: now.Add(-2 * time.Minute),
	}
	healthy := model.Machine{
		Name: "owned", OS: "linux", Cores: 16, MemTotalMB: 32768, MemAvailMB: 30000,
		Online: true,
	}
	job := model.Job{ID: "j1", Kind: "unit", Priority: model.PriorityCheck, State: model.StateQueued, Needs: model.Needs{Cores: 2, MemMB: 2048}, CreatedAt: now}
	actions := Plan(Snapshot{Now: now, Machines: []model.Machine{draining, healthy}, Queued: []model.Job{job}})
	if len(actions) != 1 || actions[0].Kind != ActionStart || actions[0].Machine != "owned" {
		t.Fatalf("expected job to land on healthy owned machine, got %+v", actions)
	}

	// Even a job pinned to the draining machine is refused with a draining reason.
	pinned := model.Job{
		ID: "j2", Kind: "unit", Priority: model.PriorityCheck, State: model.StateQueued,
		PinMachine: "burst-1", Needs: model.Needs{Cores: 2, MemMB: 2048, Features: []string{"on:burst-1"}}, CreatedAt: now,
	}
	ref := Refuse(draining, Usage{}, pinned, pinned.Needs, now)
	if ref == (Refusal{}) || !strings.Contains(ref.State, "draining since") {
		t.Fatalf("expected draining refusal for pinned job, got %+v", ref)
	}
	if acts := Plan(Snapshot{Now: now, Machines: []model.Machine{draining}, Queued: []model.Job{pinned}}); len(acts) != 0 {
		t.Fatalf("draining machine should place no new jobs, got %+v", acts)
	}
}

// A draining machine is never woken up for queued work.
func TestDrainingMachineIsNotWakeable(t *testing.T) {
	now := time.Now()
	m := model.Machine{
		Name: "box", OS: "linux", Online: false, AutoSleep: true,
		AsleepSince: now.Add(-10 * time.Minute), DrainingSince: now.Add(-15 * time.Minute),
		Power: &power.Info{Wakeable: true, MAC: "aa:bb:cc:dd:ee:ff", CanSuspend: true},
	}
	if WakeableForWork(m) {
		t.Fatal("a draining machine must not be wakeable for work")
	}
}
