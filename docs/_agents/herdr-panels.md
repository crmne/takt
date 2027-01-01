---
layout: default
title: Takt for Herdr
image:
  path: /assets/images/workspace/fleet-dark.png
  width: 2680
  height: 1592
  alt: "Herdr with sample builds on several machines in the shared Takt Fleet sidebar"
nav_order: 4
seo:
  title: "Herdr plugin for Claude Code and Codex usage and builds"
description: "Start protected agent sessions in Herdr, send builds to your Takt fleet and reconnect from your phone. Add Fleet and Accounts to Herdr Desktop or TUI."
---

# Takt Sidebar for Herdr Desktop and TUI panels

In Herdr Desktop, open the command palette and choose **Takt Sidebar**.
Switch tabs and the same panel stays in view. If the command is missing,
[install the Desktop mod](#herdr-desktop). In the terminal, follow the
[Herdr TUI plugin setup](#herdr-tui).

## Protect agents where they run

Install Takt on the machine where Herdr starts your agents. On that host,
run `takt herdr setup` as the user who runs the agents if you need to
[add or repair the launchers]({{ '/agents/#shell-and-herdr-setup' | relative_url }}).
Start a new session in Herdr and run `takt sessions` on the host to check
its protection status and scratch folder. The panels are optional.

For remote work, connect Herdr to the computer running Herdr Core. Keep
that computer awake and reachable. Takt can schedule the agent’s builds
on other workers without adding each one to Herdr. You can close the
desktop window and return to the same terminal from
[Herdr on iPhone, iPad or Android](https://herdr.dev/mobile/).

### Reopen a conversation after a restart

Closing the Desktop window leaves the agents running. If the host reboots
or Herdr Core loses a terminal, Core needs a resume command to reopen the
same conversation. A folder alone can contain several conversations.

Use Herdr Core 0.1.23 or later on Linux and a kept terminal (the Desktop
default, or `hc run --keep`). Run `takt herdr setup` on the agent host after
adding an agent or profile. Start or resume the conversation once so Core
receives its ID and folder through the terminal’s authenticated OSC 7577 channel.

| Agent | How Core learns which conversation to reopen |
| --- | --- |
| Claude Code, Codex | Takt’s session-start hook. Run `takt hook check` to check registered profiles. Approve Codex hooks in `/hooks` for each profile. |
| Copilot, Cursor | A session hook runs `takt hook herdr-resume` when the CLI reports a conversation ID. |
| Antigravity 1.5.22 or later | Hooks run `takt hook herdr-resume` when a conversation starts and when you send a message. |
| OpenCode | A plugin reports the main session when you send a message. |
| Amp | A plugin reports the active thread when its session starts. |
| Pi | Pi reports directly to Core on versions with OSC 7577 support. |

The recovery-only integrations use `~/.copilot/hooks/takt-herdr.json`
(also under registered Copilot homes), `~/.cursor/hooks.json`,
`~/.gemini/config/hooks.json`, `~/.config/opencode/plugins/takt-herdr.js`
and `~/.config/amp/plugins/takt-herdr.ts`. The two plugin paths follow
`XDG_CONFIG_HOME`. They do not route commands to Takt. Enable hooks or
plugins if the CLI asks. Set `TAKT_HERDR_RESUME=off` before launch to
disable Takt’s reports.

Takt also reports the ID when it reopens a conversation by ID itself, as
recovery does, so a second restart finds it too. If you pick an old
Antigravity conversation with `/resume`, send a message once so Core learns
about it: Antigravity runs no hook before that.

Recovery starts a new process through `takt agent` with the saved ID.
It does not replay prompts, restore running jobs or copy permission flags.
For automatic account selection, Takt uses the current Claude Code or Codex
account when both profiles share the same history directory (`projects` or
`sessions`). Otherwise it uses the original account for this launch only.
An explicit Accounts tab selection stays pinned. Takt does not copy chats
or credentials. An isolated account that has run out of credit may need to
wait for a reset.

For default Antigravity launches in Herdr on Linux, Takt supplies
`--no-server` to keep the hook in the terminal’s process tree.
The agent must have access to the transcript and report from a process
under the terminal. Detached servers, older clients and sessions that have
yet to report an ID may leave Core with only a shell in the last folder.

### Choose which agents can skip permissions

In **Accounts → Permissions**, choose an installed agent and confirm the
change on the named host. The setting is off by default and
independent of subscription tracking, account switching and memory protection.
An agent can appear here even if it has no usage meter.

Enabling this lets the agent run commands and change files without asking.
Codex also disables its sandbox. Use this only for trusted projects.
Takt stores the choice on the agent host in its user configuration directory
under `takt/accounts/<agent>/skip-permissions.json`. To change it from a shell:

```sh
takt accounts skip-permissions claude on
takt accounts skip-permissions codex off
```

The setting applies to new interactive launches through Takt, including
recovery by conversation ID. Existing sessions, job commands,
noninteractive tools and explicit permission flags keep their own behavior.
Switching it off restores the provider’s defaults. A custom shell function
that supplies its own flags takes precedence when you invoke it. Herdr’s
**+** menu uses the executable directly in Fish, bypassing functions.
Choose **Accounts → Permissions** on the agent host to set the same policy
for the menu and its number keys.

Takt has launch settings for Claude Code, Codex, OpenCode, Cursor, Copilot,
Grok, DeepSeek Harness, goose, Antigravity, Kimi, Kiro, Hermes, Qoder, Crush,
Gemini and oh-my-pi. Pi, PiG and Amp use their own defaults. Available modes
depend on the installed CLI version and provider policy.

## Fleet and Accounts

Keep the [job dashboard]({{ '/dashboard/' | relative_url }}) and [agent usage limits]({{ '/accounts/' | relative_url }}) beside your code. In Herdr Desktop, choose **Takt Sidebar** to share one pane across tabs. Open separate Fleet and Accounts splits to see both at once. Accounts works on a single computer without a coordinator.

{% include takt/screenshot.html name="herdr" %}

Try the terminal version with sample data. This preview reads no accounts,
sessions or fleet information and disables switching.

```sh
takt panel --demo
```

## Herdr desktop

The [Takt mod in Herdr's gallery](https://herdr.dev/mods/crmne/takt--extensions--herdr--desktop/)
adds a sidebar to the layout you use. You keep your terminal tabs and splits.

Takt’s agent setup installs the extension when it finds a local Herdr
Desktop profile. It leaves the layout alone. If you installed Herdr later,
run this on the computer with the Herdr window.

```sh
takt panel install desktop
```

In Herdr’s command palette, choose **Takt Sidebar** to keep one pane
across tabs. **Takt Accounts** and **Takt Fleet** each open a split beside
the selected pane in just the current tab.

The panel follows the selected space. Confirmations show the target machine.
For a remote space, install Takt on that agent host too. Check which Takt
version the existing Herdr Core connection can reach.

```sh
hc exec --on my-host -- takt version
hc exec --on my-host -- takt panel --demo --json accounts
```

If the second command fails, check that the host's login shell can find
the updated Takt binary. A disconnected host shows an error. When you
move to another host, an outstanding switch confirmation is discarded.

### Keep one panel across tabs

Open **Takt Sidebar** in the command palette on the layout you use.

- On a built-in layout, **Duplicate and add** copies your saved sizes,
  visibility and options and switches to that copy. The original stays
  available and continues receiving Herdr’s layout updates. The personal
  copy does not receive those updates.
- On a personal layout, **Add to sidebar** adds Takt on the right.
- Open **Takt Sidebar** again to toggle visibility or remove the pane
  from that layout. You can reopen this menu while the pane is hidden.

The sidebar opens on Fleet and follows the selected space. Both tabs
show connection status in the same spot. Fleet checks for updates about
every two seconds, and so does Accounts, while the window is
visible. Individual usage readings can be older. CPU and memory
history stay visible on narrow panes when space permits. Shorter machine
and job names leave more room for charts and resource details.

Remove the sidebar before running `takt panel uninstall desktop`.
Takt remembers that choice during setup and upgrades. To enable the
extension again, run `takt panel install desktop`.

## Herdr TUI

Find **crmne/takt** in the [Herdr TUI marketplace](https://herdr.dev/tui/plugins/)
or [preview both terminal panes](https://github.com/crmne/takt/tree/main/extensions/herdr/tui).

Run the following on the computer running the Herdr TUI server.
The plugin requires Herdr TUI 0.9.5 or later.

```sh
takt panel install tui
herdr plugin pane open --plugin takt --entrypoint accounts --focus
```

Replace `accounts` with `fleet` to open a different view.
Add `--placement tab` to use a whole tab.

## Any terminal

```sh
takt panel
takt panel fleet
```

Use **1** or **2** to switch views. **Tab** cycles through them.
Use the arrow keys to select rows and move between views.
Press **r** to refresh and **q** to close. When piped, the command
prints a single snapshot. Use `takt panel --json fleet` for JSON.

## What you see

- **Accounts** shows profiles with usage readings, including 0%. Use
  `takt accounts` for the full list. A tick on Weekly marks a
  separate model allowance such as Fable Weekly. Hover the bar for the
  model percentage and both reset times. The terminal prints the model
  below the bar. Takt asks each provider once a minute, and shows a
  reading's age only once it is older than five minutes.
  If new usage is unavailable, you’ll see the saved limits and their age.
  The desktop panel reads the host’s account data every two seconds.
- The terminal button starts a protected agent with that profile in a new tab on the
  connected host. The default profile stays unchanged. Remaining credits
  appear separately from time-based limits when the provider supplies them.
- On desktop, the actions sit in a toolbar under the tabs:
  **Edit AGENTS.md** on the left, then the plus (**Add account**), the cog
  (**Permissions**) and the broom (**Clean scratch**). The bar at the bottom
  only reports.
- **Edit AGENTS.md** opens the connected host’s shared instructions
  or existing Codex instructions in its editor.
- **Add account** starts setup on the selected host. Hover over the
  profile icon to reveal **Remove**. Confirm by typing the profile’s ID in a terminal. Any profile can go: a selected one hands over first, and an agent’s only profile is signed out. Omarchy removes the
  saved login. Takt-managed profile files stay on disk.
- **Sign in again** appears only when the host reports an expired login.
  It opens a terminal in the selected space. For Codex and Grok, enter the device code at the
  address printed in the terminal. The provider must allow device login.
  No browser opens on the host: open the printed link on the computer you
  are at and paste the code back when the agent asks. Pi uses `/login`. Custom
  launchers handle their own sign-ins. The panel reads usage from the
  connected host. Your local accounts stay unchanged when connected remotely.
- **Clean scratch** in the Accounts toolbar on desktop previews how
  many expired folders qualify on the selected host. Confirm to run
  `takt gc`, which checks eligibility again. This leaves live sessions
  alone. In a terminal, use `takt sessions` to inspect protection and
  `takt gc --dry-run` to preview cleanup.
- **Fleet** groups running jobs under their machines in Herdr desktop.
  During an automatic upgrade, the machine shows **Upgrading…** with
  download progress when the file size is known. If an update fails,
  select the machine to see the reason and any command to fix it.
  **Needs you** lists setup steps that block jobs and require your help,
  and any other fleet found on the coordinator's network.
  Each job takes one line. The colored edge shows priority. Select the job
  for its requester, project, features, resources, timing and any wait reason.
  Raw commands and working directories stay on the host. The queue
  sits alongside the machines above 980 px and below them otherwise.
  Its first row stays in place even when no jobs are waiting.
  Select a machine to replace its compact charts with detailed histories
  and CPU, memory and VRAM bars. Select the histories to collapse them.
  **Hardware details** shows per-core activity, swap and device information.
  Each VRAM number matches its GPU. Stripes show memory kept free or held
  for loading jobs. When per-card scheduling estimates are unavailable,
  each bar shows physical usage alone. GPUs sharing system RAM have no VRAM bar.
  The event log opens automatically for fleets with 1 to 19 recent jobs.
  Once you close it, refreshing the data leaves it closed.
  Open **Event log** to search recent jobs and machine events. **Failed**
  includes lost jobs. If the coordinator is unavailable, check `takt status`
  on the agent host.

### Manage the fleet from Herdr Desktop

Select **•••** beside a machine to change settings. Review the selected
host, the target machine and the exact command before confirming. Settings
use the permissions of the selected host. Some changes require the
coordinator. Switching hosts cancels an outstanding confirmation.

Point at a sleeping machine and select **Wake**. Fleet says **Waking…** with
the machine's name until it reconnects or Takt gives up, which can take
a few minutes. Until then, Fleet on that host doesn't refresh or take
another action. You can use **Accounts** or another host meanwhile. If the
wake fails while you're away, Fleet tells you when you come back.

On a coordinator with panel support, use the arrows to change the order
within an availability group. The web dashboard and `takt status` use the
same order. The event log can dismiss machine events and retry those
marked retryable. These controls are hidden on older coordinators.

Review join requests from any machine in the fleet. Enter the code from the installer
on the machine you intend to add and check it before approving.

### Switch accounts

A green check beside the profile name marks the selected account.
Select **Switch**, or select the desired row in the terminal and press
**Enter**. Review the host, profile and effect on existing sessions
before confirming. In the terminal, **y** confirms and **n** cancels.
The panel never restarts a conversation. A provider with a shared sign-in
can affect existing sessions, so read the displayed warning.

Automatic switching starts off. Where supported, choose **Auto switch**
beside the provider name or press **a** there, then confirm. It stays
within that provider. See [Agent accounts]({{ '/accounts/' | relative_url }}) to add profiles,
choose their order and understand when Takt can switch.

### Install, update or remove

`takt panel install` sets up both clients on this computer when Herdr
TUI is available. If it is missing, install the TUI plugin later with
`takt panel install tui`. The panels update with Takt: each checks as it
loads, and an open terminal panel switches to the new Takt by itself. On
Windows, reopen the terminal panel after an update.
The installer refuses to overwrite an existing personal mod or edited
files. It leaves Herdr's generated editor files alone.

Close open Takt panes before removing the extension. Keep the Herdr TUI
server running while unlinking its plugin.

```sh
takt panel uninstall desktop
takt panel uninstall tui
```

Before you go back to an older Takt, remove the panels with the newer
one. The older version may take their files for edited ones and refuse
to update or remove them.

The desktop mod lives in `~/.config/herdr-app/mods/takt` or under
`HERDR_APP_HOME`. Herdr TUI links a local plugin in the user's configuration
folder under `takt/herdr-tui`. Uninstalling the panels keeps your accounts,
sessions and scratch folders.

## Access and privacy

The desktop mod runs Takt commands with your permissions through Herdr's
local or remote command API. It reads a summary for the displayed view
and requests confirmed fleet changes, account changes or scratch cleanup on the same host. The TUI plugin
runs `takt panel` in a terminal on its server. The panels require no extra
listening port, SSH keys, password manager or fleet membership changes.

Displayed data includes profile names, limits, job names, requesters, machine events and host metrics.
Cleanup returns folder paths to the client and displays only counts. Account refreshes can contact configured providers. Account
tokens and job environment variables stay out of the panel response.
[Job secrets]({{ '/secrets/' | relative_url }}) still go to the worker selected for that job.
