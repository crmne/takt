---
layout: default
title: What's Takt
nav_order: 1
redirect_from:
  - /why-takt/
  - /why-not-ssh/
description: "Takt is an open source job scheduler for coding agents: it runs the builds and tests that Claude Code, Codex and their subagents start, across your own machines."
---

# What's Takt

Takt is open-source infrastructure for coding agents. It gives Claude Code, Codex and other agents a shared job queue, memory protection and a place to put temporary work.

On one computer, Takt checks what fits before starting builds and tests. Add a second machine and Takt can send it work, including your uncommitted changes. Your agent gets the result in the same terminal.

[Install Takt]({{ '/installing/' | relative_url }}) and start a fresh agent session. Open the [job dashboard]({{ '/dashboard/' | relative_url }}) to see what’s running. Use the [Herdr sidebar]({{ '/herdr-panels/' | relative_url }}) or `takt panel` to check subscription limits and switch accounts.

## What Takt does

**Your computer stays usable.** Jobs run inside memory limits the system enforces, so they can't take what your session needs. On Linux they share one budget that moves with what you use, they start by the memory and CPU the machine really has, and agent sessions get memory that jobs can't take.

**Every computer you own helps.** A Mac mini, a gaming PC, a home server or a rented VPS joins with one command. Jobs say what they need, such as macOS or a GPU, and run where it is.

**Agents learn it on install.** The installer gives Claude Code, Codex and the other agents it finds a skill, Takt's MCP server and hooks. From their next session, they send heavy work to Takt without being asked.

**Each shipped job gets its own checkout.** Portable jobs use the project image or an offline Linux MXC sandbox. Automatic macOS and Windows jobs use MXC or a configured VM.

**Wasted runs stop early.** Much of a busy fleet's time goes to runs that fail. Takt stops the rest of a group when one part fails, drops a run when a newer one replaces it, and retries a job lost with its machine without blaming your code.

## The parts

**The coordinator** runs on one machine, usually the one your agents use. It holds the queue, decides where each job runs, and serves the dashboard at `http://127.0.0.1:7742`.

**A worker** runs on every machine, the coordinator's included. It dials out to the coordinator, runs jobs and streams their logs back. Workers open no ports.

**The CLI and the MCP server** are how you and your agents use Takt: `takt run`, `takt status` and the rest, and the same as MCP tools.

[How Takt works](/how-it-works/) shows how they fit together and which setups work.

## Words Takt uses

| Word | Meaning |
| :--- | :--- |
| Fleet | Your computers working together. It has one coordinator. |
| Coordinator | The machine that holds the queue and decides where each job runs. |
| Worker | The part of Takt on every machine that runs jobs. |
| Job | One command, run once, in a clean box, inside a memory limit. |
| Job ID | Like `20261201-142210-8c1f3a2e`: when the job was queued, in the coordinator's local time, then 8 random characters. Commands take the whole ID. |
| Image | A project's container, from its `.devcontainer/` or `Dockerfile`. Without one, portable jobs require an offline Linux MXC sandbox. See [Project images](/images/). |
| Feature | Something a job needs: `darwin`, `windows`, `xcode`, `cuda` and so on. Jobs name features, never machines. |
| Priority | `P0` (landing a change) to `P3` (idle). `P1`, for checks, is the default. |
| `--preview` | Start a server on this machine at once, and get its address when the page answers. |
| `--here` | Run a job on this machine, in your checkout. Only for local services and attached devices. |
| Group | Jobs that fail together: when one fails, Takt cancels the rest. |
| Interactive mode | For a machine someone is using. Takt keeps cores and memory free there and runs its jobs at the lowest priority. |

## Why not just SSH?

One agent with SSH can run a command on another machine. Ten agents with SSH can't share one: two check `uptime`, both see an idle box, and both start a 14 GB test suite on it.

Takt uses no SSH at all. Each machine runs a worker that dials out to the coordinator and keeps one connection open.

## The name

*Takt* is German for the beat in music. In manufacturing, **takt time** is the pace a production line keeps to meet demand. Takt keeps your agents' work flowing at the pace your machines can sustain.

## Where to go next

| You want to | Read |
| :--- | :--- |
| Install it and start a fleet | [Install Takt](/installing/) |
| Run something through it now | [Your first job](/first-job/) |
| Hook up Claude Code, Codex or another agent | [Use Takt with agents](/agents/) |
| Add your Mac mini, a home server or a VPS | [Add machines](/add-machines/) |
| Test on Windows or macOS without touching your own | [Run Windows and macOS jobs](/windows-and-macos/) |
| Give a project's jobs a place to run | [Project images](/images/) |
| Give jobs API keys without leaking them | [Keep secrets](/secrets/) |
| Save power, or keep using a machine while it works | [Sleep and wake machines](/sleep-and-wake/) |
| Know what a job can and can't touch | [Run Takt safely](/safety/) |
| Know what Takt sends over the network | [Network and privacy](/network-and-privacy/) |
| Fix something that isn't working | [When something goes wrong](/troubleshooting/) |
| Understand the scheduler | [How scheduling works](/scheduling/) |
