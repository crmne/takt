Takt's Fleet and Accounts in Paseo: your machines, jobs and queue, and
the usage limits of your Claude Code, Codex and other agent accounts.
The [user guide](https://takt.now/paseo/) covers every control.

## Setup

Install the Takt release that includes this plugin on the computer
running the Paseo daemon, on the daemon's `PATH`, then run
`takt panel install paseo` there.

## Data and permissions

The plugin is unsandboxed: it runs `takt` on the daemon host, without a
shell, as the daemon's user. Every connected client sees account labels
and limits, machine names and metrics, project names, requesters and job
names, and can confirm account, scratch and fleet changes. Takt leaves
credentials, job commands, environment variables, secret names and
scratch paths out.
