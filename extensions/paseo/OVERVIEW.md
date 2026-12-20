Takt's Fleet and Accounts as a workspace panel in Paseo: your machines,
jobs and queue, and the usage limits of your Claude Code, Codex and other
agent accounts.
The [user guide](https://takt.now/paseo/) covers every control.

## Setup

Install the Takt release that includes this plugin on the computer
running the Paseo daemon, on the daemon's `PATH`, then run
`takt panel install paseo` there.

## Data and permissions

The plugin is unsandboxed: it runs `takt` on the daemon host, without a
shell, as the daemon's user. Every connected client sees account labels
and limits, machine names and metrics, project names, requesters and job
names, can rename accounts, can confirm account, scratch and fleet
changes, and can open terminals in a workspace that run `takt accounts`
commands or start an agent with `takt agent --account`. On a host with
several accounts, only the owner and accounts allowed to manage the
daemon (`daemon.manage`) can use the panel. Takt leaves credentials, job
commands, environment variables, secret names and scratch paths out.
