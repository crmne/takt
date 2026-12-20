// Check the plugin's command boundary, and that its text, layout rules and
// behavior are the Herdr mod's. Node 22.18 or later strips the TypeScript types:
// node --experimental-vm-modules --test extensions/paseo/plugin.test.mjs
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";
import { createContext, SourceTextModule, SyntheticModule } from "node:vm";
import { actionArgs, cleaned, commandText, validAction, wakeTimeout } from "./shared/actions.ts";
import * as port from "./client/format.ts";
import { openBeside } from "./client/layout.ts";
import { State, wakesOf } from "./client/state.ts";
import { palette, priorityColor, providers } from "./client/theme.ts";
import { ringSvg, tinted, withIDs } from "./client/svg.ts";
import { keep, turn, wake } from "./server/wake.ts";

// The Herdr mod with its host imports stubbed out, as main.test.mjs loads it.
async function herdr(host = {}) {
  const source = await readFile(new URL("../herdr/desktop/mods/takt/main.js", import.meta.url), "utf8");
  const names = ["thousands", "memory", "logSummary", "jobInfo", "jobFields", "queueLabel", "reasonWidth", "liveState", "jobColumns", "shares", "statSpace", "summaryStats",
    "machineNotes", "palette", "priorityColor", "providers", "ring", "wakeTimeout"];
  // The mod follows a test's mocked clock.
  const context = createContext({ Date });
  const mod = new SourceTextModule(source + "\nexport { " + names.join(", ") + " };", { context });
  const stub = { "gpui-kit": ["View", "div", "svg", "image", "PathBuilder"], "gpui-base": ["h_flex", "v_flex", "InputState", "Input", "Switch"],
    herdr: ["layout", "layouts", "shared", "appHome", "readTextFile", "closeOverlay", "panes", "run", "checking", "exec", "props", "spaces", "theme", "window"] };
  await mod.link(name => new SyntheticModule(stub[name], function () {
    for (const key of stub[name]) this.setExport(key, key === "View" ? class {} : host[key] ?? null);
  }, { context }));
  await mod.evaluate();
  return { ...mod.namespace, global: context };
}

test("each change becomes one fixed takt command", () => {
  const cases = [
    [{ kind: "use", provider: "claude", account: "work" }, ["accounts", "use", "claude", "work"]],
    [{ kind: "rename", provider: "claude", account: "work", name: "Side project (2)" }, ["accounts", "rename", "claude", "work", "Side project (2)"]],
    [{ kind: "auto", provider: "codex", on: false }, ["accounts", "auto", "codex", "off"]],
    [{ kind: "permissions", agent: "codex", skip: true }, ["accounts", "skip-permissions", "codex", "on"]],
    [{ kind: "set", machine: "mac-mini", setting: "jobs", value: "off" }, ["machine", "set", "mac-mini", "--jobs", "off"]],
    [{ kind: "set", machine: "mac-mini", setting: "trusted", value: "on" }, ["machine", "set", "mac-mini", "--trusted", "on"]],
    [{ kind: "set", machine: "atlas", setting: "interactive-mem", value: "4096M" }, ["machine", "set", "atlas", "--interactive-mem", "4096M"]],
    [{ kind: "set", machine: "atlas", setting: "auto-sleep-after", value: "default" }, ["machine", "set", "atlas", "--auto-sleep-after", "default"]],
    [{ kind: "check", machine: "atlas" }, ["machine", "check", "atlas"]],
    [{ kind: "wake", machine: "notebook" }, ["wake", "notebook"]],
    [{ kind: "wake", machine: "notebook", running: "1" }, ["wake", "notebook"]],
    [{ kind: "sleep", machine: "notebook" }, ["sleep", "notebook"]],
    [{ kind: "move", machine: "atlas", direction: "down" }, ["panel", "down", "atlas"]],
    [{ kind: "event", id: "12", action: "retry" }, ["panel", "retry", "12"]],
    [{ kind: "join", code: "ABC-234", approve: true }, ["approve", "ABC-234"]],
    [{ kind: "gc", preview: true }, ["gc", "--dry-run", "--json"]],
    [{ kind: "gc", preview: false }, ["gc", "--json"]],
  ];
  for (const [action, argv] of cases) assert.deepEqual(actionArgs(action), argv);
  assert.equal(commandText({ kind: "check", machine: "atlas" }), "takt machine check atlas");
});

test("a terminal opens beside Takt", () => {
  const explorer = { id: "e", kind: "explorer", tabIds: ["docked"] };
  const one = { id: "a", kind: "main", tabIds: ["takt", "chat"] }, two = { id: "b", kind: "main", tabIds: [] };
  // tabbed is the pane where Paseo already gave the terminal a tab.
  const open = (takt, panes, tabbed) => {
    const calls = [];
    openBeside({ get: () => ({ panes }), open(_, options) { calls.push(options?.placement); return { tabId: "t", paneId: tabbed ?? options?.placement.paneId ?? null }; },
      move(tab, placement) { calls.push([tab, placement]); } }, takt, { panelId: "paseo/terminal" });
    return calls;
  };
  const pane = { type: "pane", paneId: "b" }, split = { type: "split", paneId: "a", side: "right" };
  assert.deepEqual(open("takt", [explorer, one, two], "b"), [pane]);
  assert.deepEqual(open("takt", [explorer, one, two], "a"), [pane, ["t", pane]]);
  assert.deepEqual(open("takt", [explorer, one], "new"), [split]);
  assert.deepEqual(open("takt", [explorer, one], "a"), [split, ["t", split]]);
  assert.deepEqual(open("docked", [explorer, one], "a"), [{ type: "pane", paneId: "a" }]);
  assert.deepEqual(open("docked", [explorer]), [undefined]);
});

test("a client can't widen a command", () => {
  for (const action of [
    null, "accounts use claude work", { kind: "run", command: "rm -rf ~" },
    { kind: "use", provider: "claude", account: "--home=/tmp" },
    { kind: "use", provider: "claude", account: "next" },
    { kind: "use", provider: "Claude Code", account: "work" },
    { kind: "rename", provider: "claude", account: "--home=/tmp", name: "Work" },
    ...["", "a;id", "$(id)", "a\nb", "x".repeat(49), undefined, ["Work"]].map(name => ({ kind: "rename", provider: "claude", account: "work", name })),
    { kind: "wake", machine: "atlas", running: 1 },
    { kind: "auto", provider: "codex", on: "yes" },
    { kind: "set", machine: "atlas", setting: "wake-command", value: "curl x" },
    { kind: "set", machine: "atlas", setting: "jobs", value: "maybe" },
    { kind: "set", machine: "atlas", setting: "interactive-mem", value: "4096" },
    { kind: "set", machine: "-atlas", setting: "jobs", value: "on" },
    { kind: "event", id: "0", action: "retry" },
    { kind: "move", machine: "atlas", direction: "left" },
    { kind: "join", code: "abc 234", approve: true },
    // Inherited keys are no settings.
    { kind: "set", machine: "atlas", setting: "toString", value: "default" },
    { kind: "set", machine: "atlas", setting: "__proto__", value: "default" },
    // A regex would read these as strings.
    { kind: "use", provider: ["claude"], account: "work" },
    { kind: "check", machine: ["atlas"] },
    { kind: "event", id: 12, action: "retry" },
    { kind: "set", machine: "atlas", setting: ["jobs"], value: "on" },
  ]) {
    assert.equal(validAction(action), false, JSON.stringify(action));
  }
});

// Copy across the vm boundary, so deepEqual compares values, not realms.
const plain = value => JSON.parse(JSON.stringify(value));

test("text and layout rules are the Herdr mod's", async () => {
  const mod = await herdr();
  const jobs = [
    { title: "Unit tests", kind: "job", id: "a", priority: "P1", tags: ["go"], cpu: 2, memory: 0, measured_mem: true, hint: "4m",
      job: { requested_by: "Codex (abc)", submitter: "studio", project: "takt", cores: 2, memory: 2048, created: 1, started: 2 } },
    { title: "A very long integration test name that goes on", kind: "queue", id: "b", priority: "P2", warning: "waits for room on a machine with 8 cores · or GPU",
      wait_short: "Waits for room on a machine with 8 cores", hint: "wait 2m", job: { cores: 8, memory: 4096, requeues: 1 } },
    { title: "Lint", kind: "recent", id: "c", badge: "failed", machine: "atlas", at: 86400000, exit_code: 2, cpu: 1, memory: 512,
      job: { cores: 1, memory: 512, peak_mem_mb: 300, avg_cpu_cores: 0.5, ended: 3, shares: "" } },
    { title: "Attached", kind: "job", id: "d", job: { shares: "a" } },
    { title: "Old host", kind: "queue", warning: "waiting", facts: ["x", "y"] },
  ];
  for (const j of jobs) {
    assert.deepEqual(port.jobFields(j), plain(mod.jobFields(j)), j.title);
    assert.deepEqual(port.jobInfo(j), plain(mod.jobInfo(j)), j.title);
    assert.equal(port.queueLabel(j), mod.queueLabel(j), j.title);
    for (const width of [180, 260, 320, 420, 560, 700, 1000]) assert.deepEqual(port.jobColumns(j, width), plain(mod.jobColumns(j, width)), j.title + " at " + width);
  }
  const host = { busy: 90, free: 1024, cpu_live: true, mem_live: true, budget: 6144, reserved_cpu: 1, reserved_mem: 512, cpu_pressure: 30 };
  for (const key of ["cpu", "memory"]) for (const set of [jobs.slice(0, 3), [], [jobs[1]]])
    for (const h of [host, { busy: 10, free: 0 }]) assert.deepEqual(port.shares(key, key === "cpu" ? 8 : 8192, set, h), plain(mod.shares(key, key === "cpu" ? 8 : 8192, set, h)));
  const stats = [{ name: "CPU", value: "40%" }, { name: "MEM", value: "3G" }, { name: "GPU", value: "10%" }, { name: "GPU", value: "70%" }, { name: "DSK", value: "1 MB/s" }, { name: "NET", value: "2 KB/s" }];
  for (const room of [0, 100, 200, 300, 460, 620]) {
    assert.deepEqual(port.summaryStats(stats, room), plain(mod.summaryStats(stats, room)));
    assert.deepEqual(port.summaryStats(stats.slice(0, 2), room), plain(mod.summaryStats(stats.slice(0, 2), room)));
  }
  for (const width of [200, 354, 800]) {
    assert.equal(port.statSpace(width, "atlas"), mod.statSpace(width, "atlas"));
    assert.equal(port.reasonWidth(width), mod.reasonWidth(width));
  }
  const log = [{ kind: "recent", badge: "done" }, { kind: "recent", badge: "lost" }, { kind: "event" }];
  for (const filter of ["all", "failed"]) assert.equal(port.logSummary(log, log, filter), mod.logSummary(log, log, filter));
  for (const n of [0, 512, 1024, 1536, 12345.6]) {
    assert.equal(port.memory(n), mod.memory(n));
    assert.equal(port.thousands(n), mod.thousands(n));
  }
  const t = { amber: "a", muted: "m", green: "g" };
  for (const panel of [{ demo: true }, { problem: "x" }, { data: null }, { data: {}, view: "fleet" }, { data: {}, view: "accounts" }])
    assert.deepEqual(port.liveState({ demo: false, data: null, problem: null, view: "fleet", ...panel }, t),
      plain(mod.liveState({ demo: false, data: null, problem: null, view: "fleet", host: null, ...panel }, t)));
});

test("updates, colors and providers are the Herdr mod's", async () => {
  const mod = await herdr();
  const update = "update to 0.4.0 · unavailable · install", setup = "Git · install git";
  for (const h of [{ readiness: [update, setup, "Other"], needs: [setup] }, { readiness: [update], upgrade: "Upgrading… 42%" }, { readiness: [] }])
    for (const open of [false, true]) assert.deepEqual(port.machineNotes(h, open), plain(mod.machineNotes(h, open)));
  assert.deepEqual(port.machineNotes({ readiness: [update] }, false), ["Couldn’t update to 0.4.0"]);
  assert.deepEqual(providers, plain(mod.providers));
  assert.equal(wakeTimeout, mod.wakeTimeout);
  const t = { muted: "m" };
  for (const p of ["P0", "P1", "P2", "P3", "P9", undefined]) assert.equal(priorityColor(p, t), mod.priorityColor(p, t));
  for (const surface of ["#ffffff", "#1e1e1e"]) {
    const ours = palette({ colors: { surface0: surface, surface1: "r", surface2: "h", border: "b", foreground: "f", foregroundMuted: "m", accent: "a" } });
    const theirs = (await herdr({ theme: () => ({ surface, foreground: "f", accent: "a" }) })).palette();
    for (const key of ["dark", "green", "amber"]) assert.equal(ours[key], theirs[key], key);
    for (const id of providers) assert.equal(ours.tint(id), theirs.tint(id), id);
  }
});

test("rings are the Herdr mod's arcs", async () => {
  const drawn = [];
  const box = new Proxy(() => {}, { get: () => () => box });
  const mod = await herdr({ div: () => box, h_flex: () => box, PathBuilder: { stroke: width => {
    let d = "";
    const path = { move_to: (x, y) => (d += `M${x} ${y}`, path), build: () => ({ d, width }),
      arc_to: (rx, ry, turn, large, sweep, x, y) => (d += `A${rx} ${ry} ${turn} ${+large} ${+sweep} ${x} ${y}`, path) };
    return path;
  } } });
  mod.global.window = { paint_path: ({ d, width }, color) => { drawn.push([d, color, String(width)]); return box; } };
  const t = { border: "#ddd", amber: "#a60" };
  for (const size of [16, 56]) for (const percent of [0, 3, 50, 51, 79, 80, 100]) {
    drawn.length = 0;
    mod.ring(percent, size, t);
    const paths = [...ringSvg(percent, size, t).matchAll(/ d="(.*?)" fill="none" stroke="(.*?)" stroke-width="(.*?)"/g)].map(m => m.slice(1));
    assert.deepEqual(paths, drawn, percent + "% at " + size);
  }
});

test("every provider has Herdr's icon, and only Codex keeps its colors", async () => {
  const source = await readFile(new URL("./client/icons.ts", import.meta.url), "utf8");
  const files = Object.fromEntries([...source.matchAll(/import (\w+) from "\.\/providers\/(.*?)"/g)].map(m => [m[1], m[2]]));
  const icons = source.match(/providerIcons[^{]*{(.*?)};/s)[1];
  for (const id of providers) {
    const name = id === "agy" ? "antigravity" : id;
    assert.match(icons, id === "codex" ? /\bcodex,/ : new RegExp(`\\b${id}: tinted\\(${name}\\)`));
    const svg = await readFile(new URL("./client/providers/" + files[name], import.meta.url), "utf8");
    const icon = tinted(svg);
    assert.match(icon, /^<svg/, "Paseo takes no XML prologue");
    const fills = icon.replace(/<mask.*?<\/mask>/s, "").matchAll(/ fill="(.*?)"/g);
    for (const [, fill] of fills) assert.ok(["none", "currentColor"].includes(fill), id + " " + fill);
    // Two copies on one page share no ID, and every reference still resolves.
    const ids = text => [...text.matchAll(/ id="(.*?)"/g)].map(m => m[1]);
    const [a, b] = [withIDs(svg, ":r1:"), withIDs(svg, ":r2:")];
    assert.ok(!ids(a).some(x => ids(b).includes(x)));
    for (const [, ref] of a.matchAll(/url\(#(.*?)\)/g)) assert.ok(ids(a).includes(ref), ref);
  }
});

const settle = () => new Promise(resolve => setImmediate(resolve));

test("a wake outlasts one answer, and panels share it", async t => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  assert.ok(turn < 30000, "the daemon ends a plugin's answer after 30 seconds");
  assert.ok(keep >= 600000, "a phone may sleep through the end");
  const ends = [];
  const limits = [];
  const run = limit => new Promise((resolve, reject) => limits.push(limit) && ends.push(ok => { ok ? resolve() : reject(new Error()); return settle(); }));
  // One request, and the answer it has when its turn is over.
  const ask = async (id, machine = "mini") => {
    const answer = wake(machine, id, run);
    await settle();
    t.mock.timers.tick(turn);
    return answer;
  };
  const { running: first } = await ask();
  assert.deepEqual(await ask(first), { running: first });
  assert.deepEqual(await ask(), { running: first }, "another panel joins the wake");
  assert.equal(ends.length, 1);
  assert.deepEqual(limits, [(await herdr()).wakeTimeout]);
  assert.deepEqual(await ask(first, "atlas"), { failed: true }, "an ID belongs to its machine");
  const { running: other } = await ask(undefined, "atlas");
  assert.notEqual(other, first);
  await ends[1](true);
  await ends[0](true);
  assert.deepEqual(await ask(first), { failed: false });
  const { running: second } = await ask();
  assert.equal(ends.length, 3, "a wake that ended allows a new one");
  await ends[2](false);
  assert.deepEqual(await ask(first), { failed: false }, "the other panel still gets its own result");
  assert.deepEqual(await ask(second), { failed: true });
  t.mock.timers.tick(keep);
  assert.deepEqual(await ask(first), { failed: true }, "forgotten, as after a reload of the plugin");
  assert.equal(ends.length, 3, "asking for a wake never starts one");
});

// One Takt panel, the mod's or this one's, on commands the test answers.
// Both take the same steps and must show the same state after each.
async function open(kind, view, key = String(Math.random())) {
  const panel = { shown: true, commands: [], ends: {}, held: [], hold: false, broken: [], rows: {
    fleet: [{ kind: "machine", title: "mini", badge: "asleep", host: { can_wake: true } }],
    accounts: [{ title: "Test", provider: "claude", account: "Work", name: "Work", switch: true, auto: false, impact: "New sessions only" }],
  } };
  const tab = (name, args) => panel.commands.push("tab " + name + ": " + args.join(" "));
  const exec = args => {
    panel.commands.push(args.join(" "));
    if (args[0] === "wake") return new Promise(resolve => { panel.ends[args[1]] = code => { resolve({ code, stdout: "" }); return settle(); }; });
    const result = { code: panel.broken.includes(args[0]) ? 1 : 0, stdout: args[0] === "gc"
      ? JSON.stringify({ dry_run: args.includes("--dry-run"), folders: [{ removed: true }, { removed: false, cleared: ["node_modules"] }, { cleared: [] }, {}] })
      : JSON.stringify({ view: args.at(-1), rows: panel.rows[args.at(-1)], ...panel.extra }) };
    return panel.hold ? new Promise(resolve => panel.held.push(() => { resolve(result); return settle(); })) : Promise.resolve(result);
  };
  let state, args;
  if (kind === "herdr") {
    const cx = { spawn: task => { task(cx); }, notify() {}, timer: { every: (_, run) => { panel.tick = () => run(cx); }, after: (ms, run) => { setTimeout(() => run(cx), ms); } } };
    const mod = await herdr({
      checking: () => false, window: () => ({ visible: true }), props: () => ({ view }), panes: () => [], run: (_, { name, argv }) => tab(name, argv),
      spaces: () => [{ id: "s1", active: true, machine: "host" }], exec: (_, args) => exec([...args]),
      InputState: { new: () => { let text = ""; return { on() {}, focus() {}, value: () => text, set_value(next) { text = next; } }; } },
    });
    state = new mod.default();
    state.init({}, cx);
    args = action => [...action.args];
    Object.assign(panel, {
      reset: name => state.reset("host", name), fetch: action => state.fetchData(cx, action),
      act: (title, action) => state.machineAction(state.data?.rows[0], title, actionArgs(action), cx),
      ask: (auto, i = 0) => state.ask(state.data?.rows[i], auto, cx), review: () => state.reviewScratch(cx),
      manage: (action, r) => state.manage(action, r), permission: p => state.askPermission(p, cx), event: (r, action) => state.eventAction(r, action, cx),
      startRename: r => state.startRename(r, cx), type: (edit, text) => edit.input.set_value(text), finishRename: edit => state.finishRename(edit, cx),
    });
  } else {
    const run = async action => {
      const { code, stdout } = await exec(actionArgs(action));
      if (action.kind === "wake") return { failed: code !== 0 };
      if (code) throw new Error();
      return action.kind === "gc" ? { removed: cleaned(JSON.parse(stdout).folders) } : {};
    };
    const load = async ({ view }) => {
      const { code, stdout } = await exec(["panel", "--json", view]);
      if (code) throw new Error();
      return JSON.parse(stdout);
    };
    state = new State({ id: "host", label: "host", load, run, open: async (name, args) => { tab(name, ["takt", ...args]); }, notify() {}, shown: () => panel.shown }, view, false, wakesOf(key));
    args = action => actionArgs(action.action);
    Object.assign(panel, {
      reset: name => state.reset(name), fetch: action => state.fetchData(action),
      act: (title, action) => state.machineAction(state.data?.rows[0], title, action),
      ask: (auto, i = 0) => state.ask(state.data?.rows[i], auto), review: () => state.reviewScratch(),
      tick: () => state.tick(), manage: (action, r) => state.manage(action, r), permission: p => state.askPermission(p), event: (r, action) => state.eventAction(r, action),
      startRename: r => state.startRename(r), type: (edit, text) => { edit.value = text; }, finishRename: edit => state.finishRename(edit),
    });
  }
  panel.state = state;
  panel.show = async name => { panel.reset(name); panel.fetch(); await settle(); };
  panel.confirm = () => { const action = state.pending; state.pending = null; if (action) panel.fetch(action); return settle(); };
  panel.wake = () => { panel.act("Wake", { kind: "wake", machine: "mini" }); return panel.confirm(); };
  panel.look = () => plain({
    commands: panel.commands, busy: state.busy, refreshing: state.refreshing, problem: state.problem, notice: state.notice,
    rows: state.data?.rows ?? null, waking: state.waking() ?? null, due: state.due, filter: state.filter, logOpen: state.logOpen,
    pending: state.pending && { title: state.pending.title, impact: state.pending.impact ?? null, expires: state.pending.expires, args: args(state.pending) }, rename: state.rename?.key ?? null,
  });
  await panel.show(view);
  return panel;
}

// Take the steps on both panels, or let a number of milliseconds pass for both,
// in turns as short as the mod's own timers.
async function sideBySide(t, view, steps) {
  t.mock.timers.reset();
  t.mock.timers.enable({ apis: ["setTimeout", "Date"] });
  const [mod, ours] = [await open("herdr", view), await open("paseo", view)];
  assert.deepEqual(ours.look(), mod.look(), "open");
  for (const [name, step] of Object.entries(steps)) {
    if (typeof step === "number") for (let ms = step; ms > 0; ms -= 100) t.mock.timers.tick(Math.min(ms, 100));
    else for (const panel of [mod, ours]) await step(panel);
    await settle();
    assert.deepEqual(ours.look(), mod.look(), name);
  }
  return ours;
}
const failure = "Check takt status on this host before trying again.";

test("a wake locks Fleet, outlives a tab switch and reports a failure once, as in Herdr", async t => {
  for (const code of [0, 1]) {
    const seen = new Map();
    const see = step => async p => { await step(p); await settle(); seen.set(p, [...seen.get(p) ?? [], [p.state.waking(), p.state.problem]]); };
    const panel = await sideBySide(t, "fleet", {
      "wake": see(p => p.wake()),
      "locked": async p => { p.fetch(); p.act("Request sleep", { kind: "sleep", machine: "mini" }); await p.wake(); },
      "Accounts": see(p => p.show("accounts")),
      "Accounts stays usable": async p => { p.ask(false); await p.confirm(); },
      "Fleet again": see(p => p.show("fleet")),
      "still locked": async p => { p.fetch(); await p.wake(); },
      "a read from before the wake ended": p => { p.reset("fleet"); p.hold = true; p.fetch(); p.hold = false; },
      "ended": see(p => p.ends.mini(code)),
      "the late read": see(p => p.held.shift()()),
      "a new wake": async p => { await p.show("fleet"); await p.wake(); },
      "ended out of sight": see(async p => { await p.show("accounts"); await p.ends.mini(code); }),
      "Fleet reports it": see(p => p.show("fleet")),
      "only once": see(p => p.show("fleet")),
    });
    const problem = code ? failure : null;
    assert.deepEqual(seen.get(panel), [["mini", null], [undefined, null], ["mini", null], [undefined, problem], [undefined, problem],
      [undefined, null], [undefined, problem], [undefined, null]]);
    assert.equal(panel.commands.filter(c => c === "wake mini").length, 2);
  }
});

test("a wake outlives its panel: the next one is locked and shows the failure once", async t => {
  t.mock.timers.enable({ apis: ["setTimeout", "Date"] });
  const later = async (panel, ms) => { t.mock.timers.tick(ms); panel.tick(); await settle(); };
  const first = await open("paseo", "fleet", "one");
  await first.wake();
  // Paseo unmounts it, and its request goes on.
  first.shown = false;
  const next = await open("paseo", "fleet", "one"), other = await open("paseo", "fleet", "two");
  assert.deepEqual([next.state.waking(), other.state.waking()], ["mini", undefined], "each panel has its own wakes");
  next.act("Request sleep", { kind: "sleep", machine: "mini" });
  assert.equal(next.state.pending, null, "locked");
  await first.ends.mini(1);
  await later(first, 2000);
  assert.equal(first.state.problem, null, "nobody sees this panel");
  await later(next, 0);
  await later(other, 0);
  assert.deepEqual([next.state.waking(), next.state.problem, other.state.problem], [undefined, failure, null]);
  await later(next, 10000);
  assert.equal(next.state.problem, null, "only once");
  assert.equal([...first.commands, ...next.commands, ...other.commands].filter(c => c === "wake mini").length, 1);
});

test("a read that fails during a wake hides neither message", async t => {
  const unread = "Can’t load fleet. Check the connection and run takt panel --json fleet on this host.";
  const { state, ...panel } = await sideBySide(t, "fleet", {
    "wake": p => p.wake(),
    "unread": async p => { p.broken = ["panel"]; await p.show("fleet"); },
  });
  assert.deepEqual(state.messages(), ["Waking mini…", unread]);
  await panel.ends.mini(0);
  assert.deepEqual(state.messages(), [unread]);
});

test("controls work through a background read, and a confirmed action comes first", async t => {
  const panel = await sideBySide(t, "accounts", {
    "background read": p => { p.hold = true; p.fetch(); p.fetch(); },
    "ask": p => p.ask(false),
    "the read ends": p => p.held.shift()(),
    "another read": p => { p.confirmed = p.state.pending; p.state.pending = null; p.fetch(); },
    "confirm": p => { p.hold = false; p.fetch({ ...p.confirmed, token: p.state.token }); },
    "the read from before": p => p.held.shift()(),
    "a stale confirmation": p => p.fetch(p.confirmed),
    "locked by an action": p => { p.ask(true); p.hold = true; const action = p.state.pending; p.state.pending = null; p.fetch(action); p.ask(false); },
    "done": async p => { p.hold = false; await p.held.shift()(); },
    "a failed action": async p => { p.ask(true); p.broken = ["accounts"]; await p.confirm(); },
  });
  assert.equal(panel.commands.filter(c => c === "accounts use claude Work").length, 1);
  assert.equal(panel.state.problem, "Check takt accounts on this host before trying again.");
});

test("renaming sends a new, valid name once, as in Herdr", async t => {
  const type = text => p => {
    p.startRename(p.state.data.rows[0]);
    p.edit = p.state.rename;
    p.type(p.edit, text);
    p.finishRename(p.edit);
  };
  const steps = {
    "start": p => p.startRename(p.state.data.rows[0]),
    "kept through a read": p => p.fetch(),
    "renamed": type("  Side   project (2) "),
    "only once": p => p.finishRename(p.edit),
    "left": p => { p.startRename(p.state.data.rows[0]); const edit = p.state.rename; p.state.rename = null; p.type(edit, "Elsewhere"); p.finishRename(edit); },
    "while another action runs": async p => {
      p.hold = true;
      p.ask(false);
      const { pending } = p.state;
      p.startRename(p.state.data.rows[0]);
      p.state.pending = null;
      p.startRename(p.state.data.rows[0]);
      p.edit = p.state.rename;
      p.type(p.edit, "Later");
      p.fetch(pending);
      p.finishRename(p.edit);
      p.hold = false;
      await p.held.shift()();
    },
    "and ends": 100,
    "older takt": p => p.startRename({ ...p.state.data.rows[0], name: undefined }),
  };
  for (const text of ["Work", "   ", "a;id", "$(id)", "x".repeat(49)]) steps[text] = type(text);
  const panel = await sideBySide(t, "accounts", steps);
  assert.deepEqual(panel.commands.filter(c => c.startsWith("accounts")), ["accounts rename claude Work Side project (2)", "accounts use claude Work", "accounts rename claude Work Later"]);
  assert.match(panel.state.notice, /^Names take/);
});

test("scratch cleanup and Fleet without machines follow Herdr", async t => {
  const panel = await sideBySide(t, "accounts", {
    "review": p => p.review(),
    "clean": async p => { await p.confirm(); assert.equal(p.state.notice, "Folders cleaned: 2"); },
    "no answer": async p => { p.broken = ["gc"]; p.review(); },
  });
  assert.deepEqual(panel.commands.filter(c => c.startsWith("gc")), ["gc --dry-run --json", "gc --json", "gc --dry-run --json"]);
  const log = [{ kind: "recent", title: "a", badge: "done" }];
  const empty = "No workers connected. Run takt doctor to check this host.";
  const fleet = await sideBySide(t, "fleet", { "no rows": p => { p.rows.fleet = []; p.extra = { empty, log }; return p.show("fleet"); } });
  assert.deepEqual(fleet.state.messages(), [empty]);
  assert.equal(fleet.state.logOpen, true);
});

test("the panel asks for a running wake by ID, and again when a request fails", async t => {
  t.mock.timers.enable({ apis: ["setTimeout", "Date"] });
  const asked = [];
  let next = async () => ({ running: "7" });
  const run = action => { asked.push(action.running); return next(); };
  const state = new State({ id: "h", label: "h", run, load: async () => ({ view: "fleet", rows: [] }), open: async () => {}, notify() {}, shown: () => true }, "fleet", false, wakesOf("asks"));
  const lost = async () => { throw new Error("lost"); };
  const wait = async ms => { t.mock.timers.tick(ms); await settle(); };
  let turns = 0;
  next = async () => ++turns < 3 ? { running: "7" } : lost();
  const answer = state.exec({ kind: "wake", machine: "mini" });
  await settle();
  assert.deepEqual(asked, [undefined, "7", "7"]);
  next = async () => ({ failed: false });
  await wait(1000);
  assert.deepEqual(await answer, { failed: false }, "a lost request is asked again");
  // A daemon that stays away: the panel gives up when the wake's own limit is over.
  turns = 0;
  next = async () => ++turns < 2 ? { running: "8" } : lost();
  const given = assert.rejects(state.exec({ kind: "wake", machine: "mini" }), /lost/);
  await settle();
  await wait(1000);
  assert.equal(turns, 3);
  await wait(wakeTimeout);
  assert.equal(turns, 4, "one more try once the limit is over");
  await wait(1000);
  await given;
  assert.equal(turns, 4);
  // A phone that slept through the limit: its first error comes after it.
  let fail;
  turns = 0;
  next = () => ++turns < 2 ? Promise.resolve({ running: "9" }) : new Promise((_, reject) => { fail = reject; });
  const slept = state.exec({ kind: "wake", machine: "mini" });
  await settle();
  t.mock.timers.tick(wakeTimeout * 2);
  fail(new Error("lost"));
  await settle();
  next = async () => ({ failed: false });
  await wait(1000);
  assert.deepEqual(await slept, { failed: false });
  // The first request isn't repeated: it may have started nothing.
  next = lost;
  turns = asked.length;
  await assert.rejects(state.exec({ kind: "wake", machine: "mini" }), /lost/);
  assert.equal(asked.length, turns + 1);
});

test("refreshes and expiring confirmations keep Herdr's times", async t => {
  const tick = p => p.tick();
  const { commands, state } = await sideBySide(t, "accounts", {
    "almost 2 seconds": 1999, "early": tick,
    "2 seconds": 1, "a read that fails": p => { p.broken = ["panel"]; p.tick(); },
    "almost 10 seconds": 9999, "early after a failure": tick,
    "10 seconds": 1, "read again": p => { p.broken = []; p.tick(); },
    "ask": p => p.ask(false), "almost 30 seconds": 29999, "still asking": tick,
    "30 seconds": 1, "expired": tick,
  });
  assert.equal(commands.length, 4);
  assert.equal(state.pending, null);
});

test("account actions, permissions and events ask and run what Herdr does", async t => {
  const row = (provider, more) => ({ title: "Test " + provider, provider, account: "Work", name: "Work", switch: true, auto: true, ...more });
  const rows = [...providers.map(id => row(id)), row("claude", { account: "Old", reauth: true, subtitle: "Old · Pro" }), row("claude", { account: "next", switch: false }),
    row("claude", { account: "--x" }), row("unknown"), row("codex", { switch: false, auto: undefined })];
  const agents = ["claude", "codex"].flatMap(id => [true, false].map(skip => ({ id, name: "Agent " + id, supported: true, skip })))
    .concat({ id: "pi", name: "Pi", supported: false, skip: true }, { id: "pi", name: "Pi", supported: true }, { id: "--x", name: "X", supported: true, skip: true });
  const steps = { "rows": p => { p.rows.accounts = rows; p.extra = { permissions: agents }; return p.show("accounts"); } };
  const answer = (name, ask) => { steps[name] = ask; steps[name + ", cancelled"] = p => { p.state.pending = null; }; };
  for (const action of ["add", "instructions"]) steps[action] = p => p.manage(action);
  rows.forEach((r, i) => {
    for (const action of ["login", "remove", "start"]) steps[action + " " + i] = p => p.manage(action, p.state.data.rows[i]);
    for (const auto of [true, false]) answer("ask " + i + auto, p => p.ask(auto, i));
  });
  agents.forEach((_, i) => answer("permission " + i, p => p.permission(p.state.data.permissions[i])));
  const { commands } = await sideBySide(t, "accounts", steps);
  assert.ok(commands.includes("tab Test cursor: takt agent --account Work -- agent"));
  assert.ok(commands.includes("tab Sign in again: takt accounts manage login claude Old"));

  const log = [{ kind: "event", id: "7", title: "Build", retryable: true }, { kind: "event", id: "8", title: "Pull" }, { kind: "event", id: "0", title: "Bad" }, { kind: "recent", id: "9", title: "Job" }];
  const events = { "log": p => { p.extra = { log, panel_actions: true }; return p.show("fleet"); } };
  const each = (name, ask) => { events[name] = ask; events[name + ", cancelled"] = p => { p.state.pending = null; }; };
  log.forEach((_, i) => ["retry", "dismiss"].forEach(action => each(action + i, p => p.event(p.state.data.log[i], action))));
  events["retry runs"] = async p => { p.event(p.state.data.log[0], "retry"); await p.confirm(); };
  events["older coordinator"] = async p => { p.extra = { log }; await p.show("fleet"); p.event(p.state.data.log[0], "retry"); };
  assert.ok((await sideBySide(t, "fleet", events)).commands.includes("panel retry 7"));
});

test("Needs you and the first steps are the Herdr mod's", async () => {
  // Every element takes any call and keeps the text put in it.
  const element = () => {
    const own = [];
    const el = new Proxy(() => {}, { get: (_, key) => {
      if (key === "text") return own.flatMap(x => typeof x === "string" ? [x] : x?.text ?? []);
      if (key === "child") return x => { own.push(x); return el; };
      if (key === "children") return list => { own.push(...list); return el; };
      if (key === "when") return (on, draw) => { if (on) draw(el); return el; };
      return () => el;
    } });
    return el;
  };
  const mod = await herdr({ div: element, h_flex: element, v_flex: element, theme: () => ({ surface: "#ffffff" }) });
  const machine = (title, host = {}) => ({ kind: "machine", title, badge: "asleep", host });
  const one = [machine("mini", { needs: ["Git · install git"] })], two = [machine("mini"), machine("atlas", { coordinator: true })];
  const job = { kind: "job", title: "Test", machine: "mini" }, queued = { kind: "queue", title: "Test" };
  const other = "Another fleet is on this network";
  const seen = new Set();
  for (const rows of [[], one, two, [...one, job], [...two, job], [...two, queued]])
    for (const more of [{}, { taught: true }, { started: true }, { other_fleets: [other] }, { log: [{ kind: "recent", title: "Test", badge: "done", at: 1 }] }]) {
      const data = { view: "fleet", rows, ...more };
      const view = new mod.default(), content = element();
      Object.assign(view, { data, width: 354, demo: false, hideIntro: false, logOpen: false, filter: "all", drawers: new Set(), hardware: new Set(), expanded: new Set() });
      view.fleet(content, mod.palette());
      const text = plain(content.text), needed = port.needs(data), steps = port.firstSteps(data);
      const end = text.findIndex((x, i) => i > 1 && (x === rows[0]?.title || x.startsWith("QUEUE")));
      const drawn = [...needed.length ? ["Needs you", ...needed] : [], ...steps ? [steps[0], "Hide", ...steps.slice(1)] : []];
      assert.deepEqual(text.slice(2, end), drawn, JSON.stringify(data));
      drawn.forEach(x => seen.add(x));
    }
  for (const x of ["mini · Git · install git", other, "Your fleet is running on atlas", "2  Start a new agent session.", "+  If you have another computer, add it: takt join <host>"]) assert.ok(seen.has(x), x);
});

test("text has GPUI's default line height", async () => {
  // Herdr's sizes on a normal, a scaled and a Retina screen.
  for (const [scale, heights] of [[1, [13, 16, 18, 19, 19, 21, 22, 23]], [1.5, [38 / 3, 16, 18, 56 / 3, 58 / 3, 21.333333, 22, 68 / 3]], [2, [13, 16, 18, 18.5, 19.5, 21, 22, 22.5]]])
    [8, 10, 11, 11.5, 12, 13, 13.5, 14].forEach((size, i) => assert.ok(Math.abs(port.lineHeight(size, scale) - heights[i]) < 1e-4, size + " at " + scale + ": " + port.lineHeight(size, scale)));
  assert.ok(Math.abs(port.lineHeight(2.5 / 1.618034, 1) - 2) < 1e-4, "halves go down");
  // Label sets it, so every text has to be one. The one other Text is for screen readers.
  const source = async name => (await readFile(new URL("./client/" + name + ".tsx", import.meta.url), "utf8")).match(/<Text\b[^]*?>/g) ?? [];
  assert.equal((await source("parts")).length, 1);
  assert.equal((await source("fleet")).length + (await source("accounts")).length, 0);
  assert.match((await source("panel")).join("\n"), /^<Text role="status"[^<]*$/);
});

test("the log filter keeps lost jobs with failed ones, newest first", () => {
  const log = [{ title: "a", badge: "failed", at: 1 }, { title: "b", badge: "lost", at: 3 }, { title: "c", badge: "done", at: 2 }];
  assert.deepEqual(port.filteredLog(log, "failed", "").map(r => r.title), ["b", "a"]);
  assert.deepEqual(port.filteredLog(log, "all", "C").map(r => r.title), ["c"]);
});
