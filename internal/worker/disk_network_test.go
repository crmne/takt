//go:build !windows

package worker

import (
	"context"
	"io"
	"slices"
	"testing"
	"time"
)

// Networks of jobs that were cut off used up Docker's address ranges on a
// Mac, and the next one covered the owner's own network.
func TestTheCleanupRemovesNetworksCutOffJobsLeft(t *testing.T) {
	now := time.Now()
	old := now.Add(-3 * 24 * time.Hour)
	sidecar := func(p string) map[string]string { return map[string]string{"com.docker.compose.project": p} }
	const left = "takt-20261224-004256-2606da71-r0"
	d := fakeDisk(90*gb, 100*gb, 0)
	f := &fakeDocker{networks: []dNetwork{
		{ID: "left", Name: left + "_default", Labels: sidecar(left), Created: old},
		{ID: "here", Name: "mine", Labels: map[string]string{"takt.job": "20261224-004256-2606da71"}, Created: old},
		{ID: "running", Name: "takt-20261221-004256-2606da72-r0_default", Labels: sidecar("takt-20261221-004256-2606da72-r0"), Created: old, Used: true},
		{ID: "new", Name: "takt-20261224-104256-2606da73-r0_default", Labels: sidecar("takt-20261224-104256-2606da73-r0"), Created: now.Add(-2 * time.Hour)},
		{ID: "theirs", Name: "shop_default", Labels: sidecar("shop"), Created: old},
		{ID: "bridge", Name: "bridge", Created: old},
	}}
	e := &tidyEnv{now: now, root: t.TempDir(), docker: f, cacheDisk: d, dockerDisk: d}
	runTidy(context.Background(), []tidyStep{{"networks", e.networkItems}}, io.Discard)
	slices.Sort(f.removed)
	if want := []string{"network here", "network left"}; !slices.Equal(f.removed, want) {
		t.Fatalf("removed %q, want %q", f.removed, want)
	}
}
