# Takt for Herdr

The [user guide](../../docs/_agents/herdr-panels.md) covers installation
and controls. The terminal and desktop clients share the presentation
model emitted by `takt panel --json VIEW`. The desktop mod runs that
command on the selected space's machine. The TUI plugin starts
`takt panel VIEW` in a pane on the Herdr TUI host.

## Check the panels

Run `go test -race ./extensions/herdr` and
`node --experimental-vm-modules --test extensions/herdr/desktop/main.test.mjs`.
For desktop checks use a separate
Herdr profile with an isolated home, Core server and synthetic accounts.
Use `herdr-app check` on a copy of `desktop/mods/takt`, since the app
generates editor files. Then open the mod in the test window. The static
check covers only the initial render.

For a gallery preview, use this layout in the isolated app profile. Use
a local test space with Takt on PATH. The `demo` prop uses synthetic data
with all account actions disabled.

```json
{
  "id": "root",
  "type": "row",
  "titlebar": "none",
  "background": "border",
  "gap": 10,
  "padding": [12, 12],
  "children": [
    { "id": "accounts", "type": "block", "content": { "mod": "takt", "props": { "view": "accounts", "demo": true, "docked": true } } },
    { "id": "fleet", "type": "block", "content": { "mod": "takt", "props": { "view": "fleet", "demo": true, "docked": true } } }
  ]
}
```

Check light and dark appearances and try narrower panes. Use
`herdr-app shot preview.png` in that test profile. Check the image for
notices and real data before packaging it. Test account changes separately
with synthetic profiles on two Core machines. Confirm that a switch on a
remote space affects only its host, and cancel a change by selecting a
different machine. In the TUI test each pane, switching, confirmation,
offline state, install, upgrade and removal.

## Prepare marketplace directories

```sh
extensions/herdr/package.sh path/to/preview.png path/to/new-directory
```

This stages `desktop/` with the recipe, preview and mod, and `tui/`
with the manifest and user guide. It refuses to overwrite an existing
output directory. Review each directory separately.

The [Takt mod page](https://herdr.dev/mods/crmne/takt--extensions--herdr--desktop/)
uses the Fleet workspace capture from `docs/assets/images/workspace/fleet-dark.png`.
Keep `desktop/preview.png` in sync with it. For `tui/preview.png`, capture
both views of `takt panel --demo` side by side in a terminal.

The [Herdr gallery](https://herdr.dev/gallery/?type=mods) discovers
`desktop/RECIPE.md`, `desktop/preview.png` and `desktop/mods/takt/` via
the repository's `herdr-mod` topic. The [TUI marketplace](https://herdr.dev/tui/plugins/)
uses the `herdr-plugin` topic and `tui/herdr-plugin.toml`. Both index
the public default branch. Review changes here before pushing, including
the contents of any replacement preview.

## Visual references

Compare Fleet with `internal/coord/dashboard.html` at the same viewport
width. Use the Herdr pane width as the viewport. The desktop panel uses
native controls, compact history graphs and a read-only job summary.
Keep each collapsed job on one line. Move optional fields to its details
before truncating the name. Keep the queue in place when empty, with
one 32px slot for the first job. Use 6px card corners and a straight
3px priority stripe. Reserve space for changing telemetry values and
the status dot on both tabs. Machine
headers show one status or a single line of readings, with the full
resource bars behind a click. Count machine events separately from jobs.
Keep the shared Takt logo and tabs in the header. Use Herdr's surfaces
with the original Fleet priority, history and status colors. The desktop
tests compare allocation widths with the web dashboard's own function.
Herdr has no HTML renderer. The panel polls over Core, uses buttons to
reorder machines within a group, and asks for the installer code on
pair requests. The web view uses streaming updates and drag handles.
Use a separate test coordinator for machine changes and never approve
a real join request to test the UI.
Commands, environment variables and secret names stay on the host.
The Hardware details drawer reports the worker's hourly Takt storage
estimate in both views. Herdr renders the fields as native text under a
single heading, while the browser uses label and value columns. Both
omit paths, checkout names, per-user scratch data and power commands.
The timestamp uses the Core host's local time in Herdr and the browser's
local time on the web.

Compare Accounts with Omarchy's `shell/plugins/agents/Panel.qml`. Takt
lists every signed-in profile: one without a limit reading says why on a
muted line. Herdr supplies the theme and provider icons.

Controls stay active during background refreshes. A confirmed command takes
precedence over a pending read, and a late response cannot replace its result.
Commands get 30 seconds. **Wake** gets 5.5 minutes, longer than the
coordinator waits for a machine. Fleet says "Waking mini…" until it ends,
and neither refreshes nor takes another action meanwhile. The wake belongs
to its host: Accounts and other hosts stay usable, and Fleet on that host
still waits for it when you come back. If it fails while you are elsewhere,
Fleet says so once when you return.

The visible desktop pane checks Fleet every two seconds and Accounts
every ten. Refreshes never overlap or run over a confirmation. Provider
rate limits and usage caches are independent of this timer.

**Sign in again** replaces **Switch** only for an explicitly expired
login. Hover over the provider icon to reveal **Remove**. Any profile can
be removed: a selected one hands over to another first, and removing an
agent's only profile signs it out on that host. **Add account**, **Remove** and
**Sign in again** run `takt accounts manage` in a terminal on the
selected host. Herdr never sends login output to the mod. Device codes
stay in the terminal. No browser opens on the host: Takt prints the
sign-in link, or points at the one the agent prints, for the browser on
the computer you are at.
**Auto switch** sits beside the provider name and requires confirmation.
A green check marks the selected profile on the line below. Takt skips duplicate Omarchy identities without sending
account UUIDs to Herdr or the browser. The browser management page
also lists unmetered profiles so they can be repaired. The panels list
every signed-in agent: one that reports no limits has a row with a muted
"No measurement" line that says why. Agents that are not signed in stay out.


The cog in the Accounts toolbar opens **Permissions** for installed agents on the current
Core host. This list is separate from the usage meters so it can include
agents without readings. It sends no executable arguments or
environment values to the host. The CLI maps the agent ID to its launch mode.

### Account actions on the connected computer

Desktop uses the active space’s terminal for the terminal button and **Edit AGENTS.md**
on Linux, macOS and Windows. Start pins a profile for one protected
launch. Edit opens shared instructions or existing Codex instructions
in the host editor. Neither requires Omarchy. Terminal-only clients
can use `takt agent --account ID -- codex` and
`takt accounts edit-instructions` directly. Linux session recovery
retains explicit Claude and Codex profile choices.

A numeric credit balance appears separately from usage meters, even at
zero. An expired login can still offer **Sign in again** without a meter.
A signed-in profile without a reading keeps its row and says why. The mod receives balances
and display labels, never provider credentials or instruction file contents.
