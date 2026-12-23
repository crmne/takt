# Takt for Orca

Takt's Fleet and Accounts in [Orca](https://orca.dev)'s right sidebar. The
panel is a port of the [Herdr desktop panel](../herdr/README.md), which is
its source of truth: the same two tabs, rows, readings, charts, menus,
wording, confirmations and two-second refresh. Change both together.

The page (`src/panel.ts`) draws what `takt panel --json VIEW` returns. A
frame in Orca cannot start a program, so it asks the plugin's worker
(`src/worker.ts`), which runs `takt` on the computer Orca runs on. The
worker runs only the commands the Herdr panel runs (`allowed` and
`allowedTab` in `src/logic.ts`) and refuses anything else.

## Try it

Orca 1.4.248 or newer, with Takt installed on the same computer.

```sh
orca plugin dev load extensions/orca
```

Orca lists what the plugin may do and prints the command that approves it.
The panel then appears as **Takt** in the right sidebar.

## Orca's plugin directory

Orca's community directory lists a repository that carries the
`orca-plugin` topic, from its newest `vX.Y.Z` tag. `orca-catalog.json` at
the repository's root tells it the plugin lives in `extensions/orca`, as
`crmne.takt`, and pins each version to a commit and a hash of its files.

A change to anything in `extensions/orca` changes that hash. Before the
release that ships it, raise `version` in `orca-plugin.json`, commit, and
put what this prints first in the entry's `releases`:

```sh
orca plugin release-entry extensions/orca
orca plugin validate orca-catalog.json
```

The directory shows the manifest's `icon`, `cover` and `screenshots`, from
`images/listing`. The screenshots are the whole Orca window at 1280x800 and
twice the scale, both tabs in both themes. The cover is the Fleet panel
beside takt.now's headline, at 1600x1000. Retake them when the panel's look
changes, with demo data only (see [Check the panel](#check-the-panel)).

Orca asks for three kinds of access:

- **Run its own code**: the worker that runs `takt`.
- **Read workspaces** and **open terminals**: Add account, Remove, Sign in
  again, Edit AGENTS.md and the start button open a terminal in the
  focused workspace, as the Herdr panel opens a tab.
- **Focus terminals**: to show that terminal once it opens.

## Check the panel

```sh
node --experimental-vm-modules --test extensions/orca/logic.test.mjs
orca plugin validate extensions/orca
```

The tests run the port's rules against the Herdr panel's own functions on
the same inputs, so a change to one that the other does not follow fails.

For screenshots use a separate Orca with its own home folder, and a `takt`
on its PATH that answers `panel --json VIEW` with `takt panel --demo --json
VIEW`, so no real account or job is captured. `orca plugin shot local.takt
--width 354` saves the panel as Orca draws it. Compare narrow (280, 354)
and wide (over 980) captures in both themes with the Herdr panel at the
same widths.

## Differences from the Herdr panel

Each of these is forced by Orca or Herdr. Anything else that differs is a
bug.

- **Always this computer.** Orca runs a plugin's worker on the desktop,
  whatever host the focused workspace is on. The panel reads the desktop's
  Takt, and confirmations say "This computer". Herdr's panel follows the
  selected space's machine.
- **No Takt Sidebar command.** Orca places panels in its right sidebar
  itself, so there is no layout to edit, and no pane to rename.
- **Provider icons ship with the plugin.** Herdr supplies the provider
  icons to its panel. Orca gives a frame none, so the plugin carries
  Herdr's own in `images/providers`, with their notices, and draws them
  the same way.
- **Terminals for tabs.** Account commands open in a terminal of the
  focused workspace. With no workspace focused they do nothing, as in
  Herdr with no active space.
- **Orca's fonts, tooltips and scrollbar.** Surfaces, text, borders and
  fonts come from Orca's theme, as Herdr's do in its panel. Priority, chart
  and status colors are Takt's, the same in both.
- **A wake is answered in turns.** Orca ends a panel's request after two
  minutes at the latest, and a wake can take 5.5. The worker runs it to its
  end, and the page asks for the result every 25 seconds, also while it
  shows Accounts. Two panels that wake the same machine share one wake. The
  panel looks and behaves the same as Herdr's.
- **Screen readers hear about a wake.** The page announces "Waking mini…"
  from a live region outside the part it redraws. Herdr's mod API has none.
- **No demo setting.** Herdr's `demo` prop exists for its gallery preview.
  The Orca panel shows the Demo state only when Takt itself returns demo
  data.
