package coord

import (
	"path/filepath"
	"testing"
	"time"

	"takt.now/takt/internal/model"
)

// A job cancelled between its launch and its run's first look at it was
// saved as running again from the run's older copy, and ran to its end.
func TestACancelAsTheJobStartsStands(t *testing.T) {
	c, err := New(Config{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	launched := model.Job{ID: "j-cancelled", Command: "true", State: model.StateRunning, Machine: "gpubox",
		LogPath: filepath.Join(c.logsDir, "j-cancelled.log"), Needs: model.Needs{Cores: 1, MemMB: 256},
		CreatedAt: time.Now(), StartedAt: time.Now()}
	if err := c.store.SaveJob(launched); err != nil {
		t.Fatal(err)
	}
	if err := c.Cancel(launched.ID, "test"); err != nil {
		t.Fatal(err)
	}
	c.runJob(launched, model.Machine{Name: "gpubox"})
	if got, _, _ := c.store.GetJob(launched.ID); got.State != model.StateCancelled {
		t.Fatalf("the cancelled job is %s", got.State)
	}
	// The same for a run already under way.
	launched.ShipSec = 1
	if c.saveRun(launched, launched.Attempt()) {
		t.Fatal("a cancelled job was saved as running")
	}
	if got, _, _ := c.store.GetJob(launched.ID); got.State != model.StateCancelled || got.ShipSec != 0 {
		t.Fatalf("the cancelled job is %s", got.State)
	}
}
