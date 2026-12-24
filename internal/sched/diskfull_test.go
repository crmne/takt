package sched

import (
	"testing"
	"time"

	"takt.now/takt/internal/model"
)

// A machine whose disk is nearly full takes no job until its worker has
// freed room (busy, not refused for good); a --here job, which runs in its
// person's own folder, still starts.
func TestAMachineWithANearlyFullDiskTakesNoJob(t *testing.T) {
	now := time.Now()
	m := model.Machine{Name: "w", OS: "linux", Cores: 12, MemTotalMB: 32768, MemAvailMB: 30000, Online: true,
		Features: []string{"docker"}, Docker: &model.DockerEngine{CPUs: 12, MemMB: 32768},
		WorkDisk: &model.VMDisk{Name: "disk", FreeBytes: 12 << 30, SizeBytes: 464 << 30, At: now}}
	job := model.Job{SnapshotRef: "abc", Container: &model.Container{}}
	here := model.Job{Here: true}
	needs := model.Needs{Cores: 2, MemMB: 2048}

	if r := Refuse(m, Usage{}, job, needs, now); r.State != DiskFullState || !r.Busy {
		t.Fatalf("2%% free: %+v", r)
	}
	if r := Refuse(m, Usage{}, here, needs, now); r.State == DiskFullState {
		t.Fatalf("a --here job: %+v", r)
	}
	m.WorkDisk.FreeBytes = 33 << 30 // 7%: several builds at once would fill it
	if r := Refuse(m, Usage{}, job, needs, now); r.State != "has less than 10% of its disk free" {
		t.Fatalf("7%% free: %+v", r)
	}
	m.WorkDisk.FreeBytes = 56 << 30 // 12%: short, but the worker frees room as jobs start
	if r := Refuse(m, Usage{}, job, needs, now); r != (Refusal{}) {
		t.Fatalf("12%% free: %+v", r)
	}
	m.WorkDisk = nil // a worker too old to say
	if r := Refuse(m, Usage{}, job, needs, now); r != (Refusal{}) {
		t.Fatalf("unknown: %+v", r)
	}
}
