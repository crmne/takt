// The Orca panel's rules against the Herdr panel's own, on the same inputs, and
// the list of commands its worker may run. Run with:
//   node --experimental-vm-modules --test extensions/orca/logic.test.mjs
import assert from "node:assert/strict";
import { access, readFile } from "node:fs/promises";
import test from "node:test";
import { createContext, SourceTextModule, SyntheticModule } from "node:vm";
import * as orca from "./src/logic.ts";
import { takt, turn, wake } from "./src/worker.ts";

const names = ["machineNotes", "priorityColor", "shares", "logSummary", "summaryStats", "statSpace", "jobColumns", "queueLabel", "jobInfo", "jobFields", "memory", "reasonWidth", "thousands"];
const source = await readFile(new URL("../herdr/desktop/mods/takt/main.js", import.meta.url), "utf8");
const context = createContext();
const mod = new SourceTextModule(source + "\nexport { " + names.join(", ") + ", liveState, wakeTimeout };", { context });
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

const settle = () => new Promise(resolve => setImmediate(resolve));

test("a wake runs past Orca's request limit, answered in turns", async t => {
  assert.equal(orca.timeout(["wake", "mini"]), herdr.wakeTimeout);
  for (const args of [["sleep", "mini"], ["panel", "--json", "fleet"], ["machine", "check", "wake"]]) assert.equal(orca.timeout(args), 30000);
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const ends = [];
  const run = () => new Promise(resolve => ends.push(code => { resolve({ code, stdout: "" }); return settle(); }));
  // One request, and the answer it has when its turn is over.
  const ask = async id => {
    const answer = wake(["wake", "mini"], id, run);
    await settle();
    t.mock.timers.tick(turn);
    return answer;
  };
  const { running: first } = await ask();
  same(await ask(first), { running: first });
  same(await ask(), { running: first }, "another panel joins the wake");
  assert.equal(ends.length, 1);
  await ends[0](0);
  same(await ask(first), { code: 0, stdout: "" });
  const { running: second } = await ask();
  assert.equal(ends.length, 2, "a wake that ended allows a new one");
  await ends[1](1);
  same(await ask(first), { code: 0, stdout: "" }, "the other panel still gets its own result");
  same(await ask(second), { code: 1, stdout: "" });
  t.mock.timers.tick(60000);
  same(await ask(first), { code: 1, stdout: "" }, "forgotten, as after a restart of the worker");
  assert.equal(ends.length, 2, "asking for a wake never starts one");
});

// Just enough of a page for the panel to draw itself and be clicked.
class Element {
  attributes = {};
  listeners = {};
  childNodes = [];
  style = { setProperty() {} };
  said = [];
  classList = { add() {}, contains: () => false };
  setAttribute(name, value) { this.attributes[name] = value; }
  getAttribute(name) { return this.attributes[name] ?? null; }
  addEventListener(name, listener) { this.listeners[name] = listener; }
  append(...nodes) { this.childNodes.push(...nodes); }
  replaceChildren(...nodes) { this.childNodes = nodes; }
  querySelector() { return null; }
  getBoundingClientRect() { return { width: 354 }; }
  get innerHTML() { return JSON.stringify([this.attributes, this.childNodes.map(node => node.innerHTML ?? node)]); }
  set innerHTML(_) {}
  set textContent(text) { this.said.push(text); }
  get all() { return this.childNodes.flatMap(node => node instanceof Element ? [node, ...node.all] : [node]); }
}

// Opens a fresh copy of the panel on a stubbed Orca. Fleet gets page.reads; any
// command but a read waits for page.ends[command].
async function open(t, reads) {
  const body = new Element(), page = { reads, asked: [], ends: {} };
  const stubs = {
    Node: Element, ResizeObserver: class { observe() {} }, MutationObserver: class { observe() {} },
    document: { body, documentElement: new Element(), createElement: () => new Element(), createElementNS: () => new Element() },
    setInterval: run => { page.tick = run; },
    orca: { plugin: { request: (_, input, options) => {
      page.asked.push([input, options]);
      if (input.args.at(-1) === "accounts") return Promise.resolve(accounts);
      if (input.args[0] === "panel") return Promise.resolve(page.reads);
      return new Promise(resolve => { page.ends[input.args[0]] = result => { resolve(result); return settle(); }; });
    } } },
  };
  const own = Object.fromEntries(Object.keys(stubs).map(key => [key, globalThis[key]]));
  t.after(() => Object.assign(globalThis, own));
  Object.assign(globalThis, stubs);
  page.texts = () => body.all.filter(node => typeof node === "string");
  page.waking = () => page.texts().filter(text => text.startsWith("Waking"));
  page.messages = () => body.all.filter(node => /^message /.test(node.attributes?.class)).map(node => [node.attributes.class, ...node.childNodes]);
  page.said = () => body.childNodes.find(node => node.getAttribute("role") === "status").said;
  page.click = id => {
    body.all.find(node => node instanceof Element && node.getAttribute("data-id") === id).listeners.click({ stopPropagation() {} });
    return settle();
  };
  page.wake = async () => { await page.click("wake-mini"); await page.click("confirm"); };
  // Neither a refresh nor another action gets through.
  page.locked = async () => {
    const before = page.asked.length;
    page.tick();
    await page.click("wake-mini");
    return page.asked.length === before && !page.texts().includes("Confirm");
  };
  await import("./src/panel.ts?" + encodeURIComponent(t.name));
  await settle();
  return page;
}
const answer = data => ({ code: 0, stdout: JSON.stringify({ view: "fleet", ...data }) });
const accounts = answer({ view: "accounts", rows: [{ title: "Test", provider: "claude", account: "Work", name: "Work", switch: true }] });
const machine = { kind: "machine", title: "mini", badge: "asleep", host: { can_wake: true, online: true } };
const fleet = answer({ rows: [machine] });
const failure = "Check takt status on this host before trying again.";

test("Fleet without workers still shows join requests, the queue and the event log", async t => {
  const empty = "No workers connected. Run takt doctor to check this host.";
  const page = await open(t, answer({ rows: [], admin: true, pending_pairs: 1, empty,
    log: [{ kind: "event", id: "7", title: "Image build failed", detail: "mini", at: 1 }] }));
  for (const text of [empty, "0 running · 0 queued", "1 waiting to join", "Review request", "No jobs waiting", "▸ Event log"])
    assert.ok(page.texts().includes(text), text);
});

test("Fleet says which machine it is waking, only while the wake runs", async t => {
  const page = await open(t, fleet), { asked, ends, click, waking, texts } = page;
  await click("wake-mini");
  assert.deepEqual(waking(), [], "not before it is confirmed");
  await click("confirm");
  assert.deepEqual(waking(), ["Waking mini…"]);
  assert.ok(texts().includes("mini"), "the fleet stays visible");
  assert.ok(await page.locked());
  let before = asked.length;
  await ends.wake({ running: "1" });
  same(asked.slice(before).map(([input]) => input), [{ args: ["wake", "mini"], running: "1" }]);
  assert.deepEqual(waking(), ["Waking mini…"]);
  before = asked.length;
  await ends.wake({ code: 0, stdout: "" });
  assert.deepEqual(waking(), []);
  same(asked.slice(before).map(([{ args }]) => args), [["panel", "--json", "fleet"]], "refreshed at once");

  await page.wake();
  await ends.wake({ code: 1, stdout: "" });
  assert.deepEqual(waking(), []);
  assert.ok(texts().includes(failure));

  await click("accounts");
  await click("fleet");
  await click("settings-mini");
  await click("check");
  await click("confirm");
  same(asked.at(-1)[0].args, ["machine", "check", "mini"]);
  assert.deepEqual(waking(), [], "other commands say nothing");
  await ends.machine({ code: 0, stdout: "" });

  page.reads = answer({ rows: [machine], demo: true });
  await click("accounts");
  await click("fleet");
  await click("wake-mini");
  assert.ok(!texts().includes("Confirm"));
  assert.deepEqual(waking(), []);

  // Orca cuts any request off after two minutes, whatever it asks for.
  for (const [{ args }, { timeoutMs }] of asked)
    assert.ok(timeoutMs > (args[0] === "wake" ? turn : orca.timeout(args)) && timeoutMs <= 120000);
});

test("a wake outlives a switch to Accounts and back", async t => {
  const page = await open(t, fleet), { asked, ends, click, waking, texts } = page;
  for (const code of [0, 1]) {
    await page.wake();
    await click("accounts");
    assert.deepEqual(waking(), []);
    await click("switch-0");
    await click("confirm");
    assert.ok(ends.accounts, "Accounts stays usable");
    await ends.accounts({ code: 0, stdout: "" });
    delete ends.accounts;

    let loaded;
    page.reads = new Promise(resolve => { loaded = resolve; });
    await click("fleet");
    assert.deepEqual(waking(), ["Waking mini…"], "while its rows load");
    loaded(fleet);
    await settle();
    assert.ok(texts().includes("mini"));
    assert.deepEqual(waking(), ["Waking mini…"]);
    assert.ok(await page.locked());

    // A read from before the wake ended comes in after it.
    page.reads = new Promise(resolve => { loaded = resolve; });
    await click("accounts");
    await click("fleet");
    page.reads = fleet;
    const before = asked.length;
    await ends.wake({ running: "1" });
    assert.equal(asked.length, before + 1, "one request asks for the wake, however often the tab changed");
    await ends.wake({ code, stdout: "" });
    assert.deepEqual(waking(), []);
    assert.equal(texts().includes(failure), !!code);
    loaded(answer({ rows: [{ ...machine, title: "stale" }] }));
    await settle();
    assert.ok(!texts().includes("stale"));
    assert.equal(texts().includes(failure), !!code);
  }
});

test("a read that fails during a wake doesn't hide the wake", async t => {
  t.mock.timers.enable({ apis: ["Date"] });
  const page = await open(t, fleet), { click, ends } = page;
  const unread = "Can’t load fleet. Check the connection and run takt panel --json fleet on this host.";
  await page.wake();
  await click("accounts");
  page.reads = { code: 1, stdout: "" };
  await click("fleet");
  same(page.messages(), [["message muted", "Waking mini…"], ["message amber", unread]]);
  page.reads = fleet;
  t.mock.timers.tick(10000);
  page.tick();
  await settle();
  same(page.messages(), [["message muted", "Waking mini…"]], "the next read works");
  assert.ok(await page.locked());
  page.reads = { code: 1, stdout: "" };
  await ends.wake({ code: 0, stdout: "" });
  same(page.messages(), [["message amber", unread]], "the wake ended");
});

test("a lost request doesn't end a wake", async t => {
  t.mock.timers.enable({ apis: ["setTimeout", "Date"] });
  const page = await open(t, fleet), { asked, click, ends, texts, waking } = page;
  const lose = () => ends.wake(Promise.reject(new Error("no answer")));
  const pass = ms => { t.mock.timers.tick(ms); return settle(); };
  const start = async running => {
    await click("accounts");
    await click("fleet");
    await page.wake();
    if (running) await ends.wake({ running });
  };

  await start("1");
  for (let i = 0; i < 3; i++) {
    const before = asked.length;
    await lose();
    await pass(999);
    assert.equal(asked.length, before, "not again at once");
    assert.deepEqual(waking(), ["Waking mini…"]);
    assert.ok(await page.locked());
    await pass(1);
    same(asked.slice(before).map(([input]) => input), [{ args: ["wake", "mini"], running: "1" }]);
  }
  await ends.wake({ code: 0, stdout: "" });
  assert.deepEqual(waking(), []);
  assert.ok(!texts().includes(failure));

  await start("2");
  await lose();
  await pass(1000);
  await ends.wake({ code: 1, stdout: "" });
  assert.deepEqual(waking(), [], "the worker's own answer ends it");
  assert.ok(texts().includes(failure));

  await start("3");
  await pass(orca.timeout(["wake"]) - 500);
  const last = asked.length;
  await lose();
  await pass(1000);
  assert.deepEqual(waking(), [], "no wake runs longer than this");
  assert.ok(texts().includes(failure));
  assert.ok(!asked.slice(last).some(([{ args }]) => args[0] === "wake"), "not asked again after the limit");

  // Without an id, asking again could run the command twice.
  await start();
  const before = asked.length;
  await lose();
  await pass(1000);
  assert.deepEqual(waking(), []);
  assert.ok(texts().includes(failure));
  assert.ok(!asked.slice(before).some(([{ args }]) => args[0] === "wake"));
});

test("a wake that ends out of sight leaves Fleet unlocked, and reports a failure once", async t => {
  const page = await open(t, fleet), { ends, click, waking, texts } = page;
  for (const code of [0, 1]) {
    await page.wake();
    await click("accounts");
    const before = page.asked.length;
    await ends.wake({ code, stdout: "" });
    assert.ok(texts().includes("Work") && !texts().includes(failure), "Accounts says nothing");
    assert.equal(page.asked.length, before);
    await click("fleet");
    assert.deepEqual(waking(), []);
    assert.equal(texts().includes(failure), !!code);
    await click("accounts");
    await click("fleet");
    assert.ok(!texts().includes(failure));
    assert.ok(!await page.locked());
    await click("cancel");
  }
});

test("screen readers hear about a wake once, from outside the redrawn page", async t => {
  const page = await open(t, fleet), { ends, click, said } = page;
  await page.wake();
  await click("accounts");
  await click("fleet");
  await ends.wake({ running: "1" });
  assert.deepEqual(said(), ["Waking mini…"]);
  await ends.wake({ code: 0, stdout: "" });
  await page.wake();
  assert.deepEqual(said(), ["Waking mini…", "", "Waking mini…"], "the next wake is news again");
});
