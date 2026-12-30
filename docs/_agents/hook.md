---
layout: default
title: The hooks
seo:
  title: "Takt's hooks for Claude Code and Codex"
nav_order: 2
description: "Takt's Claude Code and Codex hooks protect each session, give it a scratch folder, and move builds and tests out of the session into Takt jobs. What they move, and how to turn them off."
---

# The hooks

Takt adds two hooks to Claude Code, Codex and Hermes. The session-start hook protects each session, gives it a scratch folder and tells the agent about the fleet. The command hook moves heavy work out of the session into Takt jobs. The skill tells agents what to send to Takt; the hooks make sure, even when an agent forgets.

## When a session starts

`takt hook session-start` protects the new session, so that when memory runs short, Takt's jobs stop before it (on Linux). On macOS and Windows it checks the agent's memory cap. A Linux session might receive the following context.

```text
Takt: this session is protected: when memory runs short, Takt's jobs stop before it. 4 of the fleet's 9 machines are ready for jobs.
Takt: webapp has an image (.devcontainer/devcontainer.json), so its jobs run on any machine that fits.
```

When the project has no image, the second line says to create `.devcontainer/` before running jobs, since portable jobs otherwise require an offline Linux MXC sandbox. See [Project images]({{ '/images/' | relative_url }}).

## A scratch folder for each session

Agents left to themselves make a new folder under `~/.cache` or `/tmp` for each task (a clone, a worktree, screenshots) and never remove it. So the session hook gives each session a folder of its own and says so:

```text
Takt: this session's scratch folder is /home/you/.cache/takt/scratch/445f92d67f29 ($TAKT_SCRATCH, and TMPDIR for your commands). Put temporary files, clones and worktrees there, never in a new folder under ~/.cache or /tmp: ...
```

| What | How |
| :--- | :--- |
| Where the folders live | The user cache under `takt/scratch`, or the folder `TAKT_SCRATCH_DIR` names, such as one on a bigger disk |
| What the agent's commands see | The [agent launcher]({{ '/agents/' | relative_url }}) sets `TAKT_SCRATCH`, `TMPDIR`, `TEMP` and `TMP` before startup. A hook alone can export the folder to Claude shell commands and tell Codex the path |
| When a folder goes | After three days without activity, once its process is gone. Each launcher invocation gets a new directory. Each new session removes the folders past their time, and [`takt gc`]({{ '/cli/#takt-gc' | relative_url }}) does it now |
| Detached local jobs | Takt keeps a session folder used as a local job’s working directory, `TAKT_SCRATCH` or `TMPDIR`, or named by absolute path in its command or environment while that job is queued or running. If the coordinator is unavailable, cleanup keeps leased folders until it can check again. |
| What stays | A checkout with uncommitted changes, a stash, or commits that are on no remote. `takt gc` names its folder, and [clears the rest of it]({{ '/agent-cleanup/' | relative_url }}) after two weeks |

The hook turns away `mkdir`, `git clone`, `git worktree add`, and Claude Code's Write tool when the path would create a new entry under `~/.cache`, `/tmp`, or `/var/tmp`. The agent gets its scratch folder path. Existing entries, such as a browser's or package manager's cache, stay usable.

This steers agents, and it is no sandbox: a script that makes folders itself still can.

## What the command hook does

When an agent starts heavy work in its own session, such as a test suite or a build, the hook moves that command into a Takt job. Pipes and redirections still act on this machine, and the line exits with the job's exit code. It runs for every session, subagents and headless `claude -p` runs included.

```text
bundle exec rspec spec/upload_spec.rb | tail -20 > out.txt
```

runs as

```text
takt run --name "webapp: upload_spec" --from-hook command -- bundle exec rspec spec/upload_spec.rb | tail -20 > out.txt
```

Before it runs, the agent reads that the command was moved into a Takt job, which runs its uncommitted changes and may take a few minutes on its first run. The job's first line names it: `takt: ran this as Takt job <id>`.

It is a `PreToolUse` hook on the shell tool, `takt hook pre-tool`. In Claude Code, the rewritten line goes through the session's usual permission prompts. Codex takes a rewritten command only together with an allow, so there the hook allows it.

## What it moves

| Moved into a Takt job | Runs as usual |
| :--- | :--- |
| Test runners, even for one file: `bin/rails test`, `rspec`, `cargo test`, `go test`, `pytest`, `npm test`, `vitest`, `playwright test`, `xcodebuild` | `git`, `gh`, `grep`, `cat`, `sed`, `ls` and other reading and searching |
| Builds: `cargo build`/`check`/`clippy`/`run`, Gradle, Maven, Bazel, `swift build` | `go build`, `go vet`, `go run`, `gofmt`, `cargo fmt` |
| Containers: `docker`/`podman` `build`, `run`, `compose up` | `docker ps`, `docker exec`, `docker logs` |
| Browsers (`chromium`, `playwright`, `cypress`), servers (`bin/dev`, `rails server`, `vite`), databases, emulators | Linters and formatters on files: `rubocop`, `eslint`, `ruff` |
| Renders (`hyperframes render`, `blender -b`) and evals (`promptfoo eval`) | `npm ci`, `ffprobe`, `--help` and `--version` of anything, and listings that run nothing (`rake -T`, `bin/rails -T`, `playwright test --list`) |
| | Anything already through Takt: `takt run ...`, `takt wait` |

What carries over into the job:

| On the line | In the job |
| :--- | :--- |
| A `cd` earlier on the line | The same folder |
| Variables set before the command | Passed with `--env NAME`, so their values never show |
| `xcodebuild` | `--feature darwin` |
| A run that writes back into the checkout: `jest -u`, `--update-snapshots`, `-update`, `cargo insta`, `UPDATE_SNAPSHOTS=1` | Runs `--here`, in the checkout itself |

The hook looks through `&&`, pipes, `bash -c '...'`, heredocs, `bundle exec`, `npx`, `uv run`, `timeout`, `nohup`, `setsid` and the like. It finds the subcommand after a program's own options too: `cargo +nightly test`, `npm --prefix web test`, `docker compose -f ci.yml up`.

It judges a command by the program it starts. It never opens a script the command runs or guesses from a task-runner target or a package script's name: `bash ci.sh`, `./bin/ci`, `node shoot.mjs`, `make test`, `just ci` and `npm run e2e` run as usual. A project names its own wrappers, scripts and targets under [`move`]({{ '/takt-yml/#project-commands-that-need-a-job' | relative_url }}) in `takt.yml`, and the hook moves those.

A command inside a Takt job is the job's own work and runs. If the hook can't read the event, it lets the command run. So does every command of a session that sees no fleet: one on a machine that hasn't joined, or one with a HOME of its own, such as a bot's sandbox.

## Git hooks

Takt leaves git commands alone. `git commit` and `git push` run as typed, in the checkout, and Git runs every hook with the real index and arguments. Takt does not read hook files or the configuration of Lefthook, Overcommit, Husky or the pre-commit framework.

A hook that starts a test suite or a build sends that step to Takt itself:

```sh
#!/bin/sh
# .git/hooks/pre-commit, or the command of a Lefthook, Overcommit or Husky step
bundle exec rubocop
takt run --name "webapp: pre-commit specs" -- bundle exec rspec
```

Git and the light checks run in the checkout with the staged files. Only the suite becomes a job, on any machine with room, on a snapshot of the working tree with uncommitted changes included. Its exit code decides the commit as before. This works the same for an agent's commit and for yours.

When no coordinator answers, `takt run` runs the step in the checkout and says so, so an unreachable fleet never blocks a commit. Contributors without Takt need the plain command, so a shared repository wraps the line:

```sh
if command -v takt >/dev/null; then
  takt run -- bundle exec rspec
else
  bundle exec rspec
fi
```

A hook that keeps its suite to itself runs it wherever Git runs: in an agent's session, under that session's memory cap.

## When it denies instead

Where a line can't be rewritten in place, the hook denies it and gives the exact command to run:

| The line | The agent gets |
| :--- | :--- |
| Heavy work inside `bash -c '...'` or a heredoc, or over `ssh` | The `takt run` line to use |
| A sleep loop that waits on a Takt job | `takt wait <id>` |
| A loop that greps `takt logs <id>` for a line | `takt logs <id> --until '<regex>'`, with the job's id, for the agent to put its own pattern in |

```text
Takt: this starts a test runner in your session. [...] Run it as:

  takt run --name "webapp: upload_test" -- bin/rails test test/system/upload_test.rb
```

To have the hook deny every heavy command instead of moving it, set `TAKT_HOOK=deny` in the environment (every project), or `hook: deny` in a project's [`takt.yml`]({{ '/takt-yml/' | relative_url }}).

## With another hook that rewrites commands

Another hook can rewrite a command before Takt's sees it. [rtk](https://github.com/rtk-ai/rtk), for one, turns `cargo test` into `rtk cargo test` to trim its output, and the hook doesn't take `rtk` for a test runner. List such wrappers in `TAKT_HOOK_WRAPPERS` in the agent's environment, separated by spaces or commas:

```sh
export TAKT_HOOK_WRAPPERS=rtk
```

The hook also reads names, one a line, from `~/.config/takt/hook-wrappers` and `/etc/takt/hook-wrappers`, so a service such as a Hermes gateway needs no variable. On NixOS and nix-darwin, `services.takt.hookWrappers = ["rtk"];` writes the machine's file.

The hook then judges the command right after a listed wrapper. When that command is heavy, it leaves the line as it was and puts a folder first on its `PATH` that holds a program of that name, which runs it as a Takt job. The wrapper still runs in the session, with its own arguments: `rtk go test ./...` runs `go test -json ./...` as the job, and rtk trims the job's output. The job never runs the wrapper, so its image needs none. The hook looks through a wrapper only in the form such hooks write: the wrapper starts the command, after any `NAME=value`, and a plain program name follows it. Any other line with the wrapper (a launcher, runner or shell after it, a path, another program in front) is left as it was without the setting. Names the hook already runs past itself, such as `env`, `nice` or `npx`, are ignored in the list. The hook decides whether the job writes back into the checkout from the command as typed, not from arguments the wrapper adds. A project's `move:` or `local:` rule for the whole line, wrapper included, works as before; a rule for the command after the wrapper applies to it too.

## When a session is at its memory cap

On Linux, the hook also tells an agent when its own session is stalled at its memory cap. The command still runs, and the agent reads beside it:

```text
Takt: this session is at its memory cap (12.5G of 12G, 98% stalled), so everything in it, you included, runs slowly while the machine has memory to spare. The biggest processes here are: pid 41022 ruby bin/minitest-queue (3.1G); [...]. Move that work to `takt run` and stop them by their exact pid.
```

It speaks when the session's scope is within 5% of its memory limit and its processes all waited for memory at least 20% of the last 10 seconds. Below that, it says nothing.

## In Hermes

Hermes runs the same two hooks as shell hooks from `~/.hermes/config.yaml`, once you [approve them]({{ '/agents/#approving-the-hook-in-hermes' | relative_url }}). Three things differ:

- **Session context arrives with the first message.** Hermes takes context for the model only before a turn, so `takt hook session-start` runs before each turn and answers a session's first one. A resumed session gets no context.
- **No context beside a command.** Hermes has no place for it, so a moved command says it was moved in its own output, and the memory-cap warning reaches Hermes only inside a denial.
- **Older versions deny.** An older Hermes, such as 0.19 from PyPI, doesn't take a rewritten command, so there the hook denies with the `takt run` line to use. Hermes 1.0.8 takes it.

The hooks cover Hermes's `terminal` and `write_file` tools. A `terminal` that runs somewhere other than this computer (Docker, SSH, a cloud sandbox) has no `takt` to run the moved command with: turn the command hook off there.

## Turning it off

| To | Do |
| :--- | :--- |
| Keep some commands in the session, such as fast unit tests | List them under [`local`]({{ '/takt-yml/#commands-that-stay-local' | relative_url }}) in the project's `takt.yml` |
| Refuse heavy commands instead of moving them | `TAKT_HOOK=deny`, or `hook: deny` in `takt.yml` |
| Look through another hook's wrapper, such as rtk | `TAKT_HOOK_WRAPPERS=rtk`, or the name in `/etc/takt/hook-wrappers` |
| Give sessions no scratch folder | `TAKT_SCRATCH=off` in the agent's environment |
| Remove the hooks, the skill and the MCP server | `takt skill remove`. `takt skill install` adds them back. |

`takt skill remove` and `takt uninstall` leave the agents' other hooks alone.
