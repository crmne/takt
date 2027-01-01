// The changes the panel can request, as typed values. The daemon turns a
// value into `takt` arguments here and nowhere else, so a client can never
// send its own command line. Keep this module free of imports: the tests run
// it directly with Node.

export type Action =
  | { kind: "use"; provider: string; account: string }
  | { kind: "rename"; provider: string; account: string; name: string }
  | { kind: "auto"; provider: string; on: boolean }
  | { kind: "permissions"; agent: string; skip: boolean }
  | { kind: "set"; machine: string; setting: string; value: string }
  | { kind: "check" | "sleep"; machine: string }
  // `running` asks for the result of a wake the server already runs.
  | { kind: "wake"; machine: string; running?: string }
  | { kind: "move"; machine: string; direction: "up" | "down" }
  | { kind: "event"; id: string; action: "retry" | "dismiss" }
  | { kind: "join"; code: string; approve: boolean }
  | { kind: "gc"; preview: boolean };

// `removed` counts cleaned folders. A wake that still runs answers with its ID,
// one that ended with whether it failed.
export interface ActionResult {
  removed?: number;
  running?: string;
  failed?: boolean;
}

// Scratch folders a cleanup removed, or cleared around unsaved work that stays.
export const cleaned = (folders: { removed?: boolean; cleared?: string[] }[]) =>
  folders.filter(f => f.removed === true || !!f.cleared?.length).length;

// takt wake returns once the worker is back: an overflow worker's own wake
// command may take 2 minutes, then the coordinator waits up to 3 more.
export const wakeTimeout = 330000;

const agent = /^[a-z][a-z0-9-]{0,31}$/;
const account = /^[a-zA-Z0-9][a-zA-Z0-9_-]{0,47}$/;
// A name a person gives an account: what takt accounts rename takes.
const name = /^[\p{L}\p{N} ._+()/-]{1,48}$/u;
const machine = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$/;
const event = /^[1-9][0-9]{0,15}$/;
const code = /^[A-Z2-9]{3}-?[A-Z2-9]{3}$/;
// The client checks names with the same rules before it asks.
export const patterns = { agent, account, name, machine, event, code };

// `takt machine set` switches and the units its amounts take.
const switches = ["jobs", "auto-sleep", "interactive", "windows", "macos", "linux-vm", "trusted"];
export const amounts: Record<string, string> = { "interactive-cores": "", "interactive-mem": "M", "auto-sleep-after": "m" };

function check(ok: boolean): void {
  if (!ok) throw new Error("Takt can't run this change.");
}

// A regex coerces its input to a string, so test only real strings.
function matches(pattern: RegExp, value: unknown): value is string {
  return typeof value === "string" && pattern.test(value);
}

function settingValue(setting: unknown, value: unknown): boolean {
  if (typeof setting !== "string" || typeof value !== "string") return false;
  if (switches.includes(setting)) return value === "on" || value === "off";
  if (!Object.hasOwn(amounts, setting)) return false;
  return value === "default" || new RegExp("^[0-9]{1,7}" + amounts[setting] + "$").test(value);
}

export function actionArgs(a: Action): string[] {
  check(typeof a === "object" && a !== null);
  switch (a.kind) {
    case "use":
      check(matches(agent, a.provider) && matches(account, a.account) && a.account !== "next");
      return ["accounts", "use", a.provider, a.account];
    case "rename":
      check(matches(agent, a.provider) && matches(account, a.account) && matches(name, a.name));
      return ["accounts", "rename", a.provider, a.account, a.name];
    case "auto":
      check(matches(agent, a.provider) && typeof a.on === "boolean");
      return ["accounts", "auto", a.provider, a.on ? "on" : "off"];
    case "permissions":
      check(matches(agent, a.agent) && typeof a.skip === "boolean");
      return ["accounts", "skip-permissions", a.agent, a.skip ? "on" : "off"];
    case "set":
      check(matches(machine, a.machine) && settingValue(a.setting, a.value));
      return ["machine", "set", a.machine, "--" + a.setting, a.value];
    case "check":
      check(matches(machine, a.machine));
      return ["machine", "check", a.machine];
    case "sleep":
      check(matches(machine, a.machine));
      return ["sleep", a.machine];
    case "wake":
      check(matches(machine, a.machine) && (a.running === undefined || typeof a.running === "string"));
      return ["wake", a.machine];
    case "move":
      check(matches(machine, a.machine) && (a.direction === "up" || a.direction === "down"));
      return ["panel", a.direction, a.machine];
    case "event":
      check(matches(event, a.id) && (a.action === "retry" || a.action === "dismiss"));
      return ["panel", a.action, a.id];
    case "join":
      check(matches(code, a.code) && typeof a.approve === "boolean");
      return [a.approve ? "approve" : "deny", a.code];
    case "gc":
      check(typeof a.preview === "boolean");
      return a.preview ? ["gc", "--dry-run", "--json"] : ["gc", "--json"];
  }
  check(false);
  return [];
}

// The command a confirmation shows, exactly as the daemon runs it.
export function commandText(a: Action): string {
  return "takt " + actionArgs(a).join(" ");
}

export function validAction(value: unknown): value is Action {
  try {
    actionArgs(value as Action);
    return true;
  } catch {
    return false;
  }
}
