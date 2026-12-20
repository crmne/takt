import type { RpcInput, RpcOutput } from "@getpaseo/plugin";
import { execCommand } from "@getpaseo/plugin/server";
import { actionArgs, cleaned } from "../shared/actions";
import { actionRpc, panelRpc } from "../shared/rpc";
import { isSnapshot } from "../shared/snapshot";
import { wake } from "./wake";

// Run Takt with separate arguments, never through a shell, and keep its raw
// output and errors on the daemon host. Every command gets the Herdr mod's
// 30 seconds, except a wake.
async function takt(args: string[], problem: string, timeout = 30000, env = process.env): Promise<string> {
  try {
    const { stdout } = await execCommand("takt", args, { timeout, env, maxBuffer: 16 << 20 });
    return stdout;
  } catch {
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

// Tells Takt that its Paseo plugin asks, so an updated Takt also updates the
// installed plugin.
const plugin = { TAKT_PASEO_PLUGIN: "1" };

export async function panel({ view, demo }: RpcInput<typeof panelRpc>): Promise<RpcOutput<typeof panelRpc>> {
  const problem = "Can’t load " + view + ". Check the connection and run takt panel --json " + view + " on this host.";
  const args = demo ? ["panel", "--demo", "--json", view] : ["panel", "--json", view];
  const data = parse(await takt(args, problem, undefined, { ...process.env, ...plugin }));
  if (!isSnapshot(data) || data.view !== view) throw new Error(problem);
  return data;
}

export async function action(a: RpcInput<typeof actionRpc>): Promise<RpcOutput<typeof actionRpc>> {
  const args = actionArgs(a);
  const problem = a.kind === "gc" ? "Check takt gc --dry-run on this host."
    : args[0] === "accounts" ? "Check takt accounts on this host before trying again."
    : "Check takt status on this host before trying again.";
  if (a.kind === "wake") return wake(a.machine, a.running, timeout => takt(args, problem, timeout));
  const stdout = await takt(args, problem);
  if (a.kind !== "gc") return {};
  const report = parse(stdout) as { dry_run?: boolean; folders?: { removed?: boolean; cleared?: string[] }[] } | null;
  if (report?.dry_run !== a.preview || !Array.isArray(report.folders)) throw new Error(problem);
  return { removed: cleaned(report.folders) };
}
