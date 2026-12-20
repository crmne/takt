// The Herdr mod's text and layout rules (extensions/herdr/desktop/mods/takt/main.js),
// ported function by function under the same names. plugin.test.mjs checks
// each against the mod. Keep this module free of imports: the tests run it
// directly with Node. Type-only imports are erased.
import type { MachinePanel, Row, Snapshot, Stat } from "../shared/snapshot";

// 12345.6 → "12,345", the same on every host.
export const thousands = (n: number) => String(Math.floor(n)).replace(/\B(?=(\d{3})+$)/g, ",");

// The line height GPUI, Herdr's toolkit, gives text that sets none: 1.618034
// times the font size, rounded to the screen's pixels with halves down.
export const lineHeight = (size: number, scale: number) => Math.ceil(size * 1.618034 * scale - .5) / scale;

export const memory = (n: number) => (n >= 1024 ? (n / 1024).toFixed(n % 1024 ? 1 : 0) + "G" : n + "M");

export const clock = (ms: number) => new Date(ms).toTimeString().slice(0, 8);

export type LogFilter = "all" | "done" | "failed" | "cancelled";

export function logSummary(log: Row[], matches: Row[], filter: LogFilter): string {
  const events = matches.filter(r => r.kind === "event").length;
  const jobs = log.filter(r => r.kind === "recent").length;
  const state = filter === "all" ? "recent" : filter;
  const count = (matches.length - events) + " " + state + " of the last " + jobs + (jobs === 1 ? " job" : " jobs");
  return count + (events ? " · " + events + (events === 1 ? " event" : " events") : "");
}

export function jobInfo(j: Row): string[] {
  return [j.title, [j.priority, ...(j.tags || [])].filter(Boolean).join(" · "), j.warning,
    ...(j.facts || []), j.kind === "recent" && [j.machine, clock(j.at ?? 0),
      j.exit_code && "exit " + j.exit_code].filter(Boolean).join(" · ")].filter((x): x is string => !!x);
}

// Match dashboard.html jobDetails. Only the panel API's explicit job
// fields are available here. Format timestamps in the viewer's time zone.
export function jobFields(j: Row): [string, string][] {
  const d = j.job;
  const fields: [string, string][] = [];
  const add = (name: string, value: string | false | undefined | 0) => {
    if (value) fields.push([name, value]);
  };
  if (!d) {
    // Older Takt hosts only send unlabelled facts.
    add("Waits", j.warning);
    for (const fact of j.facts || []) add("", fact);
    return fields;
  }
  if (d.has_command) add("Command", "Available on the host");
  if (d.shares) add("Shares", "job " + d.shares);
  else if (j.kind === "queue") {
    add("Waits", (j.warning || "waiting").split(" · ").join("\n"));
    if (d.requeues) add("Requeued", d.requeues + (d.requeues === 1 ? " time" : " times"));
  }
  const who = (d.requested_by || "").replace(/\s*\(([^()]*)\)$/, ", session $1");
  add("Asked by", [who, d.submitter && "from " + d.submitter].filter(Boolean).join(", "));
  add("Project", d.project);
  add("Features", d.features?.join(", ") || "none");
  add("Machine", j.machine ? j.machine + (d.vm ? " (" + d.vm + ")" : "") : d.pin && "only " + d.pin);
  if (d.step) add("Step", "building its " + d.step + " (its timeout starts after)");
  const live = j.measured_cpu || j.measured_mem || d.gpu;
  if (!d.shares) {
    const asked = d.asked_cores && d.asked_cores !== d.cores ? " (asked " + d.asked_cores + " cores)" : "";
    add(live ? "Asked" : "Reserved", d.cores + (d.cores === 1 ? " core " : " cores ") + memory(d.memory ?? 0) + asked);
    if (live) {
      add("Uses", [j.measured_cpu && (Math.round((j.cpu || 0) * 10) / 10).toFixed(1) + " cores",
        j.measured_mem && memory(j.memory || 0), d.gpu && memory(d.gpu) + " GPU memory"].filter(Boolean).join(" · ") + " now");
    } else {
      const used = [d.peak_mem_mb && "peak " + memory(d.peak_mem_mb),
        d.peak_gpu_mem_mb && "peak " + memory(d.peak_gpu_mem_mb) + " GPU memory",
        d.avg_cpu_cores && d.avg_cpu_cores.toFixed(1) + " cores on average"].filter(Boolean).join(" · ");
      add("Used", used || (j.kind === "job" && "measured when it ends"));
    }
  }
  const at = (name: string, ms?: number) => ms && name + " " + clock(ms);
  add("Times", [at("queued", d.created), at("started", d.started), at("ended", d.ended)].filter(Boolean).join(" · "));
  if (j.kind === "recent") add("Exit", j.badge + " · exit " + (j.exit_code || 0));
  add("Sizing", d.sizing);
  add("Memory", d.clamp);
  add("Job", j.id);
  return fields;
}

export function queueLabel(j: Row): string {
  return (j.wait_short || j.warning || "").replace(/^(waits for|waiting for) (the )?/i, "")
    .replace(/^room on a machine with .+$/i, "capacity")
    .replace(/ on a machine with .+$/i, "");
}

export function reasonWidth(width: number): number {
  return Math.min(155, width * .32);
}

export function liveState(panel: { demo: boolean; data: Snapshot | null; problem: string | null; view: string }, t: { amber: string; muted: string; green: string }): [string, string] {
  if (panel.demo || panel.data?.demo) return [t.amber, "Demo"];
  if (panel.problem) return [t.amber, "Refresh failed"];
  if (!panel.data) return [t.muted, "Connecting"];
  return [t.green, panel.view === "accounts" ? "Live · checks accounts every 2 seconds" : "Live · checks Fleet every 2 seconds"];
}

// Use the row's available width. A wide dashboard can still have a narrow queue.
export function jobColumns(j: Row, width: number): { size: boolean; owner: number } {
  // Leave room for the title and elapsed time. Shrink long titles on
  // wider rows so one verbose job cannot hide all its resource readings.
  const title = Math.min(196, Math.max(50, j.title.length * 7));
  let room = width - title - (j.hint ? 90 : 30) - (j.kind === "recent" ? 64 : 0);
  const size = j.kind !== "queue" && !j.warning && room >= 120;
  if (size) room -= 120;
  else if (j.warning || j.kind === "queue") room -= Math.min(200, width * .35);
  return { size, owner: room >= 82 ? Math.min(140, room - 10) : 0 };
}

// Same fitting rule as dashboard.html allocParts. A measured job takes its
// actual share first. Reservations divide the remaining room proportionally.
export function shares(key: "cpu" | "memory", total: number, jobs: Row[], h: MachinePanel) {
  const ram = key === "memory";
  const measured = (j: Row) => (ram ? j.measured_mem : j.measured_cpu);
  const live = jobs.length ? jobs.some(measured) : !!(ram ? h.mem_live : h.cpu_live);
  let used = 0, reserved = 0;
  for (const j of jobs) {
    if (measured(j)) used += j[key] || 0;
    else reserved += j[key] || 0;
  }
  const fit = live && reserved && total ? Math.min(1, Math.max(0, total - used) / reserved) : 1;
  const sum = used + reserved * fit, scale = Math.max(1, total, sum);
  const budget = ram && live && h.mem_live ? h.budget || 0 : 0;
  let keep = ram ? h.reserved_mem || 0 : h.reserved_cpu || 0;
  if (budget) keep = Math.max(0, total - budget);
  if (!ram && live) keep += Math.max(0, (h.busy || 0) * total / 100 - sum);
  const widths = jobs.map(j => (j[key] || 0) * (measured(j) ? 1 : fit) / scale * 100);
  return { live, sum, budget, widths, keep: (live ? Math.min(keep, Math.max(0, scale - sum)) : keep) / scale * 100 };
}

// The caption beside an allocation bar, as allocation() in the mod writes it.
export function allocationCaption(key: "cpu" | "memory", total: number, jobs: Row[], h: MachinePanel): string {
  const ram = key === "memory";
  const { live, sum, budget } = shares(key, total, jobs, h);
  const fmt = ram ? memory : (n: number) => String(+n.toFixed(1));
  const units = ram ? "" : " cores";
  let caption = fmt(sum) + " of " + fmt(budget || total) + units;
  if (live) {
    caption = "jobs use " + fmt(sum) + (budget ? " of their " : " of ") + fmt(budget || total) + units;
    if (!ram && h.cpu_live && h.busy >= 85) caption += " · pressure " + Math.round(h.cpu_pressure || 0) + "%";
  }
  else caption += " reserved" + (ram ? " · " + memory(h.free || 0) + " free" : " · " + Math.round(h.busy || 0) + "% busy");
  return caption;
}

// Older hosts send the update reason and command in a single readiness line.
export function machineNotes(host: MachinePanel | undefined, open: boolean): string[] {
  const notes: string[] = [];
  for (const item of host?.readiness || []) {
    if (host?.needs?.includes(item)) continue;
    if (item.startsWith("update to ")) {
      if (host?.upgrade) continue;
      if (!open) {
        notes.push("Couldn’t " + item.split(" · ")[0]);
        continue;
      }
    }
    notes.push(item);
  }
  return notes;
}

// What the Needs you box lists.
export function needs(data: Snapshot): string[] {
  return data.rows.filter(r => r.kind === "machine")
    .flatMap(m => (m.host?.needs || []).map(item => m.title + " · " + item)).concat(data.other_fleets || []);
}

// The first-steps box: its heading, then its steps. Null once they are done.
export function firstSteps(data: Snapshot): string[] | null {
  const hosts = data.rows.filter(r => r.kind === "machine");
  const busy = data.rows.some(r => r.kind === "job" || r.kind === "queue") || !!data.log?.length;
  if (data.started || !hosts.length || (hosts.length > 1 && busy)) return null;
  return [
    "Your fleet is running on " + (hosts.find(m => m.host?.coordinator) || hosts[0]).title,
    "1  Run a first job: takt run -- echo hello",
    data.taught ? "2  Start a new agent session." : "2  Teach your agents Takt: takt skill install",
    ...(hosts.length === 1 ? ["+  If you have another computer, add it: takt join <host>"] : []),
  ];
}

export function statSpace(width: number, name: string): number {
  return width - 58 - Math.min(name.length * 8, width * .32);
}

export function summaryStats(stats: Stat[], room: number): Stat[] {
  const selected: Stat[] = [];
  // Match the reading slots in dashboard.html. Disk and network values
  // are longer than percentages even on hosts without GPU telemetry.
  const limit: Record<string, number> = { CPU: 0, MEM: 170, GPU: 250, DSK: 450, NET: 600 };
  if (!stats.some(s => s.name === "GPU")) { limit.DSK -= 100; limit.NET -= 100; }
  if (!stats.some(s => s.name === "DSK")) limit.NET -= 145;
  for (const name of ["CPU", "MEM", "GPU", "DSK", "NET"]) {
    const choices = stats.filter(s => s.name === name);
    if (!choices.length) continue;
    if (room < limit[name]) break;
    selected.push(choices.reduce((a, b) => (parseFloat(b.value) > parseFloat(a.value) ? b : a)));
  }
  return selected;
}

export function filteredLog(log: Row[], filter: LogFilter, query: string): Row[] {
  const q = query.trim().toLowerCase();
  return log.filter(r =>
    (filter === "all" || filter === r.badge || (filter === "failed" && r.badge === "lost")) &&
    [r.title, r.detail, r.badge, r.machine].join(" ").toLowerCase().includes(q)).sort((a, b) => (b.at ?? 0) - (a.at ?? 0));
}
