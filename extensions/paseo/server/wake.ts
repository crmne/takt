// A wake can take 330 seconds, but the daemon gives a plugin 30 to answer and
// a client waits 60. So a wake runs on here, and the panel asks for it by ID
// until it ends. The tests run this module with Node.
import { wakeTimeout, type ActionResult } from "../shared/actions.ts";

const running = new Map<string, string>();
const results = new Map<string, Promise<boolean>>();
export const turn = 25_000;
// A phone may sleep through the end of a wake and ask much later.
export const keep = 600_000;

export async function wake(machine: string, id: string | undefined, run: (timeout: number) => Promise<unknown>): Promise<ActionResult> {
  // A machine that is already waking, for another panel say, isn't woken again.
  const current = id ?? running.get(machine) ?? startWake(machine, run);
  let timer: ReturnType<typeof setTimeout> | undefined;
  const later = new Promise<ActionResult>(resolve => { timer = setTimeout(resolve, turn, { running: current }); });
  // A plugin that was reloaded no longer knows the wake.
  const ended = (results.get(machine + current) ?? Promise.resolve(false)).then(ok => ({ failed: !ok }));
  const result = await Promise.race([ended, later]);
  clearTimeout(timer);
  return result;
}

function startWake(machine: string, run: (timeout: number) => Promise<unknown>): string {
  const id = crypto.randomUUID();
  running.set(machine, id);
  const result = run(wakeTimeout).then(() => true, () => false);
  results.set(machine + id, result);
  void result.then(() => {
    running.delete(machine);
    setTimeout(() => results.delete(machine + id), keep).unref();
  });
  return id;
}
