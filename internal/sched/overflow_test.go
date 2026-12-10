package sched

import (
	"fmt"
	"testing"
	"time"

	"takt.now/takt/internal/model"
)

// Normal machines take jobs before overflow machines whenever they fit
// without overcommitting, even if an overflow machine has more free room.
func TestNormalMachineBeatsOverflowWhenItFits(t *testing.T) {
	now := time.Now()
	machines := []model.Machine{
		{Name: "owned", OS: "linux", Cores: 16, MemTotalMB: 32768, MemAvailMB: 20000, Online: true},
		{Name: "burst", OS: "linux", Cores: 16, MemTotalMB: 32768, MemAvailMB: 30000, Online: true, Overflow: true},
	}
	// owned is already half busy, burst is completely idle.
	running := []model.Job{{ID: "r1", Machine: "owned", State: model.StateRunning, Needs: model.Needs{Cores: 8, MemMB: 8192}}}
	job := model.Job{ID: "j1", Kind: "unit", Priority: model.PriorityCheck, State: model.StateQueued, Needs: model.Needs{Cores: 4, MemMB: 4096}, CreatedAt: now}
	actions := Plan(Snapshot{Now: now, Machines: machines, Running: running, Queued: []model.Job{job}})
	if len(actions) != 1 || actions[0].Kind != ActionStart || actions[0].Machine != "owned" {
		t.Fatalf("expected normal machine owned to beat overflow machine burst, got %+v", actions)
	}
}

// Once normal machines would have to overcommit, an overflow machine with
// physical headroom takes the job.
func TestOverflowTakesWorkBeforeNormalOvercommits(t *testing.T) {
	now := time.Now()
	machines := []model.Machine{
		{Name: "owned", OS: "linux", Cores: 8, MemTotalMB: 32768, MemAvailMB: 24000, Online: true},
		{Name: "burst", OS: "linux", Cores: 16, MemTotalMB: 32768, MemAvailMB: 30000, Online: true, Overflow: true},
	}
	// owned has all 8 physical cores reserved; another 4-core job would overcommit it.
	running := []model.Job{{ID: "r1", Machine: "owned", State: model.StateRunning, Needs: model.Needs{Cores: 8, MemMB: 8192}}}
	job := model.Job{ID: "j1", Kind: "unit", Priority: model.PriorityCheck, State: model.StateQueued, Needs: model.Needs{Cores: 4, MemMB: 4096}, CreatedAt: now}
	actions := Plan(Snapshot{Now: now, Machines: machines, Running: running, Queued: []model.Job{job}})
	if len(actions) != 1 || actions[0].Kind != ActionStart || actions[0].Machine != "burst" {
		t.Fatalf("expected overflow machine burst to beat overcommitting owned, got %+v", actions)
	}
}

// Among overflow machines that fit without overcommitting, Takt bin-packs
// onto the fullest one so the emptier ones stay idle and can turn off.
func TestOverflowMachinesBinPackInsteadOfSpread(t *testing.T) {
	now := time.Now()
	machines := []model.Machine{
		{Name: "ovf-1", OS: "linux", Cores: 16, MemTotalMB: 32768, MemAvailMB: 30000, Online: true, Overflow: true},
		{Name: "ovf-2", OS: "linux", Cores: 16, MemTotalMB: 32768, MemAvailMB: 30000, Online: true, Overflow: true},
	}
	// ovf-1 already has a job; ovf-2 is idle. The next job packs onto ovf-1.
	running := []model.Job{{ID: "r1", Machine: "ovf-1", State: model.StateRunning, Needs: model.Needs{Cores: 4, MemMB: 4096}}}
	job := model.Job{ID: "j1", Kind: "unit", Priority: model.PriorityCheck, State: model.StateQueued, Needs: model.Needs{Cores: 4, MemMB: 4096}, CreatedAt: now}
	actions := Plan(Snapshot{Now: now, Machines: machines, Running: running, Queued: []model.Job{job}})
	if len(actions) != 1 || actions[0].Kind != ActionStart || actions[0].Machine != "ovf-1" {
		t.Fatalf("expected bin-pack onto busier overflow machine ovf-1, got %+v", actions)
	}

	// Four 4-core jobs on two idle 16-core overflow machines pack onto one
	// machine instead of splitting two and two.
	var queued []model.Job
	for i := range 4 {
		queued = append(queued, model.Job{
			ID:        fmt.Sprintf("q%d", i),
			Kind:      "unit",
			Priority:  model.PriorityCheck,
			State:     model.StateQueued,
			Needs:     model.Needs{Cores: 4, MemMB: 4096},
			CreatedAt: now.Add(time.Duration(i) * time.Second),
		})
	}
	per := map[string]int{}
	for _, a := range Plan(Snapshot{Now: now, Machines: machines, Queued: queued}) {
		per[a.Machine]++
	}
	if per["ovf-1"] != 4 && per["ovf-2"] != 4 {
		t.Fatalf("expected all 4 jobs to pack onto one overflow machine, got %v", per)
	}
}
