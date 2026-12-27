package sysinstall

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"takt.now/takt/internal/paths"
)

func TestWorkerUnit(t *testing.T) {
	u := WorkerUnit(paths.SystemLayout("linux"), 975)
	for _, want := range []string{
		"User=takt\n", "Group=takt\n",
		"ExecStart=/usr/local/lib/takt/takt worker serve\n",
		// A worker that updates itself repairs the machine's setup as root
		// on its next start, without that ever stopping it from starting.
		"ExecStartPre=-+/usr/local/lib/takt/takt system repair\n",
		"Environment=XDG_RUNTIME_DIR=/run/user/975\n",
		"Environment=DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/975/bus\n",
		"Environment=HOME=/var/lib/takt\n",
		"Wants=network-online.target user@975.service\n",
		"RestartPreventExitStatus=78\n",
		"WantedBy=multi-user.target\n",
		// It explains itself: systemctl status links the docs, and
		// systemctl cat says where the log is and how to change it.
		"Documentation=https://takt.now/how-it-works/\n",
		"# Its log: journalctl -u takt-worker\n",
		"sudo systemctl edit takt-worker\n",
	} {
		if !strings.Contains(u, want) {
			t.Errorf("the worker unit lacks %q:\n%s", want, u)
		}
	}
	if c := CoordinatorUnit(paths.SystemLayout("linux"), 975); !strings.Contains(c, "ExecStart=/usr/local/lib/takt/takt serve\n") || !strings.Contains(c, "Documentation=https://takt.now/how-it-works/\n") || !strings.Contains(c, "journalctl -u takt\n") {
		t.Errorf("coordinator unit:\n%s", c)
	}
}

// Installed from a package, the services run the package's program, which
// the package manager updates, and the worker's start allows for the
// package manager installing the coordinator's version first.
func TestUnitsRunThePackagesProgram(t *testing.T) {
	sys := paths.SystemLayout("linux")
	sys.Packaged = "/usr/bin/takt"
	u := WorkerUnit(sys, 975)
	for _, want := range []string{"ExecStartPre=-+/usr/bin/takt system repair\n", "ExecStart=/usr/bin/takt worker serve\n", "TimeoutStartSec=15min\n"} {
		if !strings.Contains(u, want) {
			t.Errorf("the worker unit lacks %q:\n%s", want, u)
		}
	}
	if strings.Contains(u, "/usr/local/lib/takt/takt") {
		t.Errorf("the worker unit still runs the copy:\n%s", u)
	}
	if c := CoordinatorUnit(sys, 975); !strings.Contains(c, "ExecStart=/usr/bin/takt serve\n") {
		t.Errorf("coordinator unit:\n%s", c)
	}
	if sys.Program() != "/usr/bin/takt" {
		t.Errorf("people run %s", sys.Program())
	}
}

// Setting Takt up for the whole Mac from Homebrew's copies the bare program,
// not the one signed as part of takt.app.
func TestInstallProgramFromAppBundle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Homebrew links")
	}
	root := t.TempDir()
	bundled := filepath.Join(root, "libexec", filepath.FromSlash(paths.AppProgram))
	if err := os.MkdirAll(filepath.Dir(bundled), 0o755); err != nil {
		t.Fatal(err)
	}
	link, dst := filepath.Join(root, "takt"), filepath.Join(root, "installed")
	for p, body := range map[string]string{bundled: "bundled", filepath.Join(root, "libexec", "takt"): "bare"} {
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(bundled, link); err != nil {
		t.Fatal(err)
	}
	if err := installProgram(link, dst, os.Getuid(), os.Getgid()); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(dst); err != nil || string(b) != "bare" {
		t.Errorf("installed %q, %v", b, err)
	}
}

func TestSudoersRule(t *testing.T) {
	r := SudoersRule("takt", []string{"ann", "root", "", "bo"}, false)
	if !strings.Contains(r, "takt ALL=(ann,bo) NOPASSWD: ALL\n") || strings.Contains(r, "root") {
		t.Errorf("rule:\n%s", r)
	}
	// sudo-rs (Ubuntu 26.04) rejects a file that names requiretty.
	if strings.Contains(r, "requiretty") {
		t.Errorf("requiretty without a sudo that requires a tty:\n%s", r)
	}
	if r := SudoersRule("takt", []string{"ann"}, true); !strings.Contains(r, "Defaults:takt !requiretty\n") {
		t.Errorf("a sudo that requires a tty, and no line lifting it:\n%s", r)
	}
	if r := SudoersRule("takt", nil, false); strings.Contains(r, "NOPASSWD") {
		t.Errorf("no people, yet a rule:\n%s", r)
	}
}

// Classic sudo -V, as root, lists requiretty when it is on; sudo-rs prints
// its version only.
func TestSudoRequiresTTY(t *testing.T) {
	for _, c := range []struct {
		out  string
		want bool
	}{
		{"Sudo version 1.9.16p2\nAlways run commands in a pseudo-tty\nType of authentication timestamp record: tty\n", false},
		{"Sudo version 1.9.16p2\nOnly allow the user to run sudo if they have a tty\nAlways run commands in a pseudo-tty\n", true},
		{"sudo-rs 0.2.13-0ubuntu1.2\n", false},
		{"", false},
	} {
		if got := sudoRequiresTTY(c.out); got != c.want {
			t.Errorf("sudoRequiresTTY(%q) = %v", c.out, got)
		}
	}
}

func TestEnvOverrides(t *testing.T) {
	got := envOverrides("[Service]\nEnvironment=TAKT_CACHE_DIR=/big/takt\nEnvironment=\"PATH=/x\" \"TAKT_STATE_DIR=/s\"\nEnvironment=TAKT_CACHE_DIR=rel\n")
	if got["TAKT_CACHE_DIR"] != "/big/takt" || got["TAKT_STATE_DIR"] != "/s" || len(got) != 2 {
		t.Errorf("%v", got)
	}
}

func TestMoveAndCopyTree(t *testing.T) {
	src := filepath.Join(t.TempDir(), "a")
	if err := os.MkdirAll(filepath.Join(src, "d"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "d", "f"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("d/f", filepath.Join(src, "l")); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "b")
	if err := copyTree(src, dst); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "l")); string(b) != "x" {
		t.Fatalf("copy: %q", b)
	}
	moved := filepath.Join(t.TempDir(), "c", "d")
	if err := moveInto(src, moved); err != nil || exists(src) || !exists(filepath.Join(moved, "d", "f")) {
		t.Fatalf("move: %v", err)
	}
}
