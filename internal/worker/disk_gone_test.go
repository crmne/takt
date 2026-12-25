//go:build !windows

package worker

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// goneDocker puts a docker on the PATH that lists three containers and can
// inspect one: stderr is what it says of the others.
func goneDocker(t *testing.T, stderr string) {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
case "$1 $2" in
"ps -aq") printf 'live\nghost1\nghost2\n' ;;
"container inspect")
	echo '{"Id":"live","Created":"2026-12-03T09:56:26Z","State":{"Status":"exited","FinishedAt":"2026-12-03T09:56:35Z"},"Config":{"Labels":{"takt.job":"20261203-105621-a30aa158"}}}'
	cat >&2 <<'END'
` + stderr + `
END
	exit 1 ;;
"volume ls") ;;
*) echo "unexpected: $*" >&2; exit 2 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// A Docker stopped halfway through removing a container lists it for good
// and can't inspect it. Two of those kept a Mac's Linux VM from removing any
// container, image or cache for weeks, until its disk was full.
func TestAContainerDockerLostDoesNotStopTheCleanup(t *testing.T) {
	goneDocker(t, `Error response from daemon: No such container: ghost1
Error response from daemon: No such container: ghost2`)
	root := t.TempDir()
	target := filepath.Join(root, "cache", "app", "cargo-target")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-20 * 24 * time.Hour)
	if err := os.Chtimes(target, old, old); err != nil {
		t.Fatal(err)
	}
	d := fakeDisk(90*gb, 100*gb, 0)
	e := &tidyEnv{now: time.Now(), root: root, docker: dockerCLI{}, cacheDisk: d, dockerDisk: d}
	if got := e.containerItems(context.Background()); len(got) != 1 {
		t.Errorf("containers to remove: %d, want the one Docker knows", len(got))
	}
	if got := e.cacheItems(context.Background()); len(got) != 1 || !got[0].due() {
		t.Errorf("caches to remove: %+v, want the one unused for 20 days", got)
	}
}

// Anything else Docker can't say still stops what depends on it, since a job
// could be using it, and the pass says so once.
func TestAListingDockerFailsKeepsEverythingAndSaysSo(t *testing.T) {
	goneDocker(t, `Error response from daemon: No such container: ghost1
Error response from daemon: context deadline exceeded`)
	var log strings.Builder
	e := &tidyEnv{now: time.Now(), root: t.TempDir(), docker: &loggedDocker{dockerOps: dockerCLI{}, log: &log, said: map[string]bool{}}}
	for range 2 {
		if got := e.containerItems(context.Background()); len(got) != 0 {
			t.Errorf("containers to remove: %d, want none", len(got))
		}
	}
	if n := strings.Count(log.String(), "couldn't list Docker's containers"); n != 1 || !strings.Contains(log.String(), "deadline exceeded") {
		t.Errorf("log: %q, want the failure said once", log.String())
	}
}
