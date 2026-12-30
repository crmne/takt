package main

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"takt.now/takt/internal/coord"
	"takt.now/takt/internal/hook"
	"takt.now/takt/internal/install"
	"takt.now/takt/internal/model"
	"takt.now/takt/internal/protect"
)

// fromHookLine is the first line of a job Takt's agent hook moved out of
// the agent's session, so the agent knows what happened to the command it
// typed.
func fromHookLine(id string) string {
	return fmt.Sprintf("takt: ran this as Takt job %s (the Takt hook moved it out of your session; `takt logs %s` has the full log)", id, id)
}

// takt hook pre-tool: the coding agents' PreToolUse hook on their shell
// tool. It reads the event on stdin and moves a command that starts heavy
// work in the session into a Takt job (or denies it, with the takt run
// line to use instead). It always exits 0, so a hook that goes wrong
// never stops the agent.
func runHook(args []string) {
	if len(args) == 1 && args[0] == "pre-tool" {
		// A session that sees no fleet (a sandbox with its own HOME, a
		// machine not joined yet) runs its commands as typed: moved into
		// takt run, they would only be refused.
		if coord.SeesNoFleet(os.Getenv("TAKT_STATE_DIR")) {
			return
		}
		hook.PreTool(os.Stdin, os.Stdout, os.Getenv)
		return
	}
	if len(args) == 1 && args[0] == "herdr-resume" {
		name, pid := agentAncestor()
		hook.HerdrEvent(os.Stdin, os.Getenv, name, pid)
		fmt.Println("{}")
		return
	}
	if len(args) == 1 && args[0] == "session-start" {
		var session hookSession
		hook.SessionStart(os.Stdin, os.Stdout, os.Getenv, hook.Session{Protect: session.protect, Fleet: fleetReadiness, Agent: session.agent, Sweep: sweepScratch})
		// A job's home is not the person's, and a hook stays quiet.
		if home, err := os.UserHomeDir(); err == nil && os.Getenv("TAKT_JOB_ID") == "" {
			_ = install.RefreshHome(home)
		}
		return
	}
	if len(args) >= 1 && args[0] == "check" {
		fs := newFlags("hook check")
		asJSON := defineJSONFlag(fs)
		parseFlags("hook check", fs, args[1:])
		noArgs("hook check", fs.Args())
		runHookCheck(*asJSON)
		return
	}
	// Exit 0 even here: an agent treats a hook that exits 2 as a block,
	// and a hook must never stop the agent.
	fmt.Fprintln(os.Stderr, "takt hook: say which: takt hook check, or takt hook pre-tool or session-start (Claude Code, Codex and Hermes run these themselves). Run takt help hook for more.")
}

// Keep the identity found during protection for scratch cleanup. The same
// PID must represent the session even on systems without /proc.
type hookSession struct{ result protect.Result }

func (s *hookSession) agent() (string, int) {
	if runtime.GOOS == "linux" {
		return agentAncestor()
	}
	name := strings.TrimSuffix(strings.ToLower(s.result.AgentName), ".exe")
	return name, s.result.AgentPID
}

func (s *hookSession) protect() (protected, supported bool, note string) {
	if runtime.GOOS == "linux" && !protect.HasSystemdUser() {
		return false, false, ""
	}
	if runtime.GOOS == "linux" {
		if _, pid := agentAncestor(); pid > 1 && externallyManaged(pid) {
			return false, false, "the agent already has its own systemd scope, so Takt left it there"
		}
	}
	res, err := protect.ProtectSelf(os.Getppid())
	s.result = res
	if err != nil {
		return false, true, err.Error()
	}
	if res.Protected && runtime.GOOS == "linux" {
		return true, true, ""
	}
	return res.Protected, true, res.Message
}

// fleetReadiness counts the fleet's machines that are ready for jobs, and
// those asleep, which Takt wakes when work needs them. It waits at most
// a few seconds: the hook runs before the session starts.
func fleetReadiness() (hook.Fleet, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	st, err := coord.NewClient(os.Getenv("TAKT_STATE_DIR")).Status(ctx)
	if err != nil {
		return hook.Fleet{}, err
	}
	f := hook.Fleet{Total: len(st.Machines)}
	for _, m := range st.Machines {
		switch m.State {
		case model.StateReady:
			f.Ready++
		case model.StateAsleep:
			f.Asleep++
		}
	}
	return f, nil
}

// takt hook check says, for each agent here that runs hooks, whether
// Takt's hooks are in place and whether the agent runs them (Codex runs it only
// once the person trusts it); it exits 1 when one won't.
func runHookCheck(asJSON bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		fatal(err)
	}
	lines, ok := install.HookCheck(home)
	if asJSON {
		if lines == nil {
			lines = []string{}
		}
		printJSON(struct {
			OK     bool     `json:"ok"`
			Agents []string `json:"agents"`
		}{ok, lines})
		if !ok {
			os.Exit(exitFailed)
		}
		return
	}
	if len(lines) == 0 {
		fmt.Println("takt: no agent here runs hooks (Claude Code, Codex and Hermes do)")
	}
	for _, l := range lines {
		fmt.Println("takt: " + l)
	}
	if !ok {
		os.Exit(1)
	}
}

// A dedicated scope begins at the agent. Ordinary terminals share their
// scope with the shell, so their agents still get individual protection.
func externallyManaged(pid int) bool {
	read := func(p int) string {
		data, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", p))
		return strings.TrimSpace(string(data))
	}
	return dedicatedScope(read(pid), read(parentPID(pid)))
}

func dedicatedScope(agent, parent string) bool {
	path, unified := strings.CutPrefix(agent, "0::")
	if !unified || parent == "" || agent == parent || strings.Contains(path, "/takt-agents.slice/") {
		return false
	}
	name := path[strings.LastIndex(path, "/")+1:]
	return strings.HasSuffix(name, ".scope") && !strings.HasPrefix(name, "session-")
}
