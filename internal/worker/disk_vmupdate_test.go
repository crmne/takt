//go:build !windows

package worker

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The mac-mini, 2026-12-25: the worker was on a build with a cleanup fix
// while its VM, given no job yet, still tidied with the build before it.
func TestTheWorkersCleanupUpdatesTheVMsTaktFirst(t *testing.T) {
	bin, root := t.TempDir(), t.TempDir()
	// No Docker: the pass must never reach this machine's.
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TAKT_CACHE_DIR", root)
	stale := filepath.Join(root, "cache", "app", "cache")
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-20 * 24 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	prev := updateVMTakt
	defer func() { updateVMTakt = prev }()
	first := false
	updateVMTakt = func(context.Context, io.Writer) error {
		_, err := os.Stat(stale)
		first = err == nil
		return errors.New("no route to host")
	}
	var log strings.Builder
	tidyAsWorker(context.Background(), &log, false)
	if !first {
		t.Error("the VM's takt wasn't updated before the pass")
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("a failed update stopped the pass (%v)", err)
	}
	if !strings.Contains(log.String(), "couldn't update takt in the Linux VM before tidying it: no route to host") {
		t.Errorf("log %q", log.String())
	}
}
