package main

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"

	"takt.now/takt/internal/accounts"
	"takt.now/takt/internal/agentcli"
	"takt.now/takt/internal/hook"
	"takt.now/takt/internal/install"
	"takt.now/takt/internal/protect"
)

func runProtect(args []string) {
	if len(args) > 0 && args[0] == "--watch-session" {
		protect.WatchSession(args[1:])
		return
	}
	fs := newFlags("protect")
	self := defineProtectFlags(fs)
	parseFlags("protect", fs, args)
	noArgs("protect", fs.Args())
	if !*self {
		fatal(usageErr("protect", "say which session: --self"))
	}
	res, err := protect.ProtectSelf(os.Getppid())
	if err != nil {
		fatal(err)
	}
	fmt.Println(res.Message)
}

func runAgent(args []string) {
	fs := newFlags("agent")
	o := defineAgentFlags(fs)
	parseFlags("agent", fs, args)
	name, memHigh, memMax := o.name, o.memHigh, o.memMax

	cmdArgs := fs.Args()
	if len(cmdArgs) == 0 {
		fatal(usageErr("agent", "give the agent's command after --"))
	}
	if *o.resumeAccount != "" && (*o.herdr || *o.account != "") {
		fatal(usageErr("agent", "use --resume-account without --account or --herdr"))
	}
	if *o.herdr {
		if err := startHerdrAgent(o, cmdArgs); err != nil {
			fatal(err)
		}
		return
	}
	// Link sibling MCP and CLI processes, including on systems without /proc.
	id := rand.Text()
	os.Setenv("TAKT_AGENT_SESSION", id)
	install.UnwrapAgent(userHome(), cmdArgs)
	identity := agentName(*name, cmdArgs[0])
	var typed []string // in a terminal, the command before Takt's own flags
	if stdinIsTerminal() && stdoutIsTerminal() {
		typed = slices.Clone(cmdArgs)
		if os.Getenv("TAKT_CODEX_DAEMON") != "shared" {
			cmdArgs = interactiveArgs(cmdArgs)
		}
		if runtime.GOOS == "linux" && os.Getenv("HC_TERMINAL_ID") != "" && os.Getenv("TAKT_HERDR_RESUME") != "off" {
			install.RefreshLaunchers(userHome())
			install.RefreshHerdrReports(userHome())
			cmdArgs = herdrArgs(cmdArgs)
		}
		cmdArgs = accounts.ApplyPermissions(cmdArgs)
	}
	account, err := accounts.ApplyLaunchProfile(cmdArgs, *o.account, *o.resumeAccount)
	if err != nil {
		fatal(err)
	}
	if len(cmdArgs) > 1 && cmdArgs[1] == "--no-daemon" {
		cmdArgs[0] = isolatedCodex(userHome(), cmdArgs[0])
	}
	os.Setenv("TAKT_HERDR_PROFILE", *o.account)
	os.Setenv("TAKT_HERDR_ORIGIN", account)
	os.Setenv("TAKT_AGENT_NAME", identity)
	if ok, err := startScratch(id, identity, account); err != nil {
		fmt.Fprintln(os.Stderr, "takt: could not prepare agent scratch:", err)
	} else if ok {
		sweepScratch()
	}
	if runtime.GOOS == "linux" { // the agent keeps this process's ID
		hook.HerdrLaunch(os.Getenv, typed, os.Getpid())
		hook.SaveHerdrToken(os.Getenv, agentName("", cmdArgs[0]), os.Getpid())
	}
	if err := protect.RunAgent(*name, *memHigh, *memMax, cmdArgs); err != nil {
		fatal(err)
	}
}

// A shared Antigravity server runs hooks outside the terminal tree.
// Keep default Herdr sessions in this terminal. Leave explicit flags alone.
func herdrArgs(argv []string) []string {
	a, ok := agentcli.Command(agentName("", argv[0]))
	if ok && a.ID == "agy" && !slices.Contains(argv, "--no-server") && (len(argv) == 1 || a.IsResume(argv[1:])) {
		return slices.Insert(slices.Clone(argv), 1, "--no-server")
	}
	return argv
}

// Shared app-server processes belong to a previous terminal and may carry
// its account and scratch directory. Leave noninteractive subcommands alone.
func interactiveArgs(argv []string) []string {
	if agentName("", argv[0]) != "codex" || slices.Contains(argv, "--no-daemon") {
		return argv
	}
	if len(argv) > 1 {
		switch argv[1] {
		case "exec", "e", "review", "login", "logout", "mcp", "mcp-server", "app-server", "exec-server", "remote-control", "completion", "debug", "sandbox", "features", "apply", "cloud", "help", "--help", "-h", "-V", "--version":
			return argv
		}
	}
	return slices.Insert(slices.Clone(argv), 1, "--no-daemon")
}

// startHerdrAgent starts exactly once. An attach failure must never launch a
// second copy of the user's agent, which could be editing the same files.
func startHerdrAgent(o *agentOptions, argv []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	args := []string{"run", "--bg", "--keep", "--json", "--", exe, "agent"}
	if o.account != nil && *o.account != "" {
		args = append(args, "--account", *o.account)
	}
	for _, opt := range []struct{ name, value string }{{"name", *o.name}, {"mem-high", *o.memHigh}, {"mem-max", *o.memMax}} {
		if opt.value != "" {
			args = append(args, "--"+opt.name+"="+opt.value)
		}
	}
	args = append(args, "--")
	if os.Getenv("TAKT_CODEX_DAEMON") != "shared" {
		argv = interactiveArgs(argv)
	}
	cmd := exec.Command("hc", append(args, argv...)...)
	cmd.Stderr = os.Stderr
	data, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("start Herdr Core terminal: %w", err)
	}
	var terminal struct{ Address string }
	if err := json.Unmarshal(data, &terminal); err != nil || terminal.Address == "" {
		return fmt.Errorf("Herdr Core returned no address, check hc ls before retrying")
	}
	if !stdinIsTerminal() || !stdoutIsTerminal() {
		fmt.Println(terminal.Address)
		return nil
	}
	fmt.Fprintln(os.Stderr, "Reconnect with hc attach "+terminal.Address)
	attach := exec.Command("hc", "attach", terminal.Address)
	attach.Stdin, attach.Stdout, attach.Stderr = os.Stdin, os.Stdout, os.Stderr
	return attach.Run()
}
