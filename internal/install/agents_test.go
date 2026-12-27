package install

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeAgentCLI is a claude or codex that keeps its MCP servers as files:
// mcp get, add and remove, and a log of each call.
const fakeAgentCLI = `#!/bin/sh
PATH=/usr/bin:/bin
d="$FAKE_AGENTS/$(basename "$0")"; mkdir -p "$d"
echo "$*" >>"$d/log"
[ "$1" = mcp ] || exit 2
case $2 in
  get) [ -f "$d/$3" ] ;;
  add) for a in "$@"; do last=$a; done; n=$3; [ "$3" = --scope ] && n=$5; echo "$*" >"$d/$n" ;;
  remove) n=$3; [ "$3" = --scope ] && n=$5; rm "$d/$n" ;;
esac
`

func agentsHome(t *testing.T, bins ...string) (home, state string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake agent CLIs are shell scripts")
	}
	home, state = t.TempDir(), t.TempDir()
	binDir := filepath.Join(state, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, b := range bins {
		if err := os.WriteFile(filepath.Join(binDir, b), []byte(fakeAgentCLI), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("PATH", binDir) // only the fakes: never a real agent on this machine
	t.Setenv("FAKE_AGENTS", state)
	return home, state
}

func TestSetupAgentsAndRemoveThem(t *testing.T) {
	home, state := agentsHome(t, "claude", "codex")
	// Antigravity is here by its folder.
	if err := os.MkdirAll(filepath.Join(home, ".gemini", "antigravity-cli"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Cursor is here by its folder, with a server of the person's own.
	if err := os.MkdirAll(filepath.Join(home, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	mine := `{"mcpServers":{"mine":{"command":"mine"}},"other":1}`
	if err := os.WriteFile(filepath.Join(home, ".cursor", "mcp.json"), []byte(mine), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := SetupAgents(home, "/opt/takt")
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Summary(); !strings.Contains(got, "Claude Code (skill + MCP + hook)") || !strings.Contains(got, "Codex (skill + MCP + hook)") || !strings.Contains(got, "Cursor (skill + MCP)") || !strings.Contains(got, "Antigravity (skill)") {
		t.Fatalf("summary: %s (%v)", got, res.Notes)
	}
	for _, rel := range []string{".claude/skills/takt", ".codex/skills/takt", ".cursor/skills/takt", ".agents/skills/takt", ".gemini/config/skills/takt"} {
		if b, err := os.ReadFile(filepath.Join(home, rel, "SKILL.md")); err != nil || string(b) != SkillMarkdown() {
			t.Errorf("%s: %v", rel, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(state, "claude", "takt")); !strings.Contains(string(b), "add --scope user takt -- /opt/takt mcp") {
		t.Errorf("claude mcp add: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(state, "codex", "takt")); !strings.Contains(string(b), "add takt -- /opt/takt mcp") {
		t.Errorf("codex mcp add: %q", b)
	}
	var doc map[string]any
	b, _ := os.ReadFile(filepath.Join(home, ".cursor", "mcp.json"))
	_ = json.Unmarshal(b, &doc)
	servers, _ := doc["mcpServers"].(map[string]any)
	if servers["mine"] == nil || servers["takt"] == nil || doc["other"] == nil {
		t.Errorf("cursor mcp.json: %s", b)
	}

	for _, rel := range []string{".claude/settings.json", ".codex/hooks.json"} {
		matcher := "Bash"
		if strings.HasPrefix(rel, ".claude/") {
			matcher += "|Write"
		}
		if got := preToolCommands(t, filepath.Join(home, rel)); len(got) != 1 || got[0] != matcher+": /opt/takt hook pre-tool" {
			t.Errorf("%s: %q", rel, got)
		}
	}

	// Again: the same, and no second add.
	if _, err := SetupAgents(home, "/opt/takt"); err != nil {
		t.Fatal(err)
	}
	if got := preToolCommands(t, filepath.Join(home, ".claude", "settings.json")); len(got) != 1 {
		t.Errorf("hook added twice: %q", got)
	}
	if log, _ := os.ReadFile(filepath.Join(state, "claude", "log")); strings.Count(string(log), "mcp add") != 1 {
		t.Errorf("claude was asked to add twice:\n%s", log)
	}

	// An update with another skill: refreshed.
	stale := filepath.Join(home, ".claude", "skills", "takt", "SKILL.md")
	_ = os.WriteFile(stale, []byte(oldTaktSkill), 0o644)
	if n := RefreshSkills(home); n != 1 {
		t.Errorf("refreshed %d", n)
	}

	removed, notes := RemoveAgents(home)
	if len(notes) != 0 {
		t.Errorf("notes: %v", notes)
	}
	for _, a := range []string{"claude", "codex"} {
		if _, err := os.Stat(filepath.Join(state, a, "takt")); err == nil {
			t.Errorf("%s keeps Takt's MCP server", a)
		}
	}
	b, _ = os.ReadFile(filepath.Join(home, ".cursor", "mcp.json"))
	if strings.Contains(string(b), "takt") || !strings.Contains(string(b), "mine") {
		t.Errorf("cursor after removal: %s", b)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills")); err == nil {
		t.Errorf("the skill stays (removed %v)", removed)
	}
	for _, rel := range []string{".claude/settings.json", ".codex/hooks.json"} {
		if got := preToolCommands(t, filepath.Join(home, rel)); len(got) != 0 {
			t.Errorf("%s keeps the hook: %q", rel, got)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".cursor")); err != nil {
		t.Error("removal took the agent's own folder")
	}
}

func TestAgentPathSurvivesHomebrewUpgrade(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Homebrew links")
	}
	// A keg holds the bare program, or on a Mac its app bundle.
	for _, program := range []string{"bin/takt", "libexec/takt.app/Contents/MacOS/takt"} {
		t.Run(program, func(t *testing.T) { testAgentPathSurvivesUpgrade(t, program) })
	}
}

func testAgentPathSurvivesUpgrade(t *testing.T, program string) {
	prefix, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(prefix, "bin/takt")
	if err := os.Mkdir(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	keg := func(version string) string {
		exe := filepath.Join(prefix, "Cellar/takt", version, program)
		write(t, exe, version)
		if err := os.Symlink("../Cellar/takt/"+version+"/"+program, link); err != nil {
			t.Fatal(err)
		}
		return exe
	}
	old := keg("1.0")
	saved := AgentPath(old)
	if saved != link || AgentPath(link) != link {
		t.Fatalf("agent command %q, want %q", saved, link)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	keg("2.0")
	if got := AgentPath(old); got != old {
		t.Fatalf("picked another version: %s", got)
	}
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(saved); err != nil || string(b) != "2.0" {
		t.Fatalf("saved command after cleanup: %s, %v", b, err)
	}
	// Keep a caller's stable symlink outside of Homebrew, too.
	other := filepath.Join(prefix, "releases/1.0/takt")
	write(t, other, "")
	custom := filepath.Join(prefix, "custom")
	if err := os.Symlink(other, custom); err != nil {
		t.Fatal(err)
	}
	if got := AgentPath(custom); got != custom {
		t.Fatalf("expanded explicit symlink to %s", got)
	}
}

func TestInstallRepairsMissingCellarMCP(t *testing.T) {
	home, state := agentsHome(t, "claude", "codex")
	old := filepath.Join(home, "Cellar/takt/1.0/bin/takt")
	current := filepath.Join(home, "bin/takt")
	write(t, old, "")
	write(t, current, "")
	cursor := filepath.Join(home, ".cursor/mcp.json")
	write(t, cursor, `{"mcpServers":{}}`)
	if _, err := InstallAgents(home, old, AgentInstall{NoHook: true}); err != nil {
		t.Fatal(err)
	}
	// The fake CLIs keep their state separately. Supply their user configs for status.
	write(t, filepath.Join(home, ".claude.json"), `{"mcpServers":{"takt":{"type":"stdio","command":"`+old+`","args":["mcp"],"env":{}}}}`)
	write(t, filepath.Join(home, ".codex/config.toml"), "[mcp_servers.takt]\ncommand = '"+old+"'\nargs = ['mcp']\n")
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	report := CheckAgents(home, "")
	for _, a := range report.Agents {
		for _, item := range a.Items {
			if item.Kind == "mcp" && item.State != StateOutdated {
				t.Errorf("%s: %+v", a.Name, item)
			}
		}
	}
	if _, err := InstallAgents(home, current, AgentInstall{NoHook: true}); err != nil {
		t.Fatal(err)
	}
	for _, cli := range []string{"claude", "codex"} {
		b, err := os.ReadFile(filepath.Join(state, cli, "takt"))
		if err != nil || !strings.Contains(string(b), "-- "+current+" mcp") {
			t.Errorf("%s: %s, %v", cli, b, err)
		}
	}
	if server, err := jsonMCPServer(cursor); err != nil || server["command"] != current {
		t.Errorf("cursor: %v, %v", server, err)
	}
}

// An update replaces the Takt a machine runs. On Nix the old store path is
// gone after `nix flake update takt`, so running takt skill install again
// repoints the server Takt recorded, and leaves anyone else's alone.
func TestInstallRepointsMissingMCPCommand(t *testing.T) {
	for _, tc := range []struct {
		name   string
		args   string
		record bool
		state  string
	}{
		{"recorded by Takt", `["mcp"]`, true, StateOutdated},
		{"edited by the person", `["mcp","--verbose"]`, true, StateBroken},
		{"not Takt's", `["mcp"]`, false, StateBroken},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, _ := agentsHome(t)
			dead := filepath.Join(home, "nix/store/abc-takt-0.3.0/bin/takt")
			file := filepath.Join(home, ".cursor/mcp.json")
			write(t, file, `{"mcpServers":{"takt":{"command":"`+dead+`","args":`+tc.args+`}}}`)
			if tc.record {
				if err := saveAgentRecord(home, agentRecord{MCP: []string{"cursor"}, Takt: dead}); err != nil {
					t.Fatalf("record: %v", err)
				}
			}
			for _, a := range CheckAgents(home, "").Agents {
				for _, item := range a.Items {
					if item.Kind == "mcp" && item.State != tc.state {
						t.Errorf("%s before install: %+v", a.Name, item)
					}
				}
			}
			current := filepath.Join(home, "nix/store/def-takt-0.4.0/bin/takt")
			write(t, current, "")
			if _, err := InstallAgents(home, current, AgentInstall{NoHook: true}); err != nil {
				t.Fatal(err)
			}
			want := dead
			if tc.state == StateOutdated {
				want = current
			}
			if server, err := jsonMCPServer(file); err != nil || server["command"] != want {
				t.Errorf("command %v, want %s (%v)", server["command"], want, err)
			}
		})
	}
}

func TestInstallLeavesCustomCellarMCP(t *testing.T) {
	home, _ := agentsHome(t)
	file := filepath.Join(home, ".cursor/mcp.json")
	old := filepath.Join(home, "Cellar/takt/1.0/bin/takt")
	config := `{"mcpServers":{"takt":{"command":"` + old + `","args":["mcp"]}}}`
	for _, tc := range []struct {
		name, body string
		owned      bool
	}{
		{"not installed by Takt", config, false},
		{"custom args", strings.Replace(config, `["mcp"]`, `["mcp","--custom"]`, 1), true},
		{"custom env", strings.Replace(config, `"args"`, `"env":{"FOO":"bar"},"args"`, 1), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write(t, file, tc.body)
			if tc.owned {
				if err := saveAgentRecord(home, agentRecord{MCP: []string{"cursor"}, Takt: old}); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := InstallAgents(home, "/opt/bin/takt", AgentInstall{}); err != nil {
				t.Fatal(err)
			}
			if b, err := os.ReadFile(file); err != nil || string(b) != tc.body {
				t.Errorf("custom entry changed: %s, %v", b, err)
			}
			report := CheckAgents(home, "")
			if report.OK || !strings.Contains(report.Format(home), "update the MCP command") || strings.Contains(report.Format(home), "Run takt skill install") {
				t.Errorf("expected a manual fix for the missing executable:\n%s", report.Format(home))
			}
		})
	}
}

func TestInstallMCPInSelectedProfile(t *testing.T) {
	home, state := agentsHome(t, "claude", "codex")
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "work-claude"))
	t.Setenv("CODEX_HOME", filepath.Join(home, "work-codex"))
	write(t, filepath.Join(home, ".claude.json"), `{"mcpServers":{"takt":{"command":"takt","args":["mcp"]}}}`)
	write(t, filepath.Join(home, ".codex/config.toml"), "[mcp_servers.takt]\ncommand = 'takt'\nargs = ['mcp']\n")
	for range 2 {
		if _, err := InstallAgents(home, "/opt/bin/takt", AgentInstall{NoHook: true}); err != nil {
			t.Fatal(err)
		}
	}
	for _, cli := range []string{"claude", "codex"} {
		log, err := os.ReadFile(filepath.Join(state, cli, "log"))
		if err != nil || strings.Count(string(log), "mcp get takt") != 2 || strings.Count(string(log), "mcp add") != 1 || strings.Contains(string(log), "remove") {
			t.Errorf("%s: %s, %v", cli, log, err)
		}
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	RemoveAgents(home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "work-claude"))
	t.Setenv("CODEX_HOME", filepath.Join(home, "work-codex"))
	for _, cli := range []string{"claude", "codex"} {
		if !fileExists(filepath.Join(state, cli, "takt")) {
			t.Errorf("default profile removed %s from another profile", cli)
		}
	}
	RemoveAgents(home)
	for _, cli := range []string{"claude", "codex"} {
		if fileExists(filepath.Join(state, cli, "takt")) {
			t.Errorf("did not remove %s from the selected profile", cli)
		}
	}
}

func TestMCPRepairMatchesRecordedCommand(t *testing.T) {
	home, _ := agentsHome(t)
	file := filepath.Join(home, ".cursor/mcp.json")
	old := filepath.Join(home, "Cellar/takt/1.0/bin/takt")
	mine := filepath.Join(home, "Cellar/takt/2.0/bin/takt")
	write(t, file, `{"mcpServers":{"takt":{"command":"`+mine+`","args":["mcp"]}}}`)
	if err := saveAgentRecord(home, agentRecord{MCP: []string{"cursor"}, Takt: old}); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallAgents(home, "/opt/bin/takt", AgentInstall{}); err != nil {
		t.Fatal(err)
	}
	if server, err := jsonMCPServer(file); err != nil || server["command"] != mine {
		t.Errorf("replaced a different command: %v, %v", server, err)
	}
}

func TestInstallCursorThroughDanglingSymlink(t *testing.T) {
	home, _ := agentsHome(t)
	link := filepath.Join(home, ".cursor", "mcp.json")
	target := filepath.Join(home, "dotfiles", "cursor.json")
	for _, dir := range []string{filepath.Dir(link), filepath.Dir(target)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("../dotfiles/cursor.json", link); err != nil {
		t.Fatal(err)
	}
	takt := fakeTakt(t, home)
	for range 2 {
		res, err := InstallAgents(home, takt, AgentInstall{})
		if err != nil || len(res.Notes) != 0 {
			t.Fatalf("install: %v, %v", res.Notes, err)
		}
		if got, err := os.Readlink(link); err != nil || got != "../dotfiles/cursor.json" {
			t.Fatalf("config link changed: %q, %v", got, err)
		}
		if server, err := jsonMCPServer(target); err != nil || server["command"] != takt {
			t.Fatalf("MCP target: %v, %v", server, err)
		}
	}
}

func TestEditMCPJSONPreservesConcurrentSave(t *testing.T) {
	file := filepath.Join(t.TempDir(), "mcp.json")
	write(t, file, `{"mcpServers":{}}`)
	newer := `{"mcpServers":{"mine":{"command":"other"}}}`
	changed, err := editMCPJSON(file, func(servers map[string]any) bool {
		write(t, file, newer)
		servers["takt"] = map[string]any{"command": "takt"}
		return true
	})
	if changed || err == nil {
		t.Errorf("did not report concurrent edit: %v, %v", changed, err)
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != newer {
		t.Errorf("lost concurrent edit: %s, %v", b, err)
	}
}

func TestEditMCPJSONRejectsChangedParent(t *testing.T) {
	home, _ := agentsHome(t)
	link := filepath.Join(home, ".cursor")
	for _, dir := range []string{"old", "new"} {
		write(t, filepath.Join(home, dir, "mcp.json"), "{}")
	}
	if err := os.Symlink("old", link); err != nil {
		t.Fatal(err)
	}
	changed, err := editMCPJSON(filepath.Join(link, "mcp.json"), func(servers map[string]any) bool {
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("new", link); err != nil {
			t.Fatal(err)
		}
		servers["takt"] = map[string]any{"command": "takt"}
		return true
	})
	if changed || err == nil {
		t.Fatalf("accepted a changed directory: %v, %v", changed, err)
	}
	for _, dir := range []string{"old", "new"} {
		if b, err := os.ReadFile(filepath.Join(home, dir, "mcp.json")); err != nil || string(b) != "{}" {
			t.Errorf("%s: %s, %v", dir, b, err)
		}
	}
}

func TestRemoveAgentsRetriesFailedMCP(t *testing.T) {
	home, state := agentsHome(t, "codex")
	config := filepath.Join(home, ".cursor", "mcp.json")
	write(t, config, "{}")
	takt := fakeTakt(t, home)
	if _, err := InstallAgents(home, takt, AgentInstall{NoHook: true}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	write(t, config, "{")
	cli := filepath.Join(state, "bin", "codex")
	write(t, cli, "#!/bin/sh\nexit 1\n")
	if _, notes := RemoveAgents(home); len(notes) != 2 {
		t.Fatalf("expected both removals to fail: %v", notes)
	}
	rec := loadAgentRecord(home)
	if len(rec.MCP) != 2 || rec.MCPCommands["codex"] != takt || rec.MCPCommands["cursor"] != takt {
		t.Fatalf("lost receipts: %+v", rec)
	}
	// The user might have replaced a registration before the retry.
	write(t, cli, fakeAgentCLI)
	mine := `{"mcpServers":{"takt":{"command":"mine","args":["mcp"]}}}`
	write(t, config, mine)
	codex := filepath.Join(home, ".codex", "config.toml")
	write(t, codex, "[mcp_servers.takt]\ncommand = 'mine'\nargs = ['mcp']\n")
	RemoveAgents(home)
	if got, err := os.ReadFile(config); err != nil || string(got) != mine || !fileExists(filepath.Join(state, "codex", "takt")) {
		t.Fatalf("removed a replacement: %s, %v", got, err)
	}
	write(t, config, string(b))
	write(t, codex, "[mcp_servers.takt]\ncommand = '"+takt+"'\nargs = ['mcp']\n")
	if _, notes := RemoveAgents(home); len(notes) != 0 {
		t.Fatalf("retry: %v", notes)
	}
	if server, err := jsonMCPServer(config); err != nil || server != nil || fileExists(filepath.Join(state, "codex", "takt")) || fileExists(agentRecordPath(home)) {
		t.Errorf("removal incomplete: %v, %v", server, err)
	}
}

// An install from before the session hook has only the pre-tool hook: an
// update adds the session hook, running the same takt.
func TestRefreshAddsTheSessionHook(t *testing.T) {
	home, _ := agentsHome(t)
	takt := filepath.Join(t.TempDir(), "takt")
	_ = os.WriteFile(takt, nil, 0o755)
	settings := filepath.Join(home, ".claude", "settings.json")
	old := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"` + takt + ` hook pre-tool"}]}]}}`
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(settings, []byte(old), 0o644)
	RefreshSkills(home)
	if got := sessionCommands(t, settings); len(got) != 1 || got[0] != ": "+takt+" hook session-start" {
		t.Fatalf("session hooks: %q", got)
	}
	if got := preToolCommands(t, settings); len(got) != 1 || got[0] != "Bash|Write: "+takt+" hook pre-tool" {
		t.Fatalf("pre-tool hooks: %q", got)
	}
	// No Takt hook at all: an update adds none.
	other := filepath.Join(home, ".codex", "hooks.json")
	_ = os.MkdirAll(filepath.Dir(other), 0o755)
	_ = os.WriteFile(other, []byte(`{"hooks":{}}`), 0o644)
	RefreshSkills(home)
	if b, _ := os.ReadFile(other); string(b) != `{"hooks":{}}` {
		t.Fatalf("added hooks no one asked for: %s", b)
	}
}

// An install that moved, such as /usr/local/bin/takt replaced by a
// package's /usr/bin/takt, leaves hooks naming a takt that is gone: an
// update points them at the takt running now, and leaves a bare takt alone.
func TestRefreshRepointsHooksWhoseTaktIsGone(t *testing.T) {
	home, _ := agentsHome(t)
	now := filepath.Join(t.TempDir(), "takt")
	_ = os.WriteFile(now, nil, 0o755)
	was := runningTakt
	runningTakt = func() string { return now }
	t.Cleanup(func() { runningTakt = was })
	gone := filepath.Join(t.TempDir(), "gone", "takt")
	settings := filepath.Join(home, ".claude", "settings.json")
	_ = os.MkdirAll(filepath.Dir(settings), 0o755)
	_ = os.WriteFile(settings, []byte(`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"`+gone+` hook pre-tool"}]}],"SessionStart":[{"hooks":[{"type":"command","command":"`+gone+` hook session-start"}]}]}}`), 0o644)
	RefreshSkills(home)
	if got := preToolCommands(t, settings); len(got) != 1 || got[0] != "Bash|Write: "+now+" hook pre-tool" {
		t.Fatalf("pre-tool hooks: %q", got)
	}
	if got := sessionCommands(t, settings); len(got) != 1 || got[0] != ": "+now+" hook session-start" {
		t.Fatalf("session hooks: %q", got)
	}
	bare := filepath.Join(home, ".codex", "hooks.json")
	_ = os.MkdirAll(filepath.Dir(bare), 0o755)
	_ = os.WriteFile(bare, []byte(`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"takt hook pre-tool"}]}],"SessionStart":[{"hooks":[{"type":"command","command":"takt hook session-start"}]}]}}`), 0o644)
	before, _ := os.ReadFile(bare)
	RefreshSkills(home)
	if after, _ := os.ReadFile(bare); string(after) != string(before) {
		t.Fatalf("changed a bare takt's hooks: %s", after)
	}
}

// A takt server the person registered is theirs: Takt neither adds a
// second nor removes it.
func TestSetupAgentsLeavesThePersonsServer(t *testing.T) {
	home, state := agentsHome(t, "claude")
	if err := os.MkdirAll(filepath.Join(state, "claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(state, "claude", "takt"), []byte("theirs"), 0o644)
	if _, err := SetupAgents(home, "/opt/takt"); err != nil {
		t.Fatal(err)
	}
	RemoveAgents(home)
	if b, _ := os.ReadFile(filepath.Join(state, "claude", "takt")); string(b) != "theirs" {
		t.Errorf("the person's server: %q", b)
	}
}

// No agent here: nothing written.
func TestSetupAgentsFindsNone(t *testing.T) {
	home, _ := agentsHome(t)
	res, err := SetupAgents(home, "/opt/takt")
	if err != nil || len(res.Skill) != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude")); err == nil {
		t.Error("made a .claude for an agent that isn't here")
	}
}

func TestProfileFilesAreIndependent(t *testing.T) {
	home, _ := agentsHome(t, "claude", "codex")
	for _, name := range []string{"work", "personal"} {
		dir := filepath.Join(home, name)
		t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(dir, "claude"))
		t.Setenv("CODEX_HOME", filepath.Join(dir, "codex"))
		if _, err := InstallAgents(home, "takt", AgentInstall{Agents: []string{"claude", "codex"}, NoMCP: true}); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(dir, "claude", ".claude.json"), `{"mcpServers":{"takt":{"command":"takt","args":["mcp"]}}}`)
		write(t, filepath.Join(dir, "codex", "config.toml"), "[mcp_servers.takt]\ncommand = 'takt'\nargs = ['mcp']\n")
		for _, a := range CheckAgents(home, "").Agents[:2] {
			if !a.Found || a.Items[1].State != StateRegistered {
				t.Fatal(a)
			}
			for _, it := range a.Items {
				if !strings.HasPrefix(it.Path, dir+string(filepath.Separator)) || !fileExists(it.Path) {
					t.Fatal(it)
				}
			}
		}
	}
	RemoveAgents(home)
	for _, agent := range []string{"claude", "codex"} {
		for _, name := range []string{"work", "personal"} {
			if fileExists(filepath.Join(home, name, agent, "skills/takt/SKILL.md")) != (name == "work") {
				t.Fatal(name, agent)
			}
		}
	}
}

func TestRemoveAlreadyAbsentMCP(t *testing.T) {
	home, state := agentsHome(t, "claude")
	write(t, filepath.Join(home, ".claude.json"), "{}")
	if err := saveAgentRecord(home, agentRecord{MCP: []string{"claude"}, Takt: "takt"}); err != nil {
		t.Fatal(err)
	}
	if _, notes := RemoveAgents(home); len(notes) != 0 || len(loadAgentRecord(home).MCP) != 0 || fileExists(filepath.Join(state, "claude", "log")) {
		t.Fatal(notes)
	}
}

func TestAgentRecordReplacedWithoutTruncation(t *testing.T) {
	home, _ := agentsHome(t)
	if err := saveAgentRecord(home, agentRecord{Takt: "old"}); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(home, "old-receipt")
	if err := os.Link(agentRecordPath(home), old); err != nil {
		t.Skip(err)
	}
	if err := saveAgentRecord(home, agentRecord{Takt: "new"}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(old); err != nil || !strings.Contains(string(b), "old") || loadAgentRecord(home).Takt != "new" {
		t.Fatal(string(b), err)
	}
}
