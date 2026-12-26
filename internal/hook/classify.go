package hook

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Finding is a command that starts heavy work in the agent's session.
type Finding struct {
	Kind string   // what it starts: "a test runner", "a build", ...
	Run  string   // the command to hand Takt, as typed
	Env  []string // NAME=VALUE assignments it was typed with
	What string   // a short name for the job: a test file, "cargo test"
	Over string   // the host when it ran over ssh
	// Exported are the variables the line set before it (export A=x;
	// A=x;), by name: the suggestion passes them with --env NAME, so their
	// values (a token) never show in it.
	Exported []string
	// Dir is where the line cd'd before it, as typed: the job's --cwd.
	Dir string
	// At is that directory resolved, "" when Takt couldn't follow the cd:
	// the job's project is the repository there.
	At string
	// Poll is set for a sleep loop that waits on a Takt job (Kind is
	// kindPoll); JobID is the job it waits on, when it names one. ForLine
	// is set when the loop greps the job's log for a line partway through
	// (a ready line).
	Poll    bool
	JobID   string
	ForLine bool
	// Writes says the work writes into the working tree (a formatter
	// that fixes files, a snapshot update), which a job on a snapshot
	// can't bring back: it runs --here, in the checkout.
	Writes bool
	// Start and End are where the command sits in the line the agent
	// typed: from its first word after any shell keyword (if, do) to its
	// last. End is 0 when it sits where Takt can't rewrite it in place
	// (bash -c '...', a heredoc, ssh). RunAt is where Run starts: what
	// comes between Start and it (NAME=value, nohup, time) stays in front
	// of the takt run that replaces it.
	Start, End, RunAt int
	// DirFromCd says Dir is a cd earlier on the line, which a rewritten
	// line has already made.
	DirFromCd bool
	// Shim is the program a looked-through wrapper (TAKT_HOOK_WRAPPERS)
	// runs by name: the rewrite keeps the line as typed and puts a program
	// of that name first on its PATH, one that runs it as a Takt job.
	Shim string
	// ShimAt is where the wrapper sits in the line: the shim's PATH goes
	// right in front of it, after the line's own NAME=value words.
	ShimAt int
	// Wrapped says the command came after a looked-through wrapper.
	Wrapped bool
}

// Check returns the first command in src that starts heavy work, or nil.
// local are the project's takt.yml local: patterns, which stay allowed.
func Check(src string, local []string) *Finding {
	return CheckIn(src, local, "")
}

// CheckIn is Check for a command run in dir: a cd on the line is followed
// from there.
func CheckIn(src string, local []string, dir string) *Finding {
	k := &checker{local: local, dir: dir, vars: map[string]string{}}
	return k.check(src, "", 0)
}

// checker reads one command line in order: where it is (cd) and the
// variables it set, which a job moved out of it takes along.
type checker struct {
	local    []string
	move     func(string) []string
	dir      string            // where relative paths are, "" when unknown
	vars     map[string]string // NAME=value set earlier in the line
	cdTyped  string            // the last cd's directory as typed
	cdAt     string            // and resolved, "" when it couldn't be
	exported []string          // the names the line set, in order
	through  map[string]bool   // wrappers to look through (TAKT_HOOK_WRAPPERS)
	wrapped  bool              // the command being checked starts with one
	wrapAt   int               // and where, by word
}

func (k *checker) check(src string, over string, depth int) *Finding {
	if depth > 4 {
		return nil
	}
	cmds := parse(src)
	if f := pollLoop(cmds); f != nil {
		return f
	}
	for _, c := range cmds {
		if over == "" {
			k.note(c)
		}
		if f := k.checkCommand(c, over, depth); f != nil {
			if f.Over == "" && f.Dir == "" && f.Exported == nil {
				f.Dir = k.cdTyped
				if f.At == "" {
					f.At = k.cdAt
				}
				f.DirFromCd = f.Dir != ""
				f.Exported = append([]string(nil), k.exported...)
			}
			return f
		}
	}
	return nil
}

// Shell keywords and wrappers that run the command after them.
var keywords = map[string]bool{"then": true, "else": true, "elif": true, "do": true, "!": true, "{": true, "}": true, "if": true, "while": true, "until": true}

// wrappers maps a program that runs the rest of its words as a command to
// its options that take a value.
var wrappers = map[string]string{
	"sudo": "-u -g -C -D -h -p -r -t -U", "doas": "-u -C", "env": "-u -C -S --unset --chdir",
	"time": "-f -o", "nice": "-n", "nohup": "", "exec": "-a", "command": "", "builtin": "",
	"stdbuf": "-i -o -e", "ionice": "-c -n -p", "taskset": "", "choom": "-n -p", "chrt": "",
	"caffeinate": "-t -w", "xvfb-run": "-n -s -f -e -p --server-args --server-num", "unbuffer": "",
	"systemd-run":     "-p -u -E --unit --property --setenv --slice --working-directory -M --machine --description",
	"systemd-inhibit": "--what --who --why --mode", "xargs": "-a -d -E -I -L -n -P -s --max-args --max-procs",
	"dbus-run-session": "", "watch": "-n -d", "setsid": "",
}

// runners maps a program whose first word (or words) runs a command.
var runners = map[string][]string{
	"bundle": {"exec"}, "bundler": {"exec"}, "pnpm": {"exec", "dlx"}, "yarn": {"dlx", "exec"},
	"uv": {"run"}, "poetry": {"run"}, "pipenv": {"run"}, "pdm": {"run"}, "hatch": {"run"}, "rbenv": {"exec"},
	"rye": {"run"}, "conda": {"run"}, "mise": {"exec", "x"}, "asdf": {"exec"}, "direnv": {"exec"},
	"op": {"run"}, "op-cache": {"run"}, "dotenv": {}, "npx": {}, "bunx": {}, "pnpx": {}, "nix": {"develop", "shell"},
	"devbox": {"run"}, "foreman": {"run"}, "heroku": {"local:run"},
}

const composeOptions = "-f -p --file --project-name --profile --env-file --project-directory --ansi --parallel --progress"

// globalOptions maps a program to the options it takes before its
// subcommand that have a value: cargo --color always test runs test.
var globalOptions = map[string]string{
	"cargo": "-C -Z --color --config", "go": "-C",
	"npm": "-C -w --prefix --workspace", "pnpm": "-C -F --dir --filter --filter-prod", "yarn": "--cwd",
	"docker": "-l --config --log-level", "podman": "--log-level",
	"docker-compose": composeOptions, "podman-compose": composeOptions,
}

// fromSubcommand drops what stands between prog and its subcommand: its
// global options with their values, and cargo's toolchain (+nightly). It
// says false when an option names a place a job doesn't have: a folder or
// file by its full path, or another Docker daemon.
func fromSubcommand(prog string, args []string) ([]string, bool) {
	if prog == "cargo" && len(args) > 0 && strings.HasPrefix(args[0], "+") {
		args = args[1:]
	}
	options, ok := globalOptions[prog]
	if !ok {
		return args, true
	}
	n := min(skipOptions(args, 0, options), len(args))
	if (prog == "docker" || prog == "podman") && n < len(args) && args[n] == "compose" {
		n = min(skipOptions(args, n+1, composeOptions), len(args))
	}
	if namesOnlyHere(args[:n]) {
		return nil, false
	}
	return args[n:], true
}

func namesOnlyHere(options []string) bool { return slices.ContainsFunc(options, onlyHere.MatchString) }

// onlyHere matches a full path, alone or after --option=, and the options
// that pick another Docker or Podman daemon.
var onlyHere = regexp.MustCompile(`^(?:-[^=]*=)?(?:/|~|\$\{?(?:HOME|PWD)\b|[A-Za-z]:[\\/])|^-[Hc]|^--(?:host|context|connection|url)(?:=|$)`)

// runnerOptions are the options with a value that a runner takes before the
// word that runs a command: pnpm --filter web exec vitest.
const runnerOptions = "-C -F --cwd --dir --directory --env-file --account --project --filter --filter-prod"

// detach are wrappers a takt run line leaves out.
var detach = map[string]bool{"nohup": true, "time": true, "exec": true, "command": true, "builtin": true, "setsid": true}

var shells = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true, "fish": true}

var sshOptsWithValue = "-B -b -c -D -E -e -F -I -i -J -L -l -m -O -o -P -p -Q -R -S -W -w"

var assignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

func (k *checker) checkCommand(c command, over string, depth int) *Finding {
	w := c.texts()
	i := 0
	var env []string
	// The suggestion runs the command as typed, from its first word that
	// isn't an assignment (those become --env) or a word that only makes
	// sense in a shell (nohup, time, exec).
	start, leading := -1, true
	k.wrapped = false
	for i < len(w) {
		prog := progName(w[i])
		if start < 0 && !keywords[w[i]] && !(leading && assignment.MatchString(w[i])) && !detach[prog] {
			start = i
		}
		switch {
		case keywords[w[i]]:
			i++
		case leading && assignment.MatchString(w[i]):
			env = append(env, w[i])
			i++
		case prog == "takt":
			return nil // already through Takt
		case prog == "git":
			// Git and the hooks it runs need the checkout, the index and
			// its own arguments. A project sends a hook's heavy step to
			// Takt itself, with takt run in the hook.
			return nil
		case k.move != nil && start >= 0 && prog != "ssh" && prog != "autossh" && allowedLocally(w[i:], k.move(k.dir)):
			if over == "" && k.keptLocal(w, i, start) {
				return nil
			}
			f := &Finding{Kind: "a project command", Run: c.raw(start), Env: env, What: prog, Over: over, Wrapped: k.wrapped}
			// On a wrapper line, judge write-back as the built-in branch
			// would: for a rule after the wrapper (move: [jest]), or one for
			// the whole line (move: [rtk jest -u]), which runs as typed.
			switch {
			case k.wrapped:
				f.Writes = writesBack(prog, w[i+1:], env)
			case leading && k.through[w[i]] && i+1 < len(w) && plainProgram(c, i+1):
				f.Writes, f.Wrapped = writesBack(progName(w[i+1]), w[i+2:], env), true
			}
			if over == "" {
				k.placed(f, c, start, depth)
			}
			return f
		case leading && k.through[w[i]] && !k.wrapped && i+1 < len(w) && plainProgram(c, i+1):
			// A rewriting hook's wrapper (rtk cargo test), named as listed,
			// starting the command and followed by a plain program: judge
			// that program. Any other form goes on as without the setting.
			// The project's rule for the whole line decides first, before
			// anything inside the command does.
			if over == "" && allowedLocally(w[i:], k.local) {
				return nil
			}
			leading, k.wrapped, k.wrapAt = false, true, i
			i++
			start = i
		case hasKey(wrappers, prog):
			leading = false
			i = skipOptions(w, i+1, wrappers[prog])
			for prog == "env" && i < len(w) && assignment.MatchString(w[i]) {
				i++
			}
		case prog == "timeout":
			leading = false
			i = skipOptions(w, i+1, "-k -s --kill-after --signal") + 1 // and the duration
		case isRunner(w, i):
			leading = false
			i = skipRunner(w, i)
		case shells[prog]:
			if shellSyntaxCheck(w, i+1) {
				return nil // bash -n: reads the script, runs none of it
			}
			script, ok := shellScript(w, i+1)
			if ok {
				return k.check(script, over, depth+1)
			}
			if i+1 >= len(w) || strings.HasPrefix(w[i+1], "-") { // bash -s / bash <<EOF: reads the heredoc
				for _, h := range c.heredocs {
					if f := k.check(h, over, depth+1); f != nil {
						return f
					}
				}
			}
			return nil
		case prog == "ssh" || prog == "autossh":
			j := skipOptions(w, i+1, sshOptsWithValue)
			if j >= len(w) {
				return nil
			}
			host := w[j]
			if j+1 < len(w) {
				// ssh joins its words with spaces for the remote shell; read
				// them as typed too, for quotes meant for the remote side.
				if f := k.check(strings.Join(w[j+1:], " "), hostOf(host), depth+1); f != nil {
					return f
				}
				if f := k.check(c.raw(j+1), hostOf(host), depth+1); f != nil {
					return f
				}
				// ssh host bash -s <<'EOF': the remote shell reads the heredoc.
				if _, ok := shellScript(w, j+2); !shells[progName(w[j+1])] || ok || len(positional(w[j+2:])) > 0 {
					return nil
				}
			}
			for _, h := range c.heredocs {
				if f := k.check(h, hostOf(host), depth+1); f != nil {
					return f
				}
			}
			return nil
		default:
			kind, what := classify(prog, w[i+1:])
			if kind == "" {
				return nil
			}
			if over == "" && k.keptLocal(w, i, start) {
				return nil
			}
			f := &Finding{Kind: kind, Run: c.raw(start), Env: env, What: what, Over: over, Writes: writesBack(prog, w[i+1:], env), Wrapped: k.wrapped}
			if over == "" {
				k.placed(f, c, start, depth)
			}
			return f
		}
	}
	return nil
}

// keptLocal says whether the project's local: rules keep the command at i
// here (start where the suggestion runs from), or the wrapper line it is in.
func (k *checker) keptLocal(w []string, i, start int) bool {
	return allowedLocally(w[i:], k.local) || allowedLocally(w[start:], k.local) || k.wrapped && allowedLocally(w[k.wrapAt:], k.local)
}

// plainProgram says whether word j of c is a program a wrapper finds on
// PATH and runs as it is: a plain, unquoted name, not an option, and not a
// launcher, runner or shell, which could change the environment or run
// another command.
func plainProgram(c command, j int) bool {
	wd := c.words[j]
	p := wd.text
	return p != "" && !strings.HasPrefix(p, "-") && !strings.Contains(p, "/") && c.src[wd.start:wd.end] == p && !assignment.MatchString(p) &&
		!builtinLauncher(p)
}

// builtinLauncher says whether the classifier already runs past p to the
// command after it: such a name is never looked through as a wrapper.
func builtinLauncher(p string) bool {
	_, runner := runners[p]
	return runner || keywords[p] || hasKey(wrappers, p) || detach[p] || p == "timeout" || shells[p]
}

// placed notes where f's command c sits in the line the agent typed, when
// it sits there itself (depth 0), so the hook can rewrite it in place.
func (k *checker) placed(f *Finding, c command, start, depth int) *Finding {
	if depth != 0 || start < 0 || start >= len(c.words) {
		return f
	}
	first := 0
	for first < len(c.words) && keywords[c.words[first].text] {
		first++
	}
	if first > start {
		return f
	}
	if k.wrapped {
		f.Shim, f.ShimAt = c.words[start].text, c.words[k.wrapAt].start
	}
	f.Start, f.RunAt, f.End = c.words[first].start, c.words[start].start, c.words[len(c.words)-1].end
	return f
}

// writesBack says whether a heavy command writes what it produces into
// the working tree for the agent to keep: a test run that updates its
// snapshots, golden files or recorded fixtures. Such a run goes --here.
func writesBack(prog string, args, env []string) bool {
	for _, a := range args {
		switch a {
		case "--updateSnapshot", "--update-snapshots", "--update-snapshot", "--snapshot-update", "--update-golden", "-update", "--update", "-update-golden", "--record":
			return true
		case "-u":
			if prog == "jest" || prog == "vitest" || prog == "bun" {
				return true
			}
		}
	}
	if prog == "cargo" && first(args) == "insta" {
		return true
	}
	for _, e := range env {
		name, _, _ := strings.Cut(e, "=")
		up := strings.ToUpper(name)
		if strings.Contains(up, "UPDATE") || strings.Contains(up, "RECORD") || strings.Contains(up, "SNAPSHOT") || strings.Contains(up, "GOLDEN") {
			return true
		}
	}
	return false
}

func hasKey(m map[string]string, k string) bool { _, ok := m[k]; return ok }

// progName is a program's name as the table knows it: bin/dev for a
// project's bin/dev, else its base name (bin/rails is rails).
func progName(p string) string {
	dir, base := path.Split(p)
	if (dir == "bin/" || strings.HasSuffix(dir, "/bin/")) && base == "dev" {
		return "bin/dev"
	}
	return base
}

// skipOptions steps over options from i: those in withValue take the next
// word. It stops at the first word that isn't an option, or after --.
func skipOptions(w []string, i int, withValue string) int {
	takes := strings.Fields(withValue)
	for i < len(w) {
		a := w[i]
		if a == "--" {
			return i + 1
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			return i
		}
		i++
		if !strings.Contains(a, "=") {
			for _, t := range takes {
				if a == t {
					i++
					break
				}
			}
		}
	}
	return i
}

func isRunner(w []string, i int) bool {
	subs, ok := runners[progName(w[i])]
	if !ok {
		return false
	}
	if len(subs) == 0 {
		return true
	}
	j := skipOptions(w, i+1, runnerOptions)
	if j >= len(w) || namesOnlyHere(w[i+1:j]) {
		return false
	}
	for _, s := range subs {
		if w[j] == s {
			return true
		}
	}
	return false
}

// skipRunner steps over `bundle exec`, `npx -y`, `mise exec node@22 --` and
// the like, to the command they run.
func skipRunner(w []string, i int) int {
	prog := progName(w[i])
	i++
	if len(runners[prog]) > 0 {
		i = skipOptions(w, i, runnerOptions) + 1
	}
	switch prog {
	case "mise", "asdf", "devbox", "op", "op-cache", "dotenv", "nix":
		// Everything up to -- is theirs (tools, env files, a flake), when there is one.
		for j := i; j < len(w); j++ {
			if w[j] == "--" || (prog == "nix" && (w[j] == "-c" || w[j] == "--command")) {
				return j + 1
			}
		}
		return skipOptions(w, i, "--env-file -f")
	case "npx", "bunx", "pnpx":
		return skipOptions(w, i, "-p --package -c --call")
	case "direnv":
		return i + 1 // the directory
	}
	return skipOptions(w, i, "--with --python --env-file -p --package")
}

// shellScript finds the script in `bash -c '...'`, `bash -lc '...'`.
func shellScript(w []string, i int) (string, bool) {
	for ; i < len(w); i++ {
		a := w[i]
		if a == "-c" || (strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.HasSuffix(a, "c")) || a == "--command" {
			if i+1 < len(w) {
				return w[i+1], true
			}
			return "", false
		}
		if !strings.HasPrefix(a, "-") {
			return "", false
		}
	}
	return "", false
}

func hostOf(h string) string {
	if at := strings.LastIndexByte(h, '@'); at >= 0 {
		h = h[at+1:]
	}
	return h
}

// positional are the words that aren't options.
func positional(args []string) []string {
	var out []string
	for _, a := range args {
		if !strings.HasPrefix(a, "-") && !assignment.MatchString(a) {
			out = append(out, a)
		}
	}
	return out
}

func asksForHelp(args []string) bool {
	for _, a := range args {
		switch a {
		case "--help", "-h", "--version", "-V", "-version":
			return true
		}
	}
	return false
}

// onlyLists says whether prog with args only lists what it could run:
// rake -T, bin/rails -T test, jest --list, playwright test --list. A
// compiler's listing (cargo test -- --list, go test -list, dotnet test
// --list-tests) still builds everything first, so it isn't one.
func onlyLists(prog string, args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		switch prog {
		case "rake", "rails":
			switch a {
			case "-T", "--tasks", "-D", "--describe", "-W", "--where", "-P", "--prereqs":
				return true
			}
			if strings.HasPrefix(a, "--tasks=") || strings.HasPrefix(a, "--describe=") || strings.HasPrefix(a, "--where=") {
				return true
			}
		case "cargo", "go", "dotnet", "swift", "gradle", "gradlew", "mvn", "mvnw", "bazel", "bazelisk", "xcodebuild", "docker", "podman", "docker-compose", "podman-compose":
			return false
		default:
			if a == "--list" || a == "--listTests" || a == "--collect-only" || a == "--co" {
				return true
			}
		}
	}
	return false
}

func first(args []string) string {
	if p := positional(args); len(p) > 0 {
		return p[0]
	}
	return ""
}

const (
	kindTest      = "a test runner"
	kindBuild     = "a build"
	kindContainer = "a container"
	kindBrowser   = "a browser"
	kindServer    = "a server"
	kindDatabase  = "a database"
	kindRender    = "a render"
	kindEval      = "an eval"
	kindEmulator  = "an emulator"
)

// classify says what prog with args starts, and a short name for it; ""
// when it is light.
func classify(prog string, args []string) (kind, what string) {
	if asksForHelp(args) {
		return "", ""
	}
	args, movable := fromSubcommand(prog, args)
	if !movable {
		return "", ""
	}
	sub := first(args)
	if onlyLists(prog, args) || sub == "help" || sub == "version" || syntaxCheck(prog, args) {
		return "", ""
	}
	named := func(k string) (string, string) { return k, prog + " " + sub }
	tests := func() (string, string) { return kindTest, testName(prog, sub, args) }
	switch prog {
	case "rails":
		switch {
		case sub == "test" || sub == "t" || strings.HasPrefix(sub, "test:") || sub == "spec":
			return tests()
		case sub == "server" || sub == "s":
			return named(kindServer)
		case strings.HasPrefix(sub, "eval"):
			return named(kindEval)
		}
	case "rake":
		switch {
		case sub == "" || sub == "default" || sub == "test" || sub == "spec" || strings.HasPrefix(sub, "test:") || strings.HasPrefix(sub, "spec:"):
			return tests()
		case strings.HasPrefix(sub, "eval"):
			return named(kindEval)
		}
	case "rspec", "pytest", "py.test", "tox", "nox", "phpunit", "pest", "jest", "mocha", "ava", "karma",
		"gotestsum", "ctest", "cucumber", "behave", "minitest", "testrb", "busted", "bats",
		"rspec-queue", "minitest-queue", "testunit-queue", "cucumber-queue": // test-queue
		return tests()
	case "ruby":
		for _, a := range positional(args) {
			if strings.HasSuffix(a, "_test.rb") || strings.HasSuffix(a, "_spec.rb") || strings.HasPrefix(a, "test/") {
				return kindTest, testName(prog, a, args)
			}
		}
	case "python", "python3":
		for i, a := range args {
			if a == "-m" && i+1 < len(args) {
				switch args[i+1] {
				case "pytest", "unittest", "tox", "nox":
					return kindTest, testName(prog, first(args[i+2:]), args[i+2:])
				}
				return "", ""
			}
		}
		if p := positional(args); len(p) > 1 && path.Base(p[0]) == "manage.py" {
			switch p[1] {
			case "test":
				return kindTest, "manage.py test"
			case "runserver":
				return kindServer, "manage.py runserver"
			}
		}
	case "node", "deno", "bun":
		for _, a := range args {
			if a == "--test" {
				return tests()
			}
		}
		if sub == "test" {
			return tests()
		}
	case "npm", "yarn", "pnpm":
		// The package manager's own test command. What its other scripts
		// start is the project's to say, under move: in takt.yml.
		if sub == "test" || prog == "npm" && (sub == "t" || sub == "tst") {
			return kindTest, prog + " test"
		}
	case "vitest":
		if sub == "" || sub == "run" || sub == "watch" || strings.Contains(sub, "/") || strings.Contains(sub, ".") {
			return tests()
		}
	case "playwright":
		if sub != "" && sub != "install" && sub != "install-deps" && sub != "show-report" && sub != "show-trace" && sub != "merge-reports" {
			if sub == "test" {
				return tests()
			}
			return named(kindBrowser)
		}
	case "cypress":
		if sub == "run" || sub == "open" {
			return named(kindBrowser)
		}
	case "chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "chrome", "firefox", "headless_shell", "chrome-headless-shell", "microsoft-edge":
		return kindBrowser, prog
	case "cargo":
		switch sub {
		case "test", "t", "nextest", "bench", "llvm-cov", "tarpaulin", "mutants", "fuzz", "miri":
			return kindTest, "cargo " + sub
		case "build", "b", "check", "c", "clippy", "run", "r", "doc", "install", "xwin", "zigbuild", "leptos", "tauri", "ndk", "apk", "bundle":
			return named(kindBuild)
		}
	case "go":
		if sub == "test" {
			return tests()
		}
	case "swift":
		switch sub {
		case "test":
			return tests()
		case "build", "run":
			return named(kindBuild)
		}
	case "dotnet":
		switch sub {
		case "test":
			return tests()
		case "build", "run", "publish":
			return named(kindBuild)
		}
	case "mix":
		switch sub {
		case "test":
			return tests()
		case "phx.server":
			return named(kindServer)
		case "compile", "release":
			return named(kindBuild)
		}
	case "flutter":
		switch sub {
		case "test":
			return tests()
		case "build", "run", "drive":
			return named(kindBuild)
		}
	case "php":
		if sub == "artisan" && len(positional(args)) > 1 {
			switch positional(args)[1] {
			case "test", "dusk":
				return kindTest, "artisan " + positional(args)[1]
			case "serve":
				return kindServer, "artisan serve"
			}
		}
	case "gradle", "gradlew", "mvn", "mvnw", "sbt", "bazel", "bazelisk", "buck2", "ninja", "xcodebuild", "nix-build", "meson", "scons":
		// Their own subcommands that only list or configure: never a build.
		if prog == "xcodebuild" {
			for _, a := range args {
				if a == "-list" || a == "-showsdks" || a == "-showBuildSettings" || a == "-showdestinations" {
					return "", ""
				}
			}
		}
		if (prog == "gradle" || prog == "gradlew") && (sub == "tasks" || sub == "--stop" || sub == "projects" || sub == "dependencies") {
			return "", ""
		}
		if (prog == "bazel" || prog == "bazelisk" || prog == "buck2") && sub != "build" && sub != "test" && sub != "run" && sub != "coverage" {
			return "", ""
		}
		if prog == "meson" && sub != "compile" && sub != "test" {
			return "", ""
		}
		if sub == "test" || strings.Contains(sub, "test") {
			return tests()
		}
		if sub == "" {
			return kindBuild, prog
		}
		return named(kindBuild)
	case "cmake":
		for _, a := range args {
			if a == "--build" {
				return kindBuild, "cmake --build"
			}
		}
	case "zig":
		if sub == "build" || sub == "test" {
			return named(kindBuild)
		}
	case "docker", "podman", "nerdctl", "buildah":
		subs := positional(args)
		if prog == "buildah" && sub != "" && sub != "bud" && sub != "build" {
			return "", ""
		}
		for _, s := range subs {
			switch s {
			case "build", "bud", "bake", "run", "up", "create":
				return kindContainer, prog + " " + s
			case "buildx", "compose", "container", "image", "builder":
				continue
			}
			break // docker exec, ps, images...: light
		}
	case "docker-compose", "podman-compose":
		switch sub {
		case "up", "run", "build", "start", "create":
			return named(kindContainer)
		}
	case "nix":
		switch sub {
		case "build", "flake":
			if sub == "flake" && first(args[1:]) != "check" {
				return "", ""
			}
			return named(kindBuild)
		}
	case "bin/dev", "overmind", "hivemind", "puma", "unicorn", "rackup", "sidekiq", "uvicorn", "gunicorn", "hypercorn", "jekyll", "hugo", "wrangler", "next", "nuxt", "astro", "webpack", "webpack-dev-server", "vite", "ng", "expo", "react-native", "storybook":
		switch prog {
		case "bin/dev", "puma", "unicorn", "rackup", "sidekiq", "uvicorn", "gunicorn", "hypercorn", "webpack-dev-server", "storybook":
			return kindServer, prog
		case "overmind", "hivemind":
			if sub == "start" || sub == "s" || prog == "hivemind" {
				return kindServer, prog
			}
		case "jekyll", "hugo":
			switch sub {
			case "serve", "server", "s":
				return named(kindServer)
			}
		case "wrangler":
			if sub == "dev" {
				return named(kindServer)
			}
		case "next", "nuxt", "astro", "ng", "vite", "webpack":
			switch sub {
			case "", "dev", "serve", "start", "preview":
				return kindServer, strings.TrimSpace(prog + " " + sub)
			case "build":
				return named(kindBuild)
			case "test", "e2e":
				return tests()
			}
		case "expo", "react-native":
			if strings.HasPrefix(sub, "run") || sub == "start" {
				return named(kindBuild)
			}
		}
	case "foreman":
		if sub == "start" || sub == "s" {
			return named(kindServer)
		}
	case "flask":
		if sub == "run" {
			return named(kindServer)
		}
	case "postgres", "postmaster", "mysqld", "mariadbd", "redis-server", "mongod", "clickhouse-server":
		return kindDatabase, prog
	case "pg_ctl", "pg_ctlcluster":
		if sub == "start" || (len(positional(args)) > 2 && positional(args)[2] == "start") {
			return kindDatabase, prog + " start"
		}
	case "emulator", "qemu-system-x86_64", "qemu-system-aarch64":
		return kindEmulator, prog
	case "xcrun":
		if p := positional(args); len(p) > 1 && p[0] == "simctl" && p[1] == "boot" {
			return kindEmulator, "simctl boot"
		}
	case "hyperframes", "remotion":
		if sub == "render" {
			return named(kindRender)
		}
	case "hf-render":
		return kindRender, prog
	case "blender":
		for _, a := range args {
			if a == "-b" || a == "--background" {
				return kindRender, "blender"
			}
		}
	case "promptfoo", "inspect", "deepeval", "lm_eval", "lm-eval":
		if sub == "eval" || sub == "test" || prog == "lm_eval" || prog == "lm-eval" {
			return kindEval, strings.TrimSpace(prog + " " + sub)
		}
	}
	return "", ""
}

// syntaxCheck says whether prog with args only checks a file's syntax
// (ruby -c, node --check, python -m py_compile), which runs none of it.
func syntaxCheck(prog string, args []string) bool {
	for i, a := range args {
		if !strings.HasPrefix(a, "-") {
			if prog == "ruby" || strings.HasPrefix(prog, "node") {
				return false // the script and its own arguments from here
			}
			continue
		}
		switch prog {
		case "ruby":
			if rubyCheckFlag.MatchString(a) {
				return true // -c, -wc, -cw
			}
		case "node", "deno", "bun":
			if a == "--check" || a == "-c" {
				return true
			}
		case "python", "python3":
			if a == "-m" && i+1 < len(args) && (args[i+1] == "py_compile" || args[i+1] == "compileall") {
				return true
			}
		}
	}
	return false
}

var rubyCheckFlag = regexp.MustCompile(`^-[wvd]*c[wvd]*$`)

// shellSyntaxCheck says whether a shell's options are -n (read the script,
// run none of it).
func shellSyntaxCheck(w []string, i int) bool {
	for ; i < len(w) && strings.HasPrefix(w[i], "-") && !strings.HasPrefix(w[i], "--"); i++ {
		if strings.Contains(w[i], "n") && !strings.Contains(w[i], "c") {
			return true
		}
	}
	return false
}

// testName names a test job after the first file it runs, else the runner.
func testName(prog, sub string, args []string) string {
	var files []string
	for _, a := range positional(args) {
		if strings.ContainsAny(a, "/.") && a != "." && a != "./..." {
			files = append(files, a)
		}
	}
	if len(files) == 0 {
		if sub != "" && !strings.ContainsAny(sub, "/.") {
			return prog + " " + sub
		}
		return prog
	}
	name := files[0]
	if i := strings.IndexByte(name, ':'); i > 0 {
		name = name[:i]
	}
	name = strings.TrimSuffix(path.Base(name), path.Ext(name))
	if len(files) > 1 {
		name += fmtMore(len(files) - 1)
	}
	return name
}

func fmtMore(n int) string { return " and " + strconv.Itoa(n) + " more" }
