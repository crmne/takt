// The panel's rules, with no DOM: ported line by line from the Herdr desktop
// panel (extensions/herdr/desktop/mods/takt/main.js), which is the source of
// truth. Change both together.

export const views = ['fleet', 'accounts']
export const providers = ['claude', 'codex', 'pi', 'opencode', 'copilot', 'grok', 'agy', 'cursor', 'amp']
// The provider's icon, named as Herdr names its own: Codex keeps its colors,
// every other one is drawn in the provider's tint.
export const providerIcon = (id: string) => ({ file: (id === 'agy' ? 'antigravity' : id) + '.svg', colored: id === 'codex' })

// 12345.6 → "12,345", the same on every host.
export const thousands = (n: number) => String(Math.floor(n)).replace(/\B(?=(\d{3})+$)/g, ',')
export const memory = (n: number) => (n >= 1024 ? (n / 1024).toFixed(n % 1024 ? 1 : 0) + 'G' : n + 'M')
export const clock = (ms: number, length = 8) => new Date(ms).toTimeString().slice(0, length)

// Keep job colors consistent across themes and between cards and allocation bars.
export const priorityColor = (p: string): string | undefined =>
  ({ P0: '#ff6938', P1: '#63aafa', P2: '#31c9bd', P3: '#939aa8' } as Record<string, string>)[p]

export function tints(dark: boolean): (string | null)[] {
  // null: the theme's own text color.
  return dark
    ? ['#f69a71', '#87acf9', null, '#bca4fe', null, null, '#62ccab']
    : ['#bd5128', '#3064ca', null, '#7249cc', null, null, '#037c61']
}

export function logSummary(log: any[], matches: any[], filter: string): string {
  const events = matches.filter(r => r.kind === 'event').length
  const jobs = log.filter(r => r.kind === 'recent').length
  const state = filter === 'all' ? 'recent' : filter
  const count = matches.length - events + ' ' + state + ' of the last ' + jobs + (jobs === 1 ? ' job' : ' jobs')
  return count + (events ? ' · ' + events + (events === 1 ? ' event' : ' events') : '')
}

export function jobInfo(j: any): string[] {
  return [
    j.title,
    [j.priority, ...(j.tags || [])].filter(Boolean).join(' · '),
    j.warning,
    ...(j.facts || []),
    j.kind === 'recent' && [j.machine, clock(j.at), j.exit_code && 'exit ' + j.exit_code].filter(Boolean).join(' · ')
  ].filter(Boolean)
}

// Match dashboard.html jobDetails. Only the panel API's explicit job
// fields are available here. Format timestamps in the viewer's time zone.
export function jobFields(j: any): [string, string][] {
  const d = j.job
  const fields: [string, string][] = []
  const add = (name: string, value: any) => {
    if (value) fields.push([name, value])
  }
  if (!d) {
    // Older Takt hosts only send unlabelled facts.
    add('Waits', j.warning)
    for (const fact of j.facts || []) add('', fact)
    return fields
  }
  if (d.has_command) add('Command', 'Available on the host')
  if (d.shares) add('Shares', 'job ' + d.shares)
  else if (j.kind === 'queue') {
    add('Waits', (j.warning || 'waiting').split(' · ').join('\n'))
    if (d.requeues) add('Requeued', d.requeues + (d.requeues === 1 ? ' time' : ' times'))
  }
  const who = (d.requested_by || '').replace(/\s*\(([^()]*)\)$/, ', session $1')
  add('Asked by', [who, d.submitter && 'from ' + d.submitter].filter(Boolean).join(', '))
  add('Project', d.project)
  add('Features', d.features?.join(', ') || 'none')
  add('Machine', j.machine ? j.machine + (d.vm ? ' (' + d.vm + ')' : '') : d.pin && 'only ' + d.pin)
  if (d.step) add('Step', 'building its ' + d.step + ' (its timeout starts after)')
  const live = j.measured_cpu || j.measured_mem || d.gpu
  if (!d.shares) {
    const asked = d.asked_cores && d.asked_cores !== d.cores ? ' (asked ' + d.asked_cores + ' cores)' : ''
    add(live ? 'Asked' : 'Reserved', d.cores + (d.cores === 1 ? ' core ' : ' cores ') + memory(d.memory) + asked)
    if (live) {
      add(
        'Uses',
        [
          j.measured_cpu && (Math.round((j.cpu || 0) * 10) / 10).toFixed(1) + ' cores',
          j.measured_mem && memory(j.memory || 0),
          d.gpu && memory(d.gpu) + ' GPU memory'
        ]
          .filter(Boolean)
          .join(' · ') + ' now'
      )
    } else {
      const used = [
        d.peak_mem_mb && 'peak ' + memory(d.peak_mem_mb),
        d.peak_gpu_mem_mb && 'peak ' + memory(d.peak_gpu_mem_mb) + ' GPU memory',
        d.avg_cpu_cores && d.avg_cpu_cores.toFixed(1) + ' cores on average'
      ]
        .filter(Boolean)
        .join(' · ')
      add('Used', used || (j.kind === 'job' && 'measured when it ends'))
    }
  }
  const at = (name: string, ms: number) => ms && name + ' ' + clock(ms)
  add('Times', [at('queued', d.created), at('started', d.started), at('ended', d.ended)].filter(Boolean).join(' · '))
  if (j.kind === 'recent') add('Exit', j.badge + ' · exit ' + (j.exit_code || 0))
  add('Sizing', d.sizing)
  add('Memory', d.clamp)
  add('Job', j.id)
  return fields
}

export function queueLabel(j: any): string {
  return (j.wait_short || j.warning || '')
    .replace(/^(waits for|waiting for) (the )?/i, '')
    .replace(/^room on a machine with .+$/i, 'capacity')
    .replace(/ on a machine with .+$/i, '')
}

export const reasonWidth = (width: number) => Math.min(155, width * 0.32)

export function liveState(panel: { data: any; problem: string | null; view: string }): ['amber' | 'muted' | 'green', string] {
  if (panel.data?.demo) return ['amber', 'Demo']
  if (panel.problem) return ['amber', 'Refresh failed']
  if (!panel.data) return ['muted', 'Connecting']
  return ['green', panel.view === 'accounts' ? 'Live · checks accounts every 2 seconds' : 'Live · checks Fleet every 2 seconds']
}

// Use the row's available width. A wide dashboard can still have a narrow queue.
export function jobColumns(j: any, width: number): { size: boolean; owner: number } {
  // Leave room for the title and elapsed time. Shrink long titles on
  // wider rows so one verbose job cannot hide all its resource readings.
  const title = Math.min(196, Math.max(50, j.title.length * 7))
  let room = width - title - (j.hint ? 90 : 30) - (j.kind === 'recent' ? 64 : 0)
  const size = j.kind !== 'queue' && !j.warning && room >= 120
  if (size) room -= 120
  else if (j.warning || j.kind === 'queue') room -= Math.min(200, width * 0.35)
  return { size, owner: room >= 82 ? Math.min(140, room - 10) : 0 }
}

// Same fitting rule as dashboard.html allocParts. A measured job takes its
// actual share first. Reservations divide the remaining room proportionally.
export function shares(key: 'cpu' | 'memory', total: number, jobs: any[], h: any) {
  const ram = key === 'memory'
  const measured = (j: any) => (ram ? j.measured_mem : j.measured_cpu)
  const live = jobs.length ? jobs.some(measured) : !!(ram ? h.mem_live : h.cpu_live)
  let used = 0,
    reserved = 0
  for (const j of jobs) {
    if (measured(j)) used += j[key] || 0
    else reserved += j[key] || 0
  }
  const fit = live && reserved && total ? Math.min(1, Math.max(0, total - used) / reserved) : 1
  const sum = used + reserved * fit,
    scale = Math.max(1, total, sum)
  const budget = ram && live && h.mem_live ? h.budget || 0 : 0
  let keep = ram ? h.reserved_mem || 0 : h.reserved_cpu || 0
  if (budget) keep = Math.max(0, total - budget)
  if (!ram && live) keep += Math.max(0, ((h.busy || 0) * total) / 100 - sum)
  const widths = jobs.map(j => ((j[key] || 0) * (measured(j) ? 1 : fit)) / scale * 100)
  return { live, sum, budget, widths, keep: ((live ? Math.min(keep, Math.max(0, scale - sum)) : keep) / scale) * 100 }
}

export function allocationCaption(key: 'cpu' | 'memory', total: number, jobs: any[], h: any): string {
  const ram = key === 'memory'
  const { live, sum, budget } = shares(key, total, jobs, h)
  const fmt = ram ? memory : (n: number) => String(+n.toFixed(1))
  const units = ram ? '' : ' cores'
  let caption = fmt(sum) + ' of ' + fmt(budget || total) + units
  if (live) {
    caption = 'jobs use ' + fmt(sum) + (budget ? ' of their ' : ' of ') + fmt(budget || total) + units
    if (!ram && h.cpu_live && h.busy >= 85) caption += ' · pressure ' + Math.round(h.cpu_pressure || 0) + '%'
  } else caption += ' reserved' + (ram ? ' · ' + memory(h.free || 0) + ' free' : ' · ' + Math.round(h.busy || 0) + '% busy')
  return caption
}

export function sparkSize(stat: any, compact: boolean, detailed: boolean) {
  const io = stat.name === 'DSK' || stat.name === 'NET'
  const width = detailed ? (compact ? 21 : io || stat.name === 'GPU' ? 36 : 42) : compact ? 17 : 33
  const bar = detailed ? 2 : 1
  return { io, width, height: detailed ? 22 : 15, bar, samples: (stat.samples || []).slice(-Math.floor((width + 1) / (bar + 1))) }
}

export const statSpace = (width: number, name: string) => width - 58 - Math.min(name.length * 8, width * 0.32)

export function summaryStats(stats: any[], room: number): any[] {
  const selected = []
  // Match the reading slots in dashboard.html. Disk and network values
  // are longer than percentages even on hosts without GPU telemetry.
  const limit: Record<string, number> = { CPU: 0, MEM: 170, GPU: 250, DSK: 450, NET: 600 }
  if (!stats.some(s => s.name === 'GPU')) {
    limit.DSK -= 100
    limit.NET -= 100
  }
  if (!stats.some(s => s.name === 'DSK')) limit.NET -= 145
  for (const name of ['CPU', 'MEM', 'GPU', 'DSK', 'NET']) {
    const choices = stats.filter(s => s.name === name)
    if (!choices.length) continue
    if (room < limit[name]) break
    selected.push(choices.reduce((a, b) => (parseFloat(b.value) > parseFloat(a.value) ? b : a)))
  }
  return selected
}

export function filterLog(log: any[], filter: string, query: string): any[] {
  const q = query.trim().toLowerCase()
  return log
    .filter(
      r =>
        (filter === 'all' || filter === r.badge || (filter === 'failed' && r.badge === 'lost')) &&
        [r.title, r.detail, r.badge, r.machine].join(' ').toLowerCase().includes(q)
    )
    .sort((a, b) => b.at - a.at)
}

export const machineName = /^[a-zA-Z0-9][a-zA-Z0-9_.-]*$/
export const accountName = /^[a-zA-Z0-9][a-zA-Z0-9_-]{0,47}$/
/** A name a person gives an account: what takt accounts rename takes. */
export const profileName = /^[\p{L}\p{N} ._+()/-]{1,48}$/u
export const pairCode = /^[A-Z2-9]{3}-?[A-Z2-9]{3}$/

// takt wake returns once the worker is back: an overflow worker's own wake
// command may take 2 minutes, then the coordinator waits up to 3 more.
export const timeout = (args: string[]) => (args[0] === 'wake' ? 330_000 : 30_000)

/** What the worker may run for the panel: the commands the Herdr panel runs, and nothing else. */
export function allowed(args: unknown): args is string[] {
  if (!Array.isArray(args) || !args.length || args.length > 8) return false
  if (!args.every(a => typeof a === 'string' && a.length > 0 && a.length <= 96 && !/[\0\n\r]/.test(a))) return false
  const [a, b, c] = args as string[]
  switch (a) {
    case 'panel':
      if (b === '--json') return args.length === 3 && views.includes(c)
      if (b === 'up' || b === 'down') return args.length === 3 && machineName.test(c)
      return (b === 'retry' || b === 'dismiss') && args.length === 3 && /^[1-9][0-9]*$/.test(c)
    case 'machine':
      if (b === 'check') return args.length === 3 && machineName.test(c)
      return b === 'set' && args.length === 5 && machineName.test(c) && /^--[a-z][a-z-]*$/.test(args[3]) && /^[a-z0-9]+[mM]?$/.test(args[4])
    case 'wake':
    case 'sleep':
      return args.length === 2 && machineName.test(b)
    case 'approve':
    case 'deny':
      return args.length === 2 && pairCode.test(b)
    case 'gc':
      return (args.length === 2 && b === '--json') || (args.length === 3 && b === '--dry-run' && c === '--json')
    case 'accounts':
      if (b === 'use') return args.length === 4 && providers.includes(c) && accountName.test(args[3])
      if (b === 'rename') return args.length === 5 && providers.includes(c) && accountName.test(args[3]) && profileName.test(args[4])
      if (b === 'auto') return args.length === 4 && providers.includes(c) && (args[3] === 'on' || args[3] === 'off')
      return b === 'skip-permissions' && args.length === 4 && /^[a-z][a-z0-9-]*$/.test(c) && (args[3] === 'on' || args[3] === 'off')
  }
  return false
}

/** The commands the panel may open in a terminal of the focused workspace. */
export function allowedTab(argv: unknown): argv is string[] {
  if (!Array.isArray(argv) || !argv.every(a => typeof a === 'string')) return false
  const a = argv as string[]
  if (a[0] !== 'takt') return false
  if (a[1] === 'accounts' && a[2] === 'edit-instructions') return a.length === 3
  if (a[1] === 'accounts' && a[2] === 'manage') {
    if (a.length === 3) return true
    if (a.length === 4) return a[3] === 'add'
    return a.length === 6 && (a[3] === 'login' || a[3] === 'remove') && providers.includes(a[4]) && accountName.test(a[5])
  }
  return (
    a[1] === 'agent' && a.length === 6 && a[2] === '--account' && accountName.test(a[3]) && a[4] === '--' &&
    (providers.includes(a[5]) || a[5] === 'agent')
  )
}

// Older hosts send the update reason and command in a single readiness line.
export function machineNotes(host: any, open: boolean) {
  const notes = []
  for (const item of host?.readiness || []) {
    if (host.needs?.includes(item)) continue
    if (item.startsWith("update to ")) {
      if (host.upgrade) continue
      if (!open) {
        notes.push("Couldn’t " + item.split(" · ")[0])
        continue
      }
    }
    notes.push(item)
  }
  return notes
}
