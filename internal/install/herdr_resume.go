package install

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"

	"takt.now/takt/internal/accounts"
	"takt.now/takt/internal/agentcli"
)

// These are conversation reports only. They neither authorize tools nor
// install a command hook. Pi sends its own OSC 7577 report.
type resumeFile struct {
	provider, path string
}

func resumeFiles(home string) []resumeFile {
	config := filepath.Join(home, ".config")
	if home == mustHome() {
		if dir, err := os.UserConfigDir(); err == nil {
			config = dir
		}
	}
	files := []resumeFile{
		{"agy", filepath.Join(home, ".gemini/config/hooks.json")},
		{"cursor", filepath.Join(home, ".cursor/hooks.json")},
		{"opencode", filepath.Join(config, "opencode/plugins/takt-herdr.js")},
		{"amp", filepath.Join(config, "amp/plugins/takt-herdr.ts")},
	}
	dirs := []string{filepath.Join(home, ".copilot")}
	if home == mustHome() {
		if dir := os.Getenv("COPILOT_HOME"); filepath.IsAbs(dir) {
			dirs = append(dirs, dir)
		}
		homes, _ := accounts.ProfileHomes("copilot")
		for _, h := range homes {
			if !slices.Contains(dirs, h.Dir) {
				dirs = append(dirs, h.Dir)
			}
		}
	}
	for i, dir := range dirs {
		if i > 0 {
			if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
				continue
			}
		}
		files = append(files, resumeFile{"copilot", filepath.Join(dir, "hooks/takt-herdr.json")})
	}
	return files
}

func (f resumeFile) installed() bool {
	for _, a := range agentcli.All {
		if a.ID == f.provider {
			for _, name := range a.Commands {
				if _, err := exec.LookPath(name); err == nil {
					return true
				}
			}
		}
	}
	return false
}

// HerdrReports adds or removes only our own entries. Empty takt removes them.
func HerdrReports(home, takt string) (paths, notes []string) {
	if runtime.GOOS != "linux" {
		return
	}
	for _, f := range resumeFiles(home) {
		if takt != "" && !f.installed() {
			continue
		}
		changed, err := f.edit(takt)
		if err != nil {
			notes = append(notes, fmt.Sprintf("%s recovery: %v", f.provider, err))
		} else if changed {
			paths = append(paths, f.path)
		}
	}
	return
}

const reportArgs = "hook herdr-resume"

func (f resumeFile) fields() (group string, events []string, field string) {
	switch f.provider {
	case "agy":
		// SessionStart runs for new conversations only, PreInvocation also
		// for one reopened from the list.
		return "takt-herdr", []string{"SessionStart", "PreInvocation"}, "command"
	case "copilot":
		return "hooks", []string{"sessionStart"}, "bash"
	default:
		return "hooks", []string{"sessionStart"}, "command"
	}
}

// programs are the takts that run as the hook, by event. Nil when the file
// has no hooks Takt can read or the person switched them off.
func (f resumeFile) programs() map[string]string {
	group, events, field := f.fields()
	var doc map[string]any
	data, err := os.ReadFile(f.path)
	if err != nil || json.Unmarshal(data, &doc) != nil {
		return nil
	}
	hooks, _ := doc[group].(map[string]any)
	if enabled, ok := hooks["enabled"].(bool); ok && !enabled {
		return nil
	}
	progs := map[string]string{}
	for _, event := range events {
		list, _ := eventList(f.path, hooks, event)
		for _, item := range list {
			entry, _ := item.(map[string]any)
			command, _ := entry[field].(string)
			if prog := hookProgram(command, reportArgs); prog != "" {
				progs[event] = prog
				break
			}
		}
	}
	return progs
}

// RefreshHerdrReports adds the hooks a newer Takt has to a file that runs
// Takt's already, with the same takt. It never installs the first one. An
// update runs nothing in the person's home, so this runs as an agent starts:
// after a reboot, several at once.
func RefreshHerdrReports(home string) {
	if runtime.GOOS != "linux" {
		return
	}
	for _, f := range resumeFiles(home) {
		if f.provider == "opencode" || f.provider == "amp" {
			continue
		}
		_, events, _ := f.fields()
		progs := f.programs()
		if len(progs) == 0 || len(progs) == len(events) {
			continue
		}
		for _, event := range events {
			if progs[event] != "" {
				_, _ = f.edit(progs[event])
				break
			}
		}
	}
}

// A local check can confirm the installed integration, not the provider’s
// runtime trust policy. Never run an agent while checking its settings.
func (f resumeFile) ready() bool {
	if f.provider == "opencode" || f.provider == "amp" {
		data, err := readRegular(f.path)
		if err != nil || !managed(string(data)) {
			return false
		}
		_, tail, ok := bytes.Cut(data, []byte("spawnSync("))
		var prog string
		return ok && json.NewDecoder(bytes.NewReader(tail)).Decode(&prog) == nil && runnable(prog)
	}
	_, events, _ := f.fields()
	progs := f.programs()
	for _, event := range events {
		if progs[event] == "" || !runnable(progs[event]) {
			return false
		}
	}
	return true
}

func (f resumeFile) edit(takt string) (bool, error) {
	if f.provider == "opencode" || f.provider == "amp" {
		return f.plugin(takt)
	}
	return editHookDocument(f.path, func(doc map[string]any) (bool, error) {
		group, events, field := f.fields()
		hooks, _ := doc[group].(map[string]any)
		if hooks == nil && doc[group] != nil {
			return false, fmt.Errorf("%s is not an object", group)
		}
		if hooks == nil {
			hooks = map[string]any{}
		}
		lists, at := map[string][]any{}, map[string]int{}
		for _, event := range events {
			list, err := eventList(f.path, hooks, event)
			if err != nil {
				return false, err
			}
			lists[event] = list
			if i := slices.IndexFunc(list, func(item any) bool {
				entry, _ := item.(map[string]any)
				command, _ := entry[field].(string)
				return hookProgram(command, reportArgs) != ""
			}); i >= 0 {
				at[event] = i
			}
		}
		if takt == "" {
			for event, i := range at {
				if list := slices.Delete(lists[event], i, i+1); len(list) > 0 {
					hooks[event] = list
				} else {
					delete(hooks, event)
				}
			}
			if f.provider == "agy" && len(at) > 0 && len(hooks) == 0 {
				delete(doc, group)
			}
			return len(at) > 0, nil
		}
		if f.provider == "agy" && doc[group] != nil && len(at) == 0 {
			return false, errors.New("existing takt-herdr entry belongs to another hook")
		}
		changed := false
		command := hookCommand(takt, reportArgs)
		for _, event := range events {
			if i, ok := at[event]; ok {
				entry := lists[event][i].(map[string]any)
				changed = changed || entry[field] != command
				entry[field] = command
				continue
			}
			entry := map[string]any{field: command}
			if f.provider != "cursor" {
				entry["type"] = "command"
			}
			hooks[event] = append(lists[event], entry)
			changed = true
		}
		if changed && f.provider != "agy" && doc["version"] == nil {
			doc["version"] = 1
		}
		doc[group] = hooks
		return changed, nil
	})
}

func (f resumeFile) plugin(takt string) (bool, error) {
	old, err := readRegular(f.path)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	if err == nil {
		if !managed(string(old)) {
			return false, fmt.Errorf("leave edited file %s alone", f.path)
		}
		if takt == "" {
			return true, os.Remove(f.path)
		}
	}
	if takt == "" {
		return false, nil
	}
	command, _ := json.Marshal(takt)
	body := "// " + launcherMark + "\n" + `import { spawnSync } from "node:child_process"

function report(sessionID) {
  if (!sessionID || !process.env.HC_TERMINAL_ID || !process.env.OSC7577_TOKEN) return
  spawnSync(` + string(command) + `, ["hook", "herdr-resume"], {
    input: JSON.stringify({sessionID, cwd: process.cwd()}),
    stdio: ["pipe", "ignore", "ignore"], timeout: 2000
  })
}
`
	if f.provider == "amp" {
		body += `
export default function (amp) {
  amp.on("session.start", event => {
    if (amp.activeThread?.current?.id === event.thread.id) report(event.thread.id)
  })
}
`
	} else {
		body += `
export const TaktHerdr = async ({client}) => ({
  "chat.message": async ({sessionID}) => {
    if (!process.env.HC_TERMINAL_ID || !process.env.OSC7577_TOKEN) return
    try {
      const session = await client.session.get({path: {id: sessionID}})
      if (session.data?.id === sessionID && !session.data.parentID) report(sessionID)
    } catch {}
  }
})
`
	}
	data := []byte(stamped(body + "// "))
	if bytes.Equal(data, old) {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(f.path), 0700); err != nil {
		return false, err
	}
	return true, os.WriteFile(f.path, data, 0600)
}

// Check recovery plugins only where Herdr Core and the agent are installed.
func checkHerdrReports(home string) (lines []string, ok bool) {
	if _, err := exec.LookPath("hc"); runtime.GOOS != "linux" || err != nil {
		return nil, true
	}
	ok = true
	for _, f := range resumeFiles(home) {
		if !f.installed() {
			continue
		}
		if f.ready() {
			lines = append(lines, f.provider+": Herdr recovery installed in "+f.path)
		} else {
			lines = append(lines, f.provider+": check Herdr recovery in "+f.path+" (run takt herdr setup)")
			ok = false
		}
	}
	return lines, ok
}
