// Package scratch gives each coding agent session a folder of its own for
// temporary files, clones and worktrees, and removes it once the session
// is over. Agents left to themselves make a new folder under ~/.cache or
// /tmp per task and never remove it.
package scratch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	// KeepFor is how long a session's folder stays after the session was
	// last seen, so a session resumed the next day finds its files.
	KeepFor = 3 * 24 * time.Hour
	// marker is the file in a session's folder that says whose it is.
	marker = ".takt-session"
	// gitDepth is how deep under a folder checkouts are looked for.
	gitDepth = 5
)

// Session is what the marker records.
type Session struct {
	Account string    `json:"account,omitempty"`
	ID      string    `json:"session"`
	Agent   string    `json:"agent,omitempty"`
	PID     int       `json:"pid,omitempty"`
	Cwd     string    `json:"cwd,omitempty"`
	Since   time.Time `json:"since"`
}

// Root is the folder the sessions' folders live in: TAKT_SCRATCH_DIR, else
// takt/scratch in the person's cache folder. "" when there is neither.
func Root(getenv func(string) string) string {
	if d := getenv("TAKT_SCRATCH_DIR"); d != "" {
		return d
	}
	if d := getenv("XDG_CACHE_HOME"); d != "" {
		return filepath.Join(d, "takt", "scratch")
	}
	d, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "takt", "scratch")
}

// Dir is session id's folder under root: a short name, since tools put
// sockets under a temp folder and a socket's path is short.
func Dir(root, id string) string {
	name := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, id)
	if root == "" || name == "" {
		return ""
	}
	if len(name) > 12 {
		name = name[:12]
	}
	return filepath.Join(root, name)
}

// Open makes s's folder under root, or takes it up again, and returns it.
func Open(root string, s Session, now time.Time) (string, error) {
	dir := Dir(root, s.ID)
	if dir == "" {
		return "", os.ErrInvalid
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	s.Since = now
	if err := os.Mkdir(dir, 0700); err != nil {
		if !os.IsExist(err) {
			return "", err
		}
		// Never claim an unrelated directory or follow a link, even when the
		// shortened name happens to match a new session.
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			return "", os.ErrInvalid
		}
		old, ok := read(dir)
		if !ok || old.ID != s.ID {
			return "", os.ErrExist
		}
		if !old.Since.IsZero() {
			s.Since = old.Since
		}
	}
	b, _ := json.Marshal(s)
	if err := os.WriteFile(filepath.Join(dir, marker), b, 0o600); err != nil {
		return "", err
	}
	return dir, nil
}

// Seen notes that session id is at work, and returns its folder: "" when
// it has none.
func Seen(root, id string, now time.Time) string {
	dir := Dir(root, id)
	if dir == "" {
		return ""
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return ""
	}
	if s, ok := read(dir); !ok || s.ID != id {
		return ""
	}
	if os.Chtimes(filepath.Join(dir, marker), now, now) != nil {
		return ""
	}
	return dir
}

func read(dir string) (Session, bool) {
	if st, err := os.Lstat(filepath.Join(dir, marker)); err != nil || !st.Mode().IsRegular() || st.Size() > 65536 {
		return Session{}, false
	}
	var s Session
	b, err := os.ReadFile(filepath.Join(dir, marker))
	if err != nil || json.Unmarshal(b, &s) != nil {
		return s, false
	}
	return s, true
}

// Swept is what a sweep did with one session's folder.
type Swept struct {
	Dir     string `json:"dir"`
	Removed bool   `json:"removed"`
	// Kept says why an expired folder stays: work in it exists nowhere else.
	Kept string `json:"kept,omitempty"`
	// Cleared are the folders in it that went (in a dry run, that would go)
	// while its unsaved work stays.
	Cleared []string `json:"cleared,omitempty"`
	// ClearsAt is when a sweep clears a folder that is kept for its work.
	ClearsAt *time.Time `json:"clears_at,omitempty"`
}

// alive says whether the process is still there; tests replace it.
var alive = processAlive

// Sweep removes the folders under root whose session is over and was last
// seen KeepFor ago, and reports them with those it kept for their work.
// Of a folder kept for its work it clears the rest after TrimAfter.
// Folders of live or recent sessions aren't mentioned. With dry it removes
// nothing.
func Sweep(root string, now time.Time, dry bool) []Swept {
	return SweepWithJobs(root, now, dry, nil)
}

func SweepWithJobs(root string, now time.Time, dry bool, active ActiveJobs) []Swept {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []Swept
	for _, e := range entries {
		dir := filepath.Join(root, e.Name())
		if !e.IsDir() {
			continue
		}
		s, ok := read(dir)
		if !ok || Dir(root, s.ID) != dir {
			continue // not a session's folder: not Takt's to remove
		}
		st, err := os.Stat(filepath.Join(dir, marker))
		if err != nil {
			continue
		}
		if s.PID > 0 && alive(s.PID, s.Since) {
			if !dry {
				_ = os.Chtimes(filepath.Join(dir, marker), now, now)
			}
			continue
		}
		if now.Sub(st.ModTime()) < KeepFor {
			continue
		}
		if why := leaseReason(dir, active); why != "" {
			out = append(out, Swept{Dir: dir, Kept: why})
			continue
		}
		if kept(dir) {
			out = append(out, Swept{Dir: dir, Kept: "you kept it (takt sessions keep)"})
			continue
		}
		if why := unsavedWork(dir); why != "" {
			s := Swept{Dir: dir, Kept: why}
			switch at := st.ModTime().Add(TrimAfter); {
			case trimmed(dir, st.ModTime(), now):
			case now.Before(at):
				s.ClearsAt = &at
			default:
				if s.Cleared, err = trim(dir, st.ModTime(), now, dry); err != nil {
					s.Kept += "; couldn't clear the rest: " + err.Error()
				}
			}
			out = append(out, s)
			continue
		}
		if !dry {
			makeWritable(dir)
			if err := os.RemoveAll(dir); err != nil {
				out = append(out, Swept{Dir: dir, Kept: "couldn't remove it: " + err.Error()})
				continue
			}
		}
		out = append(out, Swept{Dir: dir, Removed: true})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Dir < out[j].Dir })
	return out
}

// makeWritable lets RemoveAll into folders a tool left read-only (Go's
// module cache, an unpacked root filesystem).
func makeWritable(dir string) {
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
}

// work is a checkout that must stay, and why.
type work struct{ path, why string }

// unsavedWork says what under dir exists nowhere else: a checkout with
// uncommitted changes, or with commits on no remote. "" when there is none.
func unsavedWork(dir string) string {
	if found := findWork(dir, gitDepth, true); len(found) > 0 {
		return found[0].why
	}
	return ""
}

// findWork finds the checkouts under dir that must stay, down to depth
// folders (-1: all of them), or with first only the first it meets.
func findWork(dir string, depth int, first bool) []work {
	var found []work
	base := strings.Count(dir, string(filepath.Separator))
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			// What can't be looked into counts as work when clearing.
			if depth < 0 {
				found = append(found, work{p, "couldn't look into " + p})
			}
			return filepath.SkipDir
		}
		if d.Name() != ".git" {
			if d.IsDir() && depth >= 0 && strings.Count(p, string(filepath.Separator))-base >= depth {
				return filepath.SkipDir
			}
			return nil
		}
		tree := filepath.Dir(p)
		rel, _ := filepath.Rel(dir, tree)
		if why := unsavedIn(dir, tree, rel, d.IsDir()); why != "" {
			found = append(found, work{tree, why})
			if first {
				return filepath.SkipAll
			}
		}
		if d.IsDir() {
			return filepath.SkipDir
		}
		return nil
	})
	return found
}

func unsavedIn(dir, tree, rel string, repository bool) string {
	if gitSays(tree, "status", "--porcelain") != "" {
		return "uncommitted changes in " + rel
	}
	// A worktree shares its repository's branches: only its own counts.
	revs := []string{"HEAD"}
	if repository {
		revs = []string{"--branches"}
		// Commits on no branch: git checkout --detach, then commit.
		if _, err := worktreeGit(tree, "rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
			revs = append(revs, "HEAD")
		}
	}
	if gitSays(tree, append([]string{"log", "--oneline", "-1"}, append(revs, "--not", "--remotes")...)...) != "" {
		return "commits that are on no remote in " + rel
	}
	if !repository {
		return ""
	}
	if gitSays(tree, "stash", "list") != "" {
		return "stashed changes in " + rel
	}
	// A worktree elsewhere has its history here.
	links, _ := filepath.Glob(filepath.Join(tree, ".git", "worktrees", "*", "gitdir"))
	for _, l := range links {
		b, err := os.ReadFile(l)
		if err != nil {
			continue
		}
		at := filepath.Dir(resolve(filepath.Dir(l), firstLine(b)))
		if _, err := os.Stat(at); err == nil && !within(at, resolve(dir, ".")) {
			return "the repository of " + at + " in " + rel
		}
	}
	return ""
}

// gitSays is git's output in tree. A git that fails counts as work to
// keep: better a folder too many than a commit lost.
func gitSays(tree string, args ...string) string {
	out, err := worktreeGit(tree, args...)
	if err != nil {
		return "git failed"
	}
	return strings.TrimSpace(out)
}
