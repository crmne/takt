---
layout: default
title: Agent accounts
image:
  path: /assets/images/workspace/accounts-dark.png
  width: 2680
  height: 1592
  alt: "Takt in Herdr showing sample Claude Code and Codex accounts, usage limits and reset times"
nav_order: 3
seo:
  title: "Claude Code and Codex usage limits and account switching"
description: "Check usage and reset times in a terminal or Herdr. Switch Claude Code or Codex profiles for new sessions and opt into automatic switching per provider."
---

# Manage multiple Claude Code and Codex accounts

Check your [Codex usage dashboard]({{ '/codex-usage-dashboard/' | relative_url }})
or [set up the Claude Code usage monitor]({{ '/claude-code-usage-monitor/' | relative_url }})
if you only need to see your limits. To use separate work and personal sign-ins,
give each one a profile.

Run `takt panel accounts` where your agents run. Each row shows an account,
its plan when known, the percentage used and when each allowance resets.
Select a different account to change the default for new agent launches.
The same commands work on one computer with no coordinator.

```sh
takt accounts
takt accounts --json
takt accounts refresh
```

If you connect to another machine through Herdr Core, you can also run
`hc exec --on my-host -- takt accounts` and
`hc exec --on my-host -- takt accounts use codex work`. The selection
applies on `my-host`. Your existing Herdr connection must allow command
execution there.

## Add a second account

Your usual profile is called `primary`. Create another, choose it and open
the agent to sign in through its own interface.

```sh
takt accounts add codex work
takt accounts use codex work
takt agent -- codex --no-daemon
```

For a profile you already use, pass its absolute path.

```sh
takt accounts add claude studio --home "$HOME/.claude-studio"
takt accounts use claude studio
takt agent -- claude
```

A new profile starts with its own settings, sign-in and conversation
history. Install your usual hooks and skills there if needed. The agent
controls whether its OS keychain or other login method can isolate identities.
Verify the sign-in inside the agent before sending work. Explicit provider
environment settings take precedence. Existing Takt sessions keep the
environment they started with. Switching never restarts a conversation or
transfers its contents.

| Agent | Profile directory selected by Takt | Usage source |
| --- | --- | --- |
| Claude Code (`claude`) | `CLAUDE_CONFIG_DIR` | Anthropic's usage endpoint, Claude status line or Omarchy |
| Codex (`codex`) | `CODEX_HOME` | Codex app-server or Omarchy |
| Antigravity (`agy`) | Account launcher | `agy usage --json` or Omarchy |
| Pi (`pi`) | `PI_CODING_AGENT_DIR` | Local usage record |
| Grok (`grok`) | `GROK_HOME` | `grok usage --json` when supported, Omarchy or local usage record |
| Copilot (`copilot`) | `COPILOT_HOME` | Omarchy or local usage record |
| OpenCode (`opencode`), Cursor (`cursor`), Amp (`amp`) | Account launcher | Omarchy when available or local usage record |

An **account launcher** is an executable you trust that already starts the
agent with a particular sign-in. Register it with an absolute path, for
example `takt accounts add agy work --bin "$HOME/bin/agy-work"`. Takt passes
arguments through, including the agent's usage command where supported.
The launcher must handle authentication isolation itself. A bare agent
command can use this launcher. An explicit executable path always wins.
Takt never sets a different operating system home to simulate a sign-in.

## Manage accounts from Herdr or the browser

In Herdr Desktop, open **Accounts** on the connected host. **Add account**
opens a terminal there. Choose the provider and follow its prompts.

Use the terminal button beside a profile to start a protected agent in a new tab in the
active space. It uses that profile for this launch, even with automatic
switching enabled. The default stays unchanged. The CLI equivalent is
`takt agent --account work -- codex`.

**Edit AGENTS.md** runs `takt accounts edit-instructions` on the connected
computer. It opens `~/.agents/AGENTS.md`, falling back to an existing
`~/.codex/AGENTS.md` when there is no shared file. Choose a terminal editor
by setting `VISUAL` or `EDITOR` to an executable. Takt does not configure
agents to import the file or send its contents to the coordinator.

**Sign in again** appears when a provider turns the saved login away and
the agent can't renew it by itself. It renews the existing identity. If the
saved login differs from an old Claude profile label, choose **Add account** to use a different identity.
Hover over the provider icon in Herdr or the profile card in the browser
to reveal **Remove**. It asks you to
type the profile’s ID. Any profile can be removed: a selected one hands
over to the primary profile first, and removing the primary one signs the
agent out on that host. Takt keeps an added profile’s files on disk.
For Omarchy-managed accounts, removal deletes that saved login.

When Omarchy manages Claude, Codex or Grok profiles, Takt reads its
usage records and asks the stock Omarchy commands to add, remove and
switch accounts. Takt stores the **Auto switch** preference separately
and checks profiles in Omarchy’s order. **Running Claude sessions can
pick up a new login on their next message.** Two profiles sharing a
known account ID cannot serve as alternatives to one another.

Sign in, add and remove from the Herdr terminal or with
`takt accounts manage login PROVIDER ID`. A second profile needs an
isolated home or a custom launcher. Manage launcher sign-ins through
that launcher. For Pi, use `/login` in the session that opens.

## Usage and reset times

Takt reads Omarchy's local display records when available. It can also ask
the installed [Codex app-server](https://developers.openai.com/codex/app-server/)
for `account/rateLimits/read` and [Antigravity](https://antigravity.google/docs/cli/reference/)
for `agy login --status` followed by `agy usage --json` when signed in. These commands can contact their own services under
their existing sign-ins. No model prompt is sent.

OpenAI turns the saved Codex sign-in away when your plan changes. Takt then
asks Codex to renew it (`account/read`), which Codex does and saves itself,
and reads the limits of the new plan. **Sign in again** appears only when
Codex can't.

Claude Code has no command that prints an account's limits, so Takt asks
`api.anthropic.com/api/oauth/usage`, the endpoint Claude Code's own `/usage`
reads, with the sign-in in the profile's `.credentials.json`. Every five
minutes it also asks `api.anthropic.com/api/oauth/profile` which plan the
account is on, since that file keeps naming the plan you signed in with. The
token goes into those requests and nowhere else: Takt never saves, logs,
refreshes or shows it. It is the only sign-in file Takt reads. On a Mac,
where Claude Code keeps its sign-in in the keychain, Takt reads the status
line instead.

Takt asks each provider once a minute while a panel is open. When Anthropic
refuses a check, Takt waits as long as the answer says (five minutes when it
names no wait) and keeps showing the last reading, or Omarchy's when that is
newer. A reading older than five minutes, or one whose check failed, is
marked stale. `refresh` asks available sources again and rereads local
records.

Codex reports remaining credits separately from time-based limits. Takt
shows the balance in whole credits (1,234) when supplied, including zero. A balance alone never
triggers an automatic switch. Other adapters can supply a numeric
`credits` field. Claude’s former Max 20x plan appears as Ultra.

Takt also tries `grok usage --json`. Some Grok installations only offer
`/usage` within an interactive session. A paused window with no new
measurement does not count as a fresh zero.

For Claude Code, you can add this [status line](https://code.claude.com/docs/en/statusline)
to the profile's `settings.json` if you have no status line yet.

```json
{
  "statusLine": {
    "type": "command",
    "command": "takt accounts record claude"
  }
}
```

Claude sends limits after its first eligible API response. If you already
use a status line, keep it and pass a copy of its JSON input to
`takt accounts record claude` from your existing script. Takt reads just
the meters. With several profiles, it uses `CLAUDE_CONFIG_DIR` to identify
the one reporting usage.

A local adapter for any supported agent can send a display record on stdin.
Use percentages from 0 to 100 and RFC 3339 reset times. Pass an account ID
to identify the profile explicitly.

```sh
takt accounts record pi work <<'JSON'
{"plan":"Pro","credits":120,"windows":[{"name":"Weekly","used":42,"reset":"2030-01-08T00:00:00Z"}]}
JSON
```

Use display labels only. The panel and JSON output can show profile IDs,
names, plans, credit balances, percentages and timestamps to your Herdr clients. Keep tokens,
private account identifiers and login responses out of these fields.

## Automatic switching

Automatic switching is **off by default**. To enable it, first sign in to
at least two profiles and verify that both have current limits. Set the
preference order with every account ID exactly once.

```sh
takt accounts order codex work primary
takt accounts auto codex on
takt accounts auto codex off
```

A usage check or a new Takt launch can change the selected profile when a
general session, daily, weekly, monthly or spending limit reaches 100%.
Takt looks for the first available profile of the same provider in the
specified order. Both profiles need fresh readings with a reset time. A
failed check, expired window or model-specific limit alone cannot trigger
a switch. A visible Accounts page checks every ten seconds. Close it to stop polling.

## Remove a profile

```sh
takt accounts use codex primary
takt accounts remove codex work
```

Removing a profile unregisters it and drops its usage cache. The agent's
files stay in place. New profile directories live under
`~/.agent-profiles/<provider>/<id>` and survive a Takt uninstall. Register
an existing directory again with `--home`. Use the provider's own sign-out
command to revoke a login.

Takt stores the registry and usage cache under `takt/accounts` in your
user configuration directory. Agent logins do not enter the fleet. Project
[secrets]({{ '/secrets/' | relative_url }}) continue to be sealed to the worker that runs each job.
