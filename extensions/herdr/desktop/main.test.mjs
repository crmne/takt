// Exercise the real mod with Herdr's command and timer boundary stubbed out.
// The native host still owns GPUI rendering, see ../README.md for that check.
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";
import { createContext, runInNewContext, SourceTextModule, SyntheticModule } from "node:vm";

const source = await readFile(new URL("mods/takt/main.js", import.meta.url), "utf8");

// A chainable stand-in for GPUI elements that keeps only their children,
// so a test can read the text a render would show.
function element() {
  const kids = [];
  const el = new Proxy(() => {}, { get: (_, key) =>
    key === "kids" ? kids
    : key === "child" ? c => (kids.push(c), el)
    : key === "children" ? cs => (kids.push(...cs), el)
    : key === "when" ? (on, fn) => on ? fn(el) : el
    : () => el });
  return el;
}
const texts = el => typeof el === "function" ? el.kids.flatMap(texts) : el == null || el === false ? [] : [String(el)];
const colors = { dark: true, surface: "#1e1e1e", background: "#111111", foreground: "#eeeeee", muted: "#888888",
  border: "#333333", raised: "#2a2a2a", hover: "#333333", accent: "#4488ff", green: "#00ff00", amber: "#ffaa00" };

async function setup(props = {}, checking = false) {
  const commands = [], tasks = [], timers = [];
  const host = { name: "remote", result: null, panes: [], options: [] };
  const cx = {
    spawn(task) { tasks.push(task(cx)); },
    notify() {},
    timer: { every() {}, after(ms, callback) { timers.push(() => callback(cx)); } },
  };
  const imports = {
    "gpui-kit": { View: class {}, div: element, svg: element, image: element, PathBuilder: null },
    "gpui-base": { Switch: null, h_flex: element, v_flex: element, InputState: { new: () => {
      const handlers = {};
      let text = "";
      return { on(event, fn) { handlers[event] = fn; }, value: () => text, set_value(next) { text = next; }, focus() {},
        fire(event) { handlers[event]?.({}, cx); } };
    } }, Input: null },
    "herdr": {
      layout:null, layouts:null, shared:null, appHome:null, readTextFile:null, closeOverlay:null,
      checking: () => checking,
      window: () => ({ visible: true }),
      theme: () => colors,
      props: () => props,
      spaces: () => [{ id: "s1", active: true, machine: host.name }, { id: "s2", machine: "other" }],
      panes: () => host.panes,
      run: (cmd, opts) => commands.push(cmd === "tab.new" ? [cmd, opts.space, ...opts.argv] : [cmd, opts.pane, opts.name]),
      exec: async (cmd, argv, options) => {
        commands.push([cmd, ...argv, options.on]);
        host.options.push(options);
        const data = { view: props.view || "fleet", rows: [
          { title: "Test", provider: "claude", account: "Work", name: "Work", switch: true, auto: false }
        ] };
        if (typeof host.result === "function") return host.result(argv, options);
        return host.result || { code: 0, stdout: JSON.stringify(data) };
      },
    },
  };
  const context = createContext();
  const mod = new SourceTextModule(source + "\nexport { priorityColor, shares, logSummary, summaryStats, statSpace, jobColumns, sidebarPlan, queueLabel, liveState, jobInfo, jobFields, memory };", { context });
  await mod.link(name => new SyntheticModule(Object.keys(imports[name]), function() {
    for (const [key, fn] of Object.entries(imports[name])) this.setExport(key, fn);
  }, { context }));
  await mod.evaluate();
  const view = new mod.namespace.default();
  // Herdr supplies layout props through props(), independently of init().
  view.init({}, cx);
  view.reset(host.name, view.view);
  view.fetchData(cx);
  await Promise.all(tasks);
  return { view, cx, commands, host, timers, tasks, helpers: mod.namespace };
}

test("view props reach the chosen remote host and demo controls cannot act", async () => {
  for (const name of ["accounts", "fleet"]) {
    const { view, cx, commands } = await setup({ view: name, demo: true });
    assert.deepEqual(commands, [["takt", "panel", "--demo", "--json", name, "remote"]]);
    view.ask(view.data.rows[0], false, cx);
    assert.equal(view.pending, null);
  }
  assert.deepEqual((await setup({}, true)).commands, []);
});

test("a hidden split loses its pending action when the machine changes", async () => {
  const { view, cx, commands, host, timers } = await setup({ view: "accounts" });
  view.ask(view.data.rows[0], false, cx);
  assert.ok(view.pending);
  host.name = null;
  timers.pop()();
  assert.equal(view.pending, null);
  assert.equal(commands.length, 1);
});

test("confirming a switch uses argv on its original host, then refreshes", async () => {
  for (const auto of [false, true]) {
    const { view, cx, commands, tasks } = await setup({ view: "accounts" });
    view.ask(view.data.rows[0], auto, cx);
    const action = view.pending;
    assert.ok(action);
    if (auto) assert.equal(action.title, "Turn on automatic account switching for Test?");
    else assert.match(action.title, /Switch Test to Work/);
    view.pending = null;
    view.fetchData(cx, action);
    await Promise.all(tasks);
    assert.deepEqual(commands, [
      ["takt", "panel", "--json", "accounts", "remote"],
      ["takt", "accounts", auto ? "auto" : "use", "claude", auto ? "on" : "Work", "remote"],
      ["takt", "panel", "--json", "accounts", "remote"]
    ]);
    view.fetchData(cx, action);
    assert.equal(commands.length, 3, "a stale confirmation must not replay");
  }
});

test("failed remote commands never retry locally or expose diagnostics", async () => {
  const { view, cx, commands, tasks, host } = await setup({ view: "accounts" });
  host.result = { code: 1, stderr: "private failure detail" };
  view.fetchData(cx);
  await Promise.all(tasks);
  assert.ok(view.problem);
  assert.doesNotMatch(view.problem, /private/);
  assert.equal(view.data, null);
  assert.deepEqual(commands.map(c => c.at(-1)), ["remote", "remote"]);
});
test("renaming an account sends the typed name once, and only when it is a new, valid one", async () => {
  const { view, cx, commands, tasks } = await setup({ view: "accounts" });
  const type = text => {
    view.startRename(view.data.rows[0], cx);
    const edit = view.rename;
    assert.equal(edit.input.value(), "Work", "the field starts with the current name");
    edit.input.set_value(text);
    return edit;
  };
  type("  Side   project (2) ").input.fire("submit");
  await Promise.all(tasks);
  assert.equal(view.rename, null);
  assert.deepEqual(commands.slice(1), [
    ["takt", "accounts", "rename", "claude", "Work", "Side project (2)", "remote"],
    ["takt", "panel", "--json", "accounts", "remote"]
  ]);
  for (const text of ["Work", "   ", "a;id", "$(id)", "x".repeat(49)]) {
    type(text).input.fire("submit");
    await Promise.all(tasks);
    assert.equal(view.rename, null);
  }
  assert.equal(commands.length, 3, "an unchanged or invalid name runs nothing");
  assert.match(view.notice, /Names take/);
  // Clicking away, once the field had the keyboard, leaves the name alone.
  const left = type("Elsewhere");
  left.input.fire("blur");
  assert.equal(view.rename, left, "a blur before the field was ever focused is the field appearing");
  left.input.fire("focus");
  left.input.fire("blur");
  assert.equal(view.rename, null);
  left.input.fire("submit");
  await Promise.all(tasks);
  assert.equal(commands.length, 3, "a field that was left cannot rename");
  // A row without a name comes from an older takt: nothing to rename.
  view.startRename({ ...view.data.rows[0], name: undefined }, cx);
  assert.equal(view.rename, null);
});

test("only unnamed Takt splits get a native title", async () => {
  const { host, commands, timers } = await setup({ view: "accounts" });
  host.panes = [{ pane: "terminal" }, { pane: "custom", mod: "takt", name: "Mine" }, { pane: "ours", mod: "takt" }];
  timers.shift()();
  assert.deepEqual(commands.slice(1), [["pane.rename", "ours", "⁄⁄⁄⁄  Takt"]]);
});

test("scratch review is read-only and confirmation is bound to the selected host", async () => {
  const { host, view, cx, commands, tasks } = await setup({ view: "accounts" });
  host.result = { code: 0, stdout: JSON.stringify({ dry_run: true, folders: [{ removed: true }, { removed: false }] }) };
  view.reviewScratch(cx);
  await Promise.all(tasks);
  assert.match(view.pending.impact, /^1 eligible/);
  const action = view.pending;
  view.pending = null;
  host.name = null;
  view.fetchData(cx, action);
  assert.deepEqual(commands.slice(1), [["takt", "gc", "--dry-run", "--json", "remote"]]);
  const demo = await setup({view:"accounts", demo:true});
  demo.view.reviewScratch(demo.cx);
  assert.equal(demo.commands.length, 1);
});

test("shared dock has a mark and palette splits use the native title", async () => {
  assert.equal((await setup()).view.docked, true);
  assert.equal((await setup()).view.view, "fleet");
  for (const view of ["accounts", "fleet"]) {
    assert.equal((await setup({ view })).view.docked, false);
  }
  assert.equal((await setup({ view: "fleet", docked: true })).view.docked, true);
});

test("failed filter includes lost jobs, sorts by time and respects search", async () => {
  const {view} = await setup();
  view.data.log = [
    {badge:"failed", title:"Package", at:1},
    {badge:"done", title:"Build", at:3},
    {badge:"lost", title:"Tests", detail:"Studio", at:2}
  ];
  assert.deepEqual(view.filteredLog().map(j => j.title), ["Tests", "Package"]);
  view.search = {value: () => " studio "};
  assert.deepEqual(view.filteredLog().map(j => j.title), ["Tests"]);
  view.reset(null,"fleet");
  assert.equal(view.search,null);
});

test("fleet changes need confirmation and cannot follow the user to another host", async () => {
  const {view, host, commands, cx, timers} = await setup();
  const machine = {kind:"machine",title:"mini"};
  view.data.rows = [machine];
  view.machineAction(machine, "Wake", ["wake","mini"], cx);
  assert.equal(view.pending.host, "remote");
  assert.equal(commands.length, 1);
  host.name = null;
  timers.pop()();
  assert.equal(view.pending,null);
  assert.equal(commands.length, 1);
  const demo = await setup({demo:true});
  demo.view.data.rows = [machine];
  demo.view.machineAction(machine,"Wake",["wake","mini"],demo.cx);
  assert.equal(demo.view.pending,null);
});

test("event actions require a supported coordinator and a current retryable event", async () => {
  const {view, cx, commands} = await setup();
  view.fetchData(cx); // event actions also work while polling
  const event = {id:"13",kind:"event",title:"image",retryable:true};
  view.data.log = [event];
  view.eventAction(event,"retry",cx);
  assert.equal(view.pending,null);
  view.data.panel_actions = true;
  view.eventAction({...event},"retry",cx);
  view.eventAction(event,"remove",cx);
  assert.equal(view.pending,null);
  view.eventAction(event,"retry",cx);
  assert.deepEqual([...view.pending.args], ["panel","retry","13"]);
  assert.equal(commands.length,2);
  assert.ok(commands.every(c => c[1] === "panel" && c[2] === "--json"));
});

test("job priorities keep the original palette across themes", async () => {
  const {helpers} = await setup();
  for (const dark of [true,false]) {
    const theme = {dark, accent:"#ffaa00", muted:"#888888"};
    assert.deepEqual(["P0","P1","P2","P3"].map(p => helpers.priorityColor(p,theme)),
      ["#ff6938","#63aafa","#31c9bd","#939aa8"]);
    assert.equal(helpers.priorityColor("unknown",theme),theme.muted);
  }
});

test("Fleet fits measured jobs, reservations and interactive space like the dashboard", async () => {
  const { helpers } = await setup();
  const html = await readFile(new URL("../../../internal/coord/dashboard.html", import.meta.url), "utf8");
  const start = html.indexOf("function allocParts(");
  const end = html.indexOf("\n}", start);
  assert.ok(start >= 0 && end > start);
  // Exercise the dashboard function with segment widths in place of HTML.
  const web = runInNewContext("(" + html.slice(start, end + 2) + ")", {
    fmtCores: String, fmtMem: String,
    segHTML: (_, n, total) => n / total * 100 + ",",
    keepHTML: (n, total, room) => String(Math.min(n, Math.max(0, room)) / total * 100),
  });
  const machine = { cores: 8, mem_total_mb: 8192, cpu_use_pct: 75, cpu_psi_measured: true,
    interactive_on: true, interactive_cores: 1, interactive_mem_mb: 512, jobs_budget_mb: 6144, mem_measured: true };
  const host = { busy: 75, reserved_cpu: 1, reserved_mem: 512, budget: 6144, cpu_live: true, mem_live: true };
  const reserved = { cpu: 6, memory: 4096 };
  const measured = { cpu: 7, memory: 7168, measured_cpu: true, measured_mem: true };
  for (const jobs of [[], [reserved, reserved], [reserved, measured], [measured, reserved],
    [{ ...measured, cpu: 0, memory: 0 }], [{ ...reserved, measured_cpu: true }]]) {
    const expected = web(machine, jobs.map(j => ({
      barCores: j.cpu, barMem: j.memory, cores: j.cpu, mem: j.memory,
      useCores: j.measured_cpu ? j.cpu : undefined, useMem: j.measured_mem ? j.memory : undefined,
    })));
    for (const [key, total, segments, live] of [["cpu", 8, expected.coreSegs, expected.cpuLive],
      ["memory", 8192, expected.memSegs, expected.memLive]]) {
      const actual = helpers.shares(key, total, jobs, host);
      assert.equal(actual.live, live);
      assert.deepEqual([...actual.widths, actual.keep], segments.split(",").map(Number));
    }
  }
});

test("small fleets open the log once and respect a manual collapse", async () => {
  const { view, host, tasks, cx } = await setup();
  async function refresh(n) {
    host.result = { code: 0, stdout: JSON.stringify({ view: "fleet", rows: [], log: Array(n).fill({kind:"recent"}) }) };
    view.fetchData(cx);
    await Promise.all(tasks);
  }
  await refresh(20);
  assert.equal(view.logOpen, false);
  await refresh(1);
  assert.equal(view.logOpen, true);
  assert.equal(view.filter, "all");
  view.toggleLog();
  await refresh(2);
  assert.equal(view.logOpen, false);
});

test("Fleet keeps one reading per resource and the busiest GPU", async () => {
  const { helpers } = await setup();
  const stats = ["CPU","MEM","GPU","GPU","DSK","NET"].map((name,i) => ({name,value:i+"%"}));
  assert.deepEqual(Array.from(helpers.summaryStats(stats, helpers.statSpace(360,"flow")), s => s.value), ["0%","1%","3%"]);
  assert.deepEqual(Array.from(helpers.summaryStats(stats, 604), s => s.name), ["CPU","MEM","GPU","DSK","NET"]);
  assert.deepEqual(Array.from(helpers.summaryStats(stats.filter(s=>s.name!=="GPU"), 270), s => s.name), ["CPU","MEM"]);
  assert.deepEqual(Array.from(helpers.summaryStats(stats, 980), s => s.name), ["CPU","MEM","GPU","DSK","NET"]);
});

test("Fleet counts machine events separately and preserves full job details", async () => {
  const { helpers } = await setup();
  const jobs = Array(50).fill({kind:"recent"});
  const results = [...jobs, ...Array(3).fill({kind:"event"})];
  assert.equal(helpers.logSummary(results, results, "failed"), "50 failed of the last 50 jobs · 3 events");
  const info = helpers.jobInfo({title:"Build", priority:"P1", tags:["cuda"], warning:"Needs 14G of GPU memory", facts:["worker"]});
  assert.deepEqual(Array.from(info), ["Build","P1 · cuda","Needs 14G of GPU memory","worker"]);
});

test("short names make space for more Fleet readings and job details", async () => {
  const {helpers: h} = await setup();
  const stats = ["CPU","MEM","GPU"].map(name => ({name,value:"1%"}));
  assert.equal(h.summaryStats(stats,h.statSpace(360,"long-host-name")).length,2);
  assert.ok(h.statSpace(322,"flow") >= 210);
  const j = {title:"Build", hint:"4m"};
  assert.ok(h.jobColumns(j,322).size);
  assert.ok(h.jobColumns(j,354).owner);
  assert.equal(h.jobColumns({...j,title:"long".repeat(12)},322).size,false);
  assert.ok(h.jobColumns({...j,title:"long".repeat(12)},472).size);
});

test("sidebar round trips personal layouts and rejects collisions",async () => {
  const {helpers:{sidebarPlan}} = await setup();
  for (const type of ["row","column"]) {
    const tree = {type,options:{custom:true}, children:[{id:"mine",size:{px:88}},{id:"work",content:{tab:"active"}}]};
    const before = JSON.stringify(tree);
    assert.equal(sidebarPlan(tree).remove,false);
    assert.equal(sidebarPlan(tree).remove,true);
    assert.equal(JSON.stringify(tree),before);
  }
  assert.throws(()=>sidebarPlan({type:"row",children:[{id:"takt"}]}),/Another/);
  assert.throws(()=>sidebarPlan({type:"row",children:[{id:"mine",content:{mod:"takt"}}]}),/already/);
});

test("both tabs have a connection indicator while loading and after refresh", async () => {
  const {helpers: h} = await setup();
  const t = {green:"ready", muted:"pending", amber:"warning"};
  for (const view of ["accounts","fleet"]) {
    const panel = {view,host:"chalk"};
    assert.equal(h.liveState(panel,t)[0],"pending");
    panel.data = {rows:[]};
    assert.equal(h.liveState(panel,t)[0],"ready");
    panel.problem = "offline";
    assert.equal(h.liveState(panel,t)[0],"warning");
  }
  assert.equal(h.queueLabel({wait_short:"Waits for the CPU on chalk"}),"CPU on chalk");
  assert.equal(h.queueLabel({wait_short:"Waits for room on a machine with browser"}),"capacity");
  assert.equal(h.queueLabel({wait_short:"Waits for CPU or RAM"}),"CPU or RAM");
  assert.equal(h.queueLabel({wait_short:"Waits for a machine with browser"}),"a machine with browser");
  assert.equal(h.queueLabel({warning:"Waiting for GPU memory"}),"GPU memory");
});

test("expanded jobs follow the web field order and values", async () => {
  const {helpers} = await setup();
  const html = await readFile(new URL("../../../internal/coord/dashboard.html", import.meta.url), "utf8");
  const start = html.indexOf("function jobDetails(");
  const web = runInNewContext("(" + html.slice(start, html.indexOf("\n}",start)+2) + ")", {
    esc: v => String(v || ""), requester: () => ({name:"Claude Code", session:"s1"}),
    projectOf: j => j.project, shortMachine: (_,name) => name, jobUse: (_,m) => m || {},
    fmtMem: helpers.memory, fmtCores: c => c.toFixed(1), isSet: Boolean,
    fmtHHMMSS: ms => new Date(ms).toTimeString().slice(0,8),
  });
  const base = {id:"test",project:"app",needs:{cores:2,mem_mb:2048,features:["on:host","cuda"]},created_at:1700000000000};
  const job = {requested_by:"Claude Code (s1)",project:"app",features:["cuda"],cores:2,memory:2048,created:base.created_at};
  for (const [j, use, row] of [
    [{state:"running",machine:"host"}, {cores:0,mem:512,gpu:1024},
      {kind:"job",machine:"host",measured_cpu:true,measured_mem:true,memory:512,job:{...job,gpu:1024}}],
    [{state:"queued",wait_reason:"CPU · memory"}, {}, {kind:"queue",warning:"CPU · memory",job}],
    [{state:"done",exit_code:0,peak_gpu_mem_mb:512}, {}, {kind:"recent",badge:"done",job:{...job,peak_gpu_mem_mb:512}}],
    [{state:"queued",attached_to:"one"}, {}, {kind:"queue",job:{...job,shares:"one"}}],
  ]) {
    const fields = [...web({...base,...j},use).matchAll(/<dt>(.*?)<\/dt><dd[^>]*>(.*?)<\/dd>/g)];
    assert.deepEqual(Array.from(helpers.jobFields({id:base.id,...row}), pair=>Array.from(pair)),
      fields.map(([,key,value])=>[key,value.replaceAll("<br>","\n")]));
  }
});

test("visible panel refreshes Fleet and Accounts every 2 seconds", async () => {
  for (const [name, delay] of [["fleet", 2000], ["accounts", 2000]]) {
    const start = Date.now();
    const {view} = await setup({view: name});
    assert.ok(view.due >= start + delay && view.due <= Date.now() + delay);
  }
});

test("sign-in opens a terminal only for the selected space and a current account", async () => {
  const {view, host, commands, cx, tasks} = await setup({view: "accounts"});
  const row = view.data.rows[0];
  commands.length = 0;
  view.manage("login", row);
  row.reauth = true;
  host.name = "different";
  view.manage("login", row);
  host.name = "remote";
  view.manage("login", {...row});
  row.account = "--other";
  view.manage("login", row);
  row.account = "Work";
  view.data.demo = true;
  view.manage("login", row);
  view.data.demo = false;
  assert.equal(commands.length, 0);
  view.manage("login", row);
  assert.deepEqual(commands, [["tab.new", "s1", "takt", "accounts", "manage", "login", "claude", "Work"]]);
  assert.ok(view.login);
  view.fetchData(cx);
  await Promise.all(tasks);
  assert.deepEqual(commands[1], ["takt", "panel", "--json", "accounts", "remote"]);
  assert.equal(view.login, null);
});

test("account actions target the current space with fixed argv", async () => {
  const {view, commands} = await setup({view: "accounts"});
  const row = view.data.rows[0];
  for (const provider of ["codex","grok","claude","pi","copilot","agy","cursor","amp","opencode"]) {
    row.provider = provider;
    row.reauth = true;
    for (const action of ["login","remove"]) {
      view.manage(action,row);
      assert.deepEqual(commands.at(-1), ["tab.new","s1","takt","accounts","manage",action,provider,"Work"]);
    }
  }
  view.manage("add");
  assert.deepEqual(commands.at(-1), ["tab.new","s1","takt","accounts","manage"]);
  const n=commands.length;
  // The selected profile, and a provider's only one, can be removed too.
  row.switch=false;
  row.highlight=true;
  view.manage("remove",row);
  assert.deepEqual(commands.at(-1), ["tab.new","s1","takt","accounts","manage","remove","opencode","Work"]);
  view.manage("other",row);
  assert.equal(commands.length,n+1);
});

test("permission changes require a supported agent and stay on the confirmed host", async () => {
  const {view,cx,host,commands}=await setup({view:"accounts"});
  view.fetchData(cx);
  const p={id:"codex",name:"Codex",skip:false,supported:false};
  view.data.permissions=[p];
  view.askPermission(p,cx);
  assert.equal(view.pending,null);
  p.supported=true;
  view.askPermission(p,cx);
  const action=view.pending;
  assert.deepEqual(Array.from(action.args),["accounts","skip-permissions","codex","on"]);
  assert.match(action.impact,/sandbox/);
  host.name="other";
  view.pending=null;
  view.fetchData(cx,action);
  assert.equal(commands.length,2);
  assert.ok(commands.every(c => c[1] === "panel"));
});

test("start pins one profile and opens instructions on the active host", async () => {
  const {view, commands, cx} = await setup({view:"accounts"});
  view.fetchData(cx);
  commands.length = 0;
  const row = view.data.rows[0];
  row.provider = "codex";
  row.reauth = false;
  view.manage("start",row);
  view.manage("instructions");
  row.reauth = true;
  view.manage("start",row);
  row.reauth = false;
  row.account = "--other";
  view.manage("start",row);
  view.demo = true;
  view.manage("instructions");
  assert.deepEqual(commands, [
    ["tab.new","s1","takt","agent","--account","Work","--","codex"],
    ["tab.new","s1","takt","accounts","edit-instructions"]
  ]);
});

test("the dashboard keeps update progress separate from setup fixes", async () => {
  const html = await readFile(new URL("../../../internal/coord/dashboard.html", import.meta.url), "utf8");
  const code = html.slice(html.indexOf("function upgradeStatus("), html.indexOf("// Wake an asleep machine"));
  const updateOpen = new Set();
  const web = runInNewContext(code + "\n({upgradeStatus, otherNotes})", {updateOpen, esc: String});
  const machine = {name:"atlas", online:true, readiness:[
    {what:"update to 1.2.3", detail:"unavailable", fix:"install"},
    {what:"Git", fix:"install git"}
  ]};
  assert.equal(web.otherNotes(machine).length, 1);
  assert.match(web.upgradeStatus(machine), /Couldn’t update to 1.2.3/);
  assert.doesNotMatch(web.upgradeStatus(machine), /unavailable/);
  updateOpen.add(machine.name);
  assert.match(web.upgradeStatus(machine), /unavailable.*install/);
  machine.upgrade = "Upgrading… 42%";
  assert.match(web.upgradeStatus(machine), /Upgrading… 42%/);
  assert.doesNotMatch(web.upgradeStatus(machine), /install/);
});

test("one Wake click during a refresh opens the confirmation and runs only once", async () => {
  const {view, host, cx, commands, tasks} = await setup();
  const machine = {kind:"machine", title:"mini", host:{can_wake:true}};
  view.data.rows = [machine];
  let release;
  host.result = new Promise(resolve => { release = resolve; });
  view.fetchData(cx);
  view.fetchData(cx);
  assert.equal(commands.length, 2, "one background read at a time");
  const wake = () => view.machineAction(machine, "Wake", ["wake","mini"], cx);
  wake();
  assert.equal(view.pending?.title, "Wake on mini?");
  const action = view.pending;
  view.pending = null;
  host.result = null;
  view.fetchData(cx, action);
  wake();
  assert.equal(view.pending, null, "still locked while executing the confirmed command");
  await tasks.at(-1);
  release({code:1, stdout:""});
  await Promise.all(tasks);
  assert.equal(view.problem, null, "an older read cannot overwrite the action result");
  assert.equal(view.data.rows[0].title, "Test");
  assert.deepEqual(commands.slice(2), [["takt","wake","mini","remote"], ["takt","panel","--json","fleet","remote"]]);
});

test("an account confirmation stays tied to the visible row through a background read", async () => {
  const {view, host, cx, tasks} = await setup({view:"accounts"});
  const row = view.data.rows[0];
  host.result = {code:0, stdout:JSON.stringify({view:"accounts", rows:[]})};
  view.fetchData(cx);
  view.ask(row, false, cx);
  await Promise.all(tasks);
  assert.equal(view.pending?.title, "Switch Test to Work?");
  assert.equal(view.data.rows[0], row);
});

const settle = () => new Promise(resolve => setImmediate(resolve));

test("wake outlasts the coordinator's own limits, other actions keep the usual timeout", async () => {
  const {view, cx, host} = await setup();
  const machine = {kind:"machine", title:"mini"};
  const timeouts = async (title, args) => {
    view.data.rows = [machine];
    view.machineAction(machine, title, args, cx);
    const action = view.pending;
    view.pending = null;
    host.options.length = 0;
    view.fetchData(cx, action);
    await settle();
    return host.options.map(o => o.timeout);
  };
  // An overflow worker's wake command runs first, then takt waits for the worker.
  const minutes = async (file, limit) =>
    +(await readFile(new URL("../../../internal/coord/" + file, import.meta.url), "utf8")).match(limit)[1];
  const longest = 60000 * (await minutes("commandpower.go", /WithTimeout\(ctx, (\d+)\*time\.Minute\)/)
    + await minutes("sleep.go", /WakeTimeout = (\d+) \* time\.Minute/));
  const [wake, refresh] = await timeouts("Wake", ["wake","mini"]);
  assert.ok(wake > longest, wake + " ms must outlast " + longest + " ms");
  assert.ok(wake <= 600000, "Herdr caps exec at 10 minutes");
  assert.equal(refresh, 30000);
  assert.deepEqual(await timeouts("Request sleep", ["sleep","mini"]), [30000, 30000]);
});

// A Fleet where the test ends the wakes, one per host, and can hold back reads.
async function wakingFleet() {
  const {view, cx, commands, host} = await setup();
  const ends = {}, held = [];
  const page = {view, cx, commands, host, ends, held, hold: false, broken: false};
  const rows = {
    fleet: [{kind:"machine", title:"mini", badge:"asleep", host:{can_wake:true}}],
    accounts: [{title:"Test", provider:"claude", account:"Work", name:"Work", switch:true}],
  };
  host.result = ([command, ...args], {on}) => {
    if (command === "wake") return new Promise(resolve => { ends[on] = code => { resolve({code, stdout:""}); return settle(); }; });
    if (command !== "panel") return {code:0, stdout:""};
    const result = {code:page.broken ? 1 : 0, stdout:JSON.stringify({view:args.at(-1), rows:rows[args.at(-1)], summary:on})};
    return page.hold ? new Promise(resolve => held.push(() => { resolve(result); return settle(); })) : result;
  };
  page.show = name => { view.reset(host.name, name); view.fetchData(cx); return settle(); };
  page.space = name => { host.name = name; view.render(cx); return settle(); };
  page.act = (title, args) => {
    view.machineAction(view.data.rows[0], title, args, cx);
    const action = view.pending;
    view.pending = null;
    if (action) view.fetchData(cx, action);
  };
  page.wake = () => page.act("Wake", ["wake","mini"]);
  page.texts = () => texts(view.render(cx));
  page.waking = () => page.texts().filter(text => text.startsWith("Waking"));
  // Neither a refresh nor another action gets through.
  page.locked = () => {
    const before = commands.length;
    view.fetchData(cx);
    page.act("Request sleep", ["sleep","mini"]);
    page.wake();
    return commands.length === before;
  };
  await page.show("fleet");
  return page;
}
const failure = "Check takt status on this host before trying again.";

test("Fleet says which machine it is waking, only while the wake runs", async () => {
  const page = await wakingFleet(), {view, cx, commands, ends} = page;
  assert.deepEqual(page.waking(), []);
  page.wake();
  assert.deepEqual(page.waking(), ["Waking mini…"]);
  assert.ok(page.texts().includes("mini"), "the fleet stays visible");
  assert.ok(page.locked());
  let before = commands.length;
  await ends.remote(0);
  assert.deepEqual(page.waking(), []);
  assert.deepEqual(commands.slice(before), [["takt","panel","--json","fleet","remote"]], "refreshed at once");
  assert.ok(!page.locked());
  await settle();

  await page.show("fleet");
  page.wake();
  await ends.remote(1);
  assert.deepEqual(page.waking(), []);
  assert.equal(view.problem, failure);

  await page.show("fleet");
  page.act("Request sleep", ["sleep","mini"]);
  assert.ok(view.busy);
  assert.deepEqual(page.waking(), [], "other commands say nothing");
  await settle();

  view.demo = true;
  before = commands.length;
  page.wake();
  view.fetchData(cx, {host:view.host, token:view.token, args:["wake","mini"]});
  assert.deepEqual(page.waking(), []);
  assert.equal(commands.length, before);
});

test("a wake outlives a switch to Accounts and back", async () => {
  for (const code of [0, 1]) {
    const page = await wakingFleet(), {view, cx, commands, ends, held} = page;
    page.wake();
    await page.show("accounts");
    assert.deepEqual(page.waking(), []);
    view.ask(view.data.rows[0], false, cx);
    const action = view.pending;
    view.pending = null;
    view.fetchData(cx, action);
    await settle();
    assert.ok(commands.some(command => command[1] === "accounts"), "Accounts stays usable");

    page.hold = true;
    await page.show("fleet");
    assert.deepEqual(page.waking(), ["Waking mini…"], "while its rows load");
    await held.shift()();
    assert.ok(page.texts().includes("mini"));
    assert.deepEqual(page.waking(), ["Waking mini…"]);
    assert.ok(page.locked());

    // A read from before the wake ended comes in after it.
    await page.show("accounts");
    await page.show("fleet");
    const late = held.at(-1);
    page.hold = false;
    await ends.remote(code);
    assert.deepEqual(page.waking(), []);
    const {data, problem} = view;
    assert.equal(problem, code ? failure : null);
    await late();
    assert.equal(view.data, data, "a late read changes nothing");
    assert.equal(view.problem, problem);
  }
});

test("a read that fails during a wake doesn't hide the wake", async () => {
  const page = await wakingFleet(), {ends} = page;
  const messages = () => page.texts().filter(text => /^(Waking|Can’t load)/.test(text));
  const unread = "Can’t load fleet. Check the connection and run takt panel --json fleet on this host.";
  page.wake();
  await page.show("accounts");
  page.broken = true;
  await page.show("fleet");
  assert.deepEqual(messages(), ["Waking mini…", unread]);
  page.broken = false;
  page.view.fetchData(page.cx);
  await settle();
  assert.deepEqual(messages(), ["Waking mini…"], "the next read works");
  assert.ok(page.locked());
  page.broken = true;
  await ends.remote(0);
  assert.deepEqual(messages(), [unread], "the wake ended");
});

test("a wake that ends out of sight leaves Fleet unlocked, and reports a failure once", async () => {
  for (const code of [0, 1]) {
    const page = await wakingFleet(), {view, commands, ends} = page;
    page.wake();
    await page.show("accounts");
    const {data} = view, before = commands.length;
    await ends.remote(code);
    assert.equal(view.data, data);
    assert.equal(view.problem, null, "Accounts says nothing");
    assert.equal(commands.length, before);
    await page.show("fleet");
    assert.deepEqual(page.waking(), []);
    assert.equal(view.problem, code ? failure : null);
    await page.show("accounts");
    await page.show("fleet");
    assert.equal(view.problem, null);
    assert.ok(!page.locked());
  }
});

test("wakes on two hosts overlap, each locking only its own Fleet", async () => {
  const page = await wakingFleet(), {view, ends} = page;
  page.wake();
  await page.space("other");
  assert.deepEqual(page.waking(), []);
  assert.equal(view.data.summary, "other");
  page.wake();
  assert.deepEqual(page.waking(), ["Waking mini…"], "not locked by the first host");
  await ends.remote(1);
  assert.deepEqual(page.waking(), ["Waking mini…"], "the first host's wake ended, not this one");
  assert.equal(view.problem, null);
  assert.ok(page.locked());
  await page.space("remote");
  assert.deepEqual(page.waking(), []);
  assert.equal(view.problem, failure);
  await page.space("other");
  assert.deepEqual(page.waking(), ["Waking mini…"]);
  await ends.other(0);
  assert.deepEqual(page.waking(), []);
  assert.equal(view.problem, null);
  await page.show("fleet");

  // Herdr doesn't redraw a split while another space is on screen.
  page.wake();
  page.host.name = "remote";
  await ends.other(1);
  assert.equal(view.problem, null);
  page.host.name = "other";
  assert.equal(view.due, 0, "the next tick reads Fleet");
  view.fetchData(page.cx);
  await settle();
  assert.equal(view.problem, failure);
});

test("Fleet without workers still shows join requests, the queue and the event log", async () => {
  const {view, cx, tasks, host} = await setup();
  host.result = {code:0, stdout:JSON.stringify({view:"fleet", rows:[], admin:true, pending_pairs:1, panel_actions:true,
    empty:"No workers connected. Run takt doctor to check this host.",
    log:[{kind:"event", id:"7", title:"Image build failed", detail:"mini", at:1}]})};
  view.fetchData(cx);
  await Promise.all(tasks);
  const shown = texts(view.render(cx));
  for (const text of ["No workers connected. Run takt doctor to check this host.", "0 running · 0 queued",
    "1 waiting to join", "Review request", "No jobs waiting", "▸ Event log"]) assert.ok(shown.includes(text), text);
  assert.ok(!shown.some(text => text.startsWith("Your fleet is running on")));
});
