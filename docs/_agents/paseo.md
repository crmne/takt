---
layout: default
title: Takt for Paseo
nav_order: 8
seo:
  title: "Paseo plugin for Claude Code and Codex usage and builds"
description: "See your Takt fleet, job queue and agent usage limits in Paseo. Switch Claude Code or Codex accounts and change machine settings from the desktop, web or phone app."
---

# Takt for Paseo

The Takt plugin adds **Fleet** and **Accounts** to
[Paseo](https://paseo.sh). It shows the same views as the
[Herdr panels]({{ '/herdr-panels/' | relative_url }}) and `takt panel`
and runs the same commands.

## Install

Install Takt on the computer that runs the Paseo daemon, as the user
who runs it, in a folder on the `PATH` the daemon starts with. The
plugin runs plain `takt`, as the Herdr panels do. Then run this on that
computer:

```sh
takt panel install paseo
```

This copies the plugin to Takt's user configuration directory and adds
it with `paseo plugin install`. Run the command again after you update
Takt. It reloads the plugin in place. `takt panel uninstall paseo`
removes it. Takt stops without changing anything if you edited the
copied files.

Paseo runs plugins only when **Enable plugins** is on in the host's
**Settings → Plugins**. Each app asks before it loads plugin code from a
host. The plugin needs Paseo 0.22 or later.

## Use it

Choose the Takt row at the bottom of the sidebar, or **Takt: Fleet and
Accounts** in the command center. The row counts running and queued jobs,
checks once a minute and turns amber when a machine needs you.

Fleet checks for updates every two seconds while it is open and Accounts
every ten. Every change names the host and the exact Takt command and
waits for your confirmation. Fleet needs a Takt coordinator. Accounts
works on a single computer.

Adding an account, signing in again and removing a profile stay in a
terminal on the host:

```sh
takt accounts manage
```

## Data and permissions

Paseo plugins are not sandboxed. Takt's plugin runs `takt` on the daemon
host, without a shell, with that user's permissions. Any Paseo client
connected to that daemon can see account labels and limits, machine names
and metrics, project names, requesters and job names. It can switch
accounts, change machine settings, approve machines waiting to join and
remove expired scratch folders on that host. Takt leaves credentials, job
commands, environment variables, secret names and scratch paths out of the
plugin's data.
