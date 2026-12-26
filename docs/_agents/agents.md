---
layout: default
title: Use Takt with agents
nav_order: 1
seo:
  title: "Run multiple Claude Code and Codex sessions in parallel"
description: "Run Claude Code, Codex and their subagents in parallel without overloading your computer: they learn Takt on install and send it their builds and tests."
---

# Run Claude Code and Codex in parallel

Your Claude Code sessions can work in separate Git worktrees and still
start three test suites on the same laptop. If Codex starts a build too,
all four jobs compete for the same memory. Takt gives those jobs one
queue, even when the agents work in different projects.

[Install Takt]({{ '/installing/' | relative_url }}), open two fresh terminals
and start your agents as usual. Run `takt sessions` in another terminal
to check protection. With a local worker and coordinator, open the
[job dashboard]({{ '/dashboard/' | relative_url }}) and ask each agent
to run tests. Click a waiting job to see which resource it needs.

The [command hook]({{ '/hook/' | relative_url }}) moves supported builds
and tests into jobs. Each session also gets its own
[scratch space with automatic cleanup]({{ '/agent-cleanup/' | relative_url }}).

Takt can protect an agent, give it a private scratch folder and track its
[subscription limits]({{ '/accounts/' | relative_url }}) on one computer. Start with `takt panel`.
The Accounts view works without a coordinator. The Fleet view
shows the machines and jobs on your coordinator, including a single local worker.

## Start a session

After setup, open a new interactive shell. Use the usual command or start
the agent from Herdr. The launcher checks the commands available in each
new shell, so agents installed later can use the same setup.

| Agent | Command |
| --- | --- |
| Claude Code | `claude` |
| Codex | `codex` |
| Pi | `pi` |
| OpenCode | `opencode` |
| Copilot | `copilot` |
| Grok | `grok` |
| Antigravity | `agy` or `antigravity` |
| Cursor | `agent` or `cursor-agent` |
| Amp | `amp` |

`takt sessions` lists active agents and retained scratch folders.
`takt sessions --json` includes the launch account, working directory,
process ID, protection status and memory where available. These details
come from local scratch markers. Sessions with scratch disabled are absent.

`takt agent -- COMMAND` works from any shell. Use it for other agents,
noninteractive sessions, custom launchers or programs started by absolute
path. For a kept Herdr Core terminal, use `takt agent --herdr -- claude`.
The interactive Codex launcher supplies `--no-daemon` so other terminals
cannot share its process, profile and temporary folder. Set
`TAKT_CODEX_DAEMON=shared` to leave that choice to Codex, for example on
older versions. A shared server can retain a previous session's settings.

On Linux with a systemd user manager, each session runs in its own scope.
On macOS a watcher samples the process tree once per second and can stop a
child over budget. On Windows a Job Object caps committed memory. See
[session protection]({{ '/safety/' | relative_url }}) for the differences. Running
`takt protect --self` from an existing agent can protect it going forward.
It cannot change the environment the agent inherited.

## Codex cannot start its tool host

If Codex opens but commands fail with a missing `codex-code-mode-host`, check which Codex package your shell launches. For a manual installation from [OpenAI’s releases](https://github.com/openai/codex/releases), choose the full `codex-package-…` archive for your platform. Keep its directory structure intact. The standalone executable can lack helpers required by `--no-daemon`.

For an isolated launch, Takt first looks for `codex-code-mode-host` and `codex-exec-server` beside Codex. If either is missing, Takt checks the current bundle under `~/.codex/packages/app-server-daemon/`. It uses that bundle only if both helpers are executable and the Codex binary matches the one you selected byte for byte. Otherwise Takt leaves your command unchanged.

This check runs at launch. It downloads nothing, writes no files and keeps the selected account and session isolation. If the error persists, install the complete package and resume your session.

## Shell and Herdr setup

Run `takt herdr setup` as the user on the agent machine to add or repair
the launchers independently of fleet setup. Both Herdr TUI and Core can be
installed later. Connect Herdr to that machine and let Takt schedule builds.
The optional [Herdr panels]({{ '/herdr-panels/' | relative_url }}) use the same commands.

Herdr Desktop tabs and spaces load your shell on each launch. On Unix,
direct split commands and `hc run` inherit the launchers the next time Core
captures the login environment. A running Core keeps its previous PATH.
Use `hc run --keep -- takt agent -- claude` for immediate coverage.
Use `takt agent -- COMMAND` for absolute executable paths and custom
launchers. See [conversation recovery]({{ '/herdr-panels/#reopen-a-conversation-after-a-restart' | relative_url }})
for the hooks installed by `takt herdr setup`.

The installer appends one source line to the login shell's startup files.
Bash uses `~/.bashrc` and its login profile, Zsh uses `.zshrc` and `.zprofile`, Fish uses
`config.fish` and sh, Dash and KornShell use `~/.profile` for interactive
login shells. In PowerShell, Takt adds functions through the user's
PowerShell and WindowsPowerShell profiles. Profile loading must be enabled.
Takt keeps its launchers in `~/.local/share/takt/launchers`. Existing aliases
and functions take precedence. After changing login shells, run
`takt herdr setup` in the new shell. Set `TAKT_AGENTS=off` before starting
a shell to skip automatic wrapping and session-start protection. The command hook,
scratch and fleet information stay enabled. On Linux the session hook also
leaves an agent in a dedicated systemd scope started by another supervisor.
Use `takt protect --self` to explicitly request a move. For the separate agent-specific
integrations below, use `takt skill remove`.

## Send jobs to Takt

| You ask | The agent |
| :--- | :--- |
| "Add rate limiting and run the tests." | Writes the code, runs `takt run --name "api: tests" -- go test ./...`, waits, and reads the result line. |
| "Run the iOS tests." | Asks for `--feature xcode`. Takt picks a Mac with Xcode on the host or in a VM, waking it if it sleeps. |
| "Check this on Windows." | Asks for `--feature windows`. Takt chooses an eligible Windows host or a fresh VM. Project Windows setup requires a VM. |
| "Show me the site." | Runs `takt run --preview -- bin/dev`. The server starts at once on your computer, whatever is in the queue, and you get the address once the page answers. |
| "Run lint and tests in parallel." | Puts both in one `--group`, so a lint failure stops the tests. |

## Set up

The installer also adds skills, hooks and MCP servers to supported agents already present. Both `takt join` and a join line can add these integrations. The summary says which agents got what. `--no-agents` skips it.

| Agent | Skill | MCP server | Hook |
| :--- | :--- | :--- | :--- |
| Claude Code | `~/.claude/skills/takt` | `claude mcp add --scope user takt -- <takt> mcp` | `~/.claude/settings.json` |
| Codex | `~/.codex/skills/takt` | `codex mcp add takt -- <takt> mcp` | `~/.codex/hooks.json` |
| Cursor | `~/.cursor/skills/takt` | an entry in `~/.cursor/mcp.json` | |
| Hermes | `~/.hermes/skills/takt` | | `~/.hermes/config.yaml` |
| Antigravity | `~/.gemini/config/skills/takt` | | |
| Others reading `~/.agents` | `~/.agents/skills/takt` | | |

Start a new agent session afterwards. Sessions that were already open don't have the skill yet.

| To | Run |
| :--- | :--- |
| Teach an agent you installed later, or update what's there | `takt skill install` (`--no-mcp` skips the MCP server) |
| Take Takt's skill, hooks and MCP server back out, leaving your own | `takt skill remove` |
| Teach the agents of everyone who works on a repository | `takt init --agents`: it adds `.claude/skills/takt/SKILL.md` and a `## Takt` section in `AGENTS.md` |

`takt uninstall` also takes back exactly what Takt added. The repository has a Claude Code plugin with all of it too, in `plugins/claude-code`.

Agents on any joined machine submit to the whole fleet. See [How Takt works]({{ '/how-it-works/#agents-on-more-than-one-machine' | relative_url }}).

On Homebrew, Takt uses the stable link for its MCP server and hooks so they
keep working after an upgrade. If `takt skill status` shows an outdated MCP
server after `brew cleanup`, run `takt skill install` in your default profile.
It repairs the command Takt recorded for that agent. If the server shows
`broken`, update its command in the listed file to point to a working
`takt` executable. Keep your arguments and environment settings.

Set `CODEX_HOME` or `CLAUDE_CONFIG_DIR` to select a profile before running
`takt skill install`. The skill, hooks, MCP registration, status, doctor and
removal follow that profile. Repeat for each profile you use.

If `takt skill remove` can't remove an MCP server, Takt keeps its installation
record. Fix the reported problem and run the command again in the same profile.

### Trusting the hook in Codex

Codex runs a hook from `~/.codex/hooks.json` only once you trust it, and skips it until then. Takt can't record that trust for you.

So after Takt adds or changes its hooks, start `codex` and choose **Trust all and continue** when it says hooks need review. Or open `/hooks` and trust `takt hook pre-tool` and `takt hook session-start`. A one-off `codex exec --dangerously-bypass-hook-trust` runs hooks without trust, for that run only.

### Approving the hook in Hermes

Hermes runs a shell hook from `~/.hermes/config.yaml` only once you approve it, and skips it until then. Takt doesn't approve its own hooks for you.

So after Takt adds or changes its hooks, start `hermes chat` and approve `takt hook pre-tool` and `takt hook session-start` when it asks. `hermes hooks list` shows whether each one is approved. A gateway, cron or other session with nobody to ask never prompts: approve them once in `hermes chat` first.

## Check it's working

```sh
takt skill status
```

```text
Claude Code (found)
  skill   current      ~/.claude/skills/takt/SKILL.md
  mcp     registered   ~/.claude.json
  hook    current      ~/.claude/settings.json
Codex (found)
  hook    untrusted    ~/.codex/hooks.json: Codex runs them once you trust them in /hooks
```

| State | Means |
| :--- | :--- |
| `current`, `registered` | In place, and matches this Takt |
| `outdated` | From another version of Takt: `takt skill install` updates it |
| `missing` | Not there: `takt skill install` adds it |
| `untrusted` | Codex won't run the hook until you trust it in `/hooks` |
| `foreign` | Something else is at that path, and Takt leaves it alone |
| `unsupported` | This agent has no such thing |

It ends with the command that fixes what it found, and exits 1 when something needs fixing. `--json` gives the same for scripts. `takt hook check` checks the hooks alone, and `takt doctor` runs the same checks along with this machine's and the project's.

Then ask your agent to run the project's tests. It should run them with `takt run`, and the job shows up in `takt status` and on the dashboard.

## The hook

The skill tells agents what to send to Takt. The hooks make sure, even when an agent forgets: one protects each session as it starts and gives it a [scratch folder]({{ '/hook/#a-scratch-folder-for-each-session' | relative_url }}) that Takt removes later, the other moves heavy commands into Takt jobs. See [The hooks]({{ '/hook/' | relative_url }}) for what they do, how git hooks are handled, and how to turn them off.

## Projects need an image

A project's jobs run on any machine only when it has an image: a `.devcontainer/` or a `Dockerfile`. Without one, portable jobs need a Linux worker with MXC. Your agent adds one when it needs it. See [Project images]({{ '/images/' | relative_url }}).

## What an agent gets

- **Completion.** `takt run` waits and exits with the job's code. Use `--detach` to return immediately. MCP `run` always detaches. Subscribe to `takt://jobs/completions` before submitting work. This also covers `takt run --detach` and `takt submit` in the same local `takt agent` session or with the same explicit `TAKT_SESSION`. Separate sessions in a shared checkout stay independent. The CLI passes only a job ID through a temporary listener directory in the user’s Takt cache. On a resource update, read the resource for the latest 64 job IDs, states and exit codes in this session. Call `wait` with the job ID for logs and artifacts. For a queued job, MCP returns the full `wait_reason` alongside the short progress line when the coordinator knows why it is waiting. Clients without subscriptions can call `wait` directly, including after reconnecting.
- **Pages for you to look at.** `takt run --preview -- <server>` (MCP `run` with `preview`) starts a server at once on the computer the agent runs on, and prints its address once the page answers. It runs for 12 hours or until `takt cancel`. See [previews]({{ '/scheduling/#previews' | relative_url }}).
- **A line from a running job.** `takt logs <id> --until '<regex>'` (MCP `logs` with `until`) returns as soon as a line matches, such as a dev server's ready line.
- **Its own changes.** Each job ships the agent's working tree as a git snapshot, uncommitted changes included. Takt never touches your branches. `--with ../lib` ships another local repository beside it, for an app built against a library that isn't pushed yet.
- **Shared identical runs.** Two agents asking for the same command on the same snapshot, with the same features, environment and setup, share one run. Each gets its artifacts. `--no-cache` runs afresh.
- **Groups that fail fast.** Jobs with the same `--group` are cancelled on every machine as soon as one fails:

  ```sh
  UNIT=$(takt run --detach --group check-1 -- go test ./... | awk '{print $1}')
  LINT=$(takt run --detach --group check-1 -- golangci-lint run | awk '{print $1}')
  takt wait "$UNIT" & takt wait "$LINT" & wait
  ```

- **Sizing feedback.** The result line says what the job used against what it asked, with a hint when it asked for far too much. Leave the size out and Takt sizes the job from its history. `--cores` only tells the job's tools how many workers to start (`TAKT_CORES`): on Linux a job runs on every core.
- **Artifacts.** `--artifact <path, glob or folder>` copies files back to the working directory when the job ends, passed or failed. A failed job also brings back up to 10 screenshots its log names under `tmp/screenshots/` or `tmp/capybara/`.
- **Execution environment.** The CLI, `takt wait --json` and MCP results identify the selected environment after placement. For example, `execution` can say `container from .devcontainer/devcontainer.json` or `native macOS`. Read the original error in that context. Fix project dependencies in the image. Ask the owner about missing host tools or VM downloads before changing the machine.
- **Scripts that use Takt themselves.** A `takt run` inside a Takt job (a project's `bin/ci` that sends its steps to Takt) runs in that job, under its limits, unless it asks for something that job may lack.

`--here` runs directly on the submitting operating system. Drop it to request a different OS, even when this machine hosts a VM for that OS.

A `--here` job that starts containers runs its work in Docker's processes: its result says so, and the run sizes nothing. On Linux those containers still count toward its memory cap. See [containers a `--here` job starts]({{ '/safety/#containers-a---here-job-starts' | relative_url }}).

See the [CLI]({{ '/cli/' | relative_url }}) and [MCP]({{ '/mcp/' | relative_url }}) references for every flag and tool.
