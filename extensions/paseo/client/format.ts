// Text and layout rules shared with the Herdr desktop mod
// (extensions/herdr/desktop/mods/takt/main.js) and the web dashboard.
// Keep this module free of imports: the tests run it directly with Node.
// Type-only imports are erased.
import type { MachinePanel, Row, Snapshot } from "../shared/snapshot";

// 12345.6 → "12,345", the same on every host.
export const thousands = (n: number) => String(Math.floor(n)).replace(/\B(?=(\d{3})+$)/g, ",");

export const memory = (n: number) => (n >= 1024 ? (n / 1024).toFixed(n % 1024 ? 1 : 0) + "G" : n + "M");

export const clock = (ms: number) => new Date(ms).toTimeString().slice(0, 8);

// A job attached to another one shares its reservation. Any other job has
// its own size, even a measured 0 MB.
export const ownSize = (j: Row) => !j.job?.shares && (!!j.memory || !!j.measured_mem);
export const cores = (n: number) => +(n || 0).toFixed(1) + (n === 1 ? " core" : " cores");

export function queueLabel(j: Row): string {
  return (j.wait_short || j.warning || "")
    .replace(/^(waits for|waiting for) (the )?/i, "")
    .replace(/^room on a machine with .+$/i, "capacity")
    .replace(/ on a machine with .+$/i, "");
}

// Match dashboard.html jobDetails. Only the panel's explicit job fields
// are available here. Timestamps use the viewer's time zone.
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
    add(live ? "Asked" : "Reserved", (d.cores ?? 0) + (d.cores === 1 ? " core " : " cores ") + memory(d.memory ?? 0) + asked);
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

export type LogFilter = "all" | "done" | "failed" | "cancelled";

export function filterLog(log: Row[], filter: LogFilter, query: string): Row[] {
  const q = query.trim().toLowerCase();
  return log.filter(r =>
    (filter === "all" || filter === r.badge || (filter === "failed" && r.badge === "lost")) &&
    [r.title, r.detail, r.badge, r.machine].join(" ").toLowerCase().includes(q)).sort((a, b) => (b.at ?? 0) - (a.at ?? 0));
}

export function logSummary(log: Row[], matches: Row[], filter: LogFilter): string {
  const events = matches.filter(r => r.kind === "event").length;
  const jobs = log.filter(r => r.kind === "recent").length;
  const state = filter === "all" ? "recent" : filter;
  const count = (matches.length - events) + " " + state + " of the last " + jobs + (jobs === 1 ? " job" : " jobs");
  return count + (events ? " · " + events + (events === 1 ? " event" : " events") : "");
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

export function allocationCaption(key: "cpu" | "memory", total: number, jobs: Row[], h: MachinePanel): string {
  const ram = key === "memory";
  const { live, sum, budget } = shares(key, total, jobs, h);
  const fmt = ram ? memory : (n: number) => String(+n.toFixed(1));
  const units = ram ? "" : " cores";
  if (live) {
    let caption = "jobs use " + fmt(sum) + (budget ? " of their " : " of ") + fmt(budget || total) + units;
    if (!ram && h.cpu_live && h.busy >= 85) caption += " · pressure " + Math.round(h.cpu_pressure || 0) + "%";
    return caption;
  }
  return fmt(sum) + " of " + fmt(budget || total) + units + " reserved" +
    (ram ? " · " + memory(h.free || 0) + " free" : " · " + Math.round(h.busy || 0) + "% busy");
}

// The sidebar badge: jobs running and waiting across the fleet.
export function jobCounts(data: Snapshot | undefined) {
  const rows = data?.view === "fleet" ? data.rows : [];
  const running = rows.filter(r => r.kind === "job").length;
  const queued = rows.filter(r => r.kind === "queue").length;
  const attention = rows.some(r => r.host?.readiness?.length) || !!data?.pending_pairs;
  return { running, queued, attention };
}
