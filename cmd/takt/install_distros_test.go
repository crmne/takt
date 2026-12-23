package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// fakeSystem is a PATH for install.sh on a system it isn't on: uname says
// uname -s and -m, id says a person (uid 1000), and sudo, the package
// managers, brew and systemctl are fakes that log their calls. The tools
// the script itself uses come from this machine. It returns the
// environment and the log's path.
func fakeSystem(t *testing.T, osRelease, unameS, unameM string, fakes ...string) ([]string, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("install.sh runs in a POSIX shell")
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"sh", "sed", "awk", "tr", "head", "cat", "mkdir", "mktemp", "rm", "cut", "tee", "install", "env", "tar", "sha256sum", "chmod", "cp", "curl", "gpg"} {
		if p, err := exec.LookPath(tool); err == nil {
			if err := os.Symlink(p, filepath.Join(bin, tool)); err != nil {
				t.Fatal(err)
			}
		}
	}
	log := filepath.Join(dir, "calls")
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!"+sh+"\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// The simulated Arch install starts without a configured repository,
	// even on a developer machine that already gets Takt through pacman.
	grep, err := exec.LookPath("grep")
	if err != nil {
		t.Fatal(err)
	}
	write("grep", `for arg do
  [ "$arg" != /etc/pacman.conf ] || exit 1
done
exec "$TEST_GREP" "$@"
`)
	write("uname", "case \"$1\" in -s) echo "+unameS+";; -m) echo "+unameM+";; esac\n")
	write("id", "echo 1000\n")
	write("systemctl", "exit 3\n")
	write("brew", "[ \"$1\" = --prefix ] && { echo /opt/homebrew; exit 0; }\necho \"brew $*\" >>"+log+"\n")
	for _, f := range append([]string{"sudo"}, fakes...) {
		write(f, "case \"$1\" in -Q*) exit 1;; esac\necho \""+f+" $*\" >>"+log+"\n")
	}
	release := filepath.Join(dir, "os-release")
	if err := os.WriteFile(release, []byte(osRelease), 0o644); err != nil {
		t.Fatal(err)
	}
	return []string{"PATH=" + bin, "TEST_GREP=" + grep, "TAKT_OS_RELEASE=" + release, "HOME=" + dir, "TMPDIR=" + dir}, log
}

// runInstall runs install.sh with env alone, and returns what it printed
// and whether it succeeded.
func runInstall(t *testing.T, env []string, args ...string) (string, bool) {
	t.Helper()
	cmd := exec.Command("sh", append([]string{"../../install.sh"}, args...)...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	return string(out), err == nil
}

func calls(t *testing.T, log string) string {
	t.Helper()
	b, _ := os.ReadFile(log)
	return string(b)
}

const (
	ubuntu = "PRETTY_NAME=\"Ubuntu 24.04.1 LTS\"\nID=ubuntu\nID_LIKE=debian\n"
	fedora = "PRETTY_NAME=\"Fedora Linux 42 (Server Edition)\"\nID=fedora\n"
	arch   = "PRETTY_NAME=\"Arch Linux\"\nID=arch\n"
)

// --dry-run prints every command it would run, and runs none: the signed
// repository, written once in each package manager's own way, then the
// takt package, then the wizard.
func TestInstallScriptDryRunPerDistribution(t *testing.T) {
	cases := []struct {
		name, release, manager string
		want                   []string
	}{
		{"Ubuntu", ubuntu, "apt-get", []string{
			"Installing Takt on Ubuntu 24.04.1 LTS, with apt",
			"+ curl -fsSL https://pkgs.plenty.is/apt/plenty.gpg -o ",
			"+ check that the key's fingerprint is B0B95BF2B3E883399AD408210F7B5D50F63E25E8",
			"+ sudo install -d -m 0755 /etc/apt/keyrings",
			"/etc/apt/keyrings/plenty.gpg",
			"+ write /etc/apt/sources.list.d/plenty.sources:\n    Types: deb\n    URIs: https://pkgs.plenty.is/apt\n    Suites: stable\n    Components: main\n    Signed-By: /etc/apt/keyrings/plenty.gpg\n",
			"+ sudo apt-get update\n+ sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y takt\n",
		}},
		{"Linux Mint", "PRETTY_NAME=\"Linux Mint 22\"\nID=linuxmint\nID_LIKE=\"ubuntu debian\"\n", "apt-get", []string{"with apt", "apt-get install -y takt"}},
		{"Fedora", fedora, "dnf", []string{
			"Installing Takt on Fedora Linux 42 (Server Edition), with dnf",
			"+ curl -fsSL https://pkgs.plenty.is/rpm/plenty.repo -o ",
			"+ curl -fsSL https://pkgs.plenty.is/rpm/plenty.asc -o ",
			"+ check that the key's fingerprint is B0B95BF2B3E883399AD408210F7B5D50F63E25E8",
			"/etc/pki/rpm-gpg/RPM-GPG-KEY-plenty",
			"/etc/yum.repos.d/plenty.repo",
			"+ sudo dnf install -y --refresh takt\n+ sudo dnf upgrade -y takt\n",
		}},
		{"Rocky", "PRETTY_NAME=\"Rocky Linux 9.5\"\nID=\"rocky\"\nID_LIKE=\"rhel centos fedora\"\n", "dnf", []string{"with dnf", "dnf install -y --refresh takt", "dnf upgrade -y takt"}},
		{"Arch", arch, "pacman", []string{
			"Installing Takt on Arch Linux, with pacman",
			"+ curl -fsSL https://pkgs.plenty.is/arch/plenty.asc -o ",
			"+ sudo pacman-key --lsign-key B0B95BF2B3E883399AD408210F7B5D50F63E25E8",
			"+ append to /etc/pacman.conf:\n    [plenty]\n    SigLevel = Required\n    Server = https://pkgs.plenty.is/arch/$arch\n",
			"--needed --noconfirm takt",
		}},
		{"Manjaro", "PRETTY_NAME=\"Manjaro Linux\"\nID=manjaro\nID_LIKE=arch\n", "pacman", []string{"with pacman", "--noconfirm takt"}},
		{"openSUSE Tumbleweed", "PRETTY_NAME=\"openSUSE Tumbleweed\"\nID=\"opensuse-tumbleweed\"\nID_LIKE=\"opensuse suse\"\n", "zypper", []string{
			"Installing Takt on openSUSE Tumbleweed, with zypper",
			"+ curl -fsSL https://pkgs.plenty.is/rpm/plenty.asc -o ",
			"+ check that the key's fingerprint is B0B95BF2B3E883399AD408210F7B5D50F63E25E8",
			"+ sudo rpm --import ",
			"+ sudo zypper --non-interactive addrepo --refresh --gpgcheck-allow-unsigned-package https://pkgs.plenty.is/rpm plenty\n",
			"+ sudo zypper --non-interactive install takt\n",
		}},
		{"openSUSE Leap", "NAME=\"openSUSE Leap\"\nVERSION=\"15.6\"\nID=\"opensuse-leap\"\nID_LIKE=\"suse opensuse\"\nPRETTY_NAME=\"openSUSE Leap 15.6\"\n", "zypper", []string{"Installing Takt on openSUSE Leap 15.6, with zypper", "zypper --non-interactive install takt"}},
	}
	for _, c := range cases {
		env, log := fakeSystem(t, c.release, "Linux", "x86_64", c.manager, "pacman-key", "pacman-conf", "rpm")
		out, ok := runInstall(t, env, "--dry-run", "--join", "K7P-4QX")
		t.Logf("%s, --dry-run --join K7P-4QX:\n%s", c.name, out)
		if !ok {
			t.Errorf("%s: failed:\n%s", c.name, out)
			continue
		}
		for _, w := range append(c.want, "+ takt install-wizard --join 'K7P-4QX'", "Dry run: nothing changed.") {
			if !strings.Contains(out, w) {
				t.Errorf("%s: lacks %q:\n%s", c.name, w, out)
			}
		}
		if ran := calls(t, log); ran != "" {
			t.Errorf("%s: a dry run ran %q", c.name, ran)
		}
		if strings.Contains(out, "\x1b[") {
			t.Errorf("%s: colour where stdout isn't a terminal:\n%q", c.name, out)
		}
	}
}

// --beta adds the beta repository beside the stable one, for each package
// manager: it has the pre-releases, which the stable one never offers. For
// pacman it goes above the stable section, as pacman takes a package from
// the first repository that lists it.
func TestInstallScriptBetaAddsTheBetaRepository(t *testing.T) {
	cases := []struct {
		name, release, manager string
		want                   []string
	}{
		{"Ubuntu", ubuntu, "apt-get", []string{
			"Suites: stable",
			"+ write /etc/apt/sources.list.d/plenty-beta.sources:\n    Types: deb\n    URIs: https://pkgs.plenty.is/apt/beta\n    Suites: beta\n    Components: main\n    Signed-By: /etc/apt/keyrings/plenty.gpg\n",
			"apt-get install -y takt",
		}},
		{"Fedora", fedora, "dnf", []string{
			"/etc/yum.repos.d/plenty.repo",
			"+ curl -fsSL https://pkgs.plenty.is/rpm/beta/plenty-beta.repo -o ",
			"/etc/yum.repos.d/plenty-beta.repo",
			"+ sudo dnf install -y --refresh takt\n+ sudo dnf upgrade -y takt\n",
		}},
		{"Arch", arch, "pacman", []string{
			"+ append to /etc/pacman.conf:\n    [plenty]\n",
			"+ add to /etc/pacman.conf, above [plenty]:\n    [plenty-beta]\n    SigLevel = Required\n    Server = https://pkgs.plenty.is/arch/beta/$arch\n",
			"--noconfirm takt",
		}},
		{"openSUSE Tumbleweed", "PRETTY_NAME=\"openSUSE Tumbleweed\"\nID=\"opensuse-tumbleweed\"\nID_LIKE=\"opensuse suse\"\n", "zypper", []string{
			"https://pkgs.plenty.is/rpm plenty\n",
			"+ sudo zypper --non-interactive addrepo --refresh --gpgcheck-allow-unsigned-package https://pkgs.plenty.is/rpm/beta plenty-beta\n",
			"+ sudo zypper --non-interactive install takt\n+ sudo zypper --non-interactive update takt\n",
		}},
	}
	for _, c := range cases {
		env, log := fakeSystem(t, c.release, "Linux", "x86_64", c.manager, "pacman-key", "pacman-conf", "rpm")
		out, ok := runInstall(t, env, "--dry-run", "--beta", "--no-wizard")
		t.Logf("%s, --dry-run --beta:\n%s", c.name, out)
		if !ok {
			t.Errorf("%s: failed:\n%s", c.name, out)
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: lacks %q:\n%s", c.name, w, out)
			}
		}
		if ran := calls(t, log); ran != "" {
			t.Errorf("%s: a dry run ran %q", c.name, ran)
		}
		// Without --beta, nothing names the beta repository.
		if out, _ := runInstall(t, env, "--dry-run", "--no-wizard"); strings.Contains(out, "beta") {
			t.Errorf("%s: the beta repository without --beta:\n%s", c.name, out)
		}
	}
}

// A Mac has no package repository to add, so --beta refuses there and
// points at the releases, never installing the stable build in its place.
func TestInstallScriptBetaRefusesOffLinux(t *testing.T) {
	env, _ := fakeSystem(t, "", "Darwin", "arm64")
	out, ok := runInstall(t, env, "--dry-run", "--beta")
	if ok || !strings.Contains(out, "--beta adds the beta package repository") || !strings.Contains(out, "Nothing was installed") {
		t.Errorf("ok=%v\n%s", ok, out)
	}
}

// TAKT_PKGS_URL points the lab at another repository: every URL the
// installer writes follows it.
func TestInstallScriptPackageRepositoryOverride(t *testing.T) {
	env, _ := fakeSystem(t, ubuntu, "Linux", "x86_64", "apt-get")
	out, ok := runInstall(t, append(env, "TAKT_PKGS_URL=http://lab.test/pkgs"), "--dry-run")
	if !ok || !strings.Contains(out, "http://lab.test/pkgs/apt/plenty.gpg") || !strings.Contains(out, "URIs: http://lab.test/pkgs/apt") || strings.Contains(out, "pkgs.plenty.is") {
		t.Errorf("ok=%v\n%s", ok, out)
	}
}

// Any other Linux, or one of these without its package manager, gets a
// clear refusal that names what is supported and points at the manual
// steps and the release archive. It never falls back to something else.
func TestInstallScriptRefusesOtherDistributions(t *testing.T) {
	for _, c := range []struct{ name, release, manager string }{
		{"Void Linux", "PRETTY_NAME=\"Void Linux\"\nID=\"void\"\n", "xbps-install"},
		{"Alpine Linux v3.21", "PRETTY_NAME=\"Alpine Linux v3.21\"\nID=alpine\n", "apk"},
	} {
		env, log := fakeSystem(t, c.release, "Linux", "x86_64", c.manager)
		out, ok := runInstall(t, env)
		t.Logf("%s:\n%s", c.name, out)
		for _, w := range []string{
			"Takt has no package for " + c.name + " yet, so nothing was installed.",
			"Debian, Ubuntu, Fedora, RHEL, openSUSE and Arch Linux",
			"https://takt.now/installing/#other-linux",
			"https://github.com/crmne/takt/releases/latest",
		} {
			if !strings.Contains(out, w) {
				t.Errorf("%s: lacks %q:\n%s", c.name, w, out)
			}
		}
		if ok {
			t.Errorf("%s: succeeded", c.name)
		}
		if ran := calls(t, log); ran != "" {
			t.Errorf("%s: ran %q", c.name, ran)
		}
	}
	// One of these without its package manager says which is missing.
	env, _ := fakeSystem(t, ubuntu, "Linux", "x86_64")
	if out, ok := runInstall(t, env); ok || !strings.Contains(out, "Takt installs with apt-get on Ubuntu 24.04.1 LTS, and apt-get isn't here, so nothing was installed.") {
		t.Errorf("no apt-get: ok=%v\n%s", ok, out)
	}
}

// NixOS is what its configuration says: the installer installs nothing and
// names the flake and module lines that do, with or without a join code.
func TestInstallScriptOnNixOSNamesTheFlake(t *testing.T) {
	release := "PRETTY_NAME=\"NixOS 25.05 (Warbler)\"\nID=nixos\n"
	for _, args := range [][]string{nil, {"--join", "code", "--yes"}} {
		env, log := fakeSystem(t, release, "Linux", "x86_64", "nix")
		out, ok := runInstall(t, env, args...)
		for _, w := range []string{
			"NixOS 25.05 (Warbler) installs software from its configuration, so nothing was installed.",
			`inputs.takt.url = "github:crmne/takt";`,
			"imports = [ inputs.takt.nixosModules.takt ];",
			"services.takt = {",
			"sudo nixos-rebuild switch",
			"nix run github:crmne/takt",
			"https://takt.now/installing/#nix",
		} {
			if !strings.Contains(out, w) {
				t.Errorf("%v: lacks %q:\n%s", args, w, out)
			}
		}
		if ok || strings.Contains(out, "has no package") {
			t.Errorf("%v: ok=%v\n%s", args, ok, out)
		}
		if ran := calls(t, log); ran != "" {
			t.Errorf("%v: ran %q", args, ran)
		}
	}
}

// A signing key that isn't the pinned one is refused before anything
// trusts it: no keyring written, no package installed.
func TestInstallScriptRefusesAnotherKey(t *testing.T) {
	gpg, err := exec.LookPath("gpg")
	if err != nil {
		t.Skip("no gpg")
	}
	dir := t.TempDir()
	home := filepath.Join(dir, "gnupg")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(dir, "repo", "apt")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gen := exec.Command(gpg, "--homedir", home, "--batch", "--passphrase", "", "--quick-gen-key", "Not Plenty <x@example.invalid>", "ed25519", "sign", "never")
	if out, err := gen.CombinedOutput(); err != nil {
		t.Skipf("can't make a key here: %v\n%s", err, out)
	}
	key, err := exec.Command(gpg, "--homedir", home, "--export", "x@example.invalid").Output()
	if err != nil || len(key) == 0 {
		t.Fatalf("export: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, "plenty.gpg"), key, 0o644); err != nil {
		t.Fatal(err)
	}
	env, log := fakeSystem(t, ubuntu, "Linux", "x86_64", "apt-get")
	out, ok := runInstall(t, append(env, "TAKT_PKGS_URL=file://"+filepath.Join(dir, "repo")))
	if ok || !strings.Contains(out, "isn't the one Takt expects") || !strings.Contains(out, "Expected B0B95BF2B3E883399AD408210F7B5D50F63E25E8") {
		t.Errorf("ok=%v\n%s", ok, out)
	}
	if ran := calls(t, log); strings.Contains(ran, "keyrings") || strings.Contains(ran, "install -y takt") {
		t.Errorf("trusted or installed after a bad key: %q", ran)
	}
}

// Windows' Git Bash gets the PowerShell line and the MSI, and nothing else.
func TestInstallScriptOnWindowsPointsToPowerShell(t *testing.T) {
	env, log := fakeSystem(t, "", "MINGW64_NT-10.0-26100", "x86_64")
	out, ok := runInstall(t, env)
	if ok || !strings.Contains(out, "irm https://takt.now/install.ps1 | iex") || !strings.Contains(out, ".msi") {
		t.Errorf("ok=%v\n%s", ok, out)
	}
	if ran := calls(t, log); ran != "" {
		t.Errorf("ran %q", ran)
	}
}

// A Mac installs with Homebrew where it is, else from the release archive
// into /usr/local/bin, which every shell has on its PATH.
func TestInstallScriptOnAMac(t *testing.T) {
	env, log := fakeSystem(t, "", "Darwin", "arm64")
	// An empty folder stands in for /usr/local/bin, whose takt on this
	// machine (an archive install, say) would change the run.
	dir := filepath.Join(t.TempDir(), "bin")
	env = append(env, "TAKT_INSTALL_DIR="+dir)
	out, ok := runInstall(t, env, "--dry-run")
	if !ok || !strings.Contains(out, "Installing Takt on macOS, with Homebrew") || !strings.Contains(out, "+ brew install crmne/tap/takt") {
		t.Errorf("brew: ok=%v\n%s", ok, out)
	}
	if ran := calls(t, log); ran != "" {
		t.Errorf("a dry run ran %q", ran)
	}
	bin := strings.TrimPrefix(env[0], "PATH=")
	if err := os.Remove(filepath.Join(bin, "brew")); err != nil {
		t.Fatal(err)
	}
	out, ok = runInstall(t, env, "--dry-run")
	if !ok || !strings.Contains(out, "from its release archive") || !strings.Contains(out, "/takt_"+installScriptVersion(t)+"_darwin_arm64.tar.gz") || !strings.Contains(out, " "+filepath.Join(dir, "takt")+"\n") || strings.Contains(out, "--from") {
		t.Errorf("archive: ok=%v\n%s", ok, out)
	}
	if strings.Contains(out, ".local/bin") || strings.Contains(out, "export PATH") {
		t.Errorf("a PATH line:\n%s", out)
	}
	script, err := os.ReadFile("../../install.sh")
	if err != nil || !strings.Contains(string(script), "\nINSTALL_DIR=\"${TAKT_INSTALL_DIR:-/usr/local/bin}\"\n") {
		t.Errorf("the archive's folder isn't /usr/local/bin by default: %v", err)
	}
}

// installScriptVersion is the release install.sh installs when no
// TAKT_VERSION says otherwise.
func installScriptVersion(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`\nVERSION="\$\{TAKT_VERSION:-([^}]+)\}"`).FindSubmatch(b)
	if m == nil {
		t.Fatal("install.sh names no default version")
	}
	return string(m[1])
}
