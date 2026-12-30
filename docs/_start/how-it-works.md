---
layout: default
title: How Takt works
nav_order: 5
description: "How Takt queues builds on one computer and runs remote jobs with uncommitted changes. Learn which files travel, what comes back and where the agent stays."
---

# How Takt works

## The model

You have one computer where your coding agents run: your desktop, say. It runs the fleet's **coordinator**, which holds the queue, places jobs, serves the dashboard and keeps the image registry. It also runs a **worker**, so it takes jobs itself.

When an agent calls `takt run` or the MCP server, the coordinator queues the job and gives it to a worker with room. The worker runs it with a memory limit and streams the log back. The agent stays in its original checkout.

You can then connect other computers, a Mac mini, a home server, a Windows laptop or a rented VPS, to run more at once and to run jobs your desktop can't (macOS, Windows, a GPU). Each one runs a worker that dials out to the coordinator and keeps one connection open. A fleet has exactly one coordinator.

## Can I run a remote build with uncommitted changes?

Yes. Suppose your agent edits a file on Linux and starts an Xcode build on a Mac. It can keep editing while the Mac builds the version it received. You don't need to push a branch or clone the project on the Mac first.

1. **At submission**, Takt uses a temporary Git index to snapshot the working tree. That includes uncommitted edits and new files that Git doesn't ignore. Your branch and staging area stay untouched.
2. **On the worker**, Git fetches only the objects the worker lacks. Each shipped job gets its own checkout. If your app depends on an unpublished change in a neighboring repository, add `--with ../lib` to ship that checkout alongside it.
3. **When the job finishes**, you get the exit code and any requested [artifacts]({{ '/cli/' | relative_url }}#takt-artifacts). For example, `--artifact 'out/*.zip'` brings back the archives. Other edits the build made to source files stay in the job's checkout.

Use `--here` when you want a command to change your working files directly, such as a formatter. It runs in the live checkout on the submitting computer.

## One machine already helps

With that single computer and nothing else, you get:

- **A queue with priorities.** Jobs wait their turn instead of all starting at once, `P0` (landing) before `P1` (checks) before `P2` and `P3`. See [How scheduling works](/scheduling/).
- **Starts by measured room.** On Linux a job starts when the machine really has the memory and CPU for it, whatever the jobs there asked for. Jobs run on every core, and the kernel shares them. Native macOS and Windows workers use measurements when every running job is native and has a reading. Otherwise Takt uses reserved sizes.
- **Limits the kernel enforces.** On Linux all jobs share one memory budget that moves with what you use; when memory still runs short, the newest job goes back to the queue. On macOS and Windows each job has a hard limit of its size. Either way, jobs can't take the memory your session needs.
- **Your agent sessions survive.** On Linux, each agent session gets memory that jobs can't take. When memory runs short, jobs stop first. Start a session with `takt agent -- claude`, or run `takt protect --self` in one that's already open.
- **Where jobs run.** Portable jobs use the project image or an offline Linux MXC sandbox. Automatic macOS and Windows jobs use MXC or a configured VM. See [Run Takt safely](/safety/).
- **Interactive mode.** Takt keeps cores and memory free for you while you use the machine, and runs its jobs at the lowest priority. See [Sleep and wake machines](/sleep-and-wake/#interactive-mode).
- **Learned sizing, shared runs and fail-fast groups.** See [Use Takt with agents](/agents/#what-an-agent-gets).

More machines add room and kinds of jobs, not protection: each machine protects itself the same way.

## Supported setups

| Setup | Supported | How |
| :--- | :--- | :--- |
| One machine: coordinator, worker and agents | Yes | The installer's "start a fleet" |
| Agents on the coordinator's machine, more workers (Linux, Mac, Windows) | Yes | `takt join <host>` from the coordinator's machine, or the installer on each |
| A VPS or a machine outside your network as a worker | Yes | `takt join <host> --tunnel`, or a tailnet |
| Agents on more than one machine | Yes | Each of those machines joins the fleet; its CLI and MCP reach the coordinator |
| The coordinator on a machine where no agents run | Yes, on a machine that stays on | See [below](#the-coordinator-on-another-machine) |
| Several people sharing one fleet | Yes, if they trust each other | See [People and fleets](#people-and-fleets) |
| Several separate fleets | Yes | Each has its own coordinator and shares no jobs with the others. See [Several fleets](#several-fleets) |
| One machine in two fleets | No | A machine belongs to one fleet at a time |

## Agents on more than one machine

Agents on any joined machine use Takt the same way. On the coordinator's machine the CLI and MCP server talk to the coordinator over its local socket; on every other joined machine they reach it over the network with the token that machine got when it joined, checked against the coordinator's key pinned then. There is nothing else to configure: joining a machine, by `takt join` or the installer, also teaches its agents.

On such a machine:

- **`takt run` submits to the whole fleet.** The job ships that machine's working tree, uncommitted changes included, and runs wherever it fits.
- **`--here` runs on that machine,** the one that submitted it, never elsewhere. It waits while the machine's **Run jobs here** is off, so a laptop that should run only its own `--here` jobs keeps it on and uses Interactive mode.
- **Protection is local.** `takt agent` and `takt protect --self` work on any Linux machine with Takt installed, joined or not.
- **Every joined machine runs the fleet.** From your laptop you can change any machine's settings (`takt machine set`), print a join line (`takt join-command`), approve or remove a machine (`takt approve`, `takt remove`), drain, see the whole fleet, wait for, read and cancel any job, and sleep or wake any machine. `takt join <host>` over SSH, SSH tunnels and the dashboard's controls stay on the coordinator's machine.
- **Each machine is trusted, until you say otherwise.** `takt machine set <machine> --trusted off` from another machine, or **Trusted** in the machine's menu on the dashboard, automatically keeps new jobs on that machine. Agents use the same commands and the same isolation. If the machine lacks a required runner, Takt reports it. Use `--here` only when you need the live checkout. Commands can still read fleet status and wait on their own jobs, but can't cancel jobs they didn't submit, sleep and wake other machines, change their settings, or add and remove machines. This is useful for a shared laptop or rented server. A machine that isn't trusted can't make itself trusted. To keep a machine out entirely, remove it.

A machine that never joined can't submit. To submit from a laptop without running the fleet's jobs there, join it with Run jobs here off (`--not-used`).

## The coordinator on another machine

The coordinator can run on a home server or a Mac mini that stays on, with your agents on a laptop that joins as a worker. Things to know:

- **Keep it on.** Takt never sleeps the coordinator's machine. If the coordinator is unreachable, only a blocking job already set to run in place can run offline. Shipped jobs stop with an error.
- **The dashboard is on the coordinator's machine,** at `http://127.0.0.1:7742`, answering only that machine, and only under that name or `localhost`. From the laptop, `takt status` shows the fleet, or forward the port: `ssh -L 7742:127.0.0.1:7742 home-server`.
- **Adding machines** happens there too: run `takt join <host>` in a shell on it (over SSH is fine), or approve an installer's code there with `takt approve <code>`.
- **Wake-on-LAN** packets don't cross routers: a sleeping machine on another network than the coordinator's wakes only if an awake machine of the fleet is on its network. A coordinator on a rented VPS can't wake your machines at home by itself.

## People and fleets

**Installs.** On Linux and Windows Takt installs for the whole machine by default, as an account of its own, `takt`, from boot. On a Mac it installs for you by default, since macOS VMs run only from a login; `--whole-machine` starts it at boot, for Linux container jobs only. For a per-user service, download the binary and run `takt setup --user`. See [Install Takt](/installing/).

**Several people on one machine.** With a whole-machine install, everyone in the `takt` group uses it (`sudo takt system add-user <name>` adds someone), and a `--here` job runs as the person who owns its checkout. A per-user install is its installer's alone.

**Several people sharing one fleet.** Takt has no accounts per person. Anyone who can use Takt on a joined machine can submit jobs, cancel anyone's, and sleep or wake any machine, and the queue is ordered by priority and age only, with no quotas or fair share between people. Share a fleet with people you trust.

### Several fleets

Most people want one fleet: Takt places each job on the best machine it knows, and it knows only its own fleet's. Fleets are independent, each with its own coordinator, machines, queue and history, and they share no jobs.

You can end up with two by accident, for example when the coordinator was off while you set up another machine. So the installer and `takt setup` ask before they start a fleet on a network that has one, and `--separate` starts it without asking. When a coordinator finds another one on its local network, `takt status` and the dashboard say so.

**To merge two fleets into one,** choose the coordinator that stays. On the other one, run:

```sh
takt fleet merge <the coordinator that stays>
```

It shows a code. Approve it on the coordinator that stays, on its dashboard or with `takt approve <code>`. The machine you ran it on stops being a coordinator and becomes a worker, and its connected workers move with it. Each keeps whether it runs jobs, sleeps by itself and yields to you, and its caches stay where they are.

- Takt refuses while the fleet that goes away has running or waiting jobs.
- A machine that isn't connected doesn't move. After the merge, Takt says which of those the other fleet lacks: run the installer on them to join them.
- Job history isn't merged: it stays on the machine that was the coordinator.
- Trust doesn't carry over: set it again with `takt machine set` if you need it.
- A coordinator on Windows or one set up by Nix can't be merged away yet. Merge the other fleet into it.

**To keep both,** for example when the other fleet is a colleague's, run `takt fleet separate <name>` in each. They stop mentioning each other.

## Not supported

- **A machine in two fleets,** or one CLI switching between fleets. A machine joins one fleet; to move it, remove it from the first, or [merge the two fleets](#several-fleets).
- **More than one Takt install on a machine,** such as two people's per-user installs: each worker would count the same memory and cores as its own.
- **Submitting from a machine that hasn't joined,** or reaching the coordinator with a personal token: the CLI's identity is its machine's.
- **Per-person permissions, quotas or fair share.**
- **Session protection outside Linux.** On macOS a watcher checks session memory every second. On Windows a Job Object limits allocations. Neither provides Linux's reserved memory floor. See [agent session limits](/safety/#agent-sessions).
- **`--here` on a Windows whole-machine install,** since a service account can't act as you. A per-user install on Windows runs them.
- **macOS and Windows VMs on most cloud VMs,** which expose no KVM; Apple's licence also limits macOS VMs to Macs, at most two at a time.
