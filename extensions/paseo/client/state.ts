// The Herdr mod's Takt view (extensions/herdr/desktop/mods/takt/main.js)
// without its drawing, ported method by method under the same names. The mod
// runs `takt` through Herdr's exec on the space's machine; here the daemon
// runs it through the plugin's RPCs. Import no React here: plugin.test.mjs
// runs this class and the mod side by side with Node.
import { commandText, patterns, wakeTimeout, type Action, type ActionResult } from "../shared/actions.ts";
import { views, type Permission, type Row, type Snapshot, type View } from "../shared/snapshot.ts";
import { filteredLog, type LogFilter } from "./format.ts";
import { providers } from "./theme.ts";

interface Pending {
  token: number;
  expires: number;
  title: string;
  impact?: string;
  action: Action;
}

interface Rename {
  key: string;
  provider: string;
  account: string;
  name: string;
  value: string;
}

export interface Host {
  id: string;
  label: string;
  load(input: { view: View; demo: boolean }): Promise<Snapshot>;
  run(action: Action): Promise<ActionResult>;
  // Open `takt ...args` in a terminal, as the mod opens a tab.
  open(name: string, args: string[]): Promise<void>;
  notify(): void;
  // Whether this panel is on screen. Paseo keeps hidden panels mounted for a
  // while, and a wake can outlast its panel.
  shown(): boolean;
}

// The machine each host is waking, and the hosts whose wake failed.
interface Wakes {
  running: Map<string, string>;
  failed: Set<string>;
}

const kept = new Map<string, Wakes>();

// Herdr's panel lives on when its space changes, and so do its wakes. Paseo
// may unmount a panel that is off screen: the next one with its key takes over.
export function wakesOf(key: string): Wakes {
  const wakes = kept.get(key) ?? { running: new Map(), failed: new Set() };
  kept.set(key, wakes);
  return wakes;
}

export class State {
  host: Host;
  view: View = views[0];
  demo: boolean;
  width = 354;
  token = 0;
  due = 0;
  busy = false;
  refreshing = false;
  pending: Pending | null = null;
  data: Snapshot | null = null;
  problem: string | null = null;
  notice: string | null = null;
  rename: Rename | null = null;
  hovered: string | null = null;
  code: string | null = null;
  menu: string | null = null;
  search: string | null = null;
  invalidCode = false;
  // Each amount field shows the setting as it was when its menu opened.
  adjustments = new Map<string, { value: string; placeholder: string }>();
  logTouched = false;
  logOpen = false;
  hideIntro = false;
  filter: LogFilter = "failed";
  drawers = new Set<string>();
  hardware = new Set<string>();
  expanded = new Set<string>();
  showPermissions = false;
  wakes: Wakes["running"];
  failedWakes: Wakes["failed"];

  constructor(host: Host, view: View | undefined, demo: boolean, wakes: Wakes) {
    this.host = host;
    this.wakes = wakes.running;
    this.failedWakes = wakes.failed;
    this.demo = demo;
    this.reset(view ?? views[0]);
  }

  reset(view: View) {
    this.hovered = this.code = this.menu = this.search = null;
    this.invalidCode = false;
    this.adjustments = new Map();
    this.logTouched = this.logOpen = this.hideIntro = false;
    this.filter = "failed";
    this.drawers = new Set();
    this.hardware = new Set();
    this.expanded = new Set();
    this.view = view;
    this.showPermissions = false;
    this.pending = this.data = this.problem = this.notice = this.rename = null;
    this.busy = this.refreshing = false;
    this.due = 0;
    this.token++;
  }

  notify() {
    this.host.notify();
  }

  tick() {
    if (this.host.shown() && Date.now() >= this.due && !this.busy && !this.pending) this.fetchData();
  }

  // The machine Fleet waits for on this host.
  waking() {
    return this.view === "fleet" ? this.wakes.get(this.host.id) : undefined;
  }

  // Paseo cuts an answer off after 30 seconds, so the server answers a wake in
  // turns: ask again by its ID until it ends.
  async exec(action: Action) {
    const until = Date.now() + wakeTimeout;
    let result = await this.host.run(action), last = false;
    while (result.running) {
      try {
        result = await this.host.run({ ...action, running: result.running } as Action);
      } catch (error) {
        // Only the request failed: the server may still be running the command.
        await new Promise(resolve => setTimeout(resolve, 1000));
        // A phone that slept through the limit still gets one more try.
        if (last) throw error;
        last = Date.now() >= until;
      }
    }
    return result;
  }

  // A wake belongs to its host, not to the tab on screen. It locks Fleet
  // until it ends, and a failure waits there to be shown.
  async wake(action: Action & { kind: "wake" }) {
    const host = this.host.id;
    this.wakes.set(host, action.machine);
    this.token++;
    this.refreshing = false;
    let ok = false;
    try {
      ok = !(await this.exec(action)).failed;
    } catch {}
    this.wakes.delete(host);
    if (!ok) this.failedWakes.add(host);
    if (this.view === "fleet") {
      // This read replaces one from before the wake ended.
      this.token++;
      this.busy = this.refreshing = false;
      this.due = 0;
      this.fetchData();
    }
    this.notify();
  }

  async fetchData(action: Pending | null = null) {
    if (this.busy || this.pending || (!action && this.refreshing)) return;
    if (action && (this.demo || action.token !== this.token)) return;
    // During a wake, Fleet only loads the rows it doesn't have yet.
    if (this.waking() && (action || this.data)) return;
    if (action?.action.kind === "wake") return this.wake(action.action);
    // A background read mustn't swallow clicks. A confirmed action takes
    // precedence over that read by advancing the request token.
    this.refreshing = !action && !!this.data;
    this.busy = !this.refreshing;
    this.problem = this.notice = null;
    const token = ++this.token, view = this.view;
    // A panel nobody sees leaves the failure for the one on screen.
    const failedWake = !action && view === "fleet" && this.host.shown() && this.failedWakes.delete(this.host.id);
    const started = Date.now();
    try {
      if (failedWake) throw new Error();
      if (action) {
        const result = await this.host.run(action.action);
        if (this.token !== token) return;
        if (action.action.kind === "gc") {
          const preview = action.action.preview;
          const count = result.removed ?? 0;
          if (preview && count) {
            this.pending = {
              token, expires: Date.now() + 30000, action: { kind: "gc", preview: false },
              title: "Clean up expired scratch?",
              impact: count + " eligible now. Takt rechecks all folders before cleanup and leaves running sessions alone.",
            };
            this.watchConfirmation(this.pending);
          } else {
            this.notice = preview ? "No expired scratch" : "Folders cleaned: " + count;
          }
          return;
        }
      }
      const data = await this.host.load({ view, demo: this.demo });
      if (data.view !== view || !Array.isArray(data.rows)) throw new Error();
      if (this.token === token && !this.pending) {
        this.data = data;
        if (!this.logTouched && view === "fleet") {
          const recent = (data.log || []).filter(r => r.kind === "recent").length;
          if (recent > 0 && recent < 20) {
            this.filter = "all";
            this.toggleLog();
          }
        }
        if (!data.pending_pairs) this.code = null;
      }
    } catch {
      if (this.token !== token || this.pending) return;
      this.data = null;
      this.problem = action?.action.kind === "gc" ? "Check takt gc --dry-run on this host."
        : failedWake || action && view === "fleet" ? "Check takt status on this host before trying again."
        : action ? "Check takt accounts on this host before trying again."
        : "Can’t load " + view + ". Check the connection and run takt panel --json " + view + " on this host.";
    } finally {
      if (this.token === token) {
        this.busy = this.refreshing = false;
        // Measure from dispatch so the round trip does not add another tick.
        // Both views read local state, in milliseconds: usage itself is
        // measured about once a minute, whatever the panel asks.
        this.due = this.problem ? Date.now() + 10000 : started + 2000;
        this.notify();
      }
    }
  }

  reviewScratch() {
    if (this.view !== "accounts" || !this.data || this.data.demo || this.demo) return;
    this.fetchData({ token: this.token, expires: Infinity, title: "", action: { kind: "gc", preview: true } });
  }

  manage(action: "add" | "login" | "remove" | "start" | "instructions", r?: Row) {
    if (this.busy || this.pending || this.demo || !this.data || this.data.demo || this.view !== "accounts") return;
    if (action === "instructions") {
      this.openTab("Edit AGENTS.md", ["accounts", "edit-instructions"]);
      return;
    }
    const args = ["accounts", "manage"];
    let name = "Add account";
    if (action !== "add") {
      if (!r || !this.data.rows.includes(r) || !providers.includes(r.provider ?? "") ||
          typeof r.account !== "string" || !patterns.account.test(r.account) || r.account === "next" ||
          (action === "login" && r.reauth !== true)) return;
      if (action === "start") {
        if (r.reauth) return;
        const command = r.provider === "cursor" ? "agent" : r.provider!;
        this.openTab(r.title, ["agent", "--account", r.account, "--", command]);
        return;
      }
      args.push(action, r.provider!, r.account);
      name = action === "login" ? "Sign in again" : "Remove account";
    }
    this.openTab(name, args);
    this.due = Date.now() + 2000;
  }

  // Herdr's tabs open without a failure path. A Paseo terminal can fail.
  openTab(name: string, args: string[]) {
    const { view } = this;
    this.host.open(name, args).catch(() => {
      if (this.view !== view || this.busy || this.pending) return;
      this.token++;
      this.refreshing = false;
      this.data = null;
      this.problem = "Check takt accounts on this host before trying again.";
      this.due = Date.now() + 10000;
      this.notify();
    });
  }

  // Click a name, type, press Enter. Escape or clicking away leaves the name
  // as it was. The edit outlives a refresh, so it is tied to the account,
  // never to a row object.
  startRename(r: Row) {
    if (this.pending || this.demo || !this.data || this.data.demo || this.view !== "accounts" ||
        !this.data.rows.includes(r) || !providers.includes(r.provider ?? "") || typeof r.name !== "string" ||
        !patterns.account.test(r.account ?? "")) return;
    this.rename = { key: r.provider + "/" + r.account, provider: r.provider!, account: r.account!, name: r.name, value: r.name };
    this.notify();
  }

  finishRename(edit: Rename, tries = 30) {
    if (this.rename === edit) this.rename = null;
    else if (tries === 30) return;
    this.notify();
    const name = edit.value.trim().replace(/\s+/g, " ");
    if (!name || name === edit.name || this.pending || this.view !== "accounts") return;
    if (!patterns.name.test(name)) {
      this.notice = "Names take letters, digits, spaces and . _ + ( ) / -";
      return;
    }
    // Wait for a previous action to finish before renaming.
    if (this.busy) {
      if (tries > 0) setTimeout(() => this.finishRename(edit, tries - 1), 100);
      return;
    }
    this.fetchData({ token: this.token, expires: Infinity, title: "", action: { kind: "rename", provider: edit.provider, account: edit.account, name } });
  }

  askPermission(p: Permission) {
    if (this.busy || this.pending || this.demo || this.data?.demo || this.view !== "accounts" ||
        !this.data?.permissions?.includes(p) || !p.supported ||
        typeof p.skip !== "boolean" || !patterns.agent.test(p.id)) return;
    this.confirm((p.skip ? "Use default permissions for " : "Skip permissions for ") + p.name + "?",
      p.skip ? "New sessions will use the agent’s defaults." :
        "New sessions can run commands and edit files without asking." + (p.id === "codex" ? " This also disables the Codex sandbox." : ""),
      { kind: "permissions", agent: p.id, skip: !p.skip });
  }

  ask(r: Row, auto: boolean) {
    if (this.busy || this.demo || this.data?.demo || this.view !== "accounts" ||
        !this.data?.rows.includes(r) || !providers.includes(r.provider ?? "")) return;
    if (auto ? typeof r.auto !== "boolean" : !r.switch || !patterns.account.test(r.account ?? "")) return;
    this.confirm(auto ? "Turn " + (r.auto ? "off" : "on") + " automatic account switching for " + r.title + "?"
      : "Switch " + r.title + " to " + (r.subtitle || r.account) + "?", r.impact,
      auto ? { kind: "auto", provider: r.provider!, on: !r.auto } : { kind: "use", provider: r.provider!, account: r.account! });
  }

  confirm(title: string, impact: string | undefined, action: Action) {
    this.pending = { token: this.token, expires: Date.now() + 30000, title, impact, action };
    this.watchConfirmation(this.pending);
    this.notify();
  }

  // A confirmation expires, so an old snapshot can't be confirmed later.
  watchConfirmation(action: Pending) {
    setTimeout(() => {
      if (this.pending !== action) return;
      this.pending = null;
      this.due = 0;
      this.notify();
    }, Math.max(0, action.expires - Date.now()));
  }

  machineAction(m: Row, title: string, action: Action) {
    if (this.demo || this.data?.demo || this.busy || this.pending || this.view !== "fleet" ||
        !this.data?.rows.includes(m) || m.kind !== "machine" ||
        !patterns.machine.test(m.title)) return;
    this.confirmFleet(title + " on " + m.title + "?", action);
  }

  eventAction(r: Row, action: "retry" | "dismiss") {
    if (!this.data?.panel_actions || !this.data.log?.includes(r) || r.kind !== "event" ||
        !patterns.event.test(r.id ?? "") || !(action === "dismiss" || (action === "retry" && r.retryable))) return;
    this.confirmFleet((action === "retry" ? "Retry " : "Dismiss ") + r.title + "?", { kind: "event", id: r.id!, action });
  }

  confirmFleet(title: string, action: Action) {
    if (this.demo || !this.data || this.data.demo || this.busy || this.waking() || this.pending || this.view !== "fleet") return;
    this.confirm(title, commandText(action), action);
  }

  openMenu(m: Row) {
    this.menu = this.menu === m.title ? null : m.title;
    this.adjustments.clear();
    if (!this.menu) return;
    const h = m.host!;
    for (const [key, value] of [["interactive-cores", h.keep_cores], ["interactive-mem", h.keep_mem], ["auto-sleep-after", Math.round(h.sleep_after / 60)]] as const) {
      this.adjustments.set(key, { value: "", placeholder: String(value) });
    }
  }

  toggleLog() {
    this.logTouched = true;
    this.logOpen = !this.logOpen;
    if (this.logOpen && this.search === null) this.search = "";
  }

  filteredLog() {
    return filteredLog(this.data?.log || [], this.filter, this.search ?? "");
  }

  // The lines at the top of the list. A read that fails during a wake doesn't
  // hide what Fleet waits for.
  messages(): string[] {
    const waking = this.waking() && "Waking " + this.waking() + "…";
    const message = this.problem ?? (waking || this.data?.empty);
    return [this.problem && waking, message].filter((text): text is string => !!text);
  }
}
