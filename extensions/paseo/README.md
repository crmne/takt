# Takt for Paseo

The [user guide](../../docs/_agents/paseo.md) covers installation and
use, and `OVERVIEW.md` is the listing text. `shared/actions.ts` builds
every command's arguments from a fixed list and rejects anything else,
on the client and again on the server.

`takt panel install paseo` copies the embedded files to
`takt/paseo` in the user configuration directory, then runs
`paseo plugin install` on that folder, or `paseo plugin reload` when it
is already there. It uses the Herdr mod's installer: its receipt,
`.takt-installed`, lists each copied file with its SHA-256, so an upgrade
or removal stops at edited files and takes away files a newer version
dropped. Paseo compiles a directory source
itself and never runs npm, so the plugin imports only `react`,
`react-native`, `zod`, TanStack Query and `@getpaseo/plugin`.

## Check the plugin

Run `go test -race ./extensions/paseo` and
`node --test extensions/paseo/plugin.test.mjs` with Node 23.6 or later.
For the types, run `npm install` and `npm run typecheck` in a copy of
this folder outside the repository.

For a visual check, start a separate Paseo daemon with its own
`PASEO_HOME` and an isolated `HOME`, with usage readings off. Turn on
plugins in its configuration and install a copy of this folder. Put a
`takt` wrapper first on its `PATH` that answers `panel --json VIEW` with
`takt panel --demo --json VIEW` minus `"demo": true`, and logs every
other command instead of running it. This shows the actions with sample
data. Open the plugin's screen with `?param.demo=true` for the read-only
demo. Check light and dark appearances at phone, tablet and desktop
widths. Check each image for real account data and host names before
sharing it.

## Differences from Herdr and the web dashboard

Fleet follows `internal/coord/dashboard.html`: its history colors, the
event log starting on failed jobs, red failed badges, and the container
widths at which readings and job fields drop. An offline machine without a
sleep time shows "Asleep" and no ••• menu, as in the dashboard.

The plugin has no terminal, so it leaves out **Add account**, **Sign in
again**, **Remove**, starting an agent with a pinned profile and **Edit
AGENTS.md**. A profile that needs a new sign-in shows the
`takt accounts manage` command to run on the host. Hover details become
text, and the sidebar footer row with job counts takes the place of the
Herdr dock.

Paseo's own layout sets the rest. At a 768px window its sidebar leaves
the screen about 448px, so lanes show fewer readings than the dashboard
at the same window width. The header has the Takt mark and the Fleet and
Accounts tabs instead of the dashboard's title bar, and text, buttons and
switches use Paseo's fonts and native controls.
