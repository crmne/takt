package install

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"takt.now/takt/extensions/herdr/desktop"
)

// Teaching this machine's coding agents to use Takt: every install path
// (the installer's wizard, takt join, takt setup, a join line) writes the
// skill this build carries for each agent it finds here, registers
// Takt's MCP server with those whose CLI or documented config file can
// take it, and adds the hook (takt hook pre-tool) to those that run hooks
// before a shell command. It records what it added, so an update
// refreshes the skill and uninstalling removes exactly that and nothing
// the person set up.

// codingAgent is an agent Takt knows: where it looks for skills, how to
// tell it is installed here, and how to register an MCP server with it.
type codingAgent struct {
	key, name string
	skill     string   // skill directory, relative to home
	dirs      []string // config directories that say it is installed
	bins      []string // or binaries on the PATH
	mcpCLI    string   // its CLI that adds MCP servers ("" for none)
	mcpAdd    func(takt string) []string
	mcpGet    []string
	mcpRemove []string
	mcpJSON   string // or its documented mcp.json, relative to home
	hooks     string // the settings file its pre-tool hooks live in, relative to home ("" for none)
}

var codingAgents = []codingAgent{
	{key: "claude", name: "Claude Code", skill: ".claude/skills/takt", dirs: []string{".claude"}, bins: []string{"claude"},
		mcpCLI: "claude", mcpAdd: func(t string) []string { return []string{"mcp", "add", "--scope", "user", "takt", "--", t, "mcp"} },
		mcpGet: []string{"mcp", "get", "takt"}, mcpRemove: []string{"mcp", "remove", "--scope", "user", "takt"},
		hooks: ".claude/settings.json"},
	{key: "codex", name: "Codex", skill: ".codex/skills/takt", dirs: []string{".codex"}, bins: []string{"codex"},
		mcpCLI: "codex", mcpAdd: func(t string) []string { return []string{"mcp", "add", "takt", "--", t, "mcp"} },
		mcpGet: []string{"mcp", "get", "takt"}, mcpRemove: []string{"mcp", "remove", "takt"},
		hooks: ".codex/hooks.json"}, // Codex runs it once the person trusts it (codextrust.go)
	{key: "cursor", name: "Cursor", skill: ".cursor/skills/takt", dirs: []string{".cursor"}, bins: []string{"cursor", "cursor-agent"},
		mcpJSON: ".cursor/mcp.json"},
	// Hermes runs them once the person approves them (hermes.go).
	{key: "hermes", name: "Hermes", skill: ".hermes/skills/takt", dirs: []string{".hermes"}, bins: []string{"hermes"},
		hooks: ".hermes/config.yaml"},
	// Antigravity's CLI (agy) reads skills from ~/.gemini/config/skills.
	{key: "antigravity", name: "Antigravity", skill: ".gemini/config/skills/takt", dirs: []string{".gemini/antigravity-cli"}, bins: []string{"agy", "antigravity"}},
	// The shared skills folder other agents read (Codex among them).
	{key: "agents", name: "agents reading ~/.agents", skill: ".agents/skills/takt", dirs: []string{".agents", ".codex"}, bins: []string{"codex"}},
}

// SkillTargets maps agent names to the directory where they discover skills.
var SkillTargets = func() map[string]string {
	m := map[string]string{}
	for _, a := range codingAgents {
		m[a.key] = a.skill
	}
	return m
}()

// The CLI, hooks, skill and status must agree on the active profile.
// An explicit installation for another user never follows our environment.
func agentPath(home, rel string) string {
	dir, rest, _ := strings.Cut(rel, "/")
	if samePath(home, mustHome()) {
		var custom string
		switch dir {
		case ".claude":
			custom = os.Getenv("CLAUDE_CONFIG_DIR")
		case ".codex":
			custom = os.Getenv("CODEX_HOME")
		}
		if custom != "" {
			if abs, err := filepath.Abs(custom); err == nil {
				return filepath.Join(abs, rest)
			}
		}
	}
	return filepath.Join(home, rel)
}

// agentRecord is what Takt added for the agents here.
type agentRecord struct {
	Skills      []string          `json:"skills,omitempty"`      // skill files written
	MCP         []string          `json:"mcp,omitempty"`         // agents whose MCP server Takt registered
	MCPCommands map[string]string `json:"mcpCommands,omitempty"` // command registered for each agent
	Hooks       []string          `json:"hooks,omitempty"`       // settings files Takt added its hook to
	Takt        string            `json:"takt,omitempty"`        // the takt they run
}

func agentRecordPath(home string) string {
	if dir, err := os.UserConfigDir(); err == nil && home == mustHome() {
		return filepath.Join(dir, "takt", "agents.json")
	}
	return filepath.Join(home, ".config", "takt", "agents.json")
}

func mustHome() string { h, _ := os.UserHomeDir(); return h }

func loadAgentRecord(home string) agentRecord {
	var r agentRecord
	if b, err := os.ReadFile(agentRecordPath(home)); err == nil {
		_ = json.Unmarshal(b, &r)
	}
	// Older receipts had one command. Keep it for agents not being
	// installed this time, even when another agent moves to a new path.
	if r.MCPCommands == nil {
		r.MCPCommands = make(map[string]string)
		for _, key := range r.MCP {
			r.MCPCommands[key] = r.Takt
		}
	}
	return r
}

func saveAgentRecord(home string, r agentRecord) error {
	p := agentRecordPath(home)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	// Failed removals rely on the previous receipt for retries, including
	// when the disk fills during a write.
	tmp, err := os.CreateTemp(filepath.Dir(p), ".agents-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	enc := json.NewEncoder(tmp)
	enc.SetIndent("", "  ")
	if err := errors.Join(enc.Encode(r), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

func (a codingAgent) installed(home string) bool {
	for _, d := range a.dirs {
		if fi, err := os.Stat(agentPath(home, d)); err == nil && fi.IsDir() {
			return true
		}
	}
	for _, b := range a.bins {
		if _, err := exec.LookPath(b); err == nil {
			return true
		}
	}
	return false
}

// AgentSetup is what SetupAgents or InstallAgents did: the agents that
// got the skill, and those that got Takt's MCP server and hooks too.
type AgentSetup struct {
	Skill []string // agent names
	MCP   []string
	Hook  []string
	Notes []string // what didn't work, and the command that does it

	SkillFiles []string // the skill files written
	HookFiles  []string // the settings files Takt's hooks are in
}

// Summary is one line for the installer's summary screen.
func (s AgentSetup) Summary() string {
	if len(s.Skill) == 0 {
		return "none found here (takt skill install adds the skill later)"
	}
	var parts []string
	for _, n := range s.Skill {
		got := []string{"skill"}
		if slices.Contains(s.MCP, n) {
			got = append(got, "MCP")
		}
		if slices.Contains(s.Hook, n) {
			got = append(got, "hook")
		}
		parts = append(parts, n+" ("+strings.Join(got, " + ")+")")
	}
	return strings.Join(parts, ", ")
}

// SetupAgents writes the skill for every coding agent installed under home,
// registers Takt's MCP server (takt mcp) with those that take one, and
// adds Takt's hooks to those that run hooks. It can run again: it rewrites
// the skill, leaves an MCP server named takt that is there already, and
// adds the hooks once.
func SetupAgents(home, takt string) (AgentSetup, error) {
	res, err := InstallAgents(home, takt, AgentInstall{})
	if panelErr := desktop.Ensure(home); panelErr != nil {
		res.Notes = append(res.Notes, "Herdr desktop: "+panelErr.Error())
	}
	if launchErr := InstallLaunchers(home, takt); launchErr != nil {
		res.Notes = append(res.Notes, "could not prepare automatic agent sessions: "+launchErr.Error())
	} else {
		res.Notes = append(res.Notes, "Agent protection and scratch enabled in new interactive shells, including Herdr TUI and Core.")
	}
	if cleanup := UnscheduleHerdr(home); cleanup != nil {
		res.Notes = append(res.Notes, cleanup.Error())
	}
	return res, err
}

// AgentInstall is what InstallAgents sets up, and for which agents.
type AgentInstall struct {
	// Agents are the keys of the agents to set up (as ChosenAgents gives
	// them). Empty: every agent installed here. A named agent gets the skill
	// even when it isn't found; its MCP server and hooks need it installed.
	Agents []string
	NoMCP  bool // leave the MCP server out
	NoHook bool // leave the hooks out
}

// InstallAgents writes the skill, registers Takt's MCP server and adds
// Takt's hooks for the agents opts names, and records what it added for
// RemoveAgents. A skill folder holding a skill that isn't Takt's stays as
// it is.
func InstallAgents(home, takt string, opts AgentInstall) (AgentSetup, error) {
	var out AgentSetup
	takt = AgentPath(takt)
	rec := loadAgentRecord(home)
	rec.Takt = takt
	for _, a := range codingAgents {
		installed := a.installed(home)
		if len(opts.Agents) == 0 && !installed || len(opts.Agents) > 0 && !slices.Contains(opts.Agents, a.key) {
			continue
		}
		dst := filepath.Join(agentPath(home, a.skill), "SKILL.md")
		if skillStatus(dst).State == StateForeign {
			out.Notes = append(out.Notes, dst+" holds a skill that isn't Takt's, so Takt left it; move it, then run takt skill install again")
		} else {
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return out, err
			}
			if err := os.WriteFile(dst, []byte(SkillMarkdown()), 0o644); err != nil {
				return out, err
			}
			if !slices.Contains(rec.Skills, dst) {
				rec.Skills = append(rec.Skills, dst)
			}
			out.Skill = append(out.Skill, a.name)
			out.SkillFiles = append(out.SkillFiles, dst)
		}
		if !installed {
			continue
		}
		if !opts.NoMCP {
			key := a.mcpKey(home)
			added, err := a.addMCP(home, takt)
			switch {
			case err != nil:
				out.Notes = append(out.Notes, a.name+": couldn't add Takt's MCP server ("+err.Error()+")")
			case added || slices.Contains(rec.MCP, key):
				out.MCP = append(out.MCP, a.name)
				if added {
					rec.MCPCommands[key] = takt
					if !slices.Contains(rec.MCP, key) {
						rec.MCP = append(rec.MCP, key)
					}
				}
			}
		}
		if a.hooks != "" && !opts.NoHook {
			if note, err := addAgentHook(home, takt, a, &rec); err != nil {
				out.Notes = append(out.Notes, a.name+": couldn't add Takt's hooks ("+err.Error()+")")
			} else {
				out.Hook = append(out.Hook, a.name)
				out.HookFiles = append(out.HookFiles, agentPath(home, a.hooks))
				if note != "" {
					out.Notes = append(out.Notes, note)
				}
			}
		}
	}
	return out, saveAgentRecord(home, rec)
}

// addAgentHook adds Takt's hook to a's settings and records the file. note
// is what the person still has to do for the agent to run it ("" for
// nothing): Codex and Hermes run it only once they trust it.
func addAgentHook(home, takt string, a codingAgent, rec *agentRecord) (note string, err error) {
	return addHookAt(agentPath(home, a.hooks), takt, a, rec)
}

func addHookAt(p, takt string, a codingAgent, rec *agentRecord) (note string, err error) {
	changed, err := AddHook(p, takt)
	if err != nil {
		return "", err
	}
	if !slices.Contains(rec.Hooks, p) {
		rec.Hooks = append(rec.Hooks, p)
	}
	switch a.key {
	case "codex":
		note = codexTrustNote(p, changed)
	case "hermes":
		if !hermesTrusted(p) {
			note = "Hermes runs Takt's hooks once you approve them: " + HermesTrustHow
		}
	}
	return note, nil
}

// InstallHooks adds Takt's hook for the named agents (keys, as InstallSkill
// takes them) that are installed under home and run hooks, and records it
// for uninstall. It returns the files it added the hook to.
func InstallHooks(home, takt string, agents []string) (written, notes []string) {
	takt = AgentPath(takt)
	rec := loadAgentRecord(home)
	for _, a := range codingAgents {
		if a.hooks == "" || !slices.Contains(agents, a.key) || !a.installed(home) {
			continue
		}
		paths, err := a.profileHooks(home)
		if err != nil {
			notes = append(notes, a.name+": "+err.Error())
		}
		install := func(name, p string) {
			note, err := addHookAt(p, takt, a, &rec)
			if err != nil {
				notes = append(notes, name+": couldn't add Takt's hooks ("+err.Error()+")")
				return
			}
			written = append(written, p)
			if note != "" {
				if name != a.name {
					note = name + ": " + strings.TrimPrefix(note, a.name+": ")
				}
				notes = append(notes, note)
			}
		}
		install(a.name, agentPath(home, a.hooks))
		for _, p := range paths {
			install(a.name+" ("+p.id+")", p.path)
		}
	}
	if len(written) > 0 {
		if err := saveAgentRecord(home, rec); err != nil {
			notes = append(notes, err.Error())
		}
	}
	return written, notes
}

// addMCP leaves existing servers alone except for Takt's own registrations
// still pointing at an executable an update removed.
func (a codingAgent) addMCP(home, takt string) (added bool, err error) {
	switch {
	case a.mcpCLI != "":
		if _, err := exec.LookPath(a.mcpCLI); err != nil {
			return false, nil
		}
		// The CLI honors CODEX_HOME and CLAUDE_CONFIG_DIR. Only inspect
		// the default file when it actually belongs to the selected profile.
		var server map[string]any
		if samePath(home, mustHome()) {
			_, server, err = a.mcpEntry(home)
			if err != nil {
				return false, err
			}
		}
		var old string
		if server != nil {
			old = a.staleMCP(home, server)
			if old == "" {
				return false, nil
			}
			// The CLI can only remove by name. Recheck the entry just
			// before removal in case the user has edited it.
			_, current, err := a.mcpEntry(home)
			if err != nil {
				return false, err
			}
			if !reflect.DeepEqual(current, server) {
				return false, errors.New("MCP configuration changed during install; try again")
			}
			if err := runAgentCLI(a.mcpCLI, a.mcpRemove...); err != nil {
				return false, err
			}
		} else if runAgentCLI(a.mcpCLI, a.mcpGet...) == nil {
			return false, nil
		}
		if err := runAgentCLI(a.mcpCLI, a.mcpAdd(takt)...); err != nil {
			if old != "" {
				return false, errors.Join(err, runAgentCLI(a.mcpCLI, a.mcpAdd(old)...))
			}
			return false, err
		}
		return true, nil
	case a.mcpJSON != "":
		return editMCPJSON(filepath.Join(home, a.mcpJSON), func(servers map[string]any) bool {
			if entry, ok := servers["takt"]; ok {
				server, _ := entry.(map[string]any)
				if a.staleMCP(home, server) == "" {
					return false
				}
				server["command"] = takt
				return true
			}
			servers["takt"] = map[string]any{"command": takt, "args": []string{"mcp"}}
			return true
		})
	}
	return false, nil
}

// A registration in a selected CLI profile doesn't confer ownership of
// the server in the default profile. Keep the old key for default installs.
func (a codingAgent) mcpKey(home string) string {
	if a.mcpCLI == "" {
		return a.key
	}
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if a.key == "codex" {
		dir = os.Getenv("CODEX_HOME")
		if dir != "" && samePath(dir, filepath.Join(home, ".codex")) {
			dir = ""
		}
	}
	if dir == "" && samePath(home, mustHome()) {
		return a.key
	}
	if dir == "" {
		dir = mustHome()
	}
	abs, err := filepath.Abs(dir)
	if err == nil {
		dir = abs
	}
	return a.key + ":" + dir
}

// Bare commands depend on the agent's PATH. Only diagnose a missing
// absolute executable, not a permission error or a different MCP server.
func missingMCPCommand(server map[string]any) string {
	cmd, _ := server["command"].(string)
	if filepath.IsAbs(cmd) && isTaktMCP(server) {
		if _, err := os.Stat(cmd); os.IsNotExist(err) {
			return cmd
		}
	}
	return ""
}

// staleMCP returns the command to replace for an unmodified registration
// Takt added whose executable is gone: a Homebrew keg a cleanup removed, or
// a Nix store path an update replaced. A new Takt repoints it.
func (a codingAgent) staleMCP(home string, server map[string]any) string {
	cmd := missingMCPCommand(server)
	if cmd == "" {
		return ""
	}
	rec := loadAgentRecord(home)
	key := a.mcpKey(home)
	if slices.Contains(rec.MCP, key) && matchesMCP(server, rec.MCPCommands[key]) {
		return cmd
	}
	return ""
}

// Only repair or remove the unmodified registration Takt recorded. The
// user may have replaced it since installation or a failed removal.
func matchesMCP(server map[string]any, command string) bool {
	args, _ := server["args"].([]any)
	if command == "" || server["command"] != command || len(args) != 1 || args[0] != "mcp" {
		return false
	}
	for key, value := range server {
		switch key {
		case "command", "args":
		case "type":
			if value != "stdio" {
				return false
			}
		case "env":
			if env, ok := value.(map[string]any); !ok || len(env) != 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func runAgentCLI(bin string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if i := strings.IndexByte(msg, '\n'); i >= 0 {
			msg = msg[:i]
		}
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	}
	return nil
}

// Follow a dotfile link even on first install, when only its parent
// directory exists. Rename the staged file over the target, not the link.
func mcpJSONTarget(path string) (string, error) {
	// Bind the temporary file and its cleanup to the same directory even
	// if ~/.cursor is a link that changes during the edit. On first install
	// leave any missing directories for MkdirAll to create.
	dir, name := filepath.Dir(path), filepath.Base(path)
	for {
		parent, err := filepath.EvalSymlinks(dir)
		if err == nil {
			path = filepath.Join(parent, name)
			break
		}
		if !os.IsNotExist(err) || filepath.Dir(dir) == dir {
			return "", err
		}
		name = filepath.Join(filepath.Base(dir), name)
		dir = filepath.Dir(dir)
	}
	for hops := 0; ; hops++ {
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			return path, nil
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			return path, nil
		}
		if hops >= 40 {
			return "", errors.New("too many symbolic links in " + path)
		}
		target, err := os.Readlink(path)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(target) {
			dir, _ := filepath.Split(path)
			target = dir + target
		}
		dir, file := filepath.Split(target)
		parent, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return "", err
		}
		path = filepath.Join(parent, file)
	}
}

// editMCPJSON changes the mcpServers of an mcp.json (Cursor's format),
// keeping everything else in it; it writes only when change says so.
func editMCPJSON(config string, change func(servers map[string]any) bool) (bool, error) {
	path, err := mcpJSONTarget(config)
	if err != nil {
		return false, err
	}
	doc := map[string]any{}
	original, err := os.ReadFile(path)
	exists := err == nil
	if err == nil {
		if err := json.Unmarshal(original, &doc); err != nil || doc == nil {
			return false, errors.New(path + " isn't JSON Takt can read; fix the file and try again")
		}
	} else if !os.IsNotExist(err) {
		return false, err
	}
	servers, _ := doc["mcpServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	if !change(servers) {
		return false, nil
	}
	doc["mcpServers"] = servers
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	// Stage beside the config so an interrupted write leaves the old file
	// intact. Don't commit our snapshot over a concurrent save.
	tmp, err := os.CreateTemp(filepath.Dir(path), ".mcp-*.json")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	if exists {
		info, err := os.Stat(path)
		if err != nil {
			tmp.Close()
			return false, err
		}
		if err := tmp.Chmod(info.Mode().Perm()); err != nil {
			tmp.Close()
			return false, err
		}
	}
	_, err = tmp.Write(append(b, '\n'))
	if err := errors.Join(err, tmp.Close()); err != nil {
		return false, err
	}
	current, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	target, linkErr := mcpJSONTarget(config)
	if linkErr != nil {
		return false, linkErr
	}
	if target != path || exists != (err == nil) || !bytes.Equal(current, original) {
		return false, errors.New(path + " changed during the edit; try again")
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return false, err
	}
	return true, nil
}

// RemoveUserIntegrations also removes the legacy timer on uninstall.
func RemoveUserIntegrations(home string) (removed, notes []string) {
	removed, notes = removeAgents(home, true)
	reports, warnings := HerdrReports(home, "")
	removed = append(removed, reports...)
	notes = append(notes, warnings...)
	notes = append(notes, removeLaunchers(home)...)
	if err := UnscheduleHerdr(home); err != nil {
		notes = append(notes, err.Error())
	}
	return removed, notes
}

// RemoveAgents takes back what Takt added for the agents here: Takt's
// skill and hooks wherever they are, and the MCP servers Takt registered,
// never a skill, hook or server the person added. takt skill remove and
// takt uninstall run it.
func RemoveAgents(home string) (removed, notes []string) {
	return removeAgents(home, false)
}

func removeAgents(home string, allProfiles bool) (removed, notes []string) {
	rec := loadAgentRecord(home)
	var hookFiles, skills []string
	if allProfiles {
		hookFiles = slices.Clone(rec.Hooks)
	}
	for _, a := range codingAgents {
		if a.hooks != "" && !slices.Contains(hookFiles, agentPath(home, a.hooks)) {
			hookFiles = append(hookFiles, agentPath(home, a.hooks))
		}
		if p := filepath.Join(agentPath(home, a.skill), "SKILL.md"); !slices.Contains(skills, p) {
			skills = append(skills, p)
		}
	}
	for _, p := range hookFiles {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		if ok, err := RemoveHook(p); err != nil {
			notes = append(notes, err.Error())
		} else if ok {
			removed = append(removed, p+": Takt's hooks")
		}
	}
	for _, a := range codingAgents {
		key := a.mcpKey(home)
		if !slices.Contains(rec.MCP, key) {
			if a.installed(home) && a.mcpStatus(home).State == StateRegistered {
				notes = append(notes, a.name+"'s MCP server takt stays: Takt didn't register it ("+a.mcpRemoveHow(home)+" removes it)")
			}
			continue
		}
		changed := a.name + "'s MCP server takt stays: its settings have changed"
		switch {
		case a.mcpCLI != "":
			if _, err := exec.LookPath(a.mcpCLI); err != nil {
				notes = append(notes, a.name+" isn't here any more to remove Takt's MCP server from")
				continue
			}
			if samePath(home, mustHome()) {
				config, server, err := a.mcpEntry(home)
				if err != nil {
					notes = append(notes, a.name+": "+err.Error())
					continue
				}
				if server == nil && fileExists(config) {
					break
				}
				if server != nil && !matchesMCP(server, rec.MCPCommands[key]) {
					notes = append(notes, changed)
					continue
				}
			}
			if err := runAgentCLI(a.mcpCLI, a.mcpRemove...); err != nil {
				notes = append(notes, a.name+": couldn't remove Takt's MCP server ("+err.Error()+"): "+a.mcpCLI+" "+strings.Join(a.mcpRemove, " "))
				continue
			}
			removed = append(removed, a.name+"'s MCP server takt")
		case a.mcpJSON != "":
			p := filepath.Join(home, a.mcpJSON)
			var replaced bool
			ok, err := editMCPJSON(p, func(s map[string]any) bool {
				entry, had := s["takt"]
				if !had {
					return false
				}
				if server, _ := entry.(map[string]any); !matchesMCP(server, rec.MCPCommands[key]) {
					replaced = true
					return false
				}
				delete(s, "takt")
				return true
			})
			if err != nil {
				notes = append(notes, err.Error())
				continue
			}
			if replaced {
				notes = append(notes, changed)
				continue
			}
			if ok {
				removed = append(removed, p+": takt")
			}
		default:
			continue
		}
		rec.MCP = slices.DeleteFunc(rec.MCP, func(k string) bool { return k == key })
		delete(rec.MCPCommands, key)
	}
	for _, f := range skills {
		switch skillStatus(f).State {
		case StateCurrent, StateOutdated:
		default:
			continue // none there, or a skill that isn't Takt's
		}
		if os.Remove(f) == nil {
			removed = append(removed, f)
		}
		_ = os.Remove(filepath.Dir(f))               // .../skills/takt
		_ = os.Remove(filepath.Dir(filepath.Dir(f))) // .../skills, if it held only Takt's
	}
	rec.Skills = slices.DeleteFunc(rec.Skills, func(p string) bool { return slices.Contains(skills, p) })
	rec.Hooks = slices.DeleteFunc(rec.Hooks, func(p string) bool { return slices.Contains(hookFiles, p) })
	if len(rec.MCP)+len(rec.Skills)+len(rec.Hooks) == 0 {
		_ = os.Remove(agentRecordPath(home))
	} else {
		// Keep receipts for other profiles and for removals to retry.

		if err := saveAgentRecord(home, rec); err != nil {
			notes = append(notes, err.Error())
		}
	}
	return removed, notes
}

// mcpRemoveHow is the command or step that removes the MCP server named
// takt from a.
func (a codingAgent) mcpRemoveHow(home string) string {
	if a.mcpCLI != "" {
		return a.mcpCLI + " " + strings.Join(a.mcpRemove, " ")
	}
	return "deleting takt from " + filepath.Join(home, a.mcpJSON)
}

// RefreshHome brings what Takt keeps in a person's home folder to this
// build after an update: the agents' skill and hooks, and Herdr's desktop
// panel. The services do it where they run as that person. Where Takt runs
// under its own account they can't reach the folder, so the commands the
// person's agents and panels run do it too. Edited and uninstalled panels
// stay as they are; the error says which.
func RefreshHome(home string) error {
	RefreshSkills(home)
	return desktop.Ensure(home)
}

// RefreshSkills rewrites each Takt skill in an agent's folder with this
// build's, after an update, and adds the hooks a newer Takt has; it
// returns how many skills changed. A skill that isn't Takt's stays.
func RefreshSkills(home string) int {
	n := 0
	for _, a := range codingAgents {
		p := filepath.Join(agentPath(home, a.skill), "SKILL.md")
		if skillStatus(p).State != StateOutdated {
			continue
		}
		if os.WriteFile(p, []byte(SkillMarkdown()), 0o644) == nil {
			n++
		}
	}
	refreshHooks(home)
	return n
}

// refreshHooks keeps the hooks of an agent that has Takt's pre-tool hook
// working after an update: it adds the session hook a Takt from before it
// lacks, running the same takt, and points hooks whose takt is gone (an
// install that moved, such as /usr/local/bin/takt replaced by a package's
// /usr/bin/takt) at the takt running now. A hook naming a bare takt, found
// on PATH, stays as it is.
func refreshHooks(home string) {
	for _, a := range codingAgents {
		if a.hooks == "" {
			continue
		}
		p := agentPath(home, a.hooks)
		progs, err := taktHookPrograms(p)
		if err != nil || progs[preToolHook] == "" {
			continue
		}
		prog := progs[preToolHook]
		moved := false
		for _, h := range []taktHook{preToolHook, sessionStartHook} {
			if hp := progs[h]; filepath.IsAbs(hp) && !fileExists(hp) {
				moved = true
			}
		}
		if moved {
			now := runningTakt()
			if b := filepath.Base(now); b != "takt" && b != "takt.exe" {
				continue // not a takt Takt would know its hooks by
			}
			prog = now
		} else if progs[sessionStartHook] != "" && a.key != "claude" {
			continue
		}
		_, _ = AddHook(p, prog)
	}
}

// runningTakt is the path of the takt running now, or "" when it can't be
// told; a variable so tests can stand in for it.
var runningTakt = func() string {
	exe, _ := os.Executable()
	return AgentPath(exe)
}

// AgentPath keeps the link Homebrew updates across upgrades, but only
// when it actually names this executable. Don't pick another takt on PATH.
func AgentPath(exe string) string {
	if exe == "" {
		return ""
	}
	real, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return exe
	}
	if prefix := cellarPrefix(real); prefix != "" {
		for _, name := range []string{"bin/takt", "opt/takt/bin/takt"} {
			link := filepath.Join(prefix, name)
			if samePath(link, real) {
				return link
			}
		}
	}
	return exe
}

func cellarPrefix(exe string) string {
	prefix, keg, ok := strings.Cut(filepath.ToSlash(exe), "/Cellar/takt/")
	if !ok || !filepath.IsAbs(prefix) {
		return ""
	}
	version, name, _ := strings.Cut(keg, "/")
	if version == "" || name != "bin/takt" {
		return ""
	}
	return prefix
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
