// Package sysinstall installs Takt as a machine-level service: its
// coordinator and worker start at boot from the OS's service manager, with
// no one logged in, as an unprivileged account of their own (takt) that
// owns Takt's state and caches and runs the jobs. The people who use the
// machine are named in the install (paths.System.Users): they reach the
// coordinator over its socket, deploy builds, and their --here jobs run as
// them.
//
// Installing needs an administrator once (sudo on Linux and macOS; on
// Windows the PowerShell installer, elevated, does the same). It moves an
// existing per-user install of the person who runs it into place: the
// worker key, token and machine name, the coordinator's database, and the
// caches, and removes the per-user services. A person without an
// administrator keeps the per-user install (--user).
package sysinstall

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Options say what to install.
type Options struct {
	Coordinator bool              // run the coordinator here too (takt setup)
	WorkerOnly  bool              // a worker of another machine's fleet: no coordinator here, whatever the per-user install left (WorkerOf)
	Person      string            // who ran the installer (InvokingUser: sudo or pkexec); "" or root for none
	Cache       string            // the cache dir to use (takt setup --cache); "" keeps the install's, or the person's own
	CopyCache   bool              // copy the person's cache when nothing faster can (takt setup --copy-cache)
	Ask         func(string) bool // asks the person yes or no; nil where no one can answer
	Moved       []MovedJob        // what became of the jobs that ran in the per-user install during the move
	MovedKeys   []string          // their runtime directories' names
	StopJobs    []PersonJob       // the ones to stop, once the per-user services are (else they'd see them die and give up on them)
	Exe         string            // the takt program to install: the running one
	Out         io.Writer         // what the installer says
}

// MovedJob is what became of a job that ran in the person's per-user install
// when it moved (movejobs.go); the system's worker reads them back
// (worker/movedjobs.go) from MovedJobsFile in the system state.
type MovedJob struct {
	JobID   string `json:"job_id"`
	Attempt int    `json:"attempt"`
	How     string `json:"how"`              // "requeue" or "left"
	Detail  string `json:"detail,omitempty"` // left: how to stop it
}

// PersonJob is a job attempt running in a person's per-user install.
type PersonJob struct {
	JobID   string
	Attempt int
	Key     string // its runtime directory's name: <job>-r<attempt>
	Dir     string
	PID     int // its runner's
}

// CoordinatorPort is the TCP port workers dial (coord.DefaultLinkAddr):
// the one port another machine must reach, on the coordinator's machine.
const CoordinatorPort = 7743

// MovedJobsFile is where the installer records them.
const MovedJobsFile = "moved-jobs.json"

// ErrNeedAdmin is returned when the installer doesn't run as root.
var ErrNeedAdmin = errors.New("installing Takt for the whole machine needs an administrator once: run it with sudo (or install for yourself only with --user)")

// Result says what an install did.
type Result struct {
	Migrated []string // what moved from a per-user install
	Notes    []string // what the person should know
}

func (o Options) printf(f string, a ...any) {
	if o.Out != nil {
		fmt.Fprintf(o.Out, "takt: "+f+"\n", a...)
	}
}

// person is o.Person when it names someone other than root.
func (o Options) person() string {
	if o.Person == "root" {
		return ""
	}
	return o.Person
}

// SudoersRule is /etc/sudoers.d/takt: the account may run commands (--here
// jobs) as each of users, and as no one else, without a password. noTTY
// adds `Defaults:<account> !requiretty`, for a sudo whose own configuration
// requires a terminal (sudoRequiresTTY). sudo-rs (Ubuntu's sudo from 26.04)
// has no requiretty and rejects a file that names it, so the line is
// written only where it is needed.
func SudoersRule(account string, users []string, noTTY bool) string {
	var b strings.Builder
	b.WriteString("# Written by Takt's installer: Takt's worker runs --here jobs as the person\n")
	b.WriteString("# whose checkout they work in. takt uninstall removes it.\n")
	if noTTY {
		fmt.Fprintf(&b, "Defaults:%s !requiretty\n", account)
	}
	users = slices.DeleteFunc(slices.Clone(users), func(u string) bool { return u == "" || u == "root" })
	if len(users) > 0 {
		fmt.Fprintf(&b, "%s ALL=(%s) NOPASSWD: ALL\n", account, strings.Join(users, ","))
	}
	return b.String()
}

// sudoRequiresTTY says whether sudo -V (run as root) shows a configuration
// that requires a terminal: classic sudo lists requiretty among its
// defaults when it is on. sudo-rs prints its version only.
func sudoRequiresTTY(sudoV string) bool {
	return strings.Contains(sudoV, "Only allow the user to run sudo if they have a tty")
}

// addUser adds name to sys.Users once.
func addUser(users []string, name string) []string {
	if name == "" || name == "root" || slices.Contains(users, name) {
		return users
	}
	return append(users, name)
}

// chownTree gives everything under p (symlinks themselves, not what they
// point at) to uid:gid.
func chownTree(p string, uid, gid int) error {
	return filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		// A running job's log or lock may go between the listing and here.
		if err := lchown(q, uid, gid); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	})
}

var lchown = os.Lchown // tests replace it

// moveInto moves src to dst: a rename when both are on one disk, else a
// copy and then src removed. dst must not exist.
func moveInto(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	} else if !isCrossDevice(err) {
		return err
	}
	if err := copyTree(src, dst); err != nil {
		_ = os.RemoveAll(dst)
		return err
	}
	return os.RemoveAll(src)
}

// copyTree copies the files, folders and symlinks under src to dst.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		to := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(to, info.Mode().Perm()|0o700)
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(target, to)
		case info.Mode().IsRegular():
			return copyFile(p, to, info.Mode().Perm())
		}
		return nil // sockets, fifos: a running service's, made again
	})
}

func copyFile(src, dst string, mode fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// installProgram puts exe at dst (atomically: a new file renamed over the
// old one, which a running program allows), owned by uid:gid.
func installProgram(exe, dst string, uid, gid int) error {
	src, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return err
	}
	if same, _ := sameFile(src, dst); same {
		return os.Lchown(dst, uid, gid)
	}
	tmp := dst + ".new"
	if err := copyFile(src, tmp, 0o755); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	if err := os.Lchown(tmp, uid, gid); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func sameFile(a, b string) (bool, error) {
	sa, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	sb, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	return os.SameFile(sa, sb), nil
}

// isEmptyDir says whether p is a directory with nothing in it, or absent.
func isEmptyDir(p string) bool {
	entries, err := os.ReadDir(p)
	return err != nil || len(entries) == 0
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}
