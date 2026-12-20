import type { RpcInput, RpcOutput } from "@getpaseo/plugin";
import { execCommand } from "@getpaseo/plugin/server";
import { actionArgs } from "../shared/actions";
import { actionRpc, panelRpc } from "../shared/rpc";
import { isSnapshot } from "../shared/snapshot";

// Run Takt with separate arguments, never through a shell, and keep its raw
// output and errors on the daemon host.
async function takt(args: string[], problem: string, timeout = 30000): Promise<string> {
  try {
    const { stdout } = await execCommand("takt", args, { timeout, maxBuffer: 16 << 20 });
    return stdout;
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") {
      throw new Error("Takt isn't on the Paseo daemon's PATH. Add Takt's folder to the PATH the daemon starts with.");
    }
    throw new Error(problem);
  }
}

function parse(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    return null;
  }
}

export async function panel({ view, demo }: RpcInput<typeof panelRpc>): Promise<RpcOutput<typeof panelRpc>> {
  const problem = "Can't load " + view + ". Run takt panel --json " + view + " on this host.";
  const args = demo ? ["panel", "--demo", "--json", view] : ["panel", "--json", view];
  const data = parse(await takt(args, problem));
  if (!isSnapshot(data) || data.view !== view) throw new Error(problem);
  return data;
}

export async function action(a: RpcInput<typeof actionRpc>): Promise<RpcOutput<typeof actionRpc>> {
  const args = actionArgs(a);
  const problem = a.kind === "gc" ? "Check takt gc --dry-run on this host."
    : args[0] === "accounts" ? "Check takt accounts on this host before trying again."
    : "Check takt status on this host before trying again.";
  if (a.kind === "wake") return wake(args, problem);
  const stdout = await takt(args, problem);
  if (a.kind !== "gc") return {};
  const report = parse(stdout) as { dry_run?: boolean; folders?: { removed?: boolean }[] } | null;
  if (report?.dry_run !== a.preview || !Array.isArray(report.folders)) throw new Error(problem);
  return { removed: report.folders.filter((f) => f.removed === true).length };
}

// `takt wake` waits up to the coordinator's WakeTimeout (three minutes) for
// the machine to dial back in, longer than a Paseo client waits for an
// answer. Give it more than that, and answer once it has run for a while:
// Fleet shows the machine when it is back.
const wakeTimeout = 4 * 60000;
const wakeAnswer = 20000;

async function wake(args: string[], problem: string): Promise<RpcOutput<typeof actionRpc>> {
  const run = takt(args, problem, wakeTimeout);
  const later = new Promise<"later">(resolve => setTimeout(resolve, wakeAnswer, "later"));
  if (await Promise.race([run, later]) !== "later") return {};
  run.catch(() => {});
  return { waking: true };
}
