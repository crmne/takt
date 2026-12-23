// The Orca panel's rules against the Herdr panel's own, on the same inputs, and
// the list of commands its worker may run. Run with:
//   node --experimental-vm-modules --test extensions/orca/logic.test.mjs
import assert from "node:assert/strict";
import { access, readFile } from "node:fs/promises";
import test from "node:test";
import { createContext, SourceTextModule, SyntheticModule } from "node:vm";
import * as orca from "./src/logic.ts";
import { takt } from "./src/worker.ts";

const names = ["machineNotes", "priorityColor", "shares", "logSummary", "summaryStats", "statSpace", "jobColumns", "queueLabel", "jobInfo", "jobFields", "memory", "reasonWidth", "thousands"];
const source = await readFile(new URL("../herdr/desktop/mods/takt/main.js", import.meta.url), "utf8");
const context = createContext();
const mod = new SourceTextModule(source + "\nexport { " + names.join(", ") + ", liveState };", { context });
const stubs = {
  "gpui-kit": ["View", "div", "svg", "image", "PathBuilder"],
  "gpui-base": ["h_flex", "v_flex", "InputState", "Input", "Switch"],
  "herdr": ["layout", "layouts", "shared", "appHome", "readTextFile", "closeOverlay", "panes", "run", "checking", "exec", "props", "spaces", "theme", "window"],
};
await mod.link(name => new SyntheticModule(stubs[name], function () {
  for (const key of stubs[name]) this.setExport(key, key === "View" ? class {} : null);
}, { context }));
await mod.evaluate();
const herdr = mod.namespace;
const same = (a, b) => assert.deepEqual(JSON.parse(JSON.stringify(a ?? null)), JSON.parse(JSON.stringify(b ?? null)));

const jobs = [
  { kind: "job", id: "a", title: "Unit tests", priority: "P0", cpu: 8, memory: 12288, hint: "4m00s", who: "journal", tags: ["here"], measured_cpu: true, measured_mem: true,
    job: { cores: 8, memory: 12288, project: "journal", requested_by: "claude (K4AR)", submitter: "atlas", created: 1e12, started: 1e12 + 5000, features: ["gpu"], gpu: 2048 } },
  { kind: "job", id: "b", title: "A very long job title that keeps going and going", priority: "P1", cpu: 1, memory: 512, hint: "12s", warning: "over its memory",
    job: { cores: 1, memory: 512, asked_cores: 4, peak_mem_mb: 300, avg_cpu_cores: 0.5, sizing: "from history", clamp: "capped", vm: "macOS" } },
  { kind: "queue", id: "c", title: "Integration tests", priority: "P2", hint: "wait 3m00s", warning: "waits for GPU memory on a machine with darwin · behind 2 jobs", wait_short: "waiting for the GPU memory",
    job: { cores: 4, memory: 4096, requeues: 2, pin: "atlas" } },
  { kind: "queue", id: "d", title: "Docs", priority: "P3", warning: "room on a machine with xcode" },
  { kind: "recent", id: "e", title: "Package app", priority: "P9", badge: "failed", exit_code: 2, machine: "mini", at: 1e12, hint: "3m00s", facts: ["exit 2"],
    job: { cores: 2, memory: 2048, shares: "a", ended: 1e12 } },
  { kind: "recent", id: "f", title: "Old", priority: "P1", badge: "lost", machine: "atlas", at: 1e12 + 1 },
];

test("job rows read the same as in the Herdr panel", () => {
  for (const j of jobs) {
    same(orca.jobInfo(j), herdr.jobInfo(j));
    same(orca.jobFields(j), herdr.jobFields(j));
    assert.equal(orca.queueLabel(j), herdr.queueLabel(j));
    assert.equal(orca.priorityColor(j.priority) ?? "muted", herdr.priorityColor(j.priority, { muted: "muted" }));
    for (const width of [200, 280, 322, 354, 560, 640, 900, 1016]) same(orca.jobColumns(j, width), herdr.jobColumns(j, width));
  }
});

test("bars, readings and the log summary match the Herdr panel", () => {
  const hosts = [{}, { busy: 72, free: 24064, reserved_cpu: 2, reserved_mem: 4096 }, { cpu_live: true, mem_live: true, budget: 40000, busy: 91, cpu_pressure: 12.4 }];
  for (const h of hosts) for (const set of [[], jobs.slice(0, 2), jobs.slice(1, 2)]) for (const key of ["cpu", "memory"]) {
    same(orca.shares(key, key === "cpu" ? 24 : 65536, set, h), herdr.shares(key, key === "cpu" ? 24 : 65536, set, h));
  }
  const stats = [{ name: "CPU", value: "72%" }, { name: "MEM", value: "63% · 23.5G free" }, { name: "GPU", value: "16%" }, { name: "GPU", value: "40%" }, { name: "DSK", value: "608G free" }, { name: "NET", value: "↓ 12 K/s" }];
  for (const set of [stats, stats.filter(s => s.name !== "GPU"), stats.filter(s => s.name !== "DSK")]) for (const room of [0, 86, 170, 204, 250, 306, 350, 450, 500, 600, 900]) {
    same(orca.summaryStats(set, room), herdr.summaryStats(set, room));
  }
  for (const width of [280, 354, 1100]) {
    assert.equal(orca.statSpace(width, "atlas"), herdr.statSpace(width, "atlas"));
    assert.equal(orca.reasonWidth(width), herdr.reasonWidth(width));
  }
  for (const n of [0, 512, 1024, 1536, 65536]) assert.equal(orca.memory(n), herdr.memory(n));
  assert.equal(orca.thousands(1234567.8), herdr.thousands(1234567.8));
  const log = [...jobs.slice(4), { kind: "event", title: "Image build failed", detail: "x", at: 5, badge: "failed" }];
  for (const filter of ["all", "done", "failed", "cancelled"]) {
    const matches = orca.filterLog(log, filter, "");
    assert.equal(orca.logSummary(log, matches, filter), herdr.logSummary(log, matches, filter));
  }
  same(orca.filterLog(log, "failed", "").map(r => r.title), ["Old", "Package app", "Image build failed"]);
  same(orca.filterLog(log, "all", "MINI").map(r => r.title), ["Package app"]);
});

test("the status dot says what the Herdr panel says", () => {
  const colors = { amber: "amber", muted: "muted", green: "green" };
  for (const view of ["fleet", "accounts"]) for (const state of [{ data: { demo: true } }, { data: null, problem: "x" }, { data: null }, { data: {} }]) {
    const panel = { view, problem: null, host: null, ...state };
    same(orca.liveState(panel), herdr.liveState(panel, colors));
  }
});

test("the worker runs the panel's commands and nothing else", () => {
  const yes = [
    ["panel", "--json", "fleet"], ["panel", "--json", "accounts"], ["panel", "up", "atlas"], ["panel", "down", "mac-mini.local"],
    ["panel", "retry", "7"], ["panel", "dismiss", "12"], ["machine", "check", "atlas"], ["machine", "set", "atlas", "--jobs", "off"],
    ["machine", "set", "atlas", "--auto-sleep-after", "30m"], ["machine", "set", "atlas", "--interactive-mem", "2048M"],
    ["machine", "set", "atlas", "--interactive-cores", "default"], ["machine", "set", "atlas", "--linux-vm", "on"], ["machine", "set", "atlas", "--trusted", "off"],
    ["wake", "notebook"], ["sleep", "notebook"], ["approve", "ABC-234"], ["deny", "ABC234"], ["gc", "--dry-run", "--json"], ["gc", "--json"],
    ["accounts", "use", "claude", "work"], ["accounts", "rename", "claude", "work", "Side project (2)"], ["accounts", "auto", "codex", "on"], ["accounts", "skip-permissions", "claude", "off"],
  ];
  for (const args of yes) assert.equal(orca.allowed(args), true, args.join(" "));
  const no = [
    [], "panel", ["run", "--", "id"], ["panel", "--json", "fleet", "--demo"], ["panel", "--json", "../x"], ["panel", "retry", "0"],
    ["machine", "set", "atlas", "--jobs", "off; id"], ["machine", "set", "-x", "--jobs", "off"], ["machine", "remove", "atlas"], ["wake", "--all"],
    ["approve", "abc-234"], ["gc"], ["gc", "--all", "--json"], ["accounts", "use", "nope", "work"], ["accounts", "use", "claude", "-x"],
    ["accounts", "manage"], ["accounts", "rename", "claude", "work", "a;id"], ["accounts", "rename", "claude", "work", "$(id)"], ["accounts", "rename", "claude", "work", ""], ["accounts", "rename", "claude", "work", "a", "b"], ["accounts", "auto", "codex", "maybe"], ["leave"], ["agent", "--", "sh"],
  ];
  for (const args of no) assert.equal(orca.allowed(args), false, JSON.stringify(args));
});

test("only account commands open in a terminal, with nothing a shell would read", () => {
  const yes = [
    ["takt", "accounts", "edit-instructions"], ["takt", "accounts", "manage"], ["takt", "accounts", "manage", "login", "claude", "work"],
    ["takt", "accounts", "manage", "remove", "agy", "Personal_2"], ["takt", "agent", "--account", "work", "--", "claude"], ["takt", "agent", "--account", "work", "--", "agent"],
  ];
  for (const argv of yes) assert.equal(orca.allowedTab(argv), true, argv.join(" "));
  const no = [
    ["sh"], ["takt"], ["takt", "run", "--", "id"], ["takt", "accounts", "manage", "login", "claude", "a;id"], ["takt", "accounts", "manage", "login", "claude", "$(id)"],
    ["takt", "accounts", "manage", "use", "claude", "work"], ["takt", "agent", "--account", "work", "--", "sh"], ["takt", "agent", "--account", "a b", "--", "claude"],
    ["takt", "accounts", "edit-instructions", "x"],
  ];
  for (const argv of no) assert.equal(orca.allowedTab(argv), false, JSON.stringify(argv));
});

test("the worker looks for takt beyond a short PATH and reports a missing one", async () => {
  const tried = [];
  const found = await takt(["panel", "--json", "fleet"], async program => { tried.push(program); return program === "/usr/local/bin/takt" ? { code: 0, stdout: "{}" } : null; });
  same(found, { code: 0, stdout: "{}" });
  same(tried.slice(0, 3), ["takt", "/usr/bin/takt", "/usr/local/bin/takt"]);
  same(await takt(["panel", "--json", "fleet"], async () => null), { code: 127, stdout: "" });
});

test("every provider has Herdr's icon, and only Codex keeps its colors", async () => {
  for (const id of orca.providers) {
    const { file, colored } = orca.providerIcon(id);
    await access(new URL("./images/providers/" + file, import.meta.url));
    assert.equal(colored, id === "codex", id);
  }
  assert.equal(orca.providerIcon("agy").file, "antigravity.svg");
});

test("the catalog entry Orca's directory reads describes this plugin", async () => {
  const manifest = JSON.parse(await readFile(new URL("./orca-plugin.json", import.meta.url), "utf8"));
  const catalog = JSON.parse(await readFile(new URL("../../orca-catalog.json", import.meta.url), "utf8"));
  const [entry] = catalog.plugins;
  assert.equal(entry.id, "crmne." + manifest.id);
  assert.equal(entry.source.path, "extensions/orca");
  const [release] = entry.releases;
  // A new version needs a new entry: orca plugin release-entry extensions/orca.
  assert.equal(release.version, manifest.version);
  assert.equal(release.license, manifest.license);
  assert.equal(release.execution, manifest.execution);
  assert.equal(release.minimumOrca, manifest.engines.orca.replace(">=", ""));
  assert.deepEqual(release.capabilities, manifest.capabilities.map(c => c.kind));
});


test("the directory listing has an icon, a cover and both tabs in both themes", async () => {
  const manifest = JSON.parse(await readFile(new URL("./orca-plugin.json", import.meta.url), "utf8"));
  const shots = manifest.screenshots.map(s => s.path);
  for (const path of [manifest.icon, manifest.cover.path, ...shots]) await access(new URL(path, import.meta.url));
  assert.equal(new Set(shots).size, 4);
  for (const theme of ["light", "dark"]) assert.equal(manifest.screenshots.filter(s => s.theme === theme).length, 2);
});

test("updates stay under the machine and blocking fixes appear only once", () => {
  const update = "update to 0.4.0 · unavailable · install";
  const setup = "Git · install git";
  for (const panel of [herdr, orca]) {
    const host = {readiness: [update, setup, "Other"], needs: [setup]};
    same(panel.machineNotes(host, false), ["Couldn’t update to 0.4.0", "Other"]);
    same(panel.machineNotes(host, true), [update, "Other"]);
    same(panel.machineNotes({...host, upgrade: "Upgrading… 42%"}, true), ["Other"]);
    same(panel.machineNotes({readiness:[update]}, false), ["Couldn’t update to 0.4.0"]);
  }
});
