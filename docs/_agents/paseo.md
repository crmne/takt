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
it with `paseo plugin install`. The plugin updates with Takt: after an
update, the open panel brings its files to the new version and reloads
once. Paseo then asks you to allow the changed code, and shows the panel
again after that. If the daemon can't find the `paseo` command, the new
version loads when the daemon next starts, or when you run the install
command again.

`takt panel uninstall paseo` removes the plugin. If you edited the
copied files, both commands stop with an error and leave the files and
the plugin in Paseo as they are. Before you go back to an older Takt,
remove the plugin with the newer one: the older version may take the
files for edited ones, or not know the plugin at all.

Paseo runs plugins only when **Enable plugins** is on in the host's
**Settings → Plugins**. Each app asks before it loads plugin code from a
host. The plugin needs Paseo 0.22 or later.

## Use it

In a workspace, choose **Takt Sidebar** in the command center to show
Takt in the Explorer, or **Takt Fleet** or **Takt Accounts** to open it
beside the focused pane. Phones and touch tablets have no splits, so
there it opens in the main pane. **Takt** in a new tab's list opens it
too. The panel works like the
[Herdr desktop panel]({{ '/herdr-panels/' | relative_url }}):
the same rows, menus and confirmations, refreshing Fleet and Accounts
every two seconds.

Click an account's name to rename it. Every other change made in the
panel names the host and waits for your confirmation. Fleet changes also
show the exact Takt command. Waking a machine can take a few minutes:
Fleet says **Waking…** with its name until it is back, also after a look
at Accounts. Fleet needs a Takt coordinator. Accounts works on a single
computer.

**Edit AGENTS.md**, **Add account**, **Sign in again**, removing a
profile and starting an agent with one go straight to a Paseo terminal
in the workspace that runs the `takt` command, as Herdr opens a tab.
Removing a profile asks for confirmation there.

## Data and permissions

Paseo plugins are not sandboxed. Takt's plugin runs `takt` on the daemon
host, without a shell, with that user's permissions. Any Paseo client
connected to that daemon can see account labels and limits, machine
names and metrics, project names, requesters and job names. It can
switch and rename accounts, change machine settings, approve machines
waiting to join, remove expired scratch folders, and open terminals on
that host that run `takt accounts` commands or start an agent with
`takt agent --account NAME -- PROVIDER`. On a host with several
accounts, only the owner and accounts allowed to manage the daemon
(`daemon.manage`) can use the panel. Takt leaves credentials, job
commands, environment variables, secret names and scratch paths out of
the plugin's data.
