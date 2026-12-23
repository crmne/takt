//go:build !windows

package worker

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"takt.now/takt/internal/model"
)

// A job whose log couldn't be written, with the worker's disk full, was
// reported done with exit 0 while its container still ran: docker start had
// ended, and Docker says exit code 0 until a container exits.
func TestAJobIsWaitedForWhenItsLogIsCut(t *testing.T) {
	dir := t.TempDir()
	// A Docker whose start fails at once, with the container running until
	// docker wait returns.
	script := `#!/bin/sh
case $1 in
start) echo "write /dev/stderr: no space left on device" >&2; exit 1 ;;
wait) touch "$FAKE/exited"; echo 7 ;;
inspect) if [ -e "$FAKE/exited" ]; then echo false; else echo true; fi ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE", dir)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	var log bytes.Buffer
	if err := runToExit("c1", &log); err == nil {
		t.Fatal("docker start's error was lost")
	}
	if _, err := os.Stat(filepath.Join(dir, "exited")); err != nil {
		t.Fatal("it returned with the container still running")
	}
	if !strings.Contains(log.String(), "this log is incomplete") {
		t.Fatalf("log: %s", log.String())
	}
}

func TestOnlyAnExitedContainerSucceeds(t *testing.T) {
	failed := errors.New("exit status 1")
	for _, c := range []struct {
		status, code string
		err          error
		want         int
		infra        bool
	}{
		{"exited", "0", nil, 0, false},
		{"exited", "0", failed, 0, false}, // only its log was cut
		{"exited", "3", failed, 3, false},
		{"running", "0", failed, 1, true},
		{"created", "0", failed, 1, true},
		{"created", "127", failed, 127, false},
	} {
		got, infra := containerExit(c.status, c.code, c.err)
		if got != c.want || (infra != "") != c.infra {
			t.Errorf("%s %s: got %d %q", c.status, c.code, got, infra)
		}
	}
}

// Against Docker itself (TAKT_DOCKER_TEST=1), with the log on a full device.
func TestAFullDiskDoesNotEndAJob(t *testing.T) {
	dir := dockerTest(t)
	full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Skip("no /dev/full")
	}
	defer full.Close()
	res := runInContainer(context.Background(), ExecRequest{
		JobID: "test-full-" + time.Now().Format("150405.000"), Command: "for i in 1 2 3 4; do echo $i; sleep 1; done; exit 5",
		WorkDir: dir, Cores: 1, MemMB: 128, RepoID: "takt-test", Container: &model.Container{Image: "alpine:3.20"},
	}, dir, full)
	if res.ExitCode != 5 || res.InfraError != "" {
		t.Fatalf("exit %d, infra %q", res.ExitCode, res.InfraError)
	}
}
