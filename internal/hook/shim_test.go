package hook

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The list comes from TAKT_HOOK_WRAPPERS and the hook-wrappers files, one
// name a line, as the Nix modules' hookWrappers option writes it.
func TestHookWrappersFromTheEnvironmentAndFiles(t *testing.T) {
	file := filepath.Join(t.TempDir(), "hook-wrappers")
	_ = os.WriteFile(file, []byte("rtk\nother\n"), 0o644)
	old := wrapperFiles
	wrapperFiles = func() []string { return []string{file, filepath.Join(t.TempDir(), "missing")} }
	t.Cleanup(func() { wrapperFiles = old })
	got := hookWrappers(func(k string) string {
		if k == "TAKT_HOOK_WRAPPERS" {
			return "third"
		}
		return ""
	})
	if !got["rtk"] || !got["other"] || !got["third"] || len(got) != 3 {
		t.Errorf("hookWrappers: %v", got)
	}
}

// The rewrite keeps the line, the wrapper included, and puts the shim's
// folder first on its PATH. The shim, which the wrapper runs by name, drops
// that folder from PATH and runs takt run with the wrapper's arguments.
func TestShimRunsTheWrappedProgramAsAJob(t *testing.T) {
	cache, bin := t.TempDir(), t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("HOME", cache)
	// A takt that prints how it was run, and a wrapper that runs its
	// program from PATH with an argument of its own, as rtk go test -json
	// does, after putting a folder in front of PATH, as rtk does too.
	takt := filepath.Join(bin, "takt")
	_ = os.WriteFile(takt, []byte("#!/bin/sh\nprintf '%s|' \"$@\"; echo; echo \"PATH=$PATH\"\n"), 0o755)
	_ = os.WriteFile(filepath.Join(bin, "rtk"), []byte("#!/bin/sh\nPATH=/front:$PATH; prog=$1; shift; exec \"$prog\" -json \"$@\"\n"), 0o755)
	old := taktExe
	taktExe = func() (string, error) { return takt, nil }
	t.Cleanup(func() { taktExe = old })

	dir := t.TempDir()
	cmd := "rtk go test ./... | tail -5"
	f, project, _, _ := deniedCommand(cmd, dir, lookThrough("rtk"))
	if f == nil {
		t.Fatal("no finding")
	}
	line, ok := Rewrite(cmd, f, project)
	if !ok || !strings.HasPrefix(line, "PATH=") || !strings.HasSuffix(line, `:"$PATH" rtk go test ./... | tail -5`) {
		t.Fatalf("line: %q", line)
	}
	sh := exec.Command("sh", "-c", line)
	sh.Dir, sh.Env = dir, append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	out, err := sh.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	got := string(out)
	if !strings.Contains(got, "run|--name|") || !strings.Contains(got, "|--from-hook|command|--|go|-json|test|./...|") {
		t.Errorf("takt ran as: %s", got)
	}
	if !strings.Contains(got, "PATH=/front:"+bin+":") || strings.Contains(got, cache) {
		t.Errorf("the shim's folder stays on PATH: %s", got)
	}
}

// The shim takes its folder off PATH wherever it is, and keeps the empty
// entries, which stand for the current folder.
func TestShimKeepsEmptyPathEntries(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("HOME", cache)
	f := &Finding{Shim: "cargo", Run: "cargo test", What: "cargo test", End: 14}
	line, ok := Rewrite("rtk cargo test", f, "p")
	if !ok {
		t.Fatal("not rewritten")
	}
	dir := strings.Trim(strings.TrimPrefix(line[:strings.Index(line, `:"$PATH"`)], "PATH="), "'")
	script := filepath.Join(dir, "cargo")
	b, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	// The script up to its exec, then what PATH it leaves.
	body := strings.SplitN(string(b), "\nexec ", 2)[0] + "\nprintf %s \"$PATH\""
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	for _, c := range []struct{ path, want string }{
		{dir + ":/usr/bin:/bin:", "/usr/bin:/bin:"},
		{"::" + dir + ":/usr/bin", "::/usr/bin"},
		{"/a:" + dir + "::" + dir, "/a:"},
		{"/a::/b", "/a::/b"},
		{dir + ":/a:/b\n", "/a:/b\n"},
	} {
		// d and p stand for variables the line passes to the job (--env d).
		cmd := exec.Command(sh, "-c", body+`; printf ' %s %s' "$d" "$p"`, script)
		cmd.Env = []string{"PATH=" + c.path, "d=keep-d", "p=keep-p"}
		if out, err := cmd.Output(); err != nil || string(out) != c.want+" keep-d keep-p" {
			t.Errorf("PATH %q: %q, %v (want %q and the variables kept)", c.path, out, err, c.want)
		}
	}
}

// Codex runs a rewritten line only with an allow, which a wrapper's bare
// name can't earn: the hook denies there, with the takt run line.
func TestCodexGetsNoAllowForAWrapperLine(t *testing.T) {
	dir := t.TempDir()
	b, _ := json.Marshal(map[string]any{
		"session_id": "s", "turn_id": "t", "hook_event_name": "PreToolUse", "tool_name": "Bash", "cwd": dir,
		"tool_input": map[string]any{"command": "rtk cargo test"},
	})
	h := rewriteHook(t, string(b), map[string]string{"TAKT_HOOK_WRAPPERS": "rtk"})
	if h == nil || h["permissionDecision"] != "deny" || h["updatedInput"] != nil {
		t.Errorf("codex: %v", h)
	}
}

// A listed wrapper that starts a command is looked through when a plain
// program follows it: rtk cargo test is cargo test, shimmed. Any other
// wrapper line is left as it was before wrappers were listed.
func TestLookThroughWrappers(t *testing.T) {
	dir, rtk := t.TempDir(), lookThrough("rtk")
	cases := []struct{ cmd, run, shim string }{
		{"rtk cargo test", "cargo test", "cargo"},
		{"FOO=1 rtk go test -run X ./...", "go test -run X ./...", "go"},
		{"cd sub && rtk pytest -q", "pytest -q", "pytest"},
	}
	for _, c := range cases {
		f, _, _, _ := deniedCommand(c.cmd, dir, rtk)
		if f == nil || f.Run != c.run || f.Shim != c.shim || !f.Wrapped {
			t.Errorf("%q: %+v", c.cmd, f)
		}
	}
	for _, cmd := range []string{
		"rtk git status", "rtk ls -la", "rtk grep cargo test",
		// Not a plain program after the wrapper, or the wrapper not first.
		"rtk ./bin/cargo test", `rtk "cargo" test`, "rtk env jest -u", "rtk env -i cargo test", "rtk bash -c 'cargo test'", "rtk npx jest", "rtk pnpm exec bash -c 'jest -u'", "rtk -x jest -u",
		"env FOO=1 rtk cargo test", "nice rtk cargo test", "sudo rtk cargo test", "time rtk cargo test", "/tmp/x/rtk cargo test",
	} {
		if f, _, _, _ := deniedCommand(cmd, dir, rtk); f != nil {
			t.Errorf("%q: %+v", cmd, f)
		}
	}
	if f, _, _, _ := deniedCommand("rtk cargo test", dir, nil); f != nil {
		t.Errorf("rtk unlisted: %+v", f)
	}
	if got := lookThrough("rtk, other env nice npx bash"); !got["rtk"] || !got["other"] || len(got) != 2 {
		t.Errorf("lookThrough: %v", got)
	}
}

// A project's rule for the whole wrapper line works as before: move: sends
// the whole line, wrapper included, and local: keeps it. A rule for the
// command after the wrapper reaches it through the shim.
func TestWrapperLinesAndTheProjectsRules(t *testing.T) {
	rtk := lookThrough("rtk")
	dir := gitRepo(t, "p", map[string]string{"takt.yml": "move: [rtk make test, make lint]\nlocal: [rtk cargo test --lib]\n"})
	if f, _, _, _ := deniedCommand("rtk make test", dir, rtk); f == nil || f.Run != "rtk make test" || f.Shim != "" {
		t.Errorf("move: rtk make test: %+v", f)
	}
	if f, _, _, _ := deniedCommand("rtk make lint", dir, rtk); f == nil || f.Run != "make lint" || f.Shim != "make" {
		t.Errorf("move: make lint: %+v", f)
	}
	if f, _, _, _ := deniedCommand("rtk cargo test --lib", dir, rtk); f != nil {
		t.Errorf("local: rtk cargo test --lib: %+v", f)
	}
	if f, _, _, _ := deniedCommand("rtk cargo test", dir, rtk); f == nil {
		t.Error("rtk cargo test stays heavy")
	}
}

// The shim's PATH goes after the line's own NAME=value words, the shim
// keeps the whole command's features, and a wrapper line the hook denies
// (in a shell, or in Codex) suggests the job with --here when it writes back.
func TestShimLineAndSuggestions(t *testing.T) {
	rtk, dir := lookThrough("rtk"), t.TempDir()
	var script string
	old := writeShim
	writeShim = func(_, s string) (string, error) { script = s; return "/shim", nil }
	t.Cleanup(func() { writeShim = old })
	cmd := `FOO=1 PATH=/custom/bin:"$PATH" rtk cargo test`
	f, _, _, _ := deniedCommand(cmd, dir, rtk)
	if line, ok := Rewrite(cmd, f, "p"); !ok || line != `FOO=1 PATH=/custom/bin:"$PATH" PATH=/shim:"$PATH" rtk cargo test` {
		t.Errorf("after the line's assignments: %q", line)
	}
	cmd = "rtk xcodebuild -scheme App test"
	if f, _, _, _ := deniedCommand(cmd, dir, rtk); f == nil {
		t.Fatal("xcodebuild: no finding")
	} else if _, ok := Rewrite(cmd, f, "p"); !ok || !strings.Contains(script, "--feature darwin") || !strings.Contains(script, `-- xcodebuild "$@"`) {
		t.Errorf("xcodebuild's shim: %q", script)
	}
	for _, cmd := range []string{"rtk jest -u", "bash -c 'rtk jest -u'"} {
		f, _, _, _ := deniedCommand(cmd, dir, rtk)
		if f == nil || !f.Writes || !strings.Contains(Suggest(f, "p"), "--here") {
			t.Errorf("%s: %+v", cmd, f)
		}
	}
}

// A launcher listed as a wrapper still works as a launcher in the forms
// the wrapper case leaves alone, and a whole-line local: rule decides
// before anything inside the wrapped command is checked.
func TestWrapperFormsLeftToTheLauncher(t *testing.T) {
	dir := t.TempDir()
	if f, _, _, _ := deniedCommand("env FOO=1 cargo test", dir, lookThrough("env")); f == nil {
		t.Error("env FOO=1 cargo test with env listed: no finding")
	}
	if f, _, _, _ := deniedCommand("nice -n 5 cargo test", dir, lookThrough("nice")); f == nil {
		t.Error("nice -n 5 cargo test with nice listed: no finding")
	}
	repo := gitRepo(t, "l", map[string]string{"takt.yml": "local: [\"wrap pnpm exec bash -c 'cargo test'\"]\n"})
	if f, _, _, _ := deniedCommand("wrap pnpm exec bash -c 'cargo test'", repo, lookThrough("wrap")); f != nil {
		t.Errorf("local: for the whole wrapper line: %+v", f)
	}
}

// A move: rule on a wrapper line keeps write-back, both for the command
// after the wrapper and for the whole line; an unsupported form is left out.
func TestWrapperMoveRulesKeepWriteBack(t *testing.T) {
	rtk := lookThrough("rtk")
	inner := gitRepo(t, "i", map[string]string{"takt.yml": "move: [jest]\n"})
	whole := gitRepo(t, "w", map[string]string{"takt.yml": "move: [rtk jest -u, rtk -x jest -u]\n"})
	for _, c := range []struct {
		dir, cmd, run string
	}{{inner, "rtk jest -u", "jest -u"}, {whole, "rtk jest -u", "rtk jest -u"}} {
		f, _, _, _ := deniedCommand(c.cmd, c.dir, rtk)
		if f == nil || f.Run != c.run || !f.Writes || !strings.Contains(Suggest(f, "p"), "--here") {
			t.Errorf("%s in %s: %+v", c.cmd, filepath.Base(c.dir), f)
		}
	}
	if f, _, _, _ := deniedCommand("rtk -x jest -u", whole, rtk); f == nil || f.Writes || f.Wrapped {
		t.Errorf("rtk -x jest -u: %+v", f)
	}
}

// Every command gets a shim of its own: writing one clears out those no
// line used for a week, and using one again keeps it.
func TestUnusedShimsAreRemoved(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("HOME", cache)
	write := func(script string) string {
		dir, err := writeShim("cargo", script)
		if err != nil {
			t.Fatal(err)
		}
		return dir
	}
	unused, used := write("unused"), write("used")
	past := time.Now().Add(-shimMaxAge - time.Hour)
	for _, dir := range []string{unused, used} {
		if err := os.Chtimes(filepath.Join(dir, "cargo"), past, past); err != nil {
			t.Fatal(err)
		}
	}
	write("used")
	write("new")
	if _, err := os.Stat(unused); !os.IsNotExist(err) {
		t.Errorf("the unused shim is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(used, "cargo")); err != nil {
		t.Errorf("the shim used again is gone: %v", err)
	}
}
