package scratch

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A folder with unsaved work stays, but most of a long session's folder is
// something else: caches, builds, checkouts whose every commit is pushed.
// TrimAfter the session was last seen, a sweep clears those and leaves the
// unsaved checkouts, what they need, and loose files.

const (
	// TrimAfter is how long a folder with unsaved work stays whole.
	TrimAfter = 14 * 24 * time.Hour
	// keepMark in a session's folder keeps all of it, for good.
	keepMark = ".takt-keep"
	// trimMark notes when a folder was cleared, and whether anything in it
	// had changed too recently and wants another look.
	trimMark = ".takt-cleared"
	again    = "again"
	// going starts the name of a folder on its way out.
	going = ".takt-clearing-"
)

// Keep keeps the session folder named by its path or name, whatever is in
// it, or with keep false lets sweeps at it again. It returns the folder.
func Keep(root, name string, keep bool) (string, error) {
	dir := filepath.Join(root, filepath.Base(name))
	if filepath.IsAbs(name) && filepath.Clean(name) != dir {
		return "", errors.New(name + " is not a session's folder in " + root)
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return "", errors.New("no session's folder is called " + name + ": takt sessions lists them")
	}
	if s, ok := read(dir); !ok || Dir(root, s.ID) != dir {
		return "", errors.New(dir + " is not a session's folder")
	}
	mark := filepath.Join(dir, keepMark)
	if keep {
		return dir, os.WriteFile(mark, nil, 0o600)
	}
	if err := os.Remove(mark); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return dir, nil
}

func kept(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, keepMark))
	return err == nil
}

// trimmed says whether dir was cleared since the session was last seen, or
// looked at within a day.
func trimmed(dir string, seen, now time.Time) bool {
	st, err := os.Stat(filepath.Join(dir, trimMark))
	if err != nil || st.ModTime().Before(seen) {
		return false
	}
	b, err := os.ReadFile(filepath.Join(dir, trimMark))
	return err == nil && (string(b) != again || now.Sub(st.ModTime()) < 24*time.Hour)
}

// trim clears dir of what TrimAfter lets go, and returns the folders that
// went (with dry, that would go). On any doubt about what an unsaved
// checkout needs it clears nothing.
func trim(dir string, seen, now time.Time, dry bool) ([]string, error) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	if !dry { // what an interrupted sweep left
		left, _ := filepath.Glob(filepath.Join(real, going+"*"))
		for _, p := range left {
			makeWritable(p)
			if err := os.RemoveAll(p); err != nil {
				return nil, err
			}
		}
	}
	keep := map[string]bool{}
	var todo []string
	for _, w := range findWork(real, -1, false) {
		todo = append(todo, w.path)
	}
	for len(todo) > 0 {
		p := todo[0]
		todo = todo[1:]
		if keep[p] {
			continue
		}
		keep[p] = true
		needs, err := needed(p)
		if err != nil {
			return nil, err
		}
		for _, n := range needs {
			if within(n, real) {
				todo = append(todo, repoRoot(real, n))
			}
		}
	}
	if len(keep) == 0 || keep[real] {
		return nil, nil
	}
	recent := false
	var gone []string
	var clear func(string) error
	clear = func(parent string) error {
		entries, err := os.ReadDir(parent)
		if err != nil {
			return err
		}
		for _, e := range entries {
			p := filepath.Join(parent, e.Name())
			if !e.IsDir() || keep[p] || strings.HasPrefix(e.Name(), going) {
				continue // loose files stay, links too
			}
			holds := false
			for k := range keep {
				holds = holds || within(k, p)
			}
			if holds {
				if err := clear(p); err != nil {
					return err
				}
				continue
			}
			if changedSince(p, now.Add(-TrimAfter)) {
				recent = true
				continue
			}
			rel, _ := filepath.Rel(real, p)
			if !dry {
				// The session may have come back meanwhile.
				if st, err := os.Stat(filepath.Join(real, marker)); err != nil || !st.ModTime().Equal(seen) || kept(real) {
					return errors.New("its session is back")
				}
				// Out of the way first: an interrupted removal then leaves
				// nothing that looks like a folder someone works in.
				hole, err := os.MkdirTemp(real, going)
				if err != nil {
					return err
				}
				if err := os.Rename(p, filepath.Join(hole, "x")); err != nil {
					_ = os.Remove(hole)
					return err
				}
				makeWritable(hole)
				if err := os.RemoveAll(hole); err != nil {
					return err
				}
			}
			gone = append(gone, rel)
		}
		return nil
	}
	if err := clear(real); err != nil {
		return gone, err
	}
	if !dry {
		state := ""
		if recent {
			state = again
		}
		mark := filepath.Join(real, trimMark)
		if err := os.WriteFile(mark, []byte(state), 0o600); err != nil {
			return gone, err
		}
		_ = os.Chtimes(mark, now, now)
	}
	return gone, nil
}

// changedSince says whether anything under dir changed after t, or can't be
// looked at.
func changedSince(dir string, t time.Time) bool {
	changed := false
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err == nil {
			var info os.FileInfo
			if info, err = d.Info(); err == nil && !info.ModTime().After(t) {
				return nil
			}
		}
		changed = true
		return filepath.SkipAll
	})
	return changed
}

// repoRoot is the checkout whose .git p is in, or p itself.
func repoRoot(dir, p string) string {
	rel, err := filepath.Rel(dir, p)
	if err != nil {
		return p
	}
	parts := strings.Split(rel, string(filepath.Separator))
	for i, part := range parts {
		if part == ".git" {
			return filepath.Join(append([]string{dir}, parts[:i]...)...)
		}
	}
	return p
}

// needed are the folders the checkout or repository at tree can't do
// without: the repository a worktree belongs to, and those whose objects it
// borrows (git clone --shared or --reference). It reads git's files, so a
// checkout git itself rejects still says what it needs.
func needed(tree string) ([]string, error) {
	var out []string
	git := filepath.Join(tree, ".git")
	st, err := os.Lstat(git)
	switch {
	case errors.Is(err, os.ErrNotExist):
		git = tree // a bare repository
	case err != nil:
		return nil, err
	case !st.IsDir():
		b, err := os.ReadFile(git)
		if err != nil {
			return nil, err
		}
		git = resolve(tree, strings.TrimPrefix(firstLine(b), "gitdir: "))
		out = append(out, git)
	}
	common := git
	if b, err := os.ReadFile(filepath.Join(git, "commondir")); err == nil {
		common = resolve(git, firstLine(b))
		out = append(out, common)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	objects := filepath.Join(common, "objects")
	b, err := os.ReadFile(filepath.Join(objects, "info", "alternates"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, line := range strings.Split(string(b), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			// A bare repository's objects: the repository, not only them.
			out = append(out, strings.TrimSuffix(resolve(objects, line), string(filepath.Separator)+"objects"))
		}
	}
	return out, nil
}

func firstLine(b []byte) string {
	line, _, _ := strings.Cut(string(b), "\n")
	return strings.TrimSpace(line)
}

// resolve is path as git means it in dir, with links followed where it
// exists, since folders are compared by their real paths.
func resolve(dir, path string) string {
	path = filepath.FromSlash(path)
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return filepath.Clean(path)
}
