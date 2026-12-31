package store

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"takt.now/takt/internal/model"
)

// Interactive mode was called Desktop mode and stored as "desktop": a
// machine saved then keeps its setting, and one saved now uses the new key.
func TestAMachineStoredWithDesktopKeepsItsInteractiveSetting(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "takt.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.db.Exec(`INSERT INTO machines (name, data) VALUES (?, ?), (?, ?)`,
		"laptop", `{"name":"laptop","os":"linux","laptop":true,"desktop":false}`,
		"box", `{"name":"box","os":"linux","desktop":true}`); err != nil {
		t.Fatal(err)
	}
	m, _, err := s.GetMachine("laptop")
	if err != nil || m.Interactive == nil || *m.Interactive || m.InteractiveMode() {
		t.Fatalf("laptop: %+v %v", m.Interactive, err)
	}
	ms, err := s.ListMachines()
	if err != nil || len(ms) != 2 || ms[0].Name != "box" || !ms[0].InteractiveMode() {
		t.Fatalf("list: %+v %v", ms, err)
	}
	if err := s.UpsertMachine(ms[0]); err != nil {
		t.Fatal(err)
	}
	var raw string
	_ = s.db.QueryRow(`SELECT data FROM machines WHERE name = 'box'`).Scan(&raw)
	if !strings.Contains(raw, `"interactive":true`) || strings.Contains(raw, `"desktop"`) {
		t.Fatalf("saved as %s", raw)
	}
}

func TestEarlyFailuresDontTeachSizing(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "takt.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	for i := 0; i < 3; i++ {
		_ = s.RecordRun(Run{Project: "spotifast", Kind: "full checks", Machine: "workstation", DurationSec: 0.2, PeakMemMB: 40, AvgCores: 0.1, PeakCores: 0.1, Outcome: "failed", At: now})
	}
	_ = s.RecordRun(Run{Project: "spotifast", Kind: "full checks", Machine: "workstation", DurationSec: 30, PeakMemMB: 50, Outcome: "infra", At: now})
	stats, _ := s.LoadHistoryStats()
	if h := stats[HistoryKey("full checks", "workstation")]; h.SizeRuns != 0 || h.PeakMemMB != 0 {
		t.Fatalf("early failures taught sizing: %+v", h)
	}
	_ = s.RecordRun(Run{Project: "spotifast", Kind: "full checks", Machine: "workstation", DurationSec: 600, PeakMemMB: 14336, Outcome: "oom", At: now})
	_ = s.RecordRun(Run{Project: "spotifast", Kind: "full checks", Machine: "workstation", DurationSec: 300, PeakMemMB: 9000, AvgCores: 6, PeakCores: 8, Outcome: "failed", At: now})
	stats, _ = s.LoadHistoryStats()
	if h := stats[HistoryKey("full checks", "workstation")]; h.SizeRuns != 1 || h.PeakMemMB != 14336 || h.CapKillMB != 14336 || h.FailedPeakMB != 9000 || h.P95AvgCores != 0 {
		t.Fatalf("a cap kill sizes, a failed run only offers its peak: %+v", h)
	}
}

// A run that failed after a while (a test suite that died at a missing
// database) may have stopped before the real work: it never sizes the
// next run by itself, it only keeps the highest peak a failure reached.
func TestFailedRunsDontSetTheSize(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "takt.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	_ = s.RecordRun(Run{Project: "app", Kind: "system tests", Machine: "box", DurationSec: 45, PeakMemMB: 1100, AvgCores: 1, Outcome: "failed", At: now})
	stats, _ := s.LoadHistoryStats()
	h := stats[HistoryKey("system tests", "box")]
	if h.SizeRuns != 0 || h.PeakMemMB != 0 || h.P95MemMB != 0 || h.P95AvgCores != 0 || h.FailedPeakMB != 1100 {
		t.Fatalf("a failed run sized the job: %+v", h)
	}
	_ = s.RecordRun(Run{Project: "app", Kind: "system tests", Machine: "box", DurationSec: 300, PeakMemMB: 2600, AvgCores: 3, Outcome: "done", At: now})
	stats, _ = s.LoadHistoryStats()
	if h := stats[HistoryKey("system tests", "box")]; h.SizeRuns != 1 || h.PeakMemMB != 2600 || h.P95AvgCores != 3 {
		t.Fatalf("a passing run sizes it: %+v", h)
	}
}

func TestHistoryKeepsTheHighestSidecarPeak(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "takt.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	_ = s.RecordRun(Run{Project: "cww", Kind: "rails test", Machine: "gpubox", DurationSec: 120, PeakMemMB: 3000, SidecarPeakMB: 900, AvgCores: 2, PeakCores: 4, Outcome: "done", At: now})
	_ = s.RecordRun(Run{Project: "cww", Kind: "rails test", Machine: "gpubox", DurationSec: 130, PeakMemMB: 3100, SidecarPeakMB: 1400, AvgCores: 2, PeakCores: 4, Outcome: "done", At: now})
	_ = s.RecordRun(Run{Project: "cww", Kind: "rails test", Machine: "gpubox", DurationSec: 2, PeakMemMB: 100, SidecarPeakMB: 5000, Outcome: "failed", At: now}) // too short to teach sizing
	h, _ := s.LoadHistoryStats()
	if got := h[HistoryKey("rails test", "gpubox")].SidecarPeakMB; got != 1400 {
		t.Fatalf("sidecar peak = %d, want 1400", got)
	}
}

func TestHistorySizesCoresByAverageAndDropsImpossibleSamples(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "takt.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	_ = s.RecordRun(Run{Project: "cww", Kind: "lint", Machine: "local", DurationSec: 120, PeakMemMB: 3000, AvgCores: 1.5, PeakCores: 18.4, Outcome: "done", At: now})
	_ = s.RecordRun(Run{Project: "cww", Kind: "lint", Machine: "local", DurationSec: 120, PeakMemMB: 3000, AvgCores: 122212.8, PeakCores: 122212.8, Outcome: "done", At: now})
	h, err := s.LoadHistoryStats()
	if err != nil {
		t.Fatal(err)
	}
	if got := h["lint\x00local"].P95AvgCores; got != 1.5 {
		t.Fatalf("p95 average cores %.1f, want 1.5", got)
	}
}

// Old finished jobs go, with all but the latest runs of each job's
// history; jobs still queued or running and recent ones stay.
func TestPruneKeepsWhatIsRecentOrUnfinished(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "takt.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	old := now.Add(-40 * 24 * time.Hour)
	for _, j := range []model.Job{
		{ID: "old", State: model.StateDone, CreatedAt: old, EndedAt: old},
		{ID: "recent", State: model.StateFailed, CreatedAt: now, EndedAt: now},
		{ID: "queued", State: model.StateQueued, CreatedAt: old},
	} {
		if err := s.SaveJob(j); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < HistoryRunsKept+5; i++ {
		_ = s.RecordRun(Run{Project: "p", Kind: "k", Machine: "m", DurationSec: 1, PeakMemMB: 100, AvgCores: 1, PeakCores: 1, Outcome: "done", At: now.Add(time.Duration(i) * time.Second)})
	}
	ids, err := s.Prune(now.Add(-30 * 24 * time.Hour))
	if err != nil || strings.Join(ids, ",") != "old" {
		t.Fatalf("pruned %v %v", ids, err)
	}
	for id, want := range map[string]bool{"old": false, "recent": true, "queued": true} {
		if _, ok, _ := s.GetJob(id); ok != want {
			t.Errorf("%s kept=%v, want %v", id, ok, want)
		}
	}
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM job_history`).Scan(&n)
	if n != HistoryRunsKept {
		t.Fatalf("history rows %d, want %d", n, HistoryRunsKept)
	}
	ended, err := s.ListJobsEndedSince(now.Add(-time.Hour), model.StateDone, model.StateFailed)
	if err != nil || len(ended) != 1 || ended[0].ID != "recent" {
		t.Fatalf("ended since: %+v %v", ended, err)
	}
}

// A passing run's peak GPU memory is kept with it, and the history gives
// the median of the runs that measured any: failed runs and runs on a
// machine that doesn't measure say nothing.
func TestHistoryKeepsTheMedianGPUPeak(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "takt.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	for _, gpu := range []int{2000, 3000, 9000, 0} {
		_ = s.RecordRun(Run{Project: "film", Kind: "render", Machine: "box", DurationSec: 60, PeakMemMB: 1000, PeakGPUMemMB: gpu, Outcome: "done", At: now})
	}
	_ = s.RecordRun(Run{Project: "film", Kind: "render", Machine: "box", DurationSec: 60, PeakMemMB: 1000, PeakGPUMemMB: 100, Outcome: "failed", At: now})
	stats, err := s.LoadHistoryStats()
	if err != nil {
		t.Fatal(err)
	}
	if h := stats[HistoryKey("render", "box")]; h.P50GPUMemMB != 3000 {
		t.Fatalf("median GPU peak %d, want 3000: %+v", h.P50GPUMemMB, h)
	}
}

func TestMachineUpdatesPreserveSubmissionPolicy(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "takt.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	snapshot := model.Machine{Name: "client"}
	if err := s.UpsertMachine(snapshot); err != nil {
		t.Fatal(err)
	}
	for _, off := range []bool{true, false} {
		if err := s.SetSubmitOff(snapshot.Name, off); err != nil {
			t.Fatal(err)
		}
		snapshot.Cores++
		if err := s.UpsertMachine(snapshot); err != nil {
			t.Fatal(err)
		}
		got, ok, err := s.GetMachine(snapshot.Name)
		if err != nil || !ok || got.SubmitOff != off || got.Cores != snapshot.Cores {
			t.Fatalf("after stale update: submit off=%v cores=%d err=%v", got.SubmitOff, got.Cores, err)
		}
		snapshot = got
	}
}

// What runs add to the disk is learned from those that measured it, failed
// ones too: a build fills the disk whether its tests pass or not.
func TestHistoryLearnsWhatAJobAddsToTheDisk(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "takt.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i, r := range []Run{{DiskMB: 1000, Outcome: "done"}, {DiskMB: 5000, Outcome: "failed"}, {DiskMB: 3000, Outcome: "done"}, {Outcome: "done"}} {
		r.Project, r.Kind, r.Machine, r.DurationSec, r.At = "app", "build", "w", 60, time.Now().Add(time.Duration(i)*time.Second)
		if err := s.RecordRun(r); err != nil {
			t.Fatal(err)
		}
	}
	stats, err := s.LoadHistoryStats()
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range stats {
		if h.DiskMB != 4000 || h.DiskRuns != 3 {
			t.Errorf("%d MB from %d runs, want 4000 from 3", h.DiskMB, h.DiskRuns)
		}
	}
	if len(stats) != 1 {
		t.Errorf("%d kinds", len(stats))
	}
}

// Hot status, scheduling and prune queries read jobs and job_history through
// indexes instead of scanning every stored row.
func TestHotQueriesUseIndexes(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "takt.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, tc := range []struct {
		name, query, wantIndex string
	}{
		{"ListRecentJobs", `SELECT data FROM jobs ORDER BY created_at DESC LIMIT 50`, "idx_jobs_created_at"},
		{"ComputeMetrics", `SELECT data FROM jobs WHERE created_at >= 1`, "idx_jobs_created_at"},
		{"Prune", `SELECT id FROM jobs WHERE ended_at > 0 AND ended_at < 100`, "idx_jobs_ended_at"},
		{"ListJobsEndedSince", `SELECT data FROM jobs WHERE ended_at >= 1 AND state IN ('done', 'failed')`, "idx_jobs_state_ended_at"},
		{"LoadHistoryStats", `SELECT project, kind, machine, family, duration_sec, peak_mem_mb, peak_gpu_mem_mb, sidecar_peak_mb, avg_cpu_cores, peak_cpu_cores, outcome FROM job_history ORDER BY recorded_at DESC, id DESC LIMIT 2000`, "idx_history_recorded_at"},
	} {
		rows, err := s.db.Query("EXPLAIN QUERY PLAN " + tc.query)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				rows.Close()
				t.Fatalf("%s scan: %v", tc.name, err)
			}
			plan = append(plan, detail)
		}
		rows.Close()
		joined := strings.Join(plan, " | ")
		if !strings.Contains(joined, tc.wantIndex) {
			t.Errorf("%s plan = %q, want %s", tc.name, joined, tc.wantIndex)
		}
	}
}
