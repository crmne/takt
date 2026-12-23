package hook

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"takt.now/takt/internal/container"
)

// A command moved into a job of a project with no image tells the agent its
// portable jobs require MXC, and to create a .devcontainer.
func TestRewriteInAProjectWithNoImageSaysToCreateOne(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "webapp")
	_ = os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
	context := func() string {
		h := rewriteHook(t, event("go test ./...", dir), nil)
		s, _ := h["additionalContext"].(string)
		return s
	}
	if got := context(); !strings.Contains(got, "webapp has no image") || !strings.Contains(got, container.AddImage) {
		t.Errorf("no image: %q", got)
	}
	_ = os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM alpine\n"), 0o644)
	if got := context(); got == "" || strings.Contains(got, "no image") {
		t.Errorf("with an image: %q", got)
	}
}

// The hook moves heavy work into a Takt job in place, rather than refuse
// it: only the heavy command becomes takt run, and the rest of the line
// (pipes, redirections, cd, loops) stays as typed, here.
func TestRewriteInPlace(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		cmd, want string
	}{
		{`bundle exec rspec spec/x_spec.rb | tail -20 > out.txt`,
			`takt run --name "p: x_spec" --from-hook command -- bundle exec rspec spec/x_spec.rb | tail -20 > out.txt`},
		{`export TOKEN=abc; cd ` + dir + ` && PARALLEL_WORKERS=1 bin/rails test test/models/user_test.rb 2>&1 | tail -5`,
			`export TOKEN=abc; cd ` + dir + ` && PARALLEL_WORKERS=1 takt run --name "p: user_test" --env TOKEN --env PARALLEL_WORKERS --from-hook command -- bin/rails test test/models/user_test.rb 2>&1 | tail -5`},
		{`for f in a b; do bundle exec rspec spec/models; done`,
			`for f in a b; do takt run --name "p: models" --from-hook command -- bundle exec rspec spec/models; done`},
		{`git status && cargo test --lib || echo failed`,
			`git status && takt run --name "p: cargo test" --from-hook command -- cargo test --lib || echo failed`},
		{`nohup bin/rails server -p 3001 > log/server.log 2>&1 &`,
			`nohup takt run --name "p: rails server" --from-hook command -- bin/rails server -p 3001 > log/server.log 2>&1 &`},
		{`xcodebuild -scheme App test`,
			`takt run --name "p: xcodebuild App" --feature darwin --from-hook command -- xcodebuild -scheme App test`},
		{`TOKEN=$(cat .token) cargo test`,
			`TOKEN=$(cat .token) takt run --name "p: cargo test" --env TOKEN --from-hook command -- cargo test`},
		// Updating snapshots writes into the checkout: --here.
		{`npx jest -u`, `takt run --name "p: jest" --here --from-hook command -- npx jest -u`},
		{`UPDATE_SNAPSHOTS=1 go test ./...`, `UPDATE_SNAPSHOTS=1 takt run --name "p: go test" --here --env UPDATE_SNAPSHOTS --from-hook command -- go test ./...`},
	}
	for _, c := range cases {
		f := CheckIn(c.cmd, nil, dir)
		if f == nil {
			t.Errorf("%q: not heavy", c.cmd)
			continue
		}
		got, ok := Rewrite(c.cmd, f, "p")
		if !ok || got != c.want {
			t.Errorf("%q:\n got %s (%v)\nwant %s", c.cmd, got, ok, c.want)
		}
	}
	// Where it can't be rewritten in place, it is denied with the line.
	for _, cmd := range []string{
		`ssh mac 'cargo test'`,
		`bash -c 'cargo test'`,
		"bash <<'EOF'\ncargo test\nEOF",
		`until ! takt status 2>/dev/null | grep -q 20261129-030000-0702fe08; do sleep 20; done`,
	} {
		f := CheckIn(cmd, nil, dir)
		if f == nil {
			t.Errorf("%q: not heavy", cmd)
			continue
		}
		if got, ok := Rewrite(cmd, f, "p"); ok {
			t.Errorf("%q: rewritten to %s", cmd, got)
		}
	}
}

func rewriteHook(t *testing.T, in string, env map[string]string) map[string]any {
	t.Helper()
	if env == nil {
		env = map[string]string{}
	}
	if _, set := env["TAKT_HOOK"]; !set {
		env["TAKT_HOOK"] = ""
	}
	out := runHook(t, in, env)
	if out == "" {
		return nil
	}
	var res map[string]map[string]any
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("%v: %q", err, out)
	}
	return res["hookSpecificOutput"]
}

// movedCommand is the rewritten command without the notice that opens it,
// failing the test when the notice is missing.
func movedCommand(t *testing.T, cmd any) any {
	t.Helper()
	s, _ := cmd.(string)
	if !strings.HasPrefix(s, "echo 'takt: the Takt hook moved ") {
		t.Errorf("no moved notice before the command: %q", s)
		return cmd
	}
	_, rest, ok := strings.Cut(s, " >&2; ")
	if !ok {
		t.Errorf("the moved notice doesn't go to stderr: %q", s)
		return cmd
	}
	return rest
}

func TestPreToolRewritesForClaudeCodeAndCodex(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "webapp")
	_ = os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
	ev := map[string]any{
		"session_id": "s", "hook_event_name": "PreToolUse", "tool_name": "Bash", "cwd": dir,
		"tool_input": map[string]any{"command": "bin/rails test test/system/upload_test.rb | tail -3", "description": "Run the upload test", "timeout": 600000, "run_in_background": false},
	}
	b, _ := json.Marshal(ev)
	h := rewriteHook(t, string(b), nil)
	in, _ := h["updatedInput"].(map[string]any)
	if in == nil || movedCommand(t, in["command"]) != `takt run --name "webapp: upload_test" --from-hook command -- bin/rails test test/system/upload_test.rb | tail -3` {
		t.Fatalf("claude: %v", h)
	}
	// The whole input, the rest unchanged.
	if in["description"] != "Run the upload test" || in["timeout"] != float64(600000) || in["run_in_background"] != false {
		t.Errorf("claude input: %v", in)
	}
	// No decision: Claude Code's own permission rules judge the new line.
	if _, ok := h["permissionDecision"]; ok {
		t.Errorf("claude decision: %v", h)
	}
	// Codex (it sends turn_id) takes a rewrite only with allow.
	ev["turn_id"] = "t1"
	b, _ = json.Marshal(ev)
	h = rewriteHook(t, string(b), nil)
	if h["permissionDecision"] != "allow" || h["updatedInput"] == nil {
		t.Errorf("codex: %v", h)
	}
	// TAKT_HOOK=deny, or hook: deny in takt.yml, denies as before.
	if h := rewriteHook(t, string(b), map[string]string{"TAKT_HOOK": "deny"}); h["permissionDecision"] != "deny" {
		t.Errorf("TAKT_HOOK=deny: %v", h)
	}
	_ = os.WriteFile(filepath.Join(dir, "takt.yml"), []byte("hook: deny\n"), 0o644)
	if h := rewriteHook(t, string(b), nil); h["permissionDecision"] != "deny" {
		t.Errorf("hook: deny: %v", h)
	}
	_ = os.Remove(filepath.Join(dir, "takt.yml"))
	// Inside a Takt job, or already through Takt: nothing.
	if h := rewriteHook(t, string(b), map[string]string{"TAKT_JOB_ID": "j"}); h != nil {
		t.Errorf("in a job: %v", h)
	}
	if h := rewriteHook(t, event(`takt run --name x -- cargo test`, dir), nil); h != nil {
		t.Errorf("already takt: %v", h)
	}
	// A polling loop stays denied.
	if h := rewriteHook(t, event(`until ! takt status 2>/dev/null | grep -q 20261129-030000-0702fe08; do sleep 20; done`, dir), nil); h["permissionDecision"] != "deny" {
		t.Errorf("poll: %v", h)
	}
}

// A git command whose hook runs heavy checks: Git invokes every hook in the job.

// Git and its hooks need the checkout: a git command is never moved, even
// when its hook starts a test suite. A project sends that step to Takt
// itself, with takt run in the hook.
func TestGitCommandsWithHeavyHooksAreLeftAlone(t *testing.T) {
	dir := gitRepo(t, "proj", map[string]string{".git/hooks/pre-commit*": "#!/bin/sh\nbundle exec rspec\n", ".git/hooks/pre-push*": "#!/bin/sh\ncargo test\n"})
	for _, cmd := range []string{"git commit -m x", "git add -A && git commit -q -m x", "git push origin main", "git rebase --continue"} {
		if f, _, _, _ := deniedCommand(cmd, dir, nil); f != nil {
			t.Errorf("%s: moved as %+v", cmd, f)
		}
	}
	// The suite typed directly still moves.
	if f, _, _, _ := deniedCommand("bundle exec rspec", dir, nil); f == nil {
		t.Error("bundle exec rspec: left in the session")
	}
}

func gitRepo(t *testing.T, name string, files map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	// Only the repository's own configuration: no hooks path from the
	// person's global one.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "init", "-q")
	writeFiles(t, dir, files)
	return dir
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		mode := os.FileMode(0o644)
		if strings.HasSuffix(name, "*") {
			name, mode = strings.TrimSuffix(name, "*"), 0o755
		}
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
}
