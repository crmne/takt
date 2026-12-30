package sysinstall

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// An update takes ownership of folders that running jobs write in: a file
// gone meanwhile is no reason to stop before the services restart.
func TestChownTreeSkipsAFileThatWent(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"a.log", "b.log.offset", "c.log"} {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	was := lchown
	defer func() { lchown = was }()
	done := map[string]bool{}
	lchown = func(p string, _, _ int) error {
		done[filepath.Base(p)] = true
		if filepath.Base(p) == "b.log.offset" {
			return &fs.PathError{Op: "lchown", Path: p, Err: fs.ErrNotExist}
		}
		return nil
	}
	if err := chownTree(dir, 1, 1); err != nil || !done["c.log"] {
		t.Fatalf("%v, reached %v", err, done)
	}
	lchown = func(string, int, int) error { return fs.ErrPermission }
	if err := chownTree(dir, 1, 1); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("hid %v", err)
	}
}
