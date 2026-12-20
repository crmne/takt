// Check the plugin's command boundary and text rules without Paseo. Node
// 23.6 or later strips the TypeScript types:
// node --test extensions/paseo/plugin.test.mjs
import assert from "node:assert/strict";
import test from "node:test";
import { actionArgs, commandText, joinCode, validAction } from "./shared/actions.ts";
import { jobCounts, jobFields, ownSize, queueLabel, shares, thousands } from "./client/format.ts";

test("each change becomes the argv the Herdr mod sends", () => {
  const cases = [
    [{ kind: "use", provider: "claude", account: "work" }, ["accounts", "use", "claude", "work"]],
    [{ kind: "auto", provider: "codex", on: false }, ["accounts", "auto", "codex", "off"]],
    [{ kind: "permissions", agent: "codex", skip: true }, ["accounts", "skip-permissions", "codex", "on"]],
    [{ kind: "set", machine: "mac-mini", setting: "jobs", value: "off" }, ["machine", "set", "mac-mini", "--jobs", "off"]],
    [{ kind: "set", machine: "atlas", setting: "interactive-mem", value: "4096M" }, ["machine", "set", "atlas", "--interactive-mem", "4096M"]],
    [{ kind: "set", machine: "atlas", setting: "auto-sleep-after", value: "default" }, ["machine", "set", "atlas", "--auto-sleep-after", "default"]],
    [{ kind: "check", machine: "atlas" }, ["machine", "check", "atlas"]],
    [{ kind: "wake", machine: "notebook" }, ["wake", "notebook"]],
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

test("a client can't widen a command", () => {
  for (const action of [
    null, "accounts use claude work", { kind: "run", command: "rm -rf ~" },
    { kind: "use", provider: "claude", account: "--home=/tmp" },
    { kind: "use", provider: "claude", account: "next" },
    { kind: "use", provider: "Claude Code", account: "work" },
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
  assert.equal(joinCode(" abc234 "), "ABC234");
  assert.equal(joinCode("ABC-23"), null);
});

test("text follows the Herdr panel", () => {
  assert.equal(thousands(12345.6), "12,345");
  assert.equal(queueLabel({ title: "x", wait_short: "Waits for room on a machine with 8 cores" }), "capacity");
  assert.equal(queueLabel({ title: "x", wait_short: "Waits for GPU memory" }), "GPU memory");
  const fields = jobFields({ title: "Unit tests", kind: "queue", id: "test-1", warning: "a · b", job: { requested_by: "Codex (abc)", cores: 1, memory: 2048, requeues: 2 } });
  assert.deepEqual(fields.slice(0, 3), [["Waits", "a\nb"], ["Requeued", "2 times"], ["Asked by", "Codex, session abc"]]);
  assert.deepEqual(fields.at(-1), ["Job", "test-1"]);
});

test("only attached jobs share a reservation", () => {
  assert.equal(ownSize({ title: "a", memory: 0, measured_mem: true }), true);
  assert.equal(ownSize({ title: "b", memory: 2048 }), true);
  assert.equal(ownSize({ title: "c", memory: 0 }), false);
  assert.equal(ownSize({ title: "d", memory: 2048, job: { shares: "build-1" } }), false);
});

test("allocations fit reservations into a machine's room", () => {
  const jobs = [{ title: "a", cpu: 6, measured_cpu: true }, { title: "b", cpu: 8 }];
  const { widths, live } = shares("cpu", 10, jobs, { busy: 60, cpu_live: true });
  assert.equal(live, true);
  assert.deepEqual(widths.map(Math.round), [60, 40]);
});

test("the sidebar counts running and queued jobs", () => {
  assert.deepEqual(jobCounts({ view: "fleet", rows: [{ kind: "job" }, { kind: "queue" }, { kind: "machine", host: { readiness: ["x"] } }] }),
    { running: 1, queued: 1, attention: true });
  assert.deepEqual(jobCounts({ view: "accounts", rows: [{ kind: "job" }] }), { running: 0, queued: 0, attention: false });
});
