package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"takt.now/takt/internal/install"
	"takt.now/takt/internal/model"
	"takt.now/takt/internal/paths"
	"takt.now/takt/internal/sysinstall"
	"takt.now/takt/internal/worker"
)

// A system install (internal/sysinstall): Takt's services start at boot as
// their own account, with no one logged in. takt setup and the join line
// make one when an administrator is at hand (sudo, once), and keep the
// per-user install with --user.

// asAdmin runs this takt again as an administrator with args, and exits
// with its status: through sudo, or pkexec (polkit's password window, or
// its prompt on a terminal), as elevation picks. It returns only when
// neither is there.
func asAdmin(args []string) {
	err := runAsAdmin(args)
	if errors.Is(err, errNoElevation) {
		return
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			os.Exit(ee.ExitCode())
		}
		fatal(err)
	}
	os.Exit(0)
}

var errNoElevation = errors.New("neither sudo nor pkexec is here: run this as root")

// runAsAdmin runs this takt again as an administrator with args.
func runAsAdmin(args []string) error {
	tool := elevation(isTerminal(), os.Getenv("TAKT_ELEVATE"), lookPath, func(q string) string {
		fmt.Print(q)
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		return strings.TrimSpace(line)
	})
	if tool == "" {
		return errNoElevation
	}
	exe, _ := os.Executable()
	var cmd *exec.Cmd
	if filepath.Base(tool) == "pkexec" {
		// pkexec clears the environment and says who ran it in PKEXEC_UID
		// (sysinstall.InvokingUser reads it); it needs the program's path.
		cmd = exec.Command(tool, append([]string{exe}, args...)...)
	} else {
		cmd = exec.Command(tool, append([]string{"--", exe}, args...)...)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

func lookPath(name string) string {
	p, _ := exec.LookPath(name)
	return p
}

// elevation picks how to become an administrator: TAKT_ELEVATE (sudo or
// pkexec) when set, else on a terminal with both there it asks (sudo here,
// or pkexec's window), else whichever is there, sudo first, pkexec only
// where a desktop can show its window.
func elevation(terminal bool, want string, look func(string) string, ask func(string) string) string {
	sudo, pkexec := look("sudo"), look("pkexec")
	switch want {
	case "sudo":
		return sudo
	case "pkexec":
		return pkexec
	}
	desktop := os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
	switch {
	case sudo != "" && pkexec != "" && terminal:
		a := strings.ToLower(ask("Enter the administrator password with sudo here (1), or in polkit's window (2)? [1] "))
		if a == "2" || strings.HasPrefix(a, "w") || strings.HasPrefix(a, "p") {
			return pkexec
		}
		return sudo
	case sudo != "":
		if !terminal && pkexec != "" && desktop && exec.Command(sudo, "-n", "true").Run() != nil {
			return pkexec // no terminal for sudo to ask on, but a desktop for polkit's window
		}
		return sudo
	case pkexec != "" && (terminal || desktop):
		return pkexec
	}
	return ""
}

// systemSetup is takt setup on a machine that can have a system install:
// the coordinator and this machine's worker as Takt's account, from boot.
func systemSetup(noAgents, asCoordinator bool, cache string, move moveFlags, args []string) {
	if os.Geteuid() != 0 {
		systemSetupPlan(asCoordinator, noAgents)
		asAdmin(append([]string{"setup", "--separate"}, args...)) // asked already
		fatal(fmt.Errorf("neither sudo nor pkexec is here: run takt setup as root, or takt setup --user to set Takt up for you alone"))
	}
	exe, _ := os.Executable()
	person := sysinstall.InvokingUser()
	// The machine keeps its role: a worker of another machine's fleet moves
	// its worker only.
	workerOf := sysinstall.WorkerOf(person)
	coordinator := asCoordinator || workerOf == ""
	if !coordinator {
		fmt.Printf("takt: this machine is a worker of %s; moving its worker to the system install (no coordinator here; takt setup --coordinator would make it one)\n", workerOf)
	}
	moved, keys, stop := prepareMove(person, move)
	sys, res, err := sysinstall.Install(sysinstall.Options{Coordinator: coordinator, WorkerOnly: !coordinator, Person: person, Exe: exe, Cache: cache, Moved: moved, MovedKeys: keys, StopJobs: stop, CopyCache: *move.copyCache, Ask: askYesNo(), Out: os.Stdout})
	if err != nil {
		fatal(err)
	}
	report(sys, res)
	if _, err := os.Stat(filepath.Join(sys.State, "worker.json")); err != nil && coordinator {
		if err := joinOwnWorker(sys.State); err != nil {
			fmt.Fprintf(os.Stderr, "takt: this machine's worker didn't join: %v (run sudo takt setup again once the coordinator is up)\n", err)
		}
	}
	setupContainersSlice(sys)
	ensureCommandLineTools(os.Stdout, false) // a Mac: as root already, so no prompt
	if person != "" && person != "root" && !noAgents {
		teachAgentsAs(person, sys.Program(), os.Stdout)
	}
	if coordinator {
		fmt.Println("\nJoin your other machines: takt join <host> over SSH (it asks for sudo there once), or run the installer there and approve it here.")
	} else {
		fmt.Printf("\ntakt: this machine's worker runs for the whole machine now, still a worker of %s\n", workerOf)
	}
}

// report prints what an install did.
func report(sys paths.System, res sysinstall.Result) {
	for _, m := range res.Migrated {
		fmt.Println("takt: moved " + m)
	}
	fmt.Printf("takt: Takt runs for the whole machine as %s, from boot: state in %s, caches in %s, programs in %s\n", sys.Account, sys.State, sys.Cache, sys.Bin)
	if len(sys.Users) > 0 {
		fmt.Printf("takt: %s may use it (group %s): your agents reach it, and --here jobs run as you\n", strings.Join(sys.Users, ", "), sys.Account)
	}
	for _, n := range res.Notes {
		fmt.Println("takt: note: " + n)
	}
}

// setupContainersSlice puts container jobs in takt-containers.slice and lets
// Takt's account set its weights (Interactive mode), when polkit is there.
func setupContainersSlice(sys paths.System) {
	if _, err := os.Stat("/etc/polkit-1"); err != nil {
		return
	}
	_ = worker.RunSetupInteractive([]string{"--user", sys.Account})
}

// rootJoinArgs are takt worker join's arguments for takt system install,
// as root. --no-agents: root has none of the person's coding agents, which
// are taught as the person instead, so their line says it once.
func rootJoinArgs(url, urls, pin, token, name string) []string {
	join := []string{"join", "--url", url, "--urls", urls, "--pin", pin, "--token", token, "--no-agents"}
	if name != "" {
		join = append(join, "--name", name)
	}
	return join
}

// repairSystem puts back what a whole-machine install set up as root and
// a program update doesn't touch, changing only what differs from what
// this build writes, and says what it changed.
func repairSystem(sys paths.System, out io.Writer) {
	changed, notes := sysinstall.Repair(sys)
	if runtime.GOOS == "linux" && containersSliceStale(sys, "/") {
		setupContainersSlice(sys)
		changed = append(changed, "/etc/systemd/system/"+worker.ContainersSlice)
	}
	for _, c := range changed {
		fmt.Fprintln(out, "takt: repaired "+c)
	}
	for _, n := range notes {
		fmt.Fprintln(out, "takt: note: "+n)
	}
}

// containersSliceStale says whether takt-containers.slice or its polkit
// rule under root is missing or differs from this build's, where polkit
// is installed (setupContainersSlice needs it).
func containersSliceStale(sys paths.System, root string) bool {
	if _, err := os.Stat(filepath.Join(root, "etc", "polkit-1")); err != nil {
		return false
	}
	for path, want := range map[string]string{
		filepath.Join(root, "etc", "systemd", "system", worker.ContainersSlice):       worker.ContainersSliceUnit(),
		filepath.Join(root, "etc", "polkit-1", "rules.d", "50-takt-containers.rules"): worker.PolkitRule(sys.Account),
	} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			return true
		}
	}
	return false
}

// runSystem is `takt system`: install (what the join line runs under sudo)
// and add-user.
func runSystem(args []string) {
	if len(args) == 0 {
		fatal(usageErr("system", "say what to do: install, update, repair or add-user"))
	}
	switch args[0] {
	case "install":
		fs := flag.NewFlagSet("system install", flag.ExitOnError)
		coordinator := fs.Bool("coordinator", false, "Run the coordinator here too")
		person := fs.String("person", sysinstall.InvokingUser(), "Who uses Takt here (default: who ran sudo or pkexec)")
		url := fs.String("url", "", "Join: the coordinator's URL")
		urls := fs.String("urls", "", "Join: every address the coordinator answers at")
		token := fs.String("token", "", "Join: the token from takt join-command")
		tokenFile := fs.String("token-file", "", "Join: read the token from this file, and remove the file")
		pin := fs.String("pin", "", "Join: the coordinator's key pin")
		name := fs.String("name", "", "Join: this machine's name")
		cache := fs.String("cache", "", "Keep Takt's cache in this folder, on a disk of your choice")
		noAgents := fs.Bool("no-agents", false, "Don't teach the person's coding agents to use Takt")
		move := addMoveFlags(fs)
		_ = fs.Parse(args[1:])
		if os.Geteuid() != 0 {
			fatal(sysinstall.ErrNeedAdmin)
		}
		if *tokenFile != "" {
			tok, err := worker.ReadTokenFile(*tokenFile)
			if err != nil {
				fatal(err)
			}
			*token = tok
		}
		exe, _ := os.Executable()
		moved, keys, stop := prepareMove(*person, move)
		// Without --coordinator a joined machine stays a worker, whatever its
		// per-user install left behind.
		sys, res, err := sysinstall.Install(sysinstall.Options{Coordinator: *coordinator, WorkerOnly: !*coordinator && (sysinstall.JoinsElsewhere(*url, *pin) || sysinstall.WorkerOf(*person) != ""), Person: *person, Exe: exe, Cache: *cache, Moved: moved, MovedKeys: keys, StopJobs: stop, CopyCache: *move.copyCache, Ask: askYesNo(), Out: os.Stdout})
		if err != nil {
			fatal(err)
		}
		report(sys, res)
		setupContainersSlice(sys)
		ensureCommandLineTools(os.Stdout, false) // a Mac: as root already, so no prompt
		if *token != "" {
			if code := worker.RunCLI(rootJoinArgs(*url, *urls, *pin, *token, *name)); code != 0 {
				os.Exit(code)
			}
		}
		if *person != "" && *person != "root" && !*noAgents {
			teachAgentsAs(*person, sys.Program(), os.Stdout)
		}
	case "merge": // takt fleet merge's administrator step
		runSystemMerge(args[1:])
	case "update":
		// The installer run again, or a package upgrade, as root: the
		// running build replaces the whole-machine install's (update.go).
		fs := flag.NewFlagSet("system update", flag.ExitOnError)
		quiet := fs.Bool("quiet", false, "Print nothing but errors (a package's script runs it so)")
		_ = fs.Parse(args[1:])
		if runtime.GOOS == "windows" {
			// The installer updates a Windows install, through the wizard and
			// one administrator prompt; there is no root here to check for.
			fatal(errors.New("on Windows, the installer updates Takt for the whole machine: irm " + worker.WindowsInstallURL + " | iex"))
		}
		if os.Geteuid() != 0 {
			fatal(errors.New("updating Takt for the whole machine needs an administrator: sudo takt system update"))
		}
		var out io.Writer = os.Stdout
		if *quiet {
			out = io.Discard
		}
		systemUpdate(out)
	case "finish-leaving":
		// What repair does after a removal, alone: a service manager that owns
		// the rest of the setup (a NixOS module) runs it before each worker start.
		if os.Geteuid() != 0 {
			fatal(errors.New("finishing a removal for the whole machine needs an administrator: sudo takt system finish-leaving"))
		}
		sys, ok := paths.SystemInstall()
		if !ok {
			fatal(fmt.Errorf("Takt isn't installed for the whole machine here"))
		}
		sysinstall.FinishLeaving(sys, func(done string) { fmt.Println("takt: " + done) })
	case "repair":
		// takt-worker.service runs this as root before each start: an update
		// replaces the program only, so the root-owned setup an older build
		// wrote (the sudo rule, polkit rules, slices) is put back here.
		if os.Geteuid() != 0 {
			fatal(errors.New("repairing Takt's setup for the whole machine needs an administrator: sudo takt system repair"))
		}
		sys, ok := paths.SystemInstall()
		if !ok {
			fatal(fmt.Errorf("Takt isn't installed for the whole machine here"))
		}
		repairSystem(sys, os.Stdout)
		updatePackage(sys, os.Stdout)
	case "command-line-tools":
		// A Mac's setup, as root: Apple's Command Line Tools, so jobs
		// have a real git (macclt.go). As the person (the join line runs
		// it so), it asks sudo for its password on a terminal, or says
		// what to run without one.
		if os.Geteuid() != 0 {
			ensureCommandLineTools(os.Stdout, hasTTY())
			return
		}
		if commandLineToolsPresent() {
			fmt.Println("takt: the Command Line Tools are here already")
			return
		}
		if err := installCommandLineTools(os.Stdout); err != nil {
			fatal(err)
		}
	case "script":
		// The PowerShell that installs Takt for the whole Windows machine:
		// printed for an administrator's PowerShell to run, never written.
		fmt.Print(install.WindowsSystemScript)
	case "join-self":
		// Windows' installer, once the coordinator's service runs: this
		// machine's worker joins it over the socket.
		sys, ok := paths.SystemInstall()
		if !ok {
			fatal(fmt.Errorf("Takt isn't installed for the whole machine here"))
		}
		if err := joinOwnWorker(sys.State); err != nil {
			fatal(err)
		}
	case "user-services":
		// Run as the person (sudo takt setup --user on a Mac set up for the
		// whole machine does): their per-user services, with the worker
		// config moved back already.
		fs := flag.NewFlagSet("system user-services", flag.ExitOnError)
		withCoordinator := fs.Bool("coordinator", false, "Install the coordinator's service too")
		_ = fs.Parse(args[1:])
		exe, _ := os.Executable()
		if *withCoordinator {
			if _, err := install.InitWith(exe, false); err != nil {
				fatal(err)
			}
		}
		if err := worker.InstallService(); err != nil {
			fatal(err)
		}
	case "add-user":
		if len(args) != 2 {
			fatal(usageErr("system", "name the person to add: sudo takt system add-user NAME"))
		}
		if os.Geteuid() != 0 {
			asAdmin([]string{"system", "add-user", args[1]})
		}
		if err := sysinstall.AddUser(args[1]); err != nil {
			fatal(err)
		}
		fmt.Printf("takt: %s may use Takt here; their sessions from the next login on are in group takt (their agents reach the coordinator at once)\n", args[1])
	default:
		fatal(usageErr("system", fmt.Sprintf("there's no system command %q", args[0])))
	}
}

// systemUninstall is takt uninstall on a system install.
func systemUninstall(args []string) {
	fs := newFlags("uninstall")
	o := defineUninstallFlags(fs)
	parseFlags("uninstall", fs, args)
	noArgs("uninstall", fs.Args())
	keep, remove := o.keep, o.remove
	if os.Geteuid() != 0 {
		fmt.Println("takt: Takt runs for the whole machine here; removing it needs an administrator (sudo).")
		asAdmin(append([]string{"uninstall"}, args...))
		fatal(sysinstall.ErrNeedAdmin)
	}
	sys, _ := paths.SystemInstall()
	for _, p := range sys.Users { // their agents' MCP servers and skills, as them, while takt is still here
		removeAgentsAs(p, sys.Program(), os.Stdout)
	}
	if !*keep && !*remove && isTerminal() {
		fmt.Printf("Remove the account %s too? [Y/n] ", sys.Account)
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		*keep = strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "n")
	}
	cfg, joined := worker.JoinedTo() // read before it goes, to tell its coordinator after
	joined = joined && !hasSystemCoordinator(sys) && !coordinatorHere(cfg)
	if err := sysinstall.Uninstall(*keep, func(s string) { fmt.Println("takt: " + s) }); err != nil {
		fatal(err)
	}
	for _, p := range sys.Users {
		if home, _, _, err := sysinstall.LookupPerson(p); err == nil {
			for _, rel := range install.SkillTargets {
				if err := os.RemoveAll(filepath.Join(home, rel)); err == nil {
					_ = os.Remove(filepath.Dir(filepath.Join(home, rel)))
				}
			}
			// Their ~/.local/bin/takt, whatever put it there (an installer
			// run again for an update writes a program over the link), and
			// their Takt config.
			for _, l := range personLeftovers(home, runtime.GOOS) {
				if err := os.RemoveAll(l); err != nil {
					fmt.Printf("takt: couldn't remove %s: %v\n", l, err)
				} else {
					fmt.Println("takt: removed " + l)
				}
			}
		}
	}
	var leaveErr error
	if joined {
		leaveErr = worker.LeaveFleet(cfg)
	}
	fmt.Println("takt: the images Takt built stay in Docker: docker image prune -a removes those no container uses")
	if line := stillOnPath(""); line != "" {
		fmt.Println(line)
	}
	fmt.Println(goneLine(cfg, joined, leaveErr))
}

func isTerminal() bool {
	st, err := os.Stdin.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// setupWindowsSystem is takt setup on Windows: the PowerShell line that
// installs the coordinator and this machine's worker as Windows services,
// for an administrator's PowerShell (takt.exe registers no service itself).
func setupWindowsSystem(exe string) {
	if sys, ok := paths.SystemInstall(); ok && coordinatorRuns(sys.State) {
		fmt.Printf("\ntakt: Takt runs for the whole machine here (services takt-coordinator and takt-worker, as %s, from boot). To install this build again, run the line below as administrator.\n", sys.Account)
	}
	me := os.Getenv("USERDOMAIN") + `\` + os.Getenv("USERNAME")
	line := install.WindowsSystemSetupLine(exe, model.BuildVersion, me)
	if w := sysinstall.WorkerOf(os.Getenv("USERNAME")); w != "" {
		// The machine keeps its role: a worker of another fleet moves its
		// worker only.
		fmt.Printf("\ntakt: this machine is a worker of %s; moving its worker to the whole machine (no coordinator here)\n", w)
		line = install.WindowsSystemWorkerLine(exe, model.BuildVersion, me)
	}
	fmt.Printf("\nRun Takt for the whole machine, from boot with no one logged on, as an account of its own: in PowerShell run as administrator (once), run\n\n  %s\n\n", line)
	fmt.Println("It makes the local account takt, moves your own Takt install (its Scheduled Tasks, worker key, database and caches) into %ProgramData%\\takt, and registers the services takt-coordinator and takt-worker. takt setup --user sets Takt up for you alone instead, at your logon.")
}

// uninstallWindowsSystem is takt uninstall on a Windows system install: it
// removes it itself, as an administrator (one User Account Control prompt
// unless it is one already), as the installer installed it. Should that
// fail, it gives the line that does it.
func uninstallWindowsSystem(exe string, keepAccount bool) {
	home, _ := os.UserHomeDir()
	gone, agentNotes := install.RemoveUserIntegrations(home) // the MCP servers Takt added: takt.exe takes those back itself
	for _, g := range gone {
		fmt.Println("takt: removed " + g)
	}
	for _, n := range agentNotes {
		fmt.Println("takt: " + n)
	}
	var skills []string
	for _, rel := range install.SkillTargets {
		skills = append(skills, filepath.Join(home, filepath.FromSlash(rel)))
	}
	spareTo := filepath.Join(os.TempDir(), fmt.Sprintf("takt-uninstalled-%d.exe", os.Getpid()))
	// The installer's own copy of takt, in the person's
	// %LOCALAPPDATA%\takt\bin, goes too, and the folder with it when that
	// leaves it empty. When this takt.exe is that copy (the installer's
	// window finds it first), it moves out of the folder first: Windows
	// renames a running program, but won't delete it, and it is deleted
	// once this ends.
	copyBin, running := installerCopy(exe, os.Getenv("LOCALAPPDATA"))
	if running && os.Rename(exe, spareTo) != nil {
		running = false // it stays, and says so below
	}
	if copyBin != "" {
		skills = append(skills, copyBin)
	}
	script := install.WindowsSystemUninstallScript(skills, keepAccount, os.Getpid(), spareTo)
	err := runWindowsSystemUninstall(script, spareTo)
	if err != nil && running {
		_ = os.Rename(spareTo, exe) // Takt stays: so does its copy, for the line below
	}
	if copyBin != "" && err == nil {
		removeFromUserPath(copyBin)
		if _, serr := os.Stat(copyBin); serr == nil {
			fmt.Printf("takt: %s stays (in use): it is the installer's copy of takt; delete it once nothing runs from it\n", copyBin)
		}
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" && err == nil {
		// %LOCALAPPDATA%\takt goes once nothing but empty folders is left
		// in it: it stayed, empty, after its bin folder went.
		// The person's takt run leaves its snapshot locks there
		// (coord.snapshotLockDir): empty files, of no use once Takt is gone.
		_ = os.RemoveAll(filepath.Join(local, "takt", "snapshot-locks"))
		if dir := filepath.Join(local, "takt"); removeEmptyTree(dir) {
			fmt.Printf("takt: removed %s\n", dir)
		}
	}
	if err != nil {
		line := install.WindowsSystemUninstallLine(exe, skills)
		if keepAccount {
			line += " -KeepAccount"
		}
		fmt.Fprintf(os.Stderr, "\ntakt: Takt is still on this machine: %v. To remove it, in PowerShell run as administrator, run:\n\n  %s\n\n", err, line)
		os.Exit(1)
	}
}

// removeEmptyTree removes dir when it holds nothing but empty folders,
// those included, and says whether it did. A file anywhere in it keeps
// it, and the folders on that file's path.
func removeEmptyTree(dir string) bool {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return false
	}
	var dirs []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			dirs = append(dirs, p)
		}
		return nil
	})
	for i := len(dirs) - 1; i >= 0; i-- { // deepest first: WalkDir lists a folder before what is in it
		_ = os.Remove(dirs[i]) // only an empty one goes
	}
	_, err := os.Stat(dir)
	return os.IsNotExist(err)
}

// installerCopy is the folder in localAppData where install.ps1 put its
// own copy of takt (takt\bin: it runs the wizard from there), "" when
// there is none, and whether exe, this takt, is that copy. The rest of
// takt in localAppData stays: a per-user install's state, or a cache on
// another disk that setup said it left there.
func installerCopy(exe, localAppData string) (bin string, running bool) {
	if localAppData == "" {
		return "", false
	}
	bin = filepath.Join(localAppData, "takt", "bin")
	if st, err := os.Stat(bin); err != nil || !st.IsDir() {
		return "", false
	}
	return bin, strings.HasPrefix(strings.ToLower(filepath.Clean(exe)), strings.ToLower(bin)+string(filepath.Separator))
}

// moveToUser is sudo takt setup --user on a Mac set up for the whole
// machine: it moves the system install back to the person's per-user one
// (macOS VMs run only from a login), keeping the worker's identity,
// settings and caches, then installs the person's LaunchAgents as them.
func moveToUser(noAgents bool, args []string) {
	if os.Geteuid() != 0 {
		fmt.Println("takt: moving this Mac's Takt from the whole machine back to you; that needs an administrator once (sudo)")
		asAdmin(append([]string{"setup"}, args...))
		fatal(sysinstall.ErrNeedAdmin)
	}
	person := sysinstall.InvokingUser()
	fmt.Printf("takt: moving this Mac's Takt from the whole machine back to %s (keeping its worker, settings and caches)\n", person)
	hadCoordinator, err := sysinstall.MoveToUser(person, func(s string) { fmt.Println("takt: " + s) })
	if err != nil {
		fmt.Fprintf(os.Stderr, "\ntakt: ERROR: this Mac stays set up for the whole machine: %v\n", err)
		os.Exit(1)
	}
	home, uid, _, err := sysinstall.LookupPerson(person)
	if err != nil {
		fatal(err)
	}
	prog := filepath.Join(home, ".local", "bin", "takt")
	sub := []string{"asuser", strconv.Itoa(uid), "sudo", "-u", person, "-H", prog, "system", "user-services"}
	if hadCoordinator {
		sub = append(sub, "--coordinator")
	}
	cmd := exec.Command("launchctl", sub...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		fatal(fmt.Errorf("installing %s's LaunchAgents: %v (as %s, run: takt system user-services)", person, err, person))
	}
	if !noAgents {
		teachAgentsAs(person, prog, os.Stdout)
	}
	fmt.Printf("takt: this Mac's Takt runs for %s now, from their login, with its worker's name, key, settings and caches; macOS VMs run again\n", person)
}
