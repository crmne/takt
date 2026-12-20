# Takt for Paseo

The [user guide](../../docs/_agents/paseo.md) covers installation and
use, and `OVERVIEW.md` is the listing text. `shared/actions.ts` builds
every daemon command's arguments from a fixed list and rejects anything
else, on the client and again on the server. Terminal commands are the
mod's fixed `takt` argument lists.

`takt panel install paseo` copies the embedded files to
`takt/paseo` in the user configuration directory, then runs
`paseo plugin install` on that folder, or `paseo plugin reload` when it
is already there. It uses the Herdr mod's installer: its receipt,
`.takt-installed`, lists each copied file with its SHA-256, so an upgrade
or removal stops at edited files and takes away files a newer version
dropped. The plugin's server sets `TAKT_PASEO_PLUGIN` when it reads a
panel, and an updated Takt then syncs the files and runs
`paseo plugin reload` without waiting for it. Only the plugin's own reads
do that: another panel may run another Takt, and the two would take turns
reloading the plugin. Paseo compiles a directory source
itself and never runs npm, so the plugin imports only `react`,
`react-native`, `zod`, TanStack Query and `@getpaseo/plugin`.

## Check the plugin

Run `go test -race ./extensions/paseo` and
`node --experimental-vm-modules --test extensions/paseo/plugin.test.mjs`
with Node 22.18 or later. The Node tests run the Herdr mod's text and
layout functions beside this plugin's copies in `client/format.ts`, and
take the same steps through the mod and `client/state.ts`, which holds
everything the panel does apart from drawing. For the types, run
`npm install` and `npm run typecheck` in a copy of this folder outside the
repository.

For a visual check, start a separate Paseo daemon with its own
`PASEO_HOME` and an isolated `HOME`, with usage readings off. Turn on
plugins in its configuration and run `takt panel install paseo` from
this checkout with the same `HOME`, `XDG_CONFIG_HOME` and `PASEO_HOME`.
Put a `takt` wrapper first on the daemon's `PATH` that answers
`panel --json VIEW` with `takt panel --demo --json VIEW` minus
`"demo": true`, calling the real `takt` by its full path, sleeps for
more than a minute on `wake`, and logs every other command instead of
running it. The demo data offers no actions, so have the wrapper add
them: `"can_wake": true` in the sleeping machine's `host`,
`"panel_actions": true` in Fleet, and in Accounts `"switch": true` in an
inactive profile's row and a `permissions` entry such as
`{"id": "claude", "name": "Claude Code", "supported": true, "skip": false}`.
Add a workspace, then open the panel with **Takt Fleet**, **Takt
Accounts** or **Takt Sidebar** in the command center. Compare it with
the Herdr panel on the same data, in light and dark appearances at
phone, tablet and desktop widths. Check each image for real account data
and host names before sharing it.

## Differences from the Herdr panel

`client/` ports the Herdr desktop mod (`../herdr/desktop/mods/takt/main.js`)
function by function, under the same names. These differences are the
ones Paseo forces:

- **Where it lives.** Herdr docks the panel in a layout or splits it into
  a space. Paseo has no layouts to edit, so Takt is a workspace panel:
  **Takt Sidebar** opens or closes it in the workspace's Explorer, and
  **Takt Fleet** and **Takt Accounts** split it to the right of the
  focused pane, like the mod's palette entries. Paseo has no splits on
  phones and touch tablets, so there they open in the main pane, and so
  do terminals. Herdr's dialog for adding Takt to a shared layout has no
  counterpart. The panel needs a workspace, because a terminal belongs to
  one.
- **Terminals.** Herdr opens a tab in the active space for **Edit
  AGENTS.md**, **Add account**, **Sign in again**, **Remove** and the
  start button. Here the same `takt` command runs in a new Paseo terminal
  in the panel's workspace, beside the panel. Before Paseo 0.23 the tab is
  named after the command.
- **Hover.** Phones and tablets have no pointer, so they have no tooltips;
  screen readers get the texts as labels. In the desktop and web apps the
  tooltips are the mod's texts, drawn by the browser, since Paseo offers
  plugins no tooltip. Wake appears while the pointer is over a machine or
  its details are open, as in Herdr, so on a phone it shows with the
  details. The remove mark on an avatar needs a pointer too; a tap on the
  avatar removes the profile as a click does in Herdr.
- **Provider icons ship with the plugin.** Herdr supplies the provider
  icons to its panel. Paseo has other ones, so the plugin carries Herdr's
  own and draws them the same way.
- **Surfaces and text.** Surfaces, borders, text colors, the accent, the
  text font and the text inputs are Paseo's, as Herdr uses its own. Code
  is in JetBrains Mono, as in Herdr, or the device's code font. Herdr's
  background and surface both map to Paseo's base surface, since Paseo
  has one color for both. Status, provider, priority and chart colors
  and all sizes are the mod's.
- **Host name.** Confirmations, Permissions and the AGENTS.md tooltip
  name the Paseo host where Herdr says "This computer" for the local
  machine.
- **Errors.** When Paseo can't open a terminal, the panel shows the mod's
  account failure text, "Check takt accounts on this host before trying
  again." Herdr's tabs open without a failure path.
- **A wake is answered in turns.** Paseo's daemon ends a plugin's answer
  after 30 seconds and a client stops waiting after 60, and a wake can take
  5.5 minutes. The server runs it to its end, and the panel asks for the
  result every 25 seconds, also while it shows Accounts. Panels that wake
  the same machine share one wake, on any client of the daemon. The panel
  looks and behaves the same as Herdr's.
- **Screen readers hear about a wake.** The panel announces "Waking mini…"
  from a live region, in the desktop and web apps and on Android. React
  Native has none for iPhone and iPad, and Herdr's mod API has none.
