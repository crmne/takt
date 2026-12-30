// Takt's Fleet and Accounts in Orca's sidebar. A port of the Herdr desktop
// panel (extensions/herdr/desktop/mods/takt/main.js): the same tabs, rows,
// readings, charts, menus, wording, confirmations and refresh timing, drawn
// with Orca's surfaces, text and borders. Change both together.
import {
  accountName, profileName, allocationCaption, clock, filterLog, jobColumns, jobFields, jobInfo, liveState, logSummary,
  machineName, machineNotes, memory, pairCode, priorityColor, providerIcon, providers, queueLabel, reasonWidth, shares, sparkSize, statSpace,
  summaryStats, thousands, timeout, tints, views
} from './logic.ts'

declare const orca: any

type Child = Node | string | number | null | undefined | false
type Props = Record<string, any>

function h(tag: string, props: Props | null = null, ...children: (Child | Child[])[]): HTMLElement {
  const svgTag = tag === 'svg' || tag === 'circle' || tag === 'path'
  const node: any = svgTag ? document.createElementNS('http://www.w3.org/2000/svg', tag) : document.createElement(tag)
  for (const [key, value] of Object.entries(props || {})) {
    if (value === null || value === undefined || value === false) continue
    if (key === 'class') node.setAttribute('class', value)
    else if (key === 'style') for (const [name, v] of Object.entries(value)) {
      if (v !== null && v !== undefined && v !== false) node.style.setProperty(name, typeof v === 'number' ? v + 'px' : String(v))
    } else if (key.startsWith('on')) node.addEventListener(key.slice(2), value)
    else node.setAttribute(key, value === true ? '' : String(value))
  }
  for (const child of children.flat()) {
    if (child === null || child === undefined || child === false) continue
    node.append(child instanceof Node ? child : String(child))
  }
  return node
}

const icon = (paths: string) => {
  const box = h('span', { class: 'icon' })
  box.innerHTML = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">' + paths + '</svg>'
  return box
}
const icons: Record<string, string> = {
  add: '<path d="M5 12h14M12 5v14"/>',
  settings: '<path d="M10.3 5.0L10.5 2.5L13.5 2.5L13.7 5.0L15.7 5.8L17.6 4.2L19.8 6.4L18.2 8.3L19.0 10.3L21.5 10.5L21.5 13.5L19.0 13.7L18.2 15.7L19.8 17.6L17.6 19.8L15.7 18.2L13.7 19.0L13.5 21.5L10.5 21.5L10.3 19.0L8.3 18.2L6.4 19.8L4.2 17.6L5.8 15.7L5.0 13.7L2.5 13.5L2.5 10.5L5.0 10.3L5.8 8.3L4.2 6.4L6.4 4.2L8.3 5.8z"/><circle cx="12" cy="12" r="3"/>',
  clean: '<path d="M19.5 3 13 11"/><path d="M10.2 9.6l4.7 3.8-1.4 1.8-4.8-3.8z"/><path d="M8.7 11.4c-.6 3-2.3 5.2-5.2 6.4l6.6 3.7c2.3-1.6 3.6-3.7 3.4-6.3"/><path d="M6.6 18.9l2-1.9M9.7 20.4l1.6-2.2"/>',
  shell: '<path d="M5 8l4 4-4 4M12 16h7"/>'
}

const label = (text: Child, cls = '', props: Props = {}) => h('div', { ...props, class: 'label ' + cls }, text)
const mono = (text: Child, cls = '', props: Props = {}) => label(text, 'mono ' + cls, props)
function button(id: string, text: Child, click: () => void, cls = '', props: Props = {}) {
  return h('button', { type: 'button', 'data-id': id, class: 'b ' + cls, onclick: (e: Event) => { e.stopPropagation(); click() }, ...props }, text)
}

const dark = () => document.documentElement.classList.contains('dark')
const priority = (p: string) => priorityColor(p) || 'var(--muted)'
const tint = (id: string) => {
  const color = tints(dark())[providers.indexOf(id)]
  return color === undefined ? 'var(--accent)' : color ?? 'var(--fg)'
}

// The panel's state: the fields of the Herdr view, less its host and overlay.
// Orca runs a plugin's worker on the desktop, so this is always this computer.
const p = {
  view: views[0], width: 354, token: 0, due: 0, busy: false, refreshing: false,
  pending: null as any, data: null as any, problem: null as string | null, notice: null as string | null, login: null as any,
  menu: null as string | null, adjustments: new Map<string, string>(), search: null as string | null, code: null as string | null,
  invalidCode: false, filter: 'failed', logOpen: false, logTouched: false, hideIntro: false,
  drawers: new Set<string>(), hardware: new Set<string>(), expanded: new Set<string>(), showPermissions: false,
  rename: null as any, wake: null as string | null, failedWake: false
}
let seen = ''
// True while the page is being redrawn, when a field loses focus to the redraw.
let drawing = false

function reset(view: string) {
  p.code = p.menu = p.search = null
  p.invalidCode = false
  p.adjustments = new Map()
  p.logTouched = p.logOpen = p.hideIntro = false
  p.filter = 'failed'
  p.drawers = new Set()
  p.hardware = new Set()
  p.expanded = new Set()
  p.view = view
  p.showPermissions = false
  p.pending = p.data = p.problem = p.notice = p.login = p.rename = null
  p.busy = p.refreshing = false
  p.due = 0
  p.token++
  seen = ''
}

async function exec(args: string[]): Promise<{ code: number; stdout: string }> {
  const ask = (running?: string) => orca.plugin.request('takt', { args, running }, { timeoutMs: 35000 })
  const until = Date.now() + timeout(args)
  let result = await ask()
  while (result.running) {
    try {
      result = await ask(result.running)
    } catch (error) {
      // Only the request failed: the worker may still be running the command.
      await new Promise(resolve => setTimeout(resolve, 1000))
      if (Date.now() >= until) throw error
    }
  }
  return result
}
const openTab = (name: string, argv: string[]) => { orca.plugin.request('tab', { name, argv }).catch(() => {}) }

// The machine Fleet waits for.
const waking = () => p.view === 'fleet' ? p.wake : null

// A wake doesn't belong to the tab on screen. It locks Fleet until it ends,
// and a failure waits there to be shown.
async function wake({ args }: any) {
  p.wake = args[1]
  p.token++
  p.refreshing = false
  announcer.textContent = 'Waking ' + p.wake + '…'
  let ok = false
  try {
    ok = (await exec(args)).code === 0
  } catch {}
  p.wake = null
  announcer.textContent = ''
  if (!ok) p.failedWake = true
  if (p.view !== 'fleet') return
  // This read replaces one from before the wake ended.
  p.token++
  p.busy = p.refreshing = false
  p.due = 0
  fetchData()
  render()
}

async function fetchData(action: any = null) {
  if (p.busy || p.pending || (!action && p.refreshing)) return
  if (action && action.token !== p.token) return
  // During a wake, Fleet only loads the rows it doesn't have yet.
  if (waking() && (action || p.data)) return
  if (action?.args[0] === 'wake') return wake(action)
  // Keep visible controls clickable during a background read. A confirmed
  // action advances the token so an older response can't replace its result.
  p.refreshing = !action && !!p.data
  p.busy = !p.refreshing
  p.problem = p.notice = null
  const token = ++p.token, view = p.view
  const failedWake = !action && view === 'fleet' && p.failedWake
  if (failedWake) p.failedWake = false
  const started = Date.now()
  try {
    if (failedWake) throw new Error()
    if (action) {
      const result = await exec(action.args)
      if (result.code !== 0) throw new Error()
      if (p.token !== token) return
      if (action.args[0] === 'gc') {
        const report = JSON.parse(result.stdout)
        if (report.dry_run !== !!action.preview || !Array.isArray(report.folders)) throw new Error()
        const count = report.folders.filter((f: any) => f.removed === true || f.cleared?.length > 0).length
        if (action.preview && count) {
          p.pending = {
            token, expires: Date.now() + 30000, args: ['gc', '--json'],
            title: 'Clean up expired scratch?',
            impact: count + ' eligible now. Takt rechecks all folders before cleanup and leaves running sessions alone.'
          }
          watchConfirmation(p.pending)
        } else {
          p.notice = action.preview ? 'No expired scratch' : 'Folders cleaned: ' + count
        }
        return
      }
    }
    const result = await exec(['panel', '--json', view])
    if (result.code !== 0) throw new Error()
    const data = JSON.parse(result.stdout)
    if (data.view !== view || !Array.isArray(data.rows)) throw new Error()
    if (p.token === token && !p.pending) {
      // Keep the rows already drawn when nothing changed, so their controls stay put.
      if (result.stdout !== seen || !p.data) p.data = data
      seen = result.stdout
      if (p.login && !p.data.rows.some((r: any) => r.reauth && r.provider === p.login.provider && r.account === p.login.account)) {
        p.login = null
      }
      if (!p.logTouched && view === 'fleet') {
        const recent = (p.data.log || []).filter((r: any) => r.kind === 'recent').length
        if (recent > 0 && recent < 20) {
          p.filter = 'all'
          toggleLog()
        }
      }
      if (!p.data.pending_pairs) p.code = null
    }
  } catch {
    if (p.token !== token || p.pending) return
    p.data = null
    seen = ''
    p.problem = action?.args[0] === 'gc' ? 'Check takt gc --dry-run on this host.'
      : failedWake || action && view === 'fleet' ? 'Check takt status on this host before trying again.'
      : action ? 'Check takt accounts on this host before trying again.'
      : 'Can’t load ' + view + '. Check the connection and run takt panel --json ' + view + ' on this host.'
  } finally {
    if (p.token === token) {
      p.busy = p.refreshing = false
      // Measure from dispatch so the round trip does not add another tick.
      // Both views read local state, in milliseconds: usage itself is
      // measured about once a minute, whatever the panel asks.
      p.due = p.problem ? Date.now() + 10000 : started + 2000
      render()
    }
  }
}

function reviewScratch() {
  if (p.view !== 'accounts' || !p.data || p.data.demo) return
  fetchData({ token: p.token, args: ['gc', '--dry-run', '--json'], preview: true })
}

function manage(action: string, r: any = null) {
  if (p.busy || p.pending || !p.data || p.data.demo || p.view !== 'accounts') return
  if (action === 'instructions') {
    openTab('Edit AGENTS.md', ['takt', 'accounts', 'edit-instructions'])
    return
  }
  const argv = ['takt', 'accounts', 'manage']
  let name = 'Add account'
  if (action !== 'add') {
    if (!['login', 'remove', 'start'].includes(action) || !p.data.rows.includes(r) || !providers.includes(r.provider) ||
        typeof r.account !== 'string' || !accountName.test(r.account) || r.account === 'next' ||
        (action === 'login' && r.reauth !== true)) return
    if (action === 'start') {
      if (r.reauth) return
      const command = r.provider === 'cursor' ? 'agent' : r.provider
      openTab(r.title, ['takt', 'agent', '--account', r.account, '--', command])
      return
    }
    argv.push(action, r.provider, r.account)
    name = action === 'login' ? 'Sign in again' : 'Remove account'
  }
  openTab(name, argv)
  p.login = { provider: r?.provider, account: r?.account, until: Date.now() + 120000 }
  p.due = Date.now() + 2000
}

function askPermission(perm: any) {
  if (p.busy || p.pending || p.data?.demo || p.view !== 'accounts' || !p.data?.permissions?.includes(perm) || !perm.supported ||
      typeof perm.skip !== 'boolean' || !/^[a-z][a-z0-9-]*$/.test(perm.id)) return
  p.pending = {
    token: p.token, expires: Date.now() + 30000,
    title: (perm.skip ? 'Use default permissions for ' : 'Skip permissions for ') + perm.name + '?',
    impact: perm.skip ? 'New sessions will use the agent’s defaults.'
      : 'New sessions can run commands and edit files without asking.' + (perm.id === 'codex' ? ' This also disables the Codex sandbox.' : ''),
    args: ['accounts', 'skip-permissions', perm.id, perm.skip ? 'off' : 'on']
  }
  watchConfirmation(p.pending)
  render()
}

// Click a name, type, press Enter. Escape or clicking away leaves the name
// as it was. The edit outlives a refresh, so it is tied to the account,
// never to a row object.
function startRename(r: any) {
  if (p.pending || !p.data || p.data.demo || p.view !== 'accounts' || !p.data.rows.includes(r) ||
      !providers.includes(r.provider) || typeof r.name !== 'string' || !accountName.test(r.account)) return
  p.rename = { key: r.provider + '/' + r.account, provider: r.provider, account: r.account, name: r.name, value: r.name }
  render()
  const field = root.querySelector('[data-key="rename"]') as HTMLInputElement | null
  field?.focus()
  field?.select()
}

function finishRename(edit: any, tries = 30) {
  if (p.rename === edit) p.rename = null
  else if (tries === 30) return
  render()
  const name = String(edit.value).trim().replace(/\s+/g, ' ')
  if (!name || name === edit.name || p.pending || p.view !== 'accounts') return
  if (!profileName.test(name)) {
    p.notice = 'Names take letters, digits, spaces and . _ + ( ) / -'
    render()
    return
  }
  // Wait for a previous action to finish before renaming.
  if (p.busy) {
    if (tries > 0) setTimeout(() => finishRename(edit, tries - 1), 100)
    return
  }
  fetchData({ token: p.token, args: ['accounts', 'rename', edit.provider, edit.account, name] })
}

function ask(r: any, auto: boolean) {
  if (p.busy || p.data?.demo || p.view !== 'accounts' || !p.data?.rows.includes(r) || !providers.includes(r.provider)) return
  if (auto ? typeof r.auto !== 'boolean' : !r.switch || !accountName.test(r.account)) return
  const mode = r.auto ? 'off' : 'on'
  p.pending = {
    token: p.token, impact: r.impact, expires: Date.now() + 30000,
    title: auto ? 'Turn ' + mode + ' automatic account switching for ' + r.title + '?'
      : 'Switch ' + r.title + ' to ' + (r.subtitle || r.account) + '?',
    args: auto ? ['accounts', 'auto', r.provider, mode] : ['accounts', 'use', r.provider, r.account]
  }
  watchConfirmation(p.pending)
  render()
}

// A question left unanswered for 30 seconds goes away.
function watchConfirmation(action: any) {
  setTimeout(() => {
    if (p.pending !== action) return
    if (Date.now() >= action.expires) {
      p.pending = null
      p.due = 0
      render()
    } else {
      watchConfirmation(action)
    }
  }, 200)
}

function confirmation() {
  const action = p.pending
  return h('div', { class: 'confirm' },
    h('div', { class: 'semibold' }, action.title),
    h('div', { class: 'small muted' }, 'This computer'),
    action.impact && h('div', { class: 'small' }, action.impact),
    h('div', { class: 'row end gap6' },
      button('cancel', 'Cancel', () => { p.pending = null; render() }),
      button('confirm', 'Confirm', () => {
        if (p.pending !== action) return
        p.pending = null
        if (Date.now() < action.expires) fetchData(action)
        render()
      }, 'accent on-bg')))
}

function machineAction(m: any, title: string, args: string[]) {
  if (p.data?.demo || p.busy || p.pending || p.view !== 'fleet' || !p.data?.rows.includes(m) || m.kind !== 'machine' ||
      !machineName.test(m.title)) return
  confirmFleet(title + ' on ' + m.title + '?', args)
}

function eventAction(r: any, action: string) {
  if (!p.data?.panel_actions || !p.data.log?.includes(r) || r.kind !== 'event' ||
      !/^[1-9][0-9]*$/.test(r.id) || !(action === 'dismiss' || (action === 'retry' && r.retryable))) return
  confirmFleet((action === 'retry' ? 'Retry ' : 'Dismiss ') + r.title + '?', ['panel', action, r.id])
}

function confirmFleet(title: string, args: string[]) {
  if (!p.data || p.data.demo || p.busy || waking() || p.pending || p.view !== 'fleet') return
  p.pending = { token: p.token, expires: Date.now() + 30000, title, impact: 'takt ' + args.join(' '), args }
  watchConfirmation(p.pending)
  render()
}

function openMenu(m: any) {
  p.menu = p.menu === m.title ? null : m.title
  p.adjustments.clear()
}

function input(key: string, value: string, placeholder: string, change: (value: string) => void, cls = '') {
  return h('input', {
    class: 'input ' + cls, 'data-key': key, value, placeholder, spellcheck: 'false', autocomplete: 'off',
    oninput: (e: Event) => change((e.target as HTMLInputElement).value),
    onclick: (e: Event) => e.stopPropagation()
  })
}

function settings(m: any) {
  const host = m.host
  const box = h('div', { class: 'menu' })
  const toggle = (name: string, key: string, on: boolean, reason?: string) => {
    const mode = on ? 'off' : 'on'
    const title = 'Turn ' + name + ' ' + mode
    box.append(h('div', { class: 'row gap6' },
      label(name, 'grow'),
      reason ? label('Unavailable', 'muted')
        : button(key, on ? 'On' : 'Off', () => machineAction(m, title, ['machine', 'set', m.title, '--' + key, mode]), 'on-bg ' + (on ? 'green' : 'muted'))))
    if (reason) box.append(h('div', { class: 'muted' }, reason))
  }
  const adjust = (key: string, name: string, suffix: string, placeholder: any) => {
    box.append(h('div', { class: 'row gap4' },
      label(name, 'grow'),
      input('adjust-' + key, p.adjustments.get(key) || '', String(placeholder), value => p.adjustments.set(key, value), 'amount'),
      button(key + '-apply', 'Set', () => {
        const raw = (p.adjustments.get(key) || '').trim()
        if (!/^[0-9]{1,7}$/.test(raw)) return
        machineAction(m, 'Set ' + name + ' to ' + raw, ['machine', 'set', m.title, '--' + key, raw + suffix])
      }),
      button(key + '-reset', 'Reset', () => machineAction(m, 'Reset ' + name, ['machine', 'set', m.title, '--' + key, 'default']))))
  }
  toggle('Take jobs', 'jobs', !host.paused)
  if (!host.coordinator) {
    toggle('Auto-sleep', 'auto-sleep', host.auto_sleep, host.sleep_block)
    if (!host.sleep_block) adjust('auto-sleep-after', 'Idle minutes', 'm', Math.round(host.sleep_after / 60))
  }
  toggle('Interactive', 'interactive', host.interactive)
  adjust('interactive-cores', 'Keep cores', '', host.keep_cores)
  adjust('interactive-mem', 'Keep MB', 'M', host.keep_mem)
  for (const c of host.runs || []) {
    const key = ({ windows_vms: 'windows', macos_vms: 'macos', linux_vm: 'linux-vm' } as Record<string, string>)[c.key]
    if (typeof key === 'string') toggle(c.label, key, c.on, c.why_not)
  }
  // Trust comes last: it is set once, if ever.
  if (!host.coordinator) toggle('Trusted', 'trusted', host.submit)
  const actions = h('div', { class: 'row gap6 wrap' })
  if (host.online) actions.append(button('check', 'Check again', () => machineAction(m, 'Check readiness', ['machine', 'check', m.title]), 'on-bg'))
  if (host.online && !host.coordinator && !host.sleep_block)
    actions.append(button('sleep', 'Sleep', () => machineAction(m, 'Request sleep', ['sleep', m.title]), 'on-bg'))
  if (p.data.panel_actions) {
    const group = p.data.rows.filter((r: any) => r.kind === 'machine' && r.group === m.group)
    const idx = group.indexOf(m)
    if (idx > 0) actions.append(button('up', '↑', () => machineAction(m, 'Move up', ['panel', 'up', m.title]), '', { title: 'Move up' }))
    if (idx >= 0 && idx < group.length - 1)
      actions.append(button('down', '↓', () => machineAction(m, 'Move down', ['panel', 'down', m.title]), '', { title: 'Move down' }))
  }
  box.append(actions)
  return box
}

function expandedJob(j: any, width: number) {
  const line = h('div', { class: 'row wrap gap6' },
    mono(j.priority, 'chip', { style: { background: priority(j.priority) } }),
    h('div', { class: 'shrink semibold' }, j.title))
  if (j.who) line.append(h('div', { class: 'small muted' }, j.who))
  for (const tag of j.tags || []) line.append(h('div', { class: 'tag' }, tag))
  const meta = h('div', { class: 'row wrap gap10 muted tiny' })
  if (j.kind === 'recent') meta.append(label(j.badge, j.badge === 'done' ? 'green' : 'amber'))
  if (j.wait_short || j.warning) meta.append(h('div', null, j.wait_short || j.warning))
  if (!j.job?.shares && (j.memory || j.measured_mem))
    meta.append(mono(+(j.cpu || 0).toFixed(1) + (j.cpu === 1 ? ' core ' : ' cores ') + memory(j.memory || 0)))
  if (j.hint) meta.append(mono(j.hint.replace(/^wait /, '')))
  if (j.kind === 'recent' && j.at) meta.append(mono([j.machine, clock(j.at)].filter(Boolean).join(' · ')))
  const stacked = width <= 640
  if (!stacked) line.classList.add('grow', 'shrink')
  const details = h('div', { class: 'details', style: { gap: stacked ? 5 : 3 } })
  for (const [name, value] of jobFields(j)) {
    details.append(h('div', { class: stacked ? 'col gap1' : 'row top gap12' },
      name && h('div', { class: 'field muted' }, name),
      h('div', { class: 'shrink pre' + (stacked ? '' : ' grow') }, value)))
  }
  return h('div', { class: 'job open' },
    h('div', { class: stacked ? 'col gap8' : 'row gap10' }, line, meta), details,
    h('div', { class: 'stripe', style: { background: priority(j.priority) } }))
}

function jobCard(j: any, width: number) {
  const columns = jobColumns(j, width)
  const recent = j.kind === 'recent'
  const line = h('div', { class: 'line', title: jobInfo(j).join('\n') }, label(j.title, 'grow medium'))
  if (columns.owner) line.append(label(j.who || '', 'small muted', { style: { width: columns.owner } }))
  if (recent) line.append(label(j.badge, 'tiny ' + (j.badge === 'done' ? 'green' : 'amber')))
  if (j.kind === 'queue') {
    line.append(label(queueLabel(j), 'fixed tiny muted', { style: { width: reasonWidth(width) } }))
  } else if (j.warning) line.append(label(width >= 560 ? j.warning : '!', 'amber', { style: { 'max-width': 160 } }))
  else if (columns.size) {
    line.append(
      mono(j.memory ? +(j.cpu || 0).toFixed(1) + (j.cpu === 1 ? ' core' : ' cores') : 'shared', 'right muted', { style: { width: 65 } }),
      mono(j.memory ? memory(j.memory) : '', 'right muted', { style: { width: 40 } }))
  }
  if (j.hint) line.append(mono(j.hint.replace(/^wait /, ''), 'fixed right muted', { style: { width: 51 } }))
  return h('div', { class: 'job' }, line, h('div', { class: 'stripe', style: { background: priority(j.priority) } }))
}

function job(j: any, width = p.width) {
  const key = j.kind + '-' + j.id
  const card = p.expanded.has(key) ? expandedJob(j, width) : jobCard(j, width)
  if (!j.id) return card
  return h('div', {
    class: 'click fixed', 'data-id': key,
    onclick: () => {
      if (p.expanded.has(key)) p.expanded.delete(key)
      else p.expanded.add(key)
      render()
    }
  }, card)
}

function hatching(keep: number, width: number) {
  const hatch = h('div', { class: 'hatch', style: { width: keep + '%' }, title: 'Reserved capacity' })
  for (let n = 0; n < Math.ceil(width * keep / 500); n++) hatch.append(h('i'))
  return hatch
}

function allocation(key: 'cpu' | 'memory', total: number, jobs: any[], host: any, width: number) {
  const { widths, keep } = shares(key, total, jobs, host)
  const track = h('div', { class: 'track' })
  widths.forEach((value, i) => {
    if (value > 0) track.append(h('div', {
      class: 'part', style: { width: value + '%', background: priority(jobs[i].priority) }, title: jobs[i].title + ' · ' + jobs[i].detail
    }))
  })
  if (keep > 0) track.append(h('div', { class: 'grow' }), hatching(keep, width))
  const caption = allocationCaption(key, total, jobs, host)
  const text = label(caption, 'muted', { title: caption })
  const row = h('div', { class: 'row gap7 tiny' }, h('div', { class: 'bar-name' }, key === 'memory' ? 'Memory' : 'CPU'), track)
  if (width <= 640) {
    text.classList.add('caption')
    return h('div', { class: 'col gap2' }, row, text)
  }
  row.append(text)
  return row
}

function vramBar(card: any, index: number, count: number, width: number) {
  const total = card.total_mb, held = card.held_mb || 0
  const free = Math.max(0, total - card.used_mb - held)
  const title = card.number ? 'VRAM ' + card.number : count > 1 ? 'VRAM ' + (index + 1) : 'VRAM'
  const caption = memory(card.used_mb) + ' of ' + memory(total) + ' used' + (card.usage_only ? '' : ' · ' + memory(free) + ' available')
  const track = h('div', { class: 'track' },
    h('div', { class: 'vram', style: { width: Math.min(100, 100 * card.used_mb / total) + '%' } }), h('div', { class: 'grow' }))
  if (held) track.append(hatching(100 * held / total, width))
  const row = h('div', {
    class: 'row gap7 small',
    title: [card.name, caption, held && memory(held) + ' kept free or held for loading jobs'].filter(Boolean).join(' · ')
  }, h('div', { class: 'bar-name' }, title), track)
  const text = mono(caption, 'muted')
  if (width <= 640) {
    text.classList.add('caption')
    return h('div', { class: 'col gap2' }, row, text)
  }
  row.append(text)
  return row
}

function spark(stat: any, compact: boolean, detailed = false) {
  const { io, width, height, bar, samples } = sparkSize(stat, compact, detailed)
  if (!samples.length) return h('div', { class: 'flat', style: { width } })
  // Clip: a row wider than its box would grow leftwards over the label.
  const chart = h('div', { class: 'spark', style: { width, height } })
  const piece = (height: number, color: string) => h('div', { style: { height, background: color } })
  if (detailed && io) {
    // Match the web strip: reads and uploads above, writes and downloads below.
    const floor = stat.name === 'DSK' ? 524288 : 10240
    const peak = Math.max(floor, ...samples.flat()) * 1.08
    const size = (n: number) => (n ? Math.max(1, Math.round(10 * n / peak)) : 0)
    for (const [a, b] of samples) {
      const net = stat.name === 'NET'
      chart.append(h('div', { class: 'col fixed', style: { width: bar } },
        h('div', { class: 'half up' }, piece(size(net ? b : a), net ? '#66a8f3' : '#31c9bd')),
        h('div', { class: 'half' }, piece(size(net ? a : b), '#ff743e'))))
    }
    return chart
  }
  const scale = io ? Math.max(1, ...samples.map(([a, b]: number[]) => a + b)) : 100
  const size = (n: number) => Math.max(0, Math.min(height, Math.round(height * n / scale)))
  for (const [a, b] of samples) {
    chart.append(h('div', { class: 'col fixed', style: { width: bar } },
      piece(Math.min(size(b), height - size(a)), detailed ? '#66a8f3' : '#ff743e'),
      piece(size(a), stat.name === 'GPU' ? '#31c9bd' : detailed ? '#ff743e' : '#66a8f3')))
  }
  return chart
}

// Keep the full set of histories above the bars, including devices
// that do not fit in the machine heading. Each row has fixed columns.
function historyStrip(stats: any[], width: number, close: () => void) {
  const columns = Math.max(1, Math.min(stats.length, width <= 640 ? 2 : 5, Math.floor((width - 12) / 151)))
  const strip = h('div', { class: 'strip click', onclick: close })
  for (let i = 0; i < stats.length; i += columns) {
    const row = h('div', { class: 'row top gap10' })
    for (let k = 0; k < columns; k++) {
      const stat = stats[i + k]
      if (!stat) { row.append(h('div', { class: 'grow' })); continue }
      const compact = (width - 20) / columns < 175
      row.append(h('div', { class: 'row grow shrink gap5', title: [stat.name, stat.value, stat.hint].filter(Boolean).join(' · ') },
        h('div', { class: 'letters muted' }, [...stat.name].map(c => h('div', null, c))),
        spark(stat, compact, true),
        h('div', { class: 'col grow shrink' }, mono(stat.value, 'ten semibold'), mono(stat.hint || '', 'ten muted'))))
    }
    strip.append(row)
  }
  return strip
}

function ring(percent: number, size: number, title = '') {
  const c = size / 2, stroke = size > 24 ? 5 : 2, radius = c - stroke / 2, round = 2 * Math.PI * radius
  const circle = (value: number, color: string) => h('circle', {
    cx: c, cy: c, r: radius, fill: 'none', stroke: color, 'stroke-width': stroke,
    'stroke-dasharray': round * Math.min(value, 99.99) / 100 + ' ' + round, transform: 'rotate(-90 ' + c + ' ' + c + ')'
  })
  const svg = h('svg', { width: size, height: size, viewBox: '0 0 ' + size + ' ' + size }, circle(100, 'var(--border)'))
  if (percent > 0) svg.append(circle(percent, percent >= 80 ? 'var(--amber)' : '#66a8f3'))
  return h('div', { class: 'ring', style: { width: size, height: size }, title: title || null }, svg,
    size > 24 && h('div', { class: 'ring-text' }, label(Math.round(percent) + '%', 'semibold small')))
}

function drawer(cards: any[], width: number) {
  const body = h('div', { class: 'drawer' })
  const cols = width <= 640 ? 1 : Math.max(1, Math.floor((width - 16) / 270))
  for (let i = 0; i < cards.length; i += cols) {
    const row = h('div', { class: 'row top gap10' })
    for (const card of cards.slice(i, i + cols)) {
      const cell = h('div', { class: 'cell' },
        h('div', { class: 'row gap7' }, label(card.title.toUpperCase(), 'ten semibold'),
          label(card.hint || '', 'grow right muted', { title: card.hint || null })))
      if (card.cores?.length) cell.append(h('div', { class: 'row wrap gap4' },
        card.cores.map((v: number, k: number) => ring(v, 16, 'Core ' + k + ' · ' + Math.round(v) + '%'))))
      if (card.rings?.length) cell.append(h('div', { class: 'row top wrap around gap5' }, card.rings.map((r: any) =>
        h('div', { class: 'col center gap3' }, ring(r.used, 56), label(r.name, 'tiny'), label(r.hint || '', 'ten muted')))))
      for (const line of card.lines || []) cell.append(h('div', null, line))
      row.append(cell)
    }
    body.append(row)
  }
  return body
}

function lane(machine: any, jobs: any[], width: number) {
  const block = h('div', { class: 'lane', 'data-id': 'lane-' + machine.title })
  const host = machine.host
  const open = p.drawers.has(machine.title)
  const draining = machine.badge === 'draining'
  const dot = draining || host?.paused ? 'var(--paused)' : machine.highlight ? 'var(--green)' : host?.readiness?.length ? 'var(--amber)' : 'var(--muted)'
  const header = h('div', { class: 'row gap6 head' })
  const title = h('div', {
    class: 'row grow shrink gap6 click', 'data-id': 'stats-' + machine.title,
    title: [machine.title, host?.os, host?.coordinator && 'Coordinator', host?.overflow && 'Overflow worker', open ? 'Hide details' : 'Show details'].filter(Boolean).join(' · '),
    onclick: () => {
      if (open) p.drawers.delete(machine.title)
      else p.drawers.add(machine.title)
      render()
    }
  }, h('div', { class: 'dot8', style: { background: dot } }), label(machine.title, 'grow semibold name'))
  if (open && host?.online) {
    title.append(label([host.os, host.coordinator && 'Coordinator', draining && 'draining'].filter(Boolean).join(' · '), 'small muted'))
  } else if (!open && machine.highlight && machine.stats?.length) {
    const room = statSpace(width, machine.title)
    const stats = summaryStats(machine.stats, room)
    const compact = room < 306 && (room < 204 || stats.length > 2)
    const readings = h('div', { class: 'row fixed gap12' })
    for (const stat of stats) {
      const value = stat.value.split(' · ')[0]
      readings.append(h('div', { class: 'row fixed gap4', title: [stat.name, stat.value, stat.hint].filter(Boolean).join(' · ') },
        mono(stat.name, 'fixed muted'),
        room >= 86 && spark(stat, compact),
        mono(value, 'fixed', { style: { width: stat.name === 'NET' ? 84 : stat.name === 'DSK' ? 74 : 28 } })))
    }
    title.append(readings)
  } else {
    title.append(label(machine.highlight ? (jobs.length ? 'Running' : 'Idle') : machine.badge, 'small ' + (host?.readiness?.length ? 'amber' : 'muted')))
  }
  header.append(title)
  if (host?.can_wake) header.append(button('wake-' + machine.title, 'Wake', () => machineAction(machine, 'Wake', ['wake', machine.title]), open ? '' : 'on-hover'))
  if (host) header.append(button('settings-' + machine.title, '•••', () => { openMenu(machine); render() }, 'muted', { title: 'Machine settings' }))
  block.append(header)
  if (p.menu === machine.title && host) block.append(settings(machine))
  if (host?.upgrade) block.append(label(host.upgrade, 'muted small'))
  for (const item of machineNotes(host, open)) block.append(h('div', { class: 'amber small' }, item))
  if (open && host) {
    const info = [host.os, host.coordinator && 'Coordinator', machine.at && 'Asleep since ' + clock(machine.at, 5),
      host.auto_sleep && 'Auto-sleep', host.interactive && 'Interactive'].filter(Boolean)
    if (!host.online && info.length) block.append(h('div', { class: 'muted small' }, info.join(' · ')))
    if (host.online) {
      if (machine.stats?.length) block.append(historyStrip(machine.stats, width, () => { p.drawers.delete(machine.title); render() }))
      if (machine.cores) block.append(allocation('cpu', machine.cores, jobs, host, width))
      if (machine.total_mb) block.append(allocation('memory', machine.total_mb, jobs, host, width))
      const cards = (host.vram || []).filter((v: any) => !v.reserved)
      for (const [i, v] of cards.entries()) block.append(vramBar(v, i, cards.length, width))
      if (host.metrics?.length) {
        const show = p.hardware.has(machine.title)
        block.append(h('div', { class: 'row' }, button('hardware-' + machine.title, (show ? '▾ ' : '▸ ') + 'Hardware details', () => {
          if (show) p.hardware.delete(machine.title)
          else p.hardware.add(machine.title)
          render()
        }, 'muted')))
        if (show) block.append(drawer(host.metrics, width))
      }
    }
  }
  for (const j of jobs) block.append(job(j, width))
  for (const text of host?.pressure || []) block.append(h('div', { class: 'amber' }, text))
  return block
}

function toggleLog() {
  p.logTouched = true
  p.logOpen = !p.logOpen
  if (p.logOpen && p.search === null) p.search = ''
}

function eventLog() {
  const matches = filterLog(p.data.log || [], p.filter, p.search || '')
  const box = h('div', { class: 'log' })
  const summary = logSummary(p.data.log || [], matches, p.filter)
  box.append(h('div', { class: 'row gap6 click', 'data-id': 'log', onclick: () => { toggleLog(); render() } },
    label((p.logOpen ? '▾ ' : '▸ ') + 'Event log', 'semibold'), label(summary, 'grow right tiny muted', { title: summary })))
  if (!p.logOpen) return box
  const wide = p.width > 640
  box.append(h('div', { class: (wide ? 'row between' : 'col') + ' gap6' },
    input('search', p.search || '', 'Filter by job, project, machine, agent…', value => { p.search = value; render() }, 'search' + (wide ? ' wide' : '')),
    h('div', { class: 'row wrap gap4' }, ['All', 'Done', 'Failed', 'Cancelled'].map(name =>
      button('filter-' + name, name, () => { p.filter = name.toLowerCase(); render() },
        'outline tiny' + (p.filter === name.toLowerCase() ? ' raised amber' : ''))))))
  if (!matches.length) box.append(label('No matching jobs', 'muted'))
  for (const j of matches) {
    if (j.kind === 'event') {
      const card = h('div', { class: 'col gap3 event' }, label(j.title + ' · ' + clock(j.at), 'amber'), h('div', null, j.detail))
      if (p.data.panel_actions) card.append(h('div', { class: 'row gap6' },
        j.retryable && button('retry-' + j.id, 'Retry now', () => eventAction(j, 'retry')),
        button('dismiss-' + j.id, 'Dismiss', () => eventAction(j, 'dismiss'))))
      box.append(card)
    } else box.append(job(j, p.width - (p.width > 980 ? 56 : p.width < 300 ? 20 : 32) - 22))
  }
  return box
}

function fleet(content: HTMLElement) {
  const rows = p.data.rows
  const hosts = rows.filter((r: any) => r.kind === 'machine')
  const running = rows.filter((r: any) => r.kind === 'job')
  const queue = rows.filter((r: any) => r.kind === 'queue')
  content.append(h('div', { class: 'row wrap between gap4 small fixed' },
    label(running.length + ' running · ' + queue.length + ' queued', 'semibold'), label(p.data.wait || '', 'muted')))
  if (p.data.draining) content.append(h('div', { class: 'amber' }, 'Draining · no new jobs start'))
  if (p.data.pending_pairs) {
    const pairs = h('div', { class: 'card gap5' }, label(p.data.pending_pairs + ' waiting to join', 'amber'))
    if (!p.data.admin) pairs.append(h('div', null, 'This machine isn\'t trusted. Review on another.'))
    else if (p.code === null) pairs.append(h('div', { class: 'row' }, button('review-pair', 'Review request', () => { p.code = ''; render() })))
    else {
      const decide = (action: string) => {
        const code = (p.code || '').trim().toUpperCase()
        if (!pairCode.test(code)) { p.invalidCode = true; render(); return }
        p.invalidCode = false
        p.code = null
        confirmFleet(action === 'approve' ? 'Allow the machine with this code to join?' : 'Deny this request?', [action, code])
      }
      pairs.append(h('div', { class: 'small' }, 'Enter the code from the machine you want to join.'),
        input('code', p.code, 'Code on the joining machine', value => { p.code = value }, 'code'),
        p.invalidCode && h('div', null, 'Use the six characters shown by the installer.'),
        h('div', { class: 'row gap6' }, button('deny', 'Deny', () => decide('deny')), button('approve', 'Approve', () => decide('approve'))))
    }
    content.append(pairs)
  }
  const needs = hosts.flatMap((m: any) => (m.host?.needs || []).map((item: string) => m.title + ' · ' + item)).concat(p.data.other_fleets || [])
  if (needs.length) content.append(h('div', { class: 'card gap4' }, label('Needs you', 'amber semibold'),
    needs.map((item: string) => h('div', { class: 'small' }, item))))
  if (p.data.git_fix) content.append(h('div', { class: 'amber' }, p.data.git_fix))
  if (!p.hideIntro && !p.data.started && (hosts.length === 1 || !(queue.length || running.length || p.data.log?.length)) && hosts.length) {
    content.append(h('div', { class: 'card gap5' },
      h('div', { class: 'row' }, label('Your fleet is running on ' + (hosts.find((m: any) => m.host?.coordinator) || hosts[0]).title, 'grow'),
        button('hide', 'Hide', () => { p.hideIntro = true; render() })),
      h('div', null, '1  Run a first job: takt run -- echo hello'),
      h('div', null, p.data.taught ? '2  Start a new agent session.' : '2  Teach your agents Takt: takt skill install'),
      hosts.length === 1 && h('div', null, '+  If you have another computer, add it: takt join <host>')))
  }
  const wide = p.width > 980
  const queueWidth = 320
  const width = p.width - (wide ? 56 + queueWidth + 28 : p.width < 300 ? 20 : 32)
  const lanes = h('div', { class: 'col shrink' })
  for (const m of hosts) lanes.append(lane(m, running.filter((j: any) => j.machine === m.title), width))
  for (const j of running) if (!hosts.some((m: any) => m.title === j.machine)) lanes.append(job(j, width))
  // Keep a slot for the first job so neither the lanes nor the log jumps.
  const rowWidth = wide ? queueWidth - 15 : width
  const waiting = h('div', { class: 'col gap4 queue' },
    h('div', { class: 'row gap10 muted small queue-head' },
      label('QUEUE  ' + queue.length, 'grow semibold pre'),
      label(queue.length ? 'Waiting for' : '', 'tiny', { style: { width: reasonWidth(rowWidth) } }),
      label(queue.length ? 'Waited' : '', 'tiny right', { style: { width: 51 } })))
  if (!queue.length) waiting.append(h('div', { class: 'row muted small empty' }, 'No jobs waiting'))
  for (const j of queue) waiting.append(job(j, rowWidth))
  if (wide) {
    lanes.classList.add('grow')
    waiting.classList.add('beside')
    content.append(h('div', { class: 'row top fixed', style: { gap: 28 } }, lanes, waiting))
  } else {
    lanes.classList.add('fixed')
    waiting.classList.add('fixed')
    content.append(lanes, waiting)
  }
  content.append(eventLog())
}

function rail(on: boolean) {
  return h('span', { class: 'rail' + (on ? ' on' : '') }, h('i'))
}

function meter(m: any, color: string, slim: boolean) {
  const pct = Math.max(0, Math.min(100, m.used))
  const tone = pct >= 90 ? 'var(--amber)' : color
  return h('div', { class: 'meter', title: [m.name + ' · ' + pct.toFixed(1) + '% used', m.tooltip].filter(Boolean).join(' · ') },
    label(m.name, '', { style: { width: slim ? 48 : 65 } }),
    h('div', { class: 'meter-track' }, h('div', { class: 'meter-fill', style: { width: pct + '%', background: tone } }),
      (m.markers || []).map((mark: any) => h('div', { class: 'marker', style: { left: Math.min(98, Math.max(0, mark.used)) + '%' } }))),
    h('div', { class: 'pct', style: { color: pct >= 90 ? tone : 'var(--fg)' } }, Math.round(pct) + '%'),
    label(m.hint || '', 'right', { style: { width: slim ? 46 : 62 } }))
}

function providerGlyph(id: string, color: string) {
  const { file, colored } = providerIcon(id)
  const url = '../images/providers/' + file
  if (colored) return h('img', { class: 'glyph', src: url, alt: '' })
  const mask = 'url("' + url + '") center / contain no-repeat'
  return h('span', { class: 'glyph', style: { 'background-color': color, mask, '-webkit-mask': mask } })
}

function row(r: any, i: number, slim: boolean) {
  const provider = providers.includes(r.provider)
  const color = provider ? tint(r.provider) : 'var(--accent)'
  const editable = !p.data.demo && !p.busy && !p.pending
  const item = h('div', { class: 'account' })
  const top = h('div', { class: 'row gap8' })
  if (provider) {
    // Any profile can be removed: the host switches away from a selected
    // one, and signs the agent out when it is the last.
    const avatar = h('div', { class: 'avatar' + (editable ? ' editable' : ''), 'data-id': 'avatar-' + r.provider + '/' + r.account },
      // Herdr's own provider icons, shipped with the plugin since Orca gives a
      // frame none: Codex in its colors, the rest as a shape in the tint.
      providerGlyph(r.provider, color),
      editable && h('span', { class: 'x' }, '×'))
    if (editable) {
      avatar.title = 'Remove account…'
      avatar.addEventListener('click', () => manage('remove', r))
    }
    top.append(avatar)
  }
  // Auto switch belongs to the provider. Keep selection and manual
  // actions beside the profile, even when the first row is inactive.
  const heading = h('div', { class: 'row gap6' }, label(r.title, 'grow semibold title'))
  if (editable && typeof r.auto === 'boolean') {
    heading.append(h('button', {
      type: 'button', class: 'switch', role: 'switch', 'aria-checked': String(r.auto), 'aria-label': 'Auto switch ' + r.title,
      'data-id': 'auto-' + r.provider, title: 'Switch accounts when ' + r.title + ' reaches its usage limit', onclick: () => ask(r, true)
    }, 'Auto switch', rail(r.auto)))
  }
  const profile = h('div', { class: 'row gap5 profile' })
  if (r.highlight) profile.append(h('div', { class: 'check', 'aria-label': 'Selected account', title: 'Selected account' }, '✓'))
  const naming = provider && !p.pending && p.rename?.key === r.provider + '/' + r.account
  if (naming) {
    const edit = p.rename
    profile.append(h('input', {
      class: 'input name grow', 'data-key': 'rename', value: edit.value, placeholder: edit.name, spellcheck: 'false', autocomplete: 'off',
      oninput: (e: Event) => { edit.value = (e.target as HTMLInputElement).value },
      onkeydown: (e: KeyboardEvent) => {
        if (e.key === 'Enter') finishRename(edit)
        else if (e.key === 'Escape' && p.rename === edit) { p.rename = null; render() }
      },
      onblur: () => { if (p.rename === edit && !drawing) { p.rename = null; render() } }
    }))
  } else if (editable && provider && typeof r.name === 'string') {
    profile.append(label(r.subtitle || r.account, 'grow small renamable ' + (r.highlight ? '' : 'muted'),
      { title: 'Rename', 'data-id': 'name-' + r.provider + '/' + r.account, onclick: () => startRename(r) }))
  } else profile.append(label(r.subtitle || r.account, 'grow small ' + (r.highlight ? '' : 'muted')))
  if (editable && r.reauth) profile.append(button('reauth-' + i, 'Sign in again', () => manage('login', r), 'short raised'))
  else if (editable && r.switch) profile.append(button('switch-' + i, 'Switch', () => ask(r, false), 'short raised'))
  if (editable && !r.reauth) profile.append(button('start-' + i, icon(icons.shell), () => manage('start', r), 'short muted',
    { title: 'Start ' + r.title + ' with this account', 'aria-label': 'Start ' + r.title + ' with ' + r.account }))
  top.append(h('div', { class: 'col grow shrink' }, heading, profile))
  item.append(top)
  if (typeof r.credits === 'number') item.append(label(thousands(r.credits) + ' credits left', 'small'))
  for (const m of r.meters ?? []) item.append(meter(m, color, slim))
  if (r.detail) item.append(label(r.detail, 'small muted', { title: r.hint || r.detail }))
  if (r.warning) item.append(h('div', { class: 'small amber' }, r.warning))
  return item
}

function permissions(content: HTMLElement) {
  content.append(h('div', { class: 'semibold perm-title' }, 'Skip permissions'),
    h('div', { class: 'small muted' }, 'Applies to new sessions on this computer. Agents can run commands and edit files without asking.'))
  for (const perm of p.data.permissions) {
    content.append(h('div', { class: 'row perm' }, label(perm.name, 'grow'),
      perm.supported
        ? h('button', {
          type: 'button', class: 'switch', role: 'switch', 'aria-checked': String(perm.skip), 'aria-label': 'Skip permissions for ' + perm.name,
          'data-id': 'skip-' + perm.id, onclick: () => askPermission(perm)
        }, rail(perm.skip))
        : label('Agent defaults', 'small muted')))
  }
}

const root = h('div', { class: 'takt' })
// Screen readers announce a wake from here: render() replaces everything in root.
const announcer = h('div', { class: 'sr-only', role: 'status' })
let drawn = ''

function render() {
  const slim = p.width < 300, wideHeader = p.width > 980
  const [dot, status] = liveState(p)
  const pad = slim ? 8 : wideHeader ? 26 : 14
  const content = h('div', { class: 'content', 'data-id': 'list-' + p.view, style: { padding: '0 ' + (slim ? 10 : wideHeader ? 28 : 16) + 'px' } })
  if (p.pending) content.append(confirmation())
  const wake = waking() && 'Waking ' + waking() + '…'
  const message = p.problem ?? wake ?? p.data?.empty ?? null
  const hasSettings = p.view === 'accounts' && !p.data?.demo && !!p.data?.permissions?.length
  // The account actions sit in one toolbar under the tabs: the instructions
  // every agent reads on the left, then add, permissions and cleanup. The
  // bar at the bottom only reports.
  const real = p.view === 'accounts' && !!p.data && !p.data.demo && !p.pending
  const tool = (id: string, name: string, tip: string, click: () => void, cls = 'muted') =>
    button(id, icon(icons[name]), click, 'square ' + cls, { title: tip, 'aria-label': tip })
  const tools = h('div', { class: 'row gap4 tools', style: { padding: '9px ' + pad + 'px 0' } })
  if (real && !p.showPermissions)
    tools.append(button('instructions', 'Edit AGENTS.md', () => manage('instructions'), 'raised', { title: 'The instructions every agent reads on this computer' }))
  tools.append(h('div', { class: 'grow' }))
  if (real && !p.showPermissions && !p.busy) {
    tools.append(p.width >= 470
      ? button('add-account', [icon(icons.add), 'Add account'], () => manage('add'), 'raised with-icon')
      : tool('add-account', 'add', 'Add account', () => manage('add'), 'raised'))
  }
  if (real && hasSettings) tools.append(p.showPermissions
    ? button('permissions', 'Done', () => { p.showPermissions = false; render() }, 'raised')
    : tool('permissions', 'settings', 'Permissions', () => { p.showPermissions = true; render() }))
  if (real && !p.showPermissions && !p.busy)
    tools.append(tool('scratch', 'clean', 'Clean scratch: review expired folders before cleanup', () => reviewScratch()))
  if (!p.pending && hasSettings && p.showPermissions) permissions(content)
  if (!p.pending && !(hasSettings && p.showPermissions)) {
    // A read that fails during a wake doesn't hide what Fleet waits for.
    for (const text of [p.problem && wake, message])
      if (text) content.append(h('div', { class: 'message ' + (text === p.problem ? 'amber' : 'muted') }, text))
  }
  // Fleet without workers still has join requests, the queue and the event log.
  if (!p.pending && !(hasSettings && p.showPermissions) && p.data) {
    if (p.view === 'fleet' && p.data.rows.every((r: any) => r.kind)) fleet(content)
    else p.data.rows.forEach((r: any, i: number) => content.append(row(r, i, slim)))
  }
  const next = h('div', { class: 'takt' },
    h('div', { class: 'tabs', style: { padding: (wideHeader ? 16 : 8) + 'px ' + pad + 'px' } },
      h('img', { class: 'mark', src: '../images/mark-' + (dark() ? 'dark' : 'light') + '.svg', alt: 'Takt', title: 'Takt' }),
      views.map(view => button(view, view[0].toUpperCase() + view.slice(1), () => {
        if (view === p.view) return
        reset(view)
        fetchData()
        render()
      }, 'tab' + (p.view === view ? ' raised semibold' : ' muted'))),
      h('div', { class: 'live', style: { background: 'var(--' + dot + ')' }, title: status })),
    real && tools,
    h('div', { class: 'body' }, content),
    p.view === 'accounts' && h('div', { class: 'foot' },
      label(p.notice || p.data?.summary || (p.busy ? 'Loading…' : ''), 'grow muted'),
      !!p.data?.demo && h('div', { class: 'amber' }, 'Demo')))
  // A refresh that changes nothing leaves the page alone, with its hover, focus and scroll.
  const html = next.innerHTML
  if (html === drawn) return
  drawn = html
  const active = document.activeElement as HTMLInputElement | null
  const key = active?.getAttribute?.('data-key'), start = active?.selectionStart, end = active?.selectionEnd
  const scroll = root.querySelector('.content')?.scrollTop || 0
  drawing = true
  root.replaceChildren(...next.childNodes)
  drawing = false
  const list = root.querySelector('.content')
  if (list) list.scrollTop = scroll
  if (key) {
    const again = root.querySelector('[data-key="' + key + '"]') as HTMLInputElement | null
    if (again) {
      again.focus()
      if (typeof start === 'number' && typeof end === 'number') again.setSelectionRange(start, end)
    }
  }
}

document.body.append(root, announcer)
new ResizeObserver(entries => {
  const width = Math.round(entries[0].contentRect.width)
  if (width && width !== p.width) {
    p.width = width
    render()
  }
}).observe(root)
new MutationObserver(() => { drawn = ''; render() }).observe(document.documentElement, { attributes: true, attributeFilter: ['class'] })
p.width = Math.round(root.getBoundingClientRect().width) || p.width
render()
fetchData()
setInterval(() => {
  if (Date.now() >= p.due && !p.busy && !p.pending) fetchData()
}, 1000)
