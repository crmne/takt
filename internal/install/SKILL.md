---
name: takt
description: Use before running any test (even one file), build, browser, server, render or eval. Takt runs them across your machines instead of in the agent session.
license: AGPL-3.0-only
metadata:
  version: "0.1.2"
---

# Work with Takt

Takt runs heavy work on whichever of your machines fits, and tells you when it is done. It queues work and never vetoes it: a busy fleet means wait for the result, never skip verification.

## Choose the project environment

Leave placement to Takt. Portable jobs use a `.devcontainer/`, a root `Dockerfile`, or `image:` in `takt.yml`. Automatic macOS and Windows jobs use offline MXC or an enabled VM. Run from a Git project. Outside Git, local commands require `--here`. Native jobs can change the host, so only use them for trusted projects.

Portable Git projects without an image require an offline Linux MXC sandbox. If none is available, report the missing runner. Release builds include MXC. Check the current account with `takt doctor --mxc` and the fleet with `takt capabilities`. To make the project portable, add a development image when the task allows project changes.

- `.devcontainer/devcontainer.json` with `{ "build": { "dockerfile": "Dockerfile" } }`, and `.devcontainer/Dockerfile` with the project's build and test tools: its toolchain, system libraries, and the browsers and linters its tests use. Tools only: the checkout is mounted at run time.
- Make it build on both amd64 and arm64: multi-arch base images, and downloads picked by architecture (`ARG TARGETARCH`, or `uname -m`), never a hardcoded `x86_64` or `amd64` URL.
- Never put test-only tools (browsers, linters) in a production root `Dockerfile`: the devcontainer is where they go.
- Check it with one job (`takt run --name "<project>: image" -- true`) and tell the person it is there to commit.

Takt's agent launcher protects sessions on Linux with systemd, macOS and Windows. Claude Code and Codex also support session hooks. If the launcher and hook were both skipped, run `takt protect --self` (or MCP `protect`) in an existing session. From any shell, `takt agent -- COMMAND` starts a new session. Check `takt sessions` for live protection and retained scratch folders.

Put temporary files, clones and worktrees in `$TAKT_SCRATCH` or the folder reported by the session hook. The launcher points `TMPDIR`, `TEMP` and `TMP` there. Takt removes inactive folders after three days and keeps checkouts with unsaved work. Use `takt gc --dry-run` to preview cleanup.

`takt panel` shows accounts and fleet activity. Use `takt sessions` to inspect protected sessions and retained scratch. `takt panel --demo` uses synthetic data. Switch accounts only at the user's request. Switching changes new launches and some Omarchy-managed Claude sessions. Never copy sign-in files between profiles. Project secrets still travel only to the selected worker.

## Send heavy work to Takt, never run it in your session

Tests, builds, browsers, renders and evals go through `takt run` (or MCP `run`), with a clear `--name`:

```sh
takt run --name "Chat with Work: upload test" -- bin/rails test test/system/upload_test.rb
takt run --name "ZapFast: clippy" -- cargo clippy --workspace --locked
```

In your session: reading, searching, git, and a command that starts nothing else and ends in seconds. Everything else goes through Takt, however few files it names: any test runner (one file of `bin/rails test`, `rspec`, `cargo test`, `pytest`, `go test` included), a compiler or bundler, a container build, and anything that starts a browser, an app server, a database, an emulator or parallel workers. A project or a brief that says some tests may run in your session means unit tests that start none of these; system, browser and integration tests always go through Takt. If you are unsure, it is heavy.

Takt's pre-tool hook enforces this: a heavy command you run directly is moved into a Takt job automatically (the line becomes `takt run ... -- <your command>`, the rest of it unchanged, and its first output line says so). Git commands run as you type them, hooks included (see Git hooks below). Run `takt run` yourself when you want control: a name, a size, `--detach`. Where the hook can't rewrite a line (inside `bash -c`, over ssh, a sleep loop), it refuses it and tells you the `takt run` line to use: run that. A project lists what may stay in the session in `takt.yml` under `local:`. The hook judges a command by the program it starts, never by a script it runs, a task-runner target or a package script: run `bash ci.sh`, `bin/ci`, `make test`, `npm test` and the like through `takt run` yourself when they start heavy work, unless the project lists them under `move:`. When Takt says your session is at its memory cap, everything you run is slowed down: move the processes it names to `takt run` and stop them by their exact pid.

Leave out `--mem` and `--cores`: Takt sizes jobs from history, and `--cores` fences nothing (a job runs on every core; it only sets `TAKT_CORES`, the workers its tools start). Give a size only when a job was killed at its cap, and only for that job. Never write a size into a subagent's brief, a saved command or your notes: a size written once is copied into every later run. A `takt: hint:` line (MCP: `sizing_hint`), when a job starts or ends, tells you what to change on the next run: drop or change the size it names. Keep every line starting with `takt:` when you filter `takt run`'s output through `grep` or `tail`; the result and its hints are there.

When the project has a `takt.yml` with `jobs:`, run them by name: `takt run test` (MCP `run` with `job: "test"`) runs that job's command with its needs, size, env and secrets; flags you add win. Use them before retyping their commands. `takt run -- <command>` still runs anything, and a word `takt.yml` doesn't name is a command as always.

## Show someone a page

When a person is waiting to look at something you made (a site, an app, a report), start its server with `--preview`:

```sh
takt run --preview --name "Emery: website" -- python3 -m http.server 4040 -b 127.0.0.1 -d _site
```

It starts at once on this machine, in the checkout as it is, ahead of the queue. `takt run` returns when the page answers, with its address alone on stdout, and the server keeps running for 12 hours (`--timeout` changes that). Give the person that address, and nothing before it: a server still in the queue, or still starting, shows them an error. MCP: `run` with `preview: true` answers with `url`.

- Takt finds the address itself. Give the port, as in `--preview=3000` (MCP `preview_url`), when the command starts several servers or runs its server in a container.
- Build first, as an ordinary job or with `--artifact`, then preview the result. Tests and builds are refused. A server only your tests need is part of their job, not a preview.
- Stop it with `takt cancel <id>` when the person is done, and before you start another on the same port.

## Git hooks

`git commit` and `git push` run in your session, and Git runs the repository's hooks there. A hook that starts a test suite, a build or a browser must send that step to Takt itself, or it runs in your session on every commit:

```sh
takt run --name "<project>: pre-commit specs" -- bundle exec rspec
```

- **Write hooks this way.** When you add or edit a git hook, or a step in Lefthook, Overcommit, Husky or pre-commit, put `takt run --` in front of every heavy step and leave the light ones (linters, formatters, secret scanners on staged files) as they are. When no coordinator answers, `takt run` runs the step in the checkout and says so, so a commit is never blocked by the fleet.
- **In a repository other people use**, keep it working without Takt: `if command -v takt >/dev/null; then takt run -- <step>; else <step>; fi`.
- **When a commit or push is slow because its hook runs a suite directly**, tell the person which step it is and offer this change. Hook configuration is shared with everyone on the project, so change it only when they agree. Never skip the hook (`--no-verify`, `SKIP=`) to get around it unless they ask.
- The job runs on a snapshot of the working tree, uncommitted changes included, and its exit code decides the commit. A step that needs the staged file list, writes files back or reads the commit message stays as it is.

## Where it runs

**Never pick a machine.** Takt places every job wherever there's room, by what it needs. Leave `--feature` out by default; every machine then helps. `takt run --machine <name>` exists only to test one machine when the user asks for that. Never ssh into a machine of the fleet to build, test or run containers: ask for what it has instead (`--feature darwin`, `cuda`, `nvenc`).

- **Linux jobs use the project container when available.** Takt finds the image itself: a `.devcontainer/`, else a root `Dockerfile`. It builds the image once and the other machines pull it; it rebuilds when the Dockerfile or a lockfile changes. Sidecars (Postgres, Redis) come from the devcontainer's compose file and count toward the job's memory. Package and build caches (cargo, Gradle, npm, ccache, Go) and the image's own VOLUMEs persist per project.
- Use `--feature darwin` for macOS, `xcode` for Xcode or `ios-simulator` for simulator jobs. If MXC and VMs are both unavailable, report the missing runner and ask before enabling downloads.
- Use `--feature windows` for Windows. Quote commands containing `&&` as a single string for `cmd.exe`. Declare dependencies in `takt.yml` under `windows.setup` (PowerShell) and `windows.env`. These jobs use a project VM. Use `windows-vm` to require a guest or `windows-native` to explicitly skip guest setup on a trusted host.
- Ask for the GPU capability the job uses with `--feature cuda`, `nvenc`, `vaapi`, `vulkan`, `opengl`, `rocm` or `metal` (macOS). Automatic Metal jobs need a ready macOS VM because MXC cannot access the GPU. Plain `gpu` means `cuda`. Add `--gpu-mem 8000` when you know the requirement in MB. Otherwise Takt learns from NVIDIA runs and starts at 4 GB.
- Use `arm64` or `amd64` for an architecture and `browser` for headless Chromium. Include the browser in the development image.
- Leave isolation on `auto` unless the job needs a specific boundary. Use `--isolation isolated` for a project container or OS VM, `sandbox` for an available offline MXC sandbox, and `native` only for trusted host work. MCP and named jobs use `isolation`. Report a missing tool or runner with the environment that needs it. Ask before installing tools or enabling downloads.
- Use `--preview`, not `--here`, for a page a person is waiting to see (above). Reserve `--here` for a live dependency such as a local database, display or attached device. It runs in the original checkout. If shipment or the coordinator fails, report the error and retry when fixed. Never switch to `--here` to bypass a failure.
- A request bigger than any fitting machine runs with the most that machine can give, and the result says so.
- A wait reason like "waits for mac to run jobs again" means a person turned Run jobs here off on that machine (its state says "jobs off"): wait, or tell them; never `takt machine set <machine> --jobs on` it yourself unless asked. When someone turns a machine's jobs off, the jobs running there go back to the queue and run elsewhere under the same id: keep waiting on it.
- A machine marked Interactive has someone using it: Takt keeps cores and memory free there (2 cores and 4 GB unless set otherwise) and runs jobs at the lowest priority, so jobs there can be slower and a wait can say "kept for interactive use". Never turn it off (`takt machine set <m> --interactive off`) yourself unless asked.
- **Adding a machine** (only when the person asks): `takt join <host>` from a machine in the fleet installs Takt there over the person's own SSH and joins it in one step; a host outside the network (a VPS) needs `--host <address it reaches>`, such as the coordinator's tailnet name, or `--tunnel` (a reverse SSH tunnel the coordinator keeps open). Without SSH, `takt join-command` prints a line to run there.
- **Special needs: check `takt capabilities` (MCP `capabilities`) first.** For each feature it lists the machines that run it now, the ones that could after a change (with the command), and why none can. A job no machine can ever run is refused at submit with that reason.
  - **Unavailable** (e.g. "cuda: no machine has an NVIDIA GPU"): tell the user plainly that the fleet can't run it and why; don't submit it or look for workarounds.
  - A route with `setting` may start a large download. Get the user's approval before changing it with `machine_setting`. The optional macOS image includes Xcode and downloads about 71 GB. Prefer MXC or an already available VM. A first Windows image takes about an hour and 25 GB. Turning Windows VMs off deletes the image.
  - For other `ask_user` routes, tell the user which machine needs attention and why. Leave jobs-off, login and power decisions to them.

Read the original error alongside the result's `execution` field. Fix missing project tools in the indicated image or setup step. For native jobs, tell the user which machine is missing a tool. Ask before installing software or changing that machine.

## Code in, results out

Shipped jobs run a clean snapshot of your checkout, uncommitted changes and untracked files included (gitignored files stay behind). Bring files back with `--artifact 'out/*.mp4'`; a failed browser test's screenshots come back by themselves. To build against another local repository that isn't pushed (a library patched in by a relative path, like a Cargo `[patch]` with `path = "../lib"`), add `--with ../lib`: it ships with its uncommitted changes and sits beside the checkout in the job as it does here. A job's edits to the code stay in its box: to change code, edit it in your checkout. To run one job after another, `takt wait` for the first, then submit the next.

## Secrets and environment

Secrets go in `takt.yml`'s `secrets:` (`RAILS_MASTER_KEY: { from_file: config/master.key }`, or `API_KEY: $(pass show api/key)`, any command that prints it): read when you submit, sealed to the worker, never on disk or in logs. Never write a secret's value into it. Only names listed in `build_secrets: [NAME]` are available to Dockerfile steps via `RUN --mount=type=secret,id=NAME`. Plain values go on `--env NAME=VALUE`. Every job gets `TAKT_JOB_ID`, `TAKT_CORES` and `TAKT_MEM_MB`; size test parallelism from them.

## Never poll

`takt run` and `takt wait <id>` block until the job ends; `takt run` first prints `takt: job <id> ...`, and `takt run --detach` prints the id at once. MCP `run` returns the detached `job_id` immediately. Clients can subscribe to `takt://jobs/completions` before submission. This also covers CLI jobs detached in the same `takt agent` session or with a shared `TAKT_SESSION`. Call MCP `wait` with the ID for the result, even if an event was missed. A job that may outlast your shell tool's timeout: start it with `takt run --detach ...`, then run `takt wait <id>` as a background command, such as Claude Code's `run_in_background`, and you are told when it ends. After you start a job, wait for it only with `takt wait <id>` (or `takt logs <id> --until '<regex>'`): never by reading your harness's output file, searching `takt status` or `takt logs`, `sleep`, or a loop. If you lost the id, `takt status` lists your own jobs first. To wait for a ready line in a running job (a dev server's), use `takt logs <id> --until '<regex>'` (MCP: `logs` with `until`), never a sleep loop: it returns as soon as a line matches, and fails if the job ends first. If Takt says it is restarting, updating or unreachable, wait for it or tell the user; never run the work in your session instead.

## When you brief a subagent

When you start a subagent that may build, test, browse or render, paste this into its brief as it is, with no sizes and no exceptions:

> Every test run (one file included), build, browser, server, container build and render goes through Takt: `takt run --name "<project>: <what>" -- <command>`. Load the takt skill. A page the person is waiting to look at: `takt run --preview -- <server>`, which prints its address once it answers. Don't pass --here, --machine, --mem or --cores unless the skill says to, and act on any `takt: hint:` line a job prints. Never run them in your shell or over ssh. Wait for a job with `takt wait <id>` (`takt run` prints the id first), never by reading the harness's output file, searching `takt status`, or a sleep loop.
