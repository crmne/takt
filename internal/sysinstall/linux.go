//go:build linux

package sysinstall

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"takt.now/takt/internal/distro"
	"takt.now/takt/internal/paths"
	"takt.now/takt/internal/selfupdate"
)

const (
	unitDir     = "/etc/systemd/system"
	sudoersPath = "/etc/sudoers.d/takt"
	polkitPath  = "/etc/polkit-1/rules.d/50-takt.rules"
	cliLink     = "/usr/local/bin/takt"
)

func hasSystemd() bool {
	_, err := os.Stat("/run/systemd/system")
	return err == nil
}

// Supported says whether this machine can have a system install, and why not.
func Supported() error {
	if !hasSystemd() {
		return errors.New("this machine doesn't run systemd (a container, say), so nothing would start Takt's services at boot: install for yourself with --user and run takt serve and takt worker serve")
	}
	return nil
}

// Install installs Takt for the whole machine (as root): the account, its
// folders, the program, the units, and the person's per-user install moved
// in. The worker starts once it has joined (StartWorker); a migrated one
// starts at once.
func Install(o Options) (paths.System, Result, error) {
	var res Result
	if os.Geteuid() != 0 {
		return paths.System{}, res, ErrNeedAdmin
	}
	if err := Supported(); err != nil {
		return paths.System{}, res, err
	}
	sys, had := paths.SystemInstall()
	if !had {
		sys = paths.SystemLayout("linux")
	}
	sys.Users = addUser(sys.Users, o.person())
	// Installed from a package (/usr/bin/takt, which dpkg, rpm or pacman
	// owns): the services run that program, which the package manager
	// updates, and no copy of it goes into Bin or /usr/local/bin, where it
	// would come first on PATH and fall behind the package.
	sys.Packaged = ""
	if p, ok := selfupdate.PackagedProgram(o.Exe); ok {
		sys.Packaged = p
	}
	cache, note, err := applyCacheOption(o.Cache, sys.Cache)
	if err != nil {
		return sys, res, err
	}
	sys.Cache = cache
	if note != "" {
		res.Notes = append(res.Notes, note)
	}

	uid, gid, err := ensureAccount(sys)
	if err != nil {
		return sys, res, err
	}
	// Docker installed later makes its socket group docker's, and the
	// account, in that group from now on, uses it without a restart. So the
	// group comes now when it isn't there; Docker's packages keep it.
	dockerLater := !groupExists("docker")
	if dockerLater {
		if err := createGroup("docker"); err != nil {
			res.Notes = append(res.Notes, "couldn't make group docker: "+err.Error())
		}
	}
	for _, g := range []string{"docker", "kvm", "libvirt"} {
		if groupExists(g) {
			if err := addToGroup(sys.Account, g); err != nil {
				res.Notes = append(res.Notes, fmt.Sprintf("couldn't add %s to group %s: %v", sys.Account, g, err))
			}
		}
	}
	switch {
	case !groupExists("docker"):
		res.Notes = append(res.Notes, fmt.Sprintf("Docker isn't installed: container jobs wait for it. Once it is, run: sudo usermod -aG docker %s && sudo systemctl restart takt-worker", sys.Account))
	case dockerLater:
		res.Notes = append(res.Notes, "Docker isn't installed: container jobs wait for it, and run here once it is (takt doctor says how)")
	default:
		res.Notes = append(res.Notes, ensureDockerNetfilter(o)...)
	}
	if p := o.person(); p != "" {
		if err := addToGroup(p, sys.Account); err != nil {
			return sys, res, fmt.Errorf("adding %s to group %s: %w", p, sys.Account, err)
		}
	}

	// A per-user install of the person's stops before anything moves.
	coordinator := o.Coordinator || exists(filepath.Join(unitDir, "takt.service"))
	if p := o.person(); p != "" {
		m, err := migrateLinux(o, &sys)
		if err != nil {
			return sys, res, fmt.Errorf("moving %s's own Takt install: %w", p, err)
		}
		res.Migrated = m.moved
		res.Notes = append(res.Notes, m.notes...)
		coordinator = coordinator || m.coordinator
	}
	if o.WorkerOnly && !o.Coordinator {
		// A worker of another machine's fleet: never a coordinator here, and
		// one an earlier move installed by mistake goes.
		coordinator = false
		if exists(filepath.Join(unitDir, "takt.service")) {
			_ = systemctl("disable", "--now", "takt.service")
			_ = os.Remove(filepath.Join(unitDir, "takt.service"))
			closeCoordinatorPort(func(s string) { res.Notes = append(res.Notes, s) })
			res.Notes = append(res.Notes, "removed takt.service: this machine is a worker of another machine's coordinator, and runs none of its own")
		}
	}

	for _, d := range []struct {
		path string
		mode os.FileMode
	}{
		// Home and state are 0711: a person's CLI finds the socket and the
		// database by name, and reads nothing else there.
		{sys.Home, 0o711},
		{sys.State, 0o711},
		{sys.Cache, 0o750},
		// The programs and the builds the coordinator serves are Takt's
		// group's to replace: its people deploy builds.
		{sys.Bin, 0o2775},
		{filepath.Join(sys.Home, "builds"), 0o2775},
	} {
		if d.path == sys.Bin && sys.Packaged != "" {
			continue // the package's program runs; Bin goes (removeCopies)
		}
		if err := os.MkdirAll(d.path, 0o755); err != nil {
			return sys, res, err
		}
		if err := os.Chmod(d.path, d.mode); err != nil {
			return sys, res, err
		}
		if err := chownTree(d.path, uid, gid); err != nil {
			return sys, res, err
		}
	}
	if sys.Packaged != "" {
		res.Notes = append(res.Notes, removeCopies(sys)...)
	} else {
		prog := filepath.Join(sys.Bin, "takt")
		if err := installProgram(o.Exe, prog, uid, gid); err != nil {
			return sys, res, fmt.Errorf("installing %s: %w", prog, err)
		}
		if err := linkCLI(prog, cliLink); err != nil {
			res.Notes = append(res.Notes, fmt.Sprintf("couldn't link %s: %v", cliLink, err))
		}
	}
	// The person's ~/.local/bin/takt, a per-user install's, would come
	// first on their PATH: it points at the system's, or with a package
	// goes, for everyone who uses Takt here.
	people := sys.Users
	if sys.Packaged == "" {
		people = nil
		if p := o.person(); p != "" {
			people = []string{p}
		}
	}
	for _, p := range people {
		if n := relinkPersonCLI(p, sys.Packaged != ""); n != "" {
			res.Notes = append(res.Notes, n)
		}
	}
	if err := paths.WriteSystem(sys); err != nil {
		return sys, res, err
	}
	if err := writeSudoers(sys); err != nil {
		res.Notes = append(res.Notes, err.Error())
	}
	if err := writePolkit(sys); err != nil {
		res.Notes = append(res.Notes, err.Error())
	}
	// So Takt can sleep it when idle and wake it for work, once someone
	// turns auto-sleep on: never the coordinator's machine, which never
	// sleeps (power_linux.go).
	if !coordinator {
		changed, notes := applyPower(sys)
		if len(changed) > 0 {
			o.printf("set up so Takt can put this machine to sleep and wake it (auto-sleep stays off until you turn it on): %s", strings.Join(changed, ", "))
		}
		res.Notes = append(res.Notes, notes...)
	}

	// The group reaches the people's sessions only from their next login:
	// until then ACLs and the polkit rule name them, so they use Takt now.
	res.Notes = append(res.Notes, ensureACL(o, sys)...)
	res.Notes = append(res.Notes, GrantPeople(sys)...)
	// Before the services start: the jobs that ran during the move are
	// requeued or marked, never followed into the person's home.
	if err := RecordMovedJobs(sys, o.Moved, o.MovedKeys); err != nil {
		res.Notes = append(res.Notes, "couldn't record the jobs that ran during the move: "+err.Error())
	}

	units := map[string]string{"takt.slice": SystemSlice, "takt-worker.service": WorkerUnit(sys, uid)}
	if coordinator {
		units["takt.service"] = CoordinatorUnit(sys, uid)
	}
	for name, body := range units {
		if err := os.WriteFile(filepath.Join(unitDir, name), []byte(body), 0o644); err != nil {
			return sys, res, err
		}
	}
	// With SELinux on, the programs are labelled as programs before a
	// service starts (else they run confined to systemd's domain, where
	// the coordinator can't make its socket), and the rest gets its
	// place's labels (selinux_linux.go).
	homes := []string{"/home"}
	if u, err := user.Lookup(o.person()); err == nil && o.person() != "" {
		homes = append(homes, u.HomeDir)
	}
	res.Notes = append(res.Notes, labelSystem(sys.Bin, relabelPlaces(sys, units), homes...)...)
	// Its user manager runs from boot, with no one logged in: the jobs'
	// scopes and libvirt's session live there.
	if out, err := exec.Command("loginctl", "enable-linger", sys.Account).CombinedOutput(); err != nil {
		return sys, res, fmt.Errorf("loginctl enable-linger %s: %v: %s", sys.Account, err, strings.TrimSpace(string(out)))
	}
	waitUserManager(uid)
	if err := systemctl("daemon-reload"); err != nil {
		return sys, res, err
	}
	if coordinator {
		if err := systemctl("enable", "takt.service"); err != nil {
			return sys, res, err
		}
		if err := systemctl("restart", "takt.service"); err != nil {
			return sys, res, err
		}
		// Set up as a coordinator (not an update): its port in the active
		// firewall, as the plan before sudo said (firewall_linux.go).
		if o.Coordinator {
			if note, err := openCoordinatorPort(); err != nil {
				res.Notes = append(res.Notes, err.Error())
			} else if note != "" {
				res.Notes = append(res.Notes, note)
			}
		}
	}
	if exists(filepath.Join(sys.State, "worker.json")) {
		if workerStarting() {
			// The worker's own start runs this: its takt system repair has
			// the package manager install the version the worker asked for,
			// and the package's script updates this install. Restarting the
			// worker now would stop that start, the package manager with it;
			// it runs the new program once repair is done.
			return sys, res, nil
		}
		if err := StartWorker(); err != nil {
			return sys, res, err
		}
	}
	return sys, res, nil
}

// workerStarting says whether takt-worker.service is starting: its
// ExecStartPre, takt system repair, runs.
func workerStarting() bool {
	out, _ := exec.Command("systemctl", "is-active", "takt-worker.service").Output()
	return strings.TrimSpace(string(out)) == "activating"
}

// StartWorker enables takt-worker.service and starts it (again).
func StartWorker() error {
	if err := systemctl("enable", "takt-worker.service"); err != nil {
		return err
	}
	return systemctl("restart", "takt-worker.service")
}

// Own gives path (the worker's config, written by root) to the account.
func Own(sys paths.System, path string) error {
	uid, gid, err := lookupAccount(sys.Account)
	if err != nil {
		return err
	}
	return os.Lchown(path, uid, gid)
}

// AddUser makes name one of Takt's people here: the group, the socket, and
// --here jobs as them.
func AddUser(name string) error {
	if os.Geteuid() != 0 {
		return ErrNeedAdmin
	}
	sys, ok := paths.SystemInstall()
	if !ok {
		return errors.New("Takt isn't installed for the whole machine here")
	}
	if _, err := user.Lookup(name); err != nil {
		return fmt.Errorf("no user %s", name)
	}
	if err := addToGroup(name, sys.Account); err != nil {
		return err
	}
	sys.Users = addUser(sys.Users, name)
	if err := paths.WriteSystem(sys); err != nil {
		return err
	}
	if err := writePolkit(sys); err != nil {
		fmt.Fprintln(os.Stderr, "takt: "+err.Error())
	}
	for _, n := range append(ensureACL(Options{Out: os.Stderr}, sys), GrantPeople(sys)...) {
		fmt.Fprintln(os.Stderr, "takt: note: "+n)
	}
	return writeSudoers(sys)
}

// writePolkit writes the rule that lets Takt's people restart its services.
func writePolkit(sys paths.System) error { return writePolkitAt(polkitPath, sys) }

func writePolkitAt(path string, sys paths.System) error {
	if _, err := os.Stat(filepath.Dir(filepath.Dir(path))); err != nil {
		// No polkit (a minimal Fedora or Arch): Takt's people restart its
		// services with sudo, as doctor says, and nothing else changes,
		// so a note here would only name something nobody has to do.
		return nil
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(PolkitRule(sys.Account, sys.Users)), 0o644); err != nil {
		return fmt.Errorf("couldn't write %s: %v", path, err)
	}
	return nil
}

// GrantPeople gives each of Takt's people, by name, what the group gives
// them from their next login, in the sessions they have now: they write
// the programs and the builds folder (an update), and read the worker's
// config (the CLI on a machine that isn't the coordinator). ACLs, where
// setfacl and the file system have them; else they wait for that login,
// as ensureACL said once.
func GrantPeople(sys paths.System) (notes []string) {
	if !lookSetfacl() {
		return nil
	}
	for _, u := range sys.Users {
		if !validName(u) || u == "root" {
			continue
		}
		for _, args := range aclArgs(sys, u) {
			if !exists(args[len(args)-1]) {
				continue
			}
			if out, err := exec.Command("setfacl", args...).CombinedOutput(); err != nil {
				notes = append(notes, fmt.Sprintf("couldn't give %s access to %s (%s): from their next login, group %s does", u, args[len(args)-1], strings.TrimSpace(string(out)), sys.Account))
			}
		}
	}
	return notes
}

// installACL installs the acl package on this machine's family, as root;
// tests replace it.
var installACL = func(family string) error {
	switch family {
	case distro.Debian, distro.Ubuntu:
		if runRoot("apt-get", "install", "-y", "-q", "acl") == nil {
			return nil
		}
		// A fresh machine's package lists may be missing or stale.
		if err := runRoot("apt-get", "update", "-q"); err != nil {
			return err
		}
		return runRoot("apt-get", "install", "-y", "-q", "acl")
	case distro.Fedora:
		return runRoot("dnf", "install", "-y", "acl")
	case distro.Arch:
		// Without -y it syncs nothing, so it upgrades nothing in part.
		return runRoot("pacman", "-S", "--needed", "--noconfirm", "acl")
	case distro.Alpine:
		return runRoot("apk", "add", "acl")
	case distro.SUSE:
		return runRoot("zypper", "--non-interactive", "install", "acl")
	}
	return errors.New("no package manager Takt knows")
}

// lookSetfacl says whether setfacl is here; tests replace it.
var lookSetfacl = func() bool {
	_, err := exec.LookPath("setfacl")
	return err == nil
}

// ensureACL installs acl when setfacl isn't here, as root with the sudo
// the install already has, so Takt's people (sys.Users) use Takt now
// rather than from their next login, when group takt reaches them. When
// it can't, it says so once, with this machine's command.
func ensureACL(o Options, sys paths.System) []string {
	if len(sys.Users) == 0 || lookSetfacl() {
		return nil
	}
	family := distro.Family(osRelease())
	o.printf("installing acl, so %s can use Takt now, without logging in again", strings.Join(sys.Users, ", "))
	if err := installACL(family); err == nil && lookSetfacl() {
		return nil
	}
	return []string{aclNote(family, sys.Users)}
}

// aclNote says what acl's absence costs the people, and how to install it.
func aclNote(family string, users []string) string {
	how := distro.InstallCommand(family, "acl")
	if how == "" {
		how = "the acl package"
	}
	return fmt.Sprintf("install acl (%s), then run sudo takt setup again, so %s can use Takt right away; without it, from the next login", how, strings.Join(users, ", "))
}

// aclArgs are setfacl's arguments for person u: the folders theirs to
// write, now and for what is made in them later, the config theirs to read.
func aclArgs(sys paths.System, u string) [][]string {
	var out [][]string
	for _, d := range []string{sys.Bin, filepath.Join(sys.Home, "builds")} {
		out = append(out, []string{"-R", "-m", "u:" + u + ":rwX", "-m", "d:u:" + u + ":rwX", d})
	}
	return append(out, []string{"-m", "u:" + u + ":r", filepath.Join(sys.State, "worker.json")})
}

// Uninstall removes the system install: services, units, rules, folders,
// the program, and the account unless keepAccount. Docker's images and the
// people's own skills stay.
func Uninstall(keepAccount bool, out func(string)) error {
	if os.Geteuid() != 0 {
		return ErrNeedAdmin
	}
	sys, ok := paths.SystemInstall()
	if !ok {
		return errors.New("Takt isn't installed for the whole machine here")
	}
	_ = systemctl("disable", "--now", "takt-worker.service", "takt.service")
	// The slice stays active, with nothing in it, until a reboot unless it
	// is stopped: after its services, and the container jobs in its
	// takt-containers.slice.
	_ = systemctl("stop", "takt.slice")
	closeCoordinatorPort(out)                                         // if the install opened it
	_ = exec.Command("loginctl", "disable-linger", sys.Account).Run() // ends its user manager and the scopes in it
	for _, p := range []string{
		filepath.Join(unitDir, "takt.service"), filepath.Join(unitDir, "takt-worker.service"), filepath.Join(unitDir, "takt.slice"),
		sudoersPath, polkitPath, "/etc/polkit-1/rules.d/50-takt-containers.rules", filepath.Join(unitDir, "takt-containers.slice"),
	} {
		if err := os.Remove(p); err == nil {
			out("removed " + p)
		}
	}
	_ = systemctl("daemon-reload")
	removeTunnelKeys(sys, out)
	revertPower(sys, out) // before its record in the state goes
	removeTree := func(p string) {
		if p == "" || !exists(p) {
			return
		}
		if err := os.RemoveAll(p); err != nil {
			out(fmt.Sprintf("couldn't remove %s: %v", p, err))
			return
		}
		out("removed " + p)
	}
	if target, err := os.Readlink(cliLink); err == nil && strings.HasPrefix(target, sys.Bin) {
		removeTree(cliLink)
	}
	for _, p := range sys.Users {
		if u, err := user.Lookup(p); err == nil {
			l := filepath.Join(u.HomeDir, ".local", "bin", "takt")
			if target, err := os.Readlink(l); err == nil && (target == cliLink || strings.HasPrefix(target, sys.Bin)) {
				removeTree(l)
			}
		}
	}
	removeTree(sys.Bin)
	unlabelSystem(sys.Bin)
	if strings.Contains(filepath.Base(sys.Cache), "takt") {
		removeTree(sys.Cache)
	} else {
		out(sys.Cache + " stays: it was Takt's cache on another disk; remove what Takt put there yourself")
	}
	removeTree(sys.State)
	removeTree(sys.Home)
	if !keepAccount {
		// Wait for its user manager to end, or userdel refuses.
		uid, _, _ := lookupAccount(sys.Account)
		for i := 0; i < 50 && exists(fmt.Sprintf("/run/user/%d/bus", uid)); i++ {
			time.Sleep(100 * time.Millisecond)
		}
		if err := exec.Command("userdel", sys.Account).Run(); err != nil {
			_ = exec.Command("deluser", sys.Account).Run()
		}
		if groupExists(sys.Account) {
			if err := exec.Command("groupdel", sys.Account).Run(); err != nil {
				_ = exec.Command("delgroup", sys.Account).Run()
			}
		}
		if _, err := user.Lookup(sys.Account); err == nil {
			out("the account " + sys.Account + " stays (userdel refused): sudo userdel " + sys.Account)
		} else {
			out("removed the account " + sys.Account)
		}
	}
	removeTree(filepath.Dir(paths.SystemMarker()))
	return nil
}

func systemctl(args ...string) error {
	out, err := exec.Command("systemctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// waitUserManager waits up to 20 s for the account's user manager to come
// up after enable-linger.
func waitUserManager(uid int) {
	bus := fmt.Sprintf("/run/user/%d/bus", uid)
	for i := 0; i < 200 && !exists(bus); i++ {
		time.Sleep(100 * time.Millisecond)
	}
}

func lookupAccount(name string) (int, int, error) {
	u, err := user.Lookup(name)
	if err != nil {
		return 0, 0, err
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	return uid, gid, nil
}

// ensureAccount makes the system account (and its group) when it isn't
// there: no password, no login shell, its home Takt's own.
func ensureAccount(sys paths.System) (int, int, error) {
	if uid, gid, err := lookupAccount(sys.Account); err == nil {
		return uid, gid, nil
	}
	shell := "/usr/sbin/nologin"
	if !exists(shell) {
		shell = "/sbin/nologin"
	}
	if !exists(shell) {
		shell = "/bin/false"
	}
	var errs []string
	if _, err := exec.LookPath("useradd"); err == nil {
		out, err := exec.Command("useradd", "--system", "--user-group", "--home-dir", sys.Home, "--no-create-home",
			"--shell", shell, "--comment", "Takt jobs", sys.Account).CombinedOutput()
		if err != nil {
			errs = append(errs, fmt.Sprintf("useradd: %v: %s", err, strings.TrimSpace(string(out))))
		}
	} else {
		_ = exec.Command("addgroup", "-S", sys.Account).Run()
		out, err := exec.Command("adduser", "-S", "-D", "-H", "-h", sys.Home, "-s", shell, "-G", sys.Account, "-g", "Takt jobs", sys.Account).CombinedOutput()
		if err != nil {
			errs = append(errs, fmt.Sprintf("adduser: %v: %s", err, strings.TrimSpace(string(out))))
		}
	}
	uid, gid, err := lookupAccount(sys.Account)
	if err != nil {
		return 0, 0, fmt.Errorf("couldn't make the account %s: %s", sys.Account, strings.Join(errs, "; "))
	}
	return uid, gid, nil
}

func groupExists(g string) bool {
	_, err := user.LookupGroup(g)
	return err == nil
}

// createGroup makes system group g.
func createGroup(g string) error {
	var last error
	for _, args := range [][]string{{"groupadd", "--system", g}, {"addgroup", "-S", g}, {"addgroup", "--system", g}} {
		if _, err := exec.LookPath(args[0]); err != nil {
			continue
		}
		out, err := exec.Command(args[0], args[1:]...).CombinedOutput()
		if err == nil || groupExists(g) {
			return nil
		}
		last = fmt.Errorf("%s: %v: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	if last == nil {
		last = errors.New("neither groupadd nor addgroup is here")
	}
	return last
}

func inGroup(name, group string) bool {
	out, err := exec.Command("id", "-Gn", name).Output()
	return err == nil && containsField(string(out), group)
}

func containsField(s, f string) bool {
	for _, x := range strings.Fields(s) {
		if x == f {
			return true
		}
	}
	return false
}

func addToGroup(name, group string) error {
	if inGroup(name, group) {
		return nil
	}
	var last error
	for _, args := range [][]string{{"usermod", "-aG", group, name}, {"gpasswd", "-a", name, group}, {"adduser", name, group}} {
		if _, err := exec.LookPath(args[0]); err != nil {
			continue
		}
		out, err := exec.Command(args[0], args[1:]...).CombinedOutput()
		if err == nil {
			return nil
		}
		last = fmt.Errorf("%s: %v: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	if last == nil {
		last = errors.New("no usermod, gpasswd or adduser here")
	}
	return last
}

// removeCopies removes what an install without a package put in place of
// the package's program: the account's copy in Bin and the link to it in
// /usr/local/bin, which comes before /usr/bin on PATH.
func removeCopies(sys paths.System) (notes []string) {
	if target, err := os.Readlink(cliLink); err == nil {
		if strings.HasPrefix(target, sys.Bin+"/") {
			if err := os.Remove(cliLink); err != nil {
				notes = append(notes, fmt.Sprintf("couldn't remove %s, which comes before %s on PATH: %v", cliLink, sys.Packaged, err))
			}
		}
	} else if st, err := os.Lstat(cliLink); err == nil && st.Mode().IsRegular() {
		if err := os.Remove(cliLink); err != nil {
			notes = append(notes, fmt.Sprintf("couldn't remove %s, which comes before %s on PATH: %v", cliLink, sys.Packaged, err))
		}
	}
	if sys.Bin != "" && filepath.Clean(sys.Bin) != filepath.Dir(sys.Packaged) {
		for _, name := range []string{"takt", "takt.new"} {
			_ = os.Remove(filepath.Join(sys.Bin, name))
		}
		_ = os.Remove(sys.Bin) // only once it is empty
	}
	return notes
}

// linkCLI points the command people run at the account's program, unless
// a package manager's takt is there.
func linkCLI(prog, link string) error {
	if st, err := os.Lstat(link); err == nil && st.Mode().IsRegular() {
		// An earlier install's copy: the link replaces it.
		if err := os.Remove(link); err != nil {
			return err
		}
	}
	_ = os.MkdirAll(filepath.Dir(link), 0o755)
	tmp := link + ".new"
	_ = os.Remove(tmp)
	if err := os.Symlink(prog, tmp); err != nil {
		return err
	}
	return os.Rename(tmp, link)
}

// relinkPersonCLI makes the person's ~/.local/bin/takt (a per-user
// install's program, which comes first on their PATH) point at the system
// one, so they never run an old build that nothing updates. With a
// package (packaged), it removes it: the package's /usr/bin/takt is on
// their PATH already.
func relinkPersonCLI(person string, packaged bool) string {
	u, err := user.Lookup(person)
	if err != nil {
		return ""
	}
	l := filepath.Join(u.HomeDir, ".local", "bin", "takt")
	st, err := os.Lstat(l)
	if err != nil {
		return ""
	}
	if packaged {
		if err := os.Remove(l); err != nil {
			return fmt.Sprintf("couldn't remove %s (an old takt that comes before the package's on %s's PATH): %v", l, person, err)
		}
		return ""
	}
	if st.Mode()&os.ModeSymlink != 0 {
		if t, _ := os.Readlink(l); t == cliLink {
			return ""
		}
	}
	if err := os.Remove(l); err != nil {
		return fmt.Sprintf("couldn't replace %s (an old takt that would come first on %s's PATH): %v", l, person, err)
	}
	if err := os.Symlink(cliLink, l); err != nil {
		return err.Error()
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	_ = os.Lchown(l, uid, gid)
	return ""
}

func writeSudoers(sys paths.System) error {
	if _, err := os.Stat("/etc/sudoers.d"); err != nil {
		return errors.New("sudo isn't installed, so --here jobs run as Takt's account, not as you: install sudo, then run the installer again")
	}
	body, err := sudoersBody(sys)
	if err != nil {
		return err
	}
	tmp := sudoersPath + ".new"
	if err := os.WriteFile(tmp, body, 0o440); err != nil {
		return err
	}
	// Checked by the visudo that comes with the sudo installed (sudo-rs
	// brings its own), before it is put where sudo reads it: a file sudo
	// can't parse would break sudo for everyone.
	if _, err := exec.LookPath("visudo"); err == nil {
		if out, err := exec.Command("visudo", "-cf", tmp).CombinedOutput(); err != nil {
			_ = os.Remove(tmp)
			return fmt.Errorf("the sudo rule for --here jobs didn't check out, so --here jobs can't run as you here (%s): %s", sudoersPath, strings.TrimSpace(string(out)))
		}
	}
	return os.Rename(tmp, sudoersPath)
}

// migration is what moving a per-user install did.
type migration struct {
	moved       []string
	notes       []string
	coordinator bool // it ran a coordinator
}

// migrateLinux stops the person's per-user services and moves their
// state (worker key, token and name, the coordinator's database), caches
// and served builds into sys, keeping their settings.
func migrateLinux(o Options, sys *paths.System) (migration, error) {
	var m migration
	u, err := user.Lookup(o.person())
	if err != nil {
		return m, err
	}
	home := u.HomeDir
	userUnits := filepath.Join(home, ".config", "systemd", "user")
	var overrides = map[string]string{}
	var units []string
	for _, n := range []string{"takt.service", "takt-worker.service"} {
		p := filepath.Join(userUnits, n)
		if b, err := os.ReadFile(p); err == nil {
			units = append(units, n)
			for k, v := range envOverrides(string(b)) {
				overrides[k] = v
			}
			if n == "takt.service" {
				m.coordinator = true
			}
		}
	}
	// Where the per-user install really kept its things: its units say
	// first, then its running worker's environment, its user manager's
	// (environment.d included), and the environment.d files themselves.
	overrides = firstDirs(overrides, personWorkerEnv(u), parseEnvLines(userSystemctlOutput(u, "show-environment"), home), environmentD(home))
	oldState := filepath.Join(home, ".local", "state", "takt")
	if d := overrides["TAKT_STATE_DIR"]; d != "" {
		oldState = d
	}
	oldConfig := filepath.Join(home, ".config", "takt", "worker.json")
	if exists(filepath.Join(oldState, "takt.db")) {
		m.coordinator = true
	}
	if len(units) == 0 && !exists(oldConfig) && !exists(filepath.Join(oldState, "worker.key")) && !m.coordinator {
		return m, nil // nothing per-user to move
	}
	if exists(filepath.Join(sys.State, "worker.key")) || exists(filepath.Join(sys.State, "takt.db")) {
		m.notes = append(m.notes, fmt.Sprintf("%s's own install stays as it is: this machine's system install already has its state (%s)", o.person(), sys.State))
		return m, nil
	}
	o.printf("moving %s's own Takt install into the system install", o.person())

	// 1. Its services stop, and stay stopped.
	if len(units) > 0 {
		args := append([]string{"disable", "--now"}, units...)
		if err := userSystemctl(u, args...); err != nil {
			return m, fmt.Errorf("stopping %s: %w", strings.Join(units, " and "), err)
		}
		for _, n := range units {
			_ = os.Remove(filepath.Join(userUnits, n))
		}
		_ = userSystemctl(u, "daemon-reload")
		m.moved = append(m.moved, "stopped and removed "+o.person()+"'s "+strings.Join(units, " and "))
	}
	// The jobs that are to run again stop now that nothing of the per-user
	// install watches them.
	StopPersonJobs(o.person(), o.StopJobs)

	// 2. The state: worker key, tokens, the coordinator's database, logs.
	if err := os.MkdirAll(sys.State, 0o711); err != nil {
		return m, err
	}
	if entries, err := os.ReadDir(oldState); err == nil {
		for _, e := range entries {
			if e.Name() == "coord.sock" || exists(filepath.Join(sys.State, e.Name())) {
				continue
			}
			if err := moveInto(filepath.Join(oldState, e.Name()), filepath.Join(sys.State, e.Name())); err != nil {
				return m, fmt.Errorf("moving %s: %w", filepath.Join(oldState, e.Name()), err)
			}
		}
		_ = os.RemoveAll(oldState)
		m.moved = append(m.moved, oldState+" -> "+sys.State)
	}
	if exists(oldConfig) {
		if err := moveInto(oldConfig, filepath.Join(sys.State, "worker.json")); err != nil {
			return m, err
		}
		_ = os.Chmod(filepath.Join(sys.State, "worker.json"), 0o640)
		m.moved = append(m.moved, oldConfig+" -> "+filepath.Join(sys.State, "worker.json"))
	}

	// 3. The cache: kept where an override put it, else moved when it is
	// on the same disk (a rename), else left for Takt to rebuild.
	oldCache := filepath.Join(home, ".cache", "takt")
	if d := overrides["TAKT_CACHE_DIR"]; d != "" {
		oldCache = d
	}
	if o.Cache != "" {
		if filepath.Clean(oldCache) != filepath.Clean(sys.Cache) && exists(oldCache) {
			m.notes = append(m.notes, fmt.Sprintf("%s's cache in %s stays as it is: Takt's cache is %s (--cache); delete the old one when you like", o.person(), oldCache, sys.Cache))
		}
	} else if keepCacheInPlace(overrides["TAKT_CACHE_DIR"], home) {
		sys.Cache = overrides["TAKT_CACHE_DIR"]
		m.notes = append(m.notes, cacheNote(sys.Cache))
	} else if exists(oldCache) {
		if !isEmptyDir(sys.Cache) {
			m.notes = append(m.notes, fmt.Sprintf("%s stays where it is: %s has a cache already", oldCache, sys.Cache))
		} else {
			cache, said, err := moveCache(oldCache, sys.Cache, home, o.CopyCache, realCacheOps(o.Ask))
			if err != nil {
				return m, err
			}
			sys.Cache = cache
			m.notes = append(m.notes, said...)
		}
	}

	// 4. The builds the coordinator serves.
	if oldBuilds := filepath.Join(home, ".local", "share", "takt", "bin"); exists(oldBuilds) {
		builds := filepath.Join(sys.Home, "builds")
		if isEmptyDir(builds) {
			_ = os.Remove(builds)
			if err := moveInto(oldBuilds, builds); err != nil {
				return m, err
			}
			m.moved = append(m.moved, oldBuilds+" -> "+builds)
			_ = os.Remove(filepath.Dir(oldBuilds))
		}
	}

	uid, gid, err := lookupAccount(sys.Account)
	if err != nil {
		return m, err
	}
	for _, d := range []string{sys.State, sys.Cache, filepath.Join(sys.Home, "builds")} {
		if exists(d) {
			if err := chownTree(d, uid, gid); err != nil {
				return m, err
			}
		}
	}
	m.notes = append(m.notes, "Docker images Takt built for "+o.person()+"'s uid stay; jobs build their own for "+sys.Account+" once")
	return m, nil
}

// userSystemctlOutput is what systemctl --user args prints in person's user
// manager ("" when it can't be asked).
func userSystemctlOutput(u *user.User, args ...string) string {
	out, err := exec.Command("systemctl", append([]string{"--user", "--machine=" + u.Username + "@.host"}, args...)...).Output()
	if err == nil {
		return string(out)
	}
	if _, err := os.Stat("/run/user/" + u.Uid); err != nil {
		return ""
	}
	cmd := exec.Command("runuser", append([]string{"-u", u.Username, "--", "systemctl", "--user"}, args...)...)
	cmd.Env = append(os.Environ(), "XDG_RUNTIME_DIR=/run/user/"+u.Uid, "DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/"+u.Uid+"/bus")
	out, _ = cmd.Output()
	return string(out)
}

// personWorkerEnv is the environment the person's running worker (or
// coordinator) has, read from /proc as root: the dirs it really uses.
func personWorkerEnv(u *user.User) map[string]string {
	for _, unit := range []string{"takt-worker.service", "takt.service"} {
		pid := strings.TrimSpace(userSystemctlOutput(u, "show", "-p", "MainPID", "--value", unit))
		if pid == "" || pid == "0" {
			continue
		}
		if data, err := os.ReadFile("/proc/" + pid + "/environ"); err == nil {
			return parseEnviron(data)
		}
	}
	return nil
}

// userSystemctl runs systemctl --user in person's user manager, from root.
func userSystemctl(u *user.User, args ...string) error {
	out, err := exec.Command("systemctl", append([]string{"--user", "--machine=" + u.Username + "@.host"}, args...)...).CombinedOutput()
	if err == nil {
		return nil
	}
	// Older systemd: as them, with their runtime directory.
	if _, lerr := os.Stat("/run/user/" + u.Uid); lerr != nil {
		return nil // their manager doesn't run: nothing to stop
	}
	cmd := exec.Command("runuser", append([]string{"-u", u.Username, "--", "systemctl", "--user"}, args...)...)
	cmd.Env = append(os.Environ(), "XDG_RUNTIME_DIR=/run/user/"+u.Uid, "DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/"+u.Uid+"/bus")
	if out2, err2 := cmd.CombinedOutput(); err2 != nil {
		return fmt.Errorf("%v: %s / %v: %s", err, strings.TrimSpace(string(out)), err2, strings.TrimSpace(string(out2)))
	}
	return nil
}
