package scratch

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// oldSession is a session's folder last seen just over TrimAfter ago, a
// repository to push to outside it, and a way to age what a test puts in.
func oldSession(t *testing.T) (root, dir, origin string, now time.Time, age func()) {
	t.Helper()
	root = t.TempDir()
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	now = time.Now()
	seen := now.Add(-TrimAfter - time.Hour)
	alive = func(int, time.Time) bool { return false }
	t.Cleanup(func() { alive = processAlive })
	dir, err := Open(root, Session{ID: "old", PID: 1}, seen)
	if err != nil {
		t.Fatal(err)
	}
	origin = filepath.Join(t.TempDir(), "origin.git")
	seed := filepath.Join(t.TempDir(), "seed")
	for _, args := range [][]string{{"init", "-q", "--bare", origin}, {"clone", "-q", origin, seed}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	put(t, seed, "a")
	git(t, seed, "add", ".")
	git(t, seed, "commit", "-q", "-m", "a")
	git(t, seed, "push", "-q", "origin", "HEAD")
	return root, dir, origin, now, func() {
		t.Helper()
		if err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.Type()&os.ModeSymlink != 0 {
				return err
			}
			return os.Chtimes(p, seen, seen)
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func put(t *testing.T, elem ...string) string {
	t.Helper()
	p := filepath.Join(elem...)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func clone(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", append([]string{"clone", "-q"}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
}

func there(p string) bool { _, err := os.Lstat(p); return err == nil }

func TestTrimKeepsUnsavedWorkAndWhatItNeeds(t *testing.T) {
	root, dir, origin, now, age := oldSession(t)
	// A clean clone, with a worktree beside it that has a commit of its own.
	main := filepath.Join(dir, "repos", "main")
	clone(t, origin, main)
	tree := filepath.Join(dir, "tree")
	git(t, main, "worktree", "add", "-q", "--detach", tree)
	put(t, tree, "b")
	git(t, tree, "add", ".")
	git(t, tree, "commit", "-q", "-m", "b")
	// A dirty clone that borrows a clean one's objects.
	lender, borrower := filepath.Join(dir, "lender"), filepath.Join(dir, "borrower")
	clone(t, origin, lender)
	clone(t, "--shared", lender, borrower)
	dirty := put(t, borrower, "new")
	// Deeper than a quick look goes.
	deep := filepath.Join(dir, "1", "2", "3", "4", "5", "6", "deep")
	clone(t, origin, deep)
	deepNew := put(t, deep, "new")
	gone := []string{filepath.Join(dir, "clean"), filepath.Join(dir, "cache"), filepath.Join(dir, "repos", "other"), filepath.Join(dir, "1", "2", "junk")}
	clone(t, origin, gone[0])
	put(t, gone[1], "sub", "blob")
	clone(t, origin, gone[2])
	put(t, gone[3], "blob")
	note, link := put(t, dir, "notes.txt"), filepath.Join(dir, "link")
	if err := os.Symlink(origin, link); err != nil {
		link = note // Windows without the right to make links
	}
	age()
	if err := os.Chmod(filepath.Join(gone[1], "sub"), 0o500); err != nil { // Go's module cache is read-only
		t.Fatal(err)
	}

	stay := []string{main, tree, lender, borrower, dirty, deepNew, note, link}
	dry := Sweep(root, now, true)
	if len(dry) != 1 || dry[0].Removed || len(dry[0].Cleared) != len(gone) {
		t.Fatalf("dry run: %+v", dry)
	}
	for _, p := range append(gone, stay...) {
		if !there(p) {
			t.Fatalf("a dry run removed %s", p)
		}
	}
	got := Sweep(root, now, false)
	if len(got) != 1 || got[0].Removed || got[0].Kept == "" || !slices.Equal(got[0].Cleared, dry[0].Cleared) {
		t.Fatalf("sweep: %+v", got)
	}
	for _, p := range stay {
		if !there(p) {
			t.Errorf("%s went", p)
		}
	}
	for _, p := range gone {
		if there(p) {
			t.Errorf("%s stayed", p)
		}
	}
	git(t, tree, "log", "-1") // still whole
	git(t, borrower, "fsck")
	if again := Sweep(root, now, false); len(again) != 1 || len(again[0].Cleared) != 0 || !strings.Contains(again[0].Kept, "in ") {
		t.Fatalf("a second sweep: %+v", again)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, going+"*")); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
}

func TestTrimWaits(t *testing.T) {
	root, dir, origin, now, age := oldSession(t)
	clone(t, origin, filepath.Join(dir, "work"))
	put(t, dir, "work", "new")
	cache := put(t, dir, "cache", "blob")
	used := put(t, dir, "used", "blob")
	age()
	seen := now.Add(-TrimAfter - time.Hour)
	if err := os.Chtimes(used, now, now); err != nil {
		t.Fatal(err)
	}

	early := Sweep(root, now.Add(-2*time.Hour), false)
	if len(early) != 1 || early[0].ClearsAt == nil || !early[0].ClearsAt.Equal(seen.Add(TrimAfter)) || !there(cache) {
		t.Fatalf("before its time: %+v", early)
	}
	if _, err := Keep(root, dir, true); err != nil {
		t.Fatal(err)
	}
	if s := Sweep(root, now, false); len(s) != 1 || !strings.Contains(s[0].Kept, "you kept it") || !there(cache) {
		t.Fatalf("a kept one: %+v", s)
	}
	if list, err := List(root); err != nil || !list[0].Keep || !list[0].Clears.IsZero() {
		t.Fatalf("%+v %v", list, err)
	}
	if _, err := Keep(root, "old", false); err != nil {
		t.Fatal(err)
	}
	if s := Sweep(root, now, false); !slices.Equal(s[0].Cleared, []string{"cache"}) || !there(used) {
		t.Fatalf("what changed lately goes: %+v", s)
	}
	// It looks again once that is old too, and at most once a day.
	if s := Sweep(root, now.Add(time.Hour), false); len(s[0].Cleared) != 0 {
		t.Fatalf("%+v", s)
	}
	if s := Sweep(root, now.Add(TrimAfter+time.Hour), false); !slices.Equal(s[0].Cleared, []string{"used"}) {
		t.Fatalf("%+v", s)
	}
	for _, name := range []string{"nope", filepath.Join(t.TempDir(), "old"), "..", "."} {
		if _, err := Keep(root, name, true); err == nil {
			t.Errorf("kept %s", name)
		}
	}
}

func TestSweepSeesEveryKindOfUnsavedWork(t *testing.T) {
	for name, make := range map[string]func(tree string){
		"stashed": func(tree string) { put(t, tree, "b"); git(t, tree, "add", "."); git(t, tree, "stash", "-q") },
		"no remote": func(tree string) {
			git(t, tree, "checkout", "-q", "--detach")
			git(t, tree, "commit", "-q", "--allow-empty", "-m", "b")
		},
		"elsewhere": func(tree string) {
			git(t, tree, "worktree", "add", "-q", "--detach", filepath.Join(t.TempDir(), "elsewhere"))
		},
		"uncommitted": func(tree string) { put(t, tree, "b") },
	} {
		t.Run(name, func(t *testing.T) {
			root, dir, origin, now, age := oldSession(t)
			tree := filepath.Join(dir, "work")
			clone(t, origin, tree)
			make(tree)
			age()
			if s := Sweep(root, now, false); len(s) != 1 || s[0].Removed || !strings.Contains(s[0].Kept, name) || !there(tree) {
				t.Fatalf("%+v", s)
			}
		})
	}
}
