package hook

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The incident: a subagent ran five named test files in its session; the
// project's parallelize(workers: :number_of_processors) gave it 24 workers
// with a Chrome each, and the session ran out of memory.
const incident = `bin/rails test test/system/chat_form_upload_test.rb test/integration/encrypted_files_test.rb test/system/composer_attaching_test.rb test/system/question_files_test.rb test/system/pending_question_test.rb`

func TestCheckTable(t *testing.T) {
	cases := []struct {
		cmd  string
		kind string // "" when it may run in the session
		run  string // what the suggestion runs, when it isn't cmd
		over string
	}{
		// Heavy: test runners, one file included.
		{cmd: incident, kind: kindTest},
		{cmd: `bin/rails test test/system/native_app_test.rb:701`, kind: kindTest},
		{cmd: `sed -i 's/UPLOADS_AT_ONCE = 3/UPLOADS_AT_ONCE = 100/' app/x.rb && bin/rails test test/system/chat_form_upload_test.rb -n "/three at a time/"`, kind: kindTest, run: `bin/rails test test/system/chat_form_upload_test.rb -n "/three at a time/"`},
		{cmd: `cd ~/w/cww && PARALLEL_WORKERS=1 bin/rails test test/models/user_test.rb 2>&1 | tail -20`, kind: kindTest, run: `bin/rails test test/models/user_test.rb`},
		{cmd: `bundle exec rspec spec/ruby_llm/chat_spec.rb`, kind: kindTest},
		{cmd: `cargo test -j 8 --lib probe_114`, kind: kindTest},
		{cmd: `go test ./...`, kind: kindTest},
		// Options, or a toolchain, before the subcommand.
		{cmd: `cargo +nightly test`, kind: kindTest},
		{cmd: `cargo +nightly --color always build --release`, kind: kindBuild},
		{cmd: `go -C tools test ./...`, kind: kindTest},
		{cmd: `npm --prefix web test`, kind: kindTest},
		{cmd: `npm -w web test`, kind: kindTest},
		{cmd: `pnpm --filter web test`, kind: kindTest},
		{cmd: `pnpm --filter web exec vitest run`, kind: kindTest},
		{cmd: `yarn --cwd web test`, kind: kindTest},
		{cmd: `docker --log-level warn run --rm alpine true`, kind: kindContainer},
		{cmd: `docker compose -f compose.test.yml -p ci up -d`, kind: kindContainer},
		{cmd: `docker-compose -f compose.test.yml up`, kind: kindContainer},
		{cmd: `go test -v -run TestX ./internal/hook`, kind: kindTest},
		{cmd: `python -m pytest tests/test_api.py -x`, kind: kindTest},
		{cmd: `uv run pytest`, kind: kindTest},
		{cmd: `npx -y playwright test e2e/login.spec.ts`, kind: kindTest},
		{cmd: `timeout 600 bin/rails test`, kind: kindTest},
		{cmd: `op-cache run --env-file .env -- bin/rails test test/models`, kind: kindTest},
		{cmd: `bash -lc 'cd /w && cargo nextest run'`, kind: kindTest, run: `cargo nextest run`},
		{cmd: "for f in a b; do\n  bundle exec rspec spec/$f\ndone", kind: kindTest, run: `bundle exec rspec spec/$f`},
		{cmd: "bash <<'EOF'\nset -e\ncargo test\nEOF", kind: kindTest, run: `cargo test`},
		// Builds, containers, browsers, servers, renders, evals.
		{cmd: `cargo clippy -j 8 --all-targets`, kind: kindBuild},
		{cmd: `cargo build --release`, kind: kindBuild},
		{cmd: `docker build --progress=plain -t cww-android-image-test .devcontainer`, kind: kindContainer},
		{cmd: `docker buildx build .`, kind: kindContainer},
		{cmd: `docker compose up -d`, kind: kindContainer},
		{cmd: `podman run --rm -it alpine sh`, kind: kindContainer},
		{cmd: `xcodebuild -scheme App test`, kind: kindBuild},
		{cmd: `./gradlew assembleDebug`, kind: kindBuild},
		{cmd: `chromium --headless --screenshot=out.png http://localhost:3000`, kind: kindBrowser},
		{cmd: `xvfb-run -a npx playwright screenshot http://x out.png`, kind: kindBrowser},
		{cmd: `bin/dev`, kind: kindServer},
		{cmd: `nohup bin/rails server -p 3001 > log/server.log 2>&1 &`, kind: kindServer, run: `bin/rails server -p 3001`},
		{cmd: `npx hyperframes render --output out.mp4`, kind: kindRender},
		{cmd: `promptfoo eval -c evals.yaml`, kind: kindEval},
		{cmd: `FOO=1 env BAR=2 sudo -u me nice -n 5 cargo test`, kind: kindTest, run: `env BAR=2 sudo -u me nice -n 5 cargo test`},
		// Over ssh: the same, on another machine.
		{cmd: `ssh carmines-mac-mini.local 'bash -lc "cd ~/agent-work/ruby_llm-resolver && bundle exec rspec spec/ruby_llm/sandbox"'`, kind: kindTest, run: `bundle exec rspec spec/ruby_llm/sandbox`, over: "carmines-mac-mini.local"},
		{cmd: `ssh -o BatchMode=yes me@flow.local 'cd ~/agent-work/x && nohup cargo build --locked > build.log 2>&1 &'`, kind: kindBuild, run: `cargo build --locked`, over: "flow.local"},
		{cmd: `ssh flow.local nohup bash -c "time docker build -f images/Containerfile ."`, kind: kindContainer, run: `docker build -f images/Containerfile .`, over: "flow.local"},
		{cmd: "ssh mac <<'EOF'\ncd x && swift test\nEOF", kind: kindTest, run: `swift test`, over: "mac"},

		// Light: normal shell work stays in the session.
		{cmd: `git status && git diff --stat`},
		{cmd: `grep -rn "parallelize" test/ | head`},
		{cmd: `cat test/test_helper.rb`},
		{cmd: `gh pr view 12 --json title`},
		{cmd: `ls -la && pwd`},
		{cmd: `go vet ./...`},
		{cmd: `go build ./...`},
		{cmd: `gofmt -l cmd internal`},
		{cmd: `bundle exec rubocop app/models/user.rb`},
		{cmd: `npx eslint src/app.ts`},
		{cmd: `ruff check src/`},
		{cmd: `cargo fmt --check`},
		{cmd: `npm ci`},
		{cmd: `docker ps`},
		{cmd: `cargo +nightly fmt --check`},
		{cmd: `cargo +nightly`},
		{cmd: `go -C tools build ./...`},
		{cmd: `npm --prefix web ci`},
		{cmd: `npm --prefix test ci`},
		{cmd: `pnpm --filter web lint`},
		{cmd: `docker --log-level warn ps`},
		// A full path or another daemon isn't there in a job.
		{cmd: `go -C /home/dev/app/tools test ./...`},
		{cmd: `npm --prefix=/home/dev/app/web test`},
		{cmd: `yarn --cwd ~/app/web test`},
		{cmd: `pnpm -C "$HOME/app/web" test`},
		{cmd: `docker compose -f /home/dev/ci.yml up -d`},
		{cmd: `docker --context lab run --rm alpine true`},
		{cmd: `docker --host=ssh://lab run --rm alpine true`},
		{cmd: `docker -Hssh://lab run --rm alpine true`},
		{cmd: `docker -c=lab compose -f ci.yml up`},
		{cmd: `podman -c=lab compose -f ci.yml up`},
		{cmd: `pnpm -C /home/dev/app --filter web exec vitest run`},
		{cmd: `docker --help run`},
		{cmd: `docker compose -f compose.test.yml ps`},
		{cmd: `docker compose -p run logs`},
		{cmd: `docker compose -f`},
		{cmd: `docker exec -it db psql`},
		{cmd: `ffprobe -v error out.mp4`},
		{cmd: `bin/rails routes | grep upload`},
		{cmd: `bin/rails db:migrate`},
		{cmd: `cargo test --help`},
		{cmd: `pytest --version`},
		{cmd: `ssh flow.local uptime`},
		{cmd: `ssh flow.local`},
		{cmd: `echo "run cargo test later"`},
		{cmd: `git commit -m "Run bin/rails test in Takt"`},
		{cmd: "cat > notes.md <<'EOF'\ncargo test\nbin/rails test test/system\nEOF"},
		{cmd: `grep -n "cargo build" README.md # cargo test`},
		{cmd: `make lint`},
		{cmd: `make -n test`},
		{cmd: `just --list`},
		{cmd: `go run ./cmd/tool`},
		{cmd: `playwright install chromium`},
		// Listing what it could run runs none of it.
		{cmd: `bin/rails -T test`},
		{cmd: `bin/rails --tasks test`},
		{cmd: `bundle exec rake -T`},
		{cmd: `rake -D test`},
		{cmd: `rails test --help`},
		{cmd: `rspec -h`},
		{cmd: `npm run`},
		{cmd: `yarn run`},
		{cmd: `npx playwright test --list`},
		{cmd: `npx jest --listTests`},
		{cmd: `pytest --collect-only -q`},
		{cmd: `cargo test --version`},
		// A compiler's listing still builds: heavy.
		{cmd: `cargo test --no-run`, kind: kindTest},
		{cmd: `cargo test -- --list`, kind: kindTest},
		{cmd: `go test -list . ./...`, kind: kindTest},
		{cmd: `docker compose run -T web bin/rails test`, kind: kindContainer},
		// Already through Takt.
		{cmd: `takt run --name "cww: chat_form_upload_test" -- ` + incident},
		{cmd: `cd ~/w && takt run --detach -- cargo test`},
		{cmd: `takt run --name "x: ssh" -- ssh mac cargo build`},
		{cmd: `takt wait 20261202-1 && takt logs 20261202-1 | tail`},
	}
	for _, c := range cases {
		f := Check(c.cmd, nil)
		switch {
		case c.kind == "" && f != nil:
			t.Errorf("%q: blocked as %s (%q)", c.cmd, f.Kind, f.Run)
		case c.kind != "" && f == nil:
			t.Errorf("%q: allowed, want %s", c.cmd, c.kind)
		case f != nil:
			want := c.run
			if want == "" {
				want = c.cmd
			}
			if f.Kind != c.kind || f.Run != want || f.Over != c.over {
				t.Errorf("%q: got %s %q over %q, want %s %q over %q", c.cmd, f.Kind, f.Run, f.Over, c.kind, want, c.over)
			}
		}
	}
}

func TestSuggestion(t *testing.T) {
	f := Check(incident, nil)
	got := Suggest(f, "chatwithwork")
	want := `takt run --name "chatwithwork: chat_form_upload_test and 4 more" -- ` + incident
	if got != want {
		t.Errorf("suggest:\n got %s\nwant %s", got, want)
	}
	f = Check(`PARALLEL_WORKERS=2 RAILS_ENV=test bin/rails test test/models/user_test.rb`, nil)
	if got := Suggest(f, "cww"); got != `takt run --name "cww: user_test" --env PARALLEL_WORKERS=2 --env RAILS_ENV=test -- bin/rails test test/models/user_test.rb` {
		t.Errorf("env: %s", got)
	}
	f = Check(`ssh mac 'cargo build --locked'`, nil)
	if r := Reason(f, "spotifast"); !strings.Contains(r, `takt run --name "spotifast: cargo build" -- cargo build --locked`) || !strings.Contains(r, "over ssh") || !strings.Contains(r, "--feature") {
		t.Errorf("ssh reason: %s", r)
	}
	f = Check(`ssh mac "cd app && xcodebuild test -scheme App"`, nil)
	if got := Suggest(f, "app"); !strings.Contains(got, "--feature darwin -- xcodebuild test -scheme App") {
		t.Errorf("xcodebuild needs a Mac: %s", got)
	}
}

func TestLocalPatterns(t *testing.T) {
	local := []string{"go test", "bin/rails test test/models/** test/controllers/*_test.rb", "bundle exec rspec spec/models/**"}
	cases := map[string]bool{
		`go test ./internal/hook`:                                                true,
		`go test ./...`:                                                          true,
		`bundle exec rspec spec/models/user_spec.rb`:                             true,
		`bundle exec rspec spec/system/upload_spec.rb`:                           false,
		`bin/rails test test/models/user_test.rb`:                                true,
		`./bin/rails test test/models/a/b_test.rb:12 test/controllers/x_test.rb`: true,
		`bin/rails test test/models/user_test.rb test/system/upload_test.rb`:     false,
		`bin/rails test test/controllers/admin/x_test.rb`:                        false, // * stays in its folder
		`bin/rails test`: false, // the whole suite
		`bin/rails test test/system/upload_test.rb`: false,
		`cargo test`:            false,
		`ssh mac go test ./...`: false, // local means this session
		`bin/rails test test/models/user_test.rb -n "/three/"`:                               false, // every other argument must match
		`PARALLEL_WORKERS=1 bin/rails test test/models/user_test.rb --verbose`:               true,
		`cd x && bin/rails test test/models/user_test.rb && bin/rails test test/system/a.rb`: false,
	}
	for cmd, allowed := range cases {
		if got := Check(cmd, local) == nil; got != allowed {
			t.Errorf("%q with %q: allowed %v, want %v", cmd, local, got, allowed)
		}
	}
}

func runHook(t *testing.T, in string, env map[string]string) string {
	t.Helper()
	// The tests of what the hook finds read its deny's reason; those of
	// the rewrite set TAKT_HOOK themselves.
	if _, set := env["TAKT_HOOK"]; !set {
		e := map[string]string{"TAKT_HOOK": "deny"}
		for k, v := range env {
			e[k] = v
		}
		env = e
	}
	var out bytes.Buffer
	PreTool(strings.NewReader(in), &out, func(k string) string { return env[k] })
	return out.String()
}

func event(cmd any, cwd string) string {
	b, _ := json.Marshal(map[string]any{
		"session_id": "s", "hook_event_name": "PreToolUse", "tool_name": "Bash", "cwd": cwd,
		"tool_input": map[string]any{"command": cmd, "description": "x"},
	})
	return string(b)
}

func TestPreToolDeniesWithTheTaktLine(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "chatwithwork")
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "takt.yml"), []byte("local: bin/rails test test/models/**\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var res output
	out := runHook(t, event(incident, filepath.Join(dir, "app")), nil)
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("%v: %q", err, out)
	}
	h := res.HookSpecificOutput
	if h.HookEventName != "PreToolUse" || h.PermissionDecision != "deny" || !strings.Contains(h.PermissionDecisionReason, `takt run --name "chatwithwork: chat_form_upload_test and 4 more" -- bin/rails test test/system/`) {
		t.Fatalf("%+v", h)
	}
	// takt.yml's local: lets the unit test run here.
	if out := runHook(t, event("bin/rails test test/models/user_test.rb", dir), nil); out != "" {
		t.Errorf("local pattern: %s", out)
	}
	// Codex sends argv.
	if out := runHook(t, event([]string{"bash", "-lc", "cargo test"}, dir), nil); !strings.Contains(out, `"deny"`) {
		t.Errorf("argv: %q", out)
	}
	// Inside a Takt job the command is the job's own work.
	if out := runHook(t, event(incident, dir), map[string]string{"TAKT_JOB_ID": "j"}); out != "" {
		t.Errorf("in a job: %s", out)
	}
}

// Whatever goes wrong, the hook says nothing and the command runs.
func TestPreToolFailsOpen(t *testing.T) {
	broken := filepath.Join(t.TempDir(), "p")
	_ = os.MkdirAll(filepath.Join(broken, ".git"), 0o755)
	_ = os.WriteFile(filepath.Join(broken, "takt.yml"), []byte("jobs: [\n"), 0o644)
	for name, in := range map[string]string{
		"empty":        "",
		"not json":     "cargo test",
		"no command":   `{"hook_event_name":"PreToolUse","tool_name":"Read","tool_input":{"file_path":"x"}}`,
		"odd command":  `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":{"x":1}}}`,
		"other event":  `{"hook_event_name":"PostToolUse","tool_name":"Bash","tool_input":{"command":"cargo test"}}`,
		"light":        event("git status", "/nonexistent"),
		"unclosed":     event(`echo "cargo test`, ""),
		"deep nesting": event(strings.Repeat("bash -c '", 50)+"ls", ""),
	} {
		if out := runHook(t, in, nil); out != "" {
			t.Errorf("%s: %q", name, out)
		}
	}
	// A takt.yml Takt can't read allows nothing extra, and the check goes on.
	if out := runHook(t, event("cargo test", broken), nil); !strings.Contains(out, "deny") {
		t.Errorf("broken takt.yml: %q", out)
	}
	var out bytes.Buffer
	PreTool(errReader{}, &out, os.Getenv)
	if out.Len() != 0 {
		t.Errorf("read error: %q", out.String())
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("broken pipe") }

// A git worktree's jobs are named after its repository.
func TestProjectNameInAWorktree(t *testing.T) {
	wt := filepath.Join(t.TempDir(), "agent-a1")
	_ = os.MkdirAll(wt, 0o755)
	_ = os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: /src/chatwithwork/.git/worktrees/agent-a1\n"), 0o644)
	if name, _, _, _ := projectAt(wt); name != "chatwithwork" {
		t.Errorf("name %q", name)
	}
}

// ANSI-C quoting with an escaped quote, $'a\'b', lost track of quotes, so
// a later single-quoted argument was read as code and the command denied.
func TestANSICQuoting(t *testing.T) {
	if f := Check(`probe $'a\'b'; probe 'export T=x && bin/rails test test/models/a_test.rb'`, nil); f != nil {
		t.Fatalf("a quoted argument read as code: %+v", f)
	}
	if f := Check(`printf $'x\'y\n'; cargo test`, nil); f == nil || f.Run != "cargo test" {
		t.Fatalf("the command after it: %+v", f)
	}
	if w := parse(`echo $'a\'b' c`)[0].texts(); len(w) != 3 || w[1] != "a'b" {
		t.Fatalf("words %q", w)
	}
}

// A syntax check runs none of the file: ruby -c of a spec isn't a test.
func TestSyntaxChecksStayInTheSession(t *testing.T) {
	for _, cmd := range []string{
		`ruby -c spec/x_spec.rb`,
		`$(mise where ruby)/bin/ruby -wc test/models/user_test.rb`,
		`node --check e2e/shoot.mjs`,
		`python3 -m py_compile tests/test_api.py`,
		`bash -n script/check`,
		`sh -n bin/ci`,
	} {
		if f := Check(cmd, nil); f != nil {
			t.Errorf("%q: denied as %s", cmd, f.Kind)
		}
	}
	for _, cmd := range []string{`ruby -Itest test/models/user_test.rb`, `ruby test/x_test.rb -c`, `bash -c 'cargo test'`} {
		if Check(cmd, nil) == nil {
			t.Errorf("%q: allowed", cmd)
		}
	}
}

func TestMoveProjectCommands(t *testing.T) {
	dir := gitRepo(t, "wrapper", map[string]string{"takt.yml": "move: [bin/ci, bash big.sh]\nlocal: bin/ci --help\nhook: deny\n", "big.sh": strings.Repeat("#", 70000)})
	for _, cmd := range []string{"./bin/ci --all", "bash big.sh", "env MODE=x bin/ci"} {
		f, project, mode, _ := deniedCommand("cd wrapper && "+cmd, filepath.Dir(dir), nil)
		if f == nil || f.Run != cmd || project != "wrapper" || mode != "deny" {
			t.Errorf("%s: %+v %s %s", cmd, f, project, mode)
		}
	}
	for _, cmd := range []string{"bin/ci --help", "takt run -- bin/ci", "bin/city"} {
		if f, _, _, _ := deniedCommand(cmd, dir, nil); f != nil {
			t.Errorf("%s: %+v", cmd, f)
		}
	}
}

// A task runner's target or a package script is the project's own name for
// its work: the hook doesn't guess what it runs. A project that wants one
// moved names it under move: in takt.yml.
func TestTaskRunnersMoveOnlyWhenListed(t *testing.T) {
	cmds := []string{"make test", "make", "just ci", "npm run e2e", "yarn build", "bun run dev"}
	plain := gitRepo(t, "plain", map[string]string{"takt.yml": "hook: deny\n"})
	for _, cmd := range cmds {
		if f, _, _, _ := deniedCommand(cmd, plain, nil); f != nil {
			t.Errorf("%s: moved without move: (%+v)", cmd, f)
		}
	}
	listed := gitRepo(t, "listed", map[string]string{"takt.yml": "move: [" + strings.Join(cmds, ", ") + "]\nhook: deny\n"})
	for _, cmd := range cmds {
		if f, _, _, _ := deniedCommand(cmd, listed, nil); f == nil || f.Run != cmd {
			t.Errorf("%s: not moved with move: (%+v)", cmd, f)
		}
	}
}
