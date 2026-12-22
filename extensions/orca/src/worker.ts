// Runs Takt for the panel. Orca's frames have no process access, so the page
// asks this worker, which runs only the commands the Herdr panel runs.
import { execFile } from 'node:child_process'
import { randomUUID } from 'node:crypto'
import { homedir } from 'node:os'
import { join } from 'node:path'
import type { OrcaWorkerApi } from 'orca/worker'
import { allowed, allowedTab, timeout } from './logic.ts'

// A desktop app can start with a shorter PATH than a terminal has.
const programs = ['takt', '/usr/bin/takt', '/usr/local/bin/takt', '/opt/homebrew/bin/takt', join(homedir(), '.local/bin/takt')]

type Result = { code: number; stdout: string }

function runOne(program: string, args: string[]): Promise<Result | null> {
  return new Promise(resolve => {
    execFile(program, args, { timeout: timeout(args), maxBuffer: 16 * 1024 * 1024, killSignal: 'SIGKILL', encoding: 'utf8' }, (error, stdout) => {
      if (error && (error as NodeJS.ErrnoException).code === 'ENOENT') return resolve(null)
      const code = error ? (typeof error.code === 'number' ? error.code : 1) : 0
      resolve({ code, stdout })
    })
  })
}

export async function takt(args: string[], run = runOne): Promise<Result> {
  for (const program of programs) {
    const result = await run(program, args)
    if (result) return result
  }
  return { code: 127, stdout: '' }
}

// Orca ends a panel's request after two minutes at the latest, and a wake can
// take longer. It runs on here, and the page asks for it by id until it ends.
const running = new Map<string, string>()
const results = new Map<string, Promise<Result>>()
export const turn = 25_000

export async function wake(args: string[], id?: string, run = takt): Promise<Result | { running: string }> {
  // A machine that is already waking, for another panel say, isn't woken again.
  const current = id ?? running.get(args[1]) ?? startWake(args, run)
  let timer: ReturnType<typeof setTimeout> | undefined
  const later = new Promise<{ running: string }>(resolve => { timer = setTimeout(resolve, turn, { running: current }) })
  // A worker Orca restarted no longer knows the wake.
  const result = await Promise.race([results.get(current) ?? { code: 1, stdout: '' }, later])
  clearTimeout(timer)
  return result
}

function startWake(args: string[], run: typeof takt): string {
  const id = randomUUID(), result = run(args)
  running.set(args[1], id)
  results.set(id, result)
  result.then(() => {
    running.delete(args[1])
    // Every page that was between two requests has asked again by then.
    setTimeout(() => results.delete(id), 60_000).unref()
  })
  return id
}

function refuse(): never {
  throw Object.assign(new Error('Not a command the Takt panel runs.'), { code: 'invalid_params' })
}

export default function activate(orca: OrcaWorkerApi): void {
  orca.panels.handle('takt', async (input: any) => {
    if (!allowed(input?.args)) refuse()
    return input.args[0] === 'wake' ? wake(input.args, input.running) : takt(input.args)
  })
  // Account sign-in, removal and editing are interactive: they open in a
  // terminal of the focused workspace, as the Herdr panel opens a tab.
  orca.panels.handle('tab', async (input: any) => {
    if (!allowedTab(input?.argv) || typeof input.name !== 'string' || input.name.length > 80) refuse()
    const context: any = await orca.host.call('workspace.readContext', {})
    if (!context?.workspaceId) return { opened: false }
    // Every argument passed allowedTab, so none needs quoting.
    const { terminalId }: any = await orca.host.call('terminal.create', {
      workspaceId: context.workspaceId,
      title: input.name,
      command: input.argv.join(' ')
    })
    if (orca.host.has('terminal.focus')) await orca.host.call('terminal.focus', { terminalId }).catch(() => {})
    return { opened: true }
  })
}
