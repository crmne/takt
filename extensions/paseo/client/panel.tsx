// The Herdr mod's Takt view (extensions/herdr/desktop/mods/takt/main.js):
// what it draws, method by method under the same names. client/state.ts holds
// the rest of the view.
import type { PluginTheme } from "@getpaseo/plugin";
import type { PluginPaseoApi, PluginWorkspaceLayout } from "@getpaseo/plugin/client";
import { ScrollView, TextInput } from "@getpaseo/plugin/client/ui";
import { createRef, useEffect, useReducer, useState, type ReactElement } from "react";
import { AppState, Pressable, Text, View } from "react-native";
import { patterns, type Action, type ActionResult } from "../shared/actions";
import type { Row, Snapshot, View as TaktView } from "../shared/snapshot";
import { views } from "../shared/snapshot";
import { permissions, row } from "./accounts";
import { expandedJob, jobCard, lane } from "./fleet";
import { firstSteps, jobInfo, liveState, logSummary, needs, reasonWidth, type LogFilter } from "./format";
import { marks } from "./icons";
import { openBeside } from "./layout";
import { Button, Label, Svg, icons } from "./parts";
import { State, wakesOf, type Host } from "./state";
import { palette, type Palette } from "./theme";
import { laidOut, tip } from "./web";

export interface TaktProps {
  host: { id: string; label: string };
  theme: PluginTheme;
  workspaceId: string;
  view?: TaktView;
  demo: boolean;
  docked: boolean;
  load(input: { view: TaktView; demo: boolean }): Promise<Snapshot>;
  run(action: Action): Promise<ActionResult>;
  paseo: PluginPaseoApi;
  layout: PluginWorkspaceLayout;
  tabId: string;
  // The panel's identity across remounts.
  panelKey: string;
}

export function TaktPanel(props: TaktProps) {
  const [, redraw] = useReducer((n: number) => n + 1, 0);
  const host: Host = {
    ...props.host, load: props.load, run: props.run, notify: redraw,
    shown: () => AppState.currentState === "active" && panel.mounted && laidOut(panel.root.current),
    // Herdr opens a tab in the active space. A terminal here opens in the
    // panel's workspace, on the same host.
    open: async (name, args) => {
      const terminal: { id: string; rename?(title: string): Promise<void> } = await props.paseo.workspaces.ref(props.workspaceId).terminals.create({ name, command: "takt", args });
      // Paseo names the tab after the command. Only 0.23 and later let a plugin
      // change that, and a tab without its name still works.
      terminal.rename?.(name).catch(() => {});
      openBeside(props.layout, props.tabId, { panelId: "paseo/terminal", params: { terminalId: terminal.id } });
    },
  };
  const [panel] = useState(() => new Takt(host, props.view, props.demo, wakesOf(props.panelKey)));
  panel.host = host;
  useEffect(() => {
    panel.mounted = true;
    panel.fetchData();
    const timer = setInterval(() => panel.tick(), 1000);
    return () => {
      panel.mounted = false;
      clearInterval(timer);
    };
  }, [panel]);
  return panel.render(palette(props.theme), props.docked);
}

export class Takt extends State {
  mounted = false;
  root = createRef<View>();

  confirmation(t: Palette) {
    const action = this.pending!;
    return (
      <View key="confirmation" style={{ padding: 12, gap: 6, borderRadius: 10, backgroundColor: t.raised }}>
        <Label t={t} weight="600" lines={0}>{action.title}</Label>
        <Label t={t} size={12} color={t.muted} lines={0}>{this.host.label}</Label>
        {action.impact ? <Label t={t} size={12} lines={0}>{action.impact}</Label> : null}
        <View style={{ flexDirection: "row", justifyContent: "flex-end", gap: 6 }}>
          <Button t={t} label="Cancel" onPress={() => { this.pending = null; this.notify(); }} />
          <Button t={t} label="Confirm" color={t.accent} bg={t.background} onPress={() => {
            if (this.pending !== action) return;
            this.pending = null;
            if (Date.now() < action.expires) this.fetchData(action);
            this.notify();
          }} />
        </View>
      </View>
    );
  }

  settings(m: Row, t: Palette) {
    const h = m.host!;
    const items: ReactElement[] = [];
    const set = (key: string, value: string): Action => ({ kind: "set", machine: m.title, setting: key, value });
    const toggle = (name: string, key: string, on: boolean, reason?: string) => {
      const mode = on ? "off" : "on";
      const title = "Turn " + name + " " + mode;
      items.push(
        <View key={key} style={{ flexDirection: "row", alignItems: "center", gap: 6 }}>
          <Label t={t} size={12} style={{ flex: 1 }}>{name}</Label>
          {reason ? <Label t={t} size={12} color={t.muted}>Unavailable</Label>
            : <Button t={t} label={on ? "On" : "Off"} bg={t.background} color={on ? t.green : t.muted} accessibilityLabel={title}
              onPress={() => this.machineAction(m, title, set(key, mode))} />}
        </View>,
      );
      if (reason) items.push(<Label key={key + "-why"} t={t} size={12} color={t.muted} lines={0}>{reason}</Label>);
    };
    const adjust = (key: string, name: string, suffix: string) => {
      const field = this.adjustments.get(key) ?? { value: "", placeholder: "" };
      const value = field.value;
      items.push(
        <View key={key} style={{ flexDirection: "row", alignItems: "center", gap: 4 }}>
          <Label t={t} size={12} style={{ flex: 1 }}>{name}</Label>
          <TextInput value={value} onChangeText={v => { this.adjustments.set(key, { ...field, value: v }); this.notify(); }} placeholder={field.placeholder}
            placeholderTextColor={t.muted} accessibilityLabel={name}
            style={{ width: 58, height: 25, paddingHorizontal: 4, borderRadius: 4, backgroundColor: t.background, color: t.foreground, fontSize: 12 }} />
          <Button t={t} label="Set" onPress={() => {
            const raw = value.trim();
            if (!/^[0-9]{1,7}$/.test(raw)) return;
            this.machineAction(m, "Set " + name + " to " + raw, set(key, raw + suffix));
          }} />
          <Button t={t} label="Reset" onPress={() => this.machineAction(m, "Reset " + name, set(key, "default"))} />
        </View>,
      );
    };
    toggle("Take jobs", "jobs", !h.paused);
    if (!h.coordinator) {
      toggle("Auto-sleep", "auto-sleep", h.auto_sleep, h.sleep_block);
      if (!h.sleep_block) adjust("auto-sleep-after", "Idle minutes", "m");
    }
    toggle("Interactive", "interactive", h.interactive);
    adjust("interactive-cores", "Keep cores", "");
    adjust("interactive-mem", "Keep MB", "M");
    const vms: Record<string, string> = { windows_vms: "windows", macos_vms: "macos", linux_vm: "linux-vm" };
    for (const c of h.runs || []) {
      const key = vms[c.key];
      if (typeof key === "string") toggle(c.label, key, c.on, c.why_not);
    }
    // Trust comes last: it is set once, if ever.
    if (!h.coordinator) toggle("Trusted", "trusted", h.submit);
    const actions: ReactElement[] = [];
    if (h.online) actions.push(<Button key="check" t={t} label="Check again" bg={t.background}
      onPress={() => this.machineAction(m, "Check readiness", { kind: "check", machine: m.title })} />);
    if (h.online && !h.coordinator && !h.sleep_block) actions.push(<Button key="sleep" t={t} label="Sleep" bg={t.background}
      onPress={() => this.machineAction(m, "Request sleep", { kind: "sleep", machine: m.title })} />);
    if (this.data?.panel_actions) {
      const group = this.data.rows.filter(r => r.kind === "machine" && r.group === m.group);
      const idx = group.indexOf(m);
      if (idx > 0) actions.push(<Button key="up" t={t} label="↑" accessibilityLabel="Move up" tip="Move up"
        onPress={() => this.machineAction(m, "Move up", { kind: "move", machine: m.title, direction: "up" })} />);
      if (idx >= 0 && idx < group.length - 1) actions.push(<Button key="down" t={t} label="↓" accessibilityLabel="Move down" tip="Move down"
        onPress={() => this.machineAction(m, "Move down", { kind: "move", machine: m.title, direction: "down" })} />);
    }
    return (
      <View key="settings" style={{ gap: 6, padding: 10, backgroundColor: t.raised, borderRadius: 8 }}>
        {items}
        <View style={{ flexDirection: "row", flexWrap: "wrap", gap: 6 }}>{actions}</View>
      </View>
    );
  }

  // A job whose files are still uploading has no ID yet, and nothing to open.
  job(j: Row, i: number, t: Palette, width = this.width) {
    const key = j.kind + "-" + j.id;
    const card = this.expanded.has(key) ? expandedJob(j, width, t) : jobCard(j, width, t);
    if (!j.id) return <View key={"no-id-" + i} accessible accessibilityLabel={jobInfo(j).join("\n")}>{card}</View>;
    return (
      <Pressable key={key} accessibilityRole="button" accessibilityLabel={jobInfo(j).join("\n")}
        onPress={() => {
          if (this.expanded.has(key)) this.expanded.delete(key);
          else this.expanded.add(key);
          this.notify();
        }}>
        {card}
      </Pressable>
    );
  }

  eventLog(t: Palette) {
    const matches = this.filteredLog();
    const summary = logSummary(this.data?.log || [], matches, this.filter);
    const wide = this.width > 640;
    return (
      <View key="log" style={{ gap: 6, marginTop: 12, padding: 10, borderWidth: 1, borderColor: t.border, borderRadius: 8 }}>
        <Pressable accessibilityRole="button" onPress={() => { this.toggleLog(); this.notify(); }}
          style={{ flexDirection: "row", alignItems: "center", gap: 6 }}>
          <Label t={t} weight="600">{(this.logOpen ? "▾ " : "▸ ") + "Event log"}</Label>
          <Label t={t} size={11} color={t.muted} style={{ flex: 1, textAlign: "right" }} tip={summary}>{summary}</Label>
        </Pressable>
        {this.logOpen ? (
          <>
            <View style={[{ gap: 6 }, wide && { flexDirection: "row", justifyContent: "space-between", alignItems: "center" }]}>
              <TextInput value={this.search ?? ""} onChangeText={v => { this.search = v; this.notify(); }}
                placeholder="Filter by job, project, machine, agent…" placeholderTextColor={t.muted} accessibilityLabel="Filter by job, project, machine, agent"
                style={[{ height: 30, flexShrink: 0, paddingHorizontal: 8, borderRadius: 6, borderWidth: 1, borderColor: t.border,
                  backgroundColor: t.surface, color: t.foreground, fontSize: 13 }, wide && { width: 250 }]} />
              <View style={{ flexDirection: "row", flexWrap: "wrap", gap: 4 }}>
                {["All", "Done", "Failed", "Cancelled"].map(name => {
                  const on = this.filter === name.toLowerCase();
                  return <Button key={name} t={t} label={name} size={11} bg={on ? t.raised : undefined} color={on ? t.amber : undefined}
                    style={{ borderWidth: 1, borderColor: t.border }} onPress={() => { this.filter = name.toLowerCase() as LogFilter; this.notify(); }} />;
                })}
              </View>
            </View>
            {!matches.length ? <Label t={t} color={t.muted}>No matching jobs</Label> : null}
            {matches.map((j, i) => {
              if (j.kind !== "event") return this.job(j, i, t, this.width - (this.width > 980 ? 56 : this.width < 300 ? 20 : 32) - 22);
              const time = new Date(j.at ?? 0).toTimeString().slice(0, 8);
              return (
                <View key={"event-" + j.id} style={{ gap: 3, paddingVertical: 6 }}>
                  <Label t={t} color={t.amber}>{j.title + " · " + time}</Label>
                  <Label t={t} lines={0}>{j.detail}</Label>
                  {this.data?.panel_actions && !this.demo ? (
                    <View style={{ flexDirection: "row", gap: 6 }}>
                      {j.retryable ? <Button t={t} label="Retry now" onPress={() => this.eventAction(j, "retry")} /> : null}
                      <Button t={t} label="Dismiss" onPress={() => this.eventAction(j, "dismiss")} />
                    </View>
                  ) : null}
                </View>
              );
            })}
          </>
        ) : null}
      </View>
    );
  }

  fleet(t: Palette) {
    const data = this.data!;
    const rows = data.rows;
    const hosts = rows.filter(r => r.kind === "machine");
    const running = rows.filter(r => r.kind === "job");
    const queue = rows.filter(r => r.kind === "queue");
    const out: ReactElement[] = [];
    out.push(
      <View key="counts" style={{ flexDirection: "row", alignItems: "center", flexWrap: "wrap", justifyContent: "space-between", gap: 4 }}>
        <Label t={t} size={12} weight="600">{running.length + " running · " + queue.length + " queued"}</Label>
        <Label t={t} size={12} color={t.muted}>{data.wait || ""}</Label>
      </View>,
    );
    if (data.draining) out.push(<Label key="draining" t={t} color={t.amber} lines={0}>Draining · no new jobs start</Label>);
    if (data.pending_pairs) {
      const decide = (approve: boolean) => {
        const code = (this.code ?? "").trim().toUpperCase();
        if (!patterns.code.test(code)) { this.invalidCode = true; this.notify(); return; }
        this.invalidCode = false;
        this.code = null;
        this.confirmFleet(approve ? "Allow the machine with this code to join?" : "Deny this request?", { kind: "join", code, approve });
      };
      out.push(
        <View key="pairs" style={{ gap: 5, padding: 10, marginTop: 8, borderRadius: 8, backgroundColor: t.raised }}>
          <Label t={t} color={t.amber}>{data.pending_pairs + " waiting to join"}</Label>
          {!data.admin ? <Label t={t} lines={0}>This machine isn't trusted. Review on another.</Label>
            : this.code === null ? <View style={{ flexDirection: "row" }}><Button t={t} label="Review request" onPress={() => { this.code = ""; this.notify(); }} /></View>
            : (
              <>
                <Label t={t} size={12} lines={0}>Enter the code from the machine you want to join.</Label>
                <TextInput value={this.code} onChangeText={v => { this.code = v; this.notify(); }} autoCorrect={false}
                  placeholder="Code on the joining machine" placeholderTextColor={t.muted} accessibilityLabel="Code on the joining machine"
                  style={{ height: 32, paddingHorizontal: 6, borderRadius: 5, backgroundColor: t.background, color: t.foreground, fontSize: 13 }} />
                {this.invalidCode ? <Label t={t} lines={0}>Use the six characters shown by the installer.</Label> : null}
                <View style={{ flexDirection: "row", gap: 6 }}>
                  <Button t={t} label="Deny" onPress={() => decide(false)} />
                  <Button t={t} label="Approve" onPress={() => decide(true)} />
                </View>
              </>
            )}
        </View>,
      );
    }
    const needed = needs(data);
    if (needed.length) out.push(
      <View key="needs" style={{ padding: 10, gap: 4, marginTop: 8, borderRadius: 8, backgroundColor: t.raised }}>
        <Label t={t} weight="600" color={t.amber}>Needs you</Label>
        {needed.map((item, i) => <Label key={i} t={t} size={12} lines={0}>{item}</Label>)}
      </View>,
    );
    if (data.git_fix) out.push(<Label key="git" t={t} color={t.amber} lines={0}>{data.git_fix}</Label>);
    const intro = this.hideIntro ? null : firstSteps(data);
    if (intro) {
      out.push(
        <View key="intro" style={{ gap: 5, padding: 10, marginTop: 8, borderRadius: 8, backgroundColor: t.raised }}>
          <View style={{ flexDirection: "row", alignItems: "center" }}>
            <Label t={t} style={{ flex: 1 }}>{intro[0]}</Label>
            <Button t={t} label="Hide" onPress={() => { this.hideIntro = true; this.notify(); }} />
          </View>
          {intro.slice(1).map(step => <Label key={step} t={t} lines={0}>{step}</Label>)}
        </View>,
      );
    }
    const wide = this.width > 980;
    const queueWidth = 320;
    const width = this.width - (wide ? 56 + queueWidth + 28 : this.width < 300 ? 20 : 32);
    const lanes = (
      <View key="lanes" style={[{ minWidth: 0 }, wide && { flex: 1 }]}>
        {hosts.map(m => lane(this, m, running.filter(j => j.machine === m.title), width, t))}
        {running.filter(j => !hosts.some(m => m.title === j.machine)).map((j, i) => this.job(j, i, t, width))}
      </View>
    );
    // Keep a slot for the first job so neither the lanes nor the log jumps.
    const rowWidth = wide ? queueWidth - 15 : width;
    const waiting = (
      <View key="queue" style={[{ gap: 4, paddingVertical: 9 }, wide && { width: queueWidth, paddingLeft: 14, borderLeftWidth: 1, borderColor: t.border }]}>
        <View style={{ height: 28, flexDirection: "row", alignItems: "center", paddingHorizontal: 10, gap: 10 }}>
          <Label t={t} size={12} weight="600" color={t.muted} style={{ flex: 1 }}>{"QUEUE\u00a0 " + queue.length}</Label>
          <Label t={t} size={11} color={t.muted} style={{ width: reasonWidth(rowWidth) }}>{queue.length ? "Waiting for" : ""}</Label>
          <Label t={t} size={11} color={t.muted} style={{ width: 51, textAlign: "right" }}>{queue.length ? "Waited" : ""}</Label>
        </View>
        {!queue.length ? <View style={{ height: 32, justifyContent: "center" }}><Label t={t} size={12} color={t.muted}>No jobs waiting</Label></View> : null}
        {queue.map((j, i) => this.job(j, i, t, rowWidth))}
      </View>
    );
    // One container at every width, so lanes keep their state across the breakpoint.
    out.push(<View key="body" style={wide ? { flexDirection: "row", gap: 28, alignItems: "flex-start" } : undefined}>{lanes}{waiting}</View>);
    out.push(this.eventLog(t));
    return out;
  }

  render(t: Palette, docked: boolean) {
    const slim = this.width < 300;
    const wideHeader = this.width > 980;
    const [dot, status] = liveState(this, t);
    const settings = this.view === "accounts" && !this.demo && !this.data?.demo && !!this.data?.permissions?.length;
    // The account actions sit in one toolbar under the tabs: the instructions
    // every agent reads on the left, then add, permissions and cleanup. The
    // bar at the bottom only reports.
    const real = this.view === "accounts" && !!this.data && !this.demo && !this.data.demo && !this.pending;
    const icon = (file: keyof typeof icons, title: string, click: () => void, bg?: string, color = t.muted) => (
      <Button key={file} t={t} label={over => <Svg svg={icons[file]} size={15} color={over ? t.foreground : color} />} accessibilityLabel={title} tip={title} onPress={click}
        bg={bg} style={{ width: 28, paddingHorizontal: 0 }} />
    );
    const tools: ReactElement[] = [];
    if (real && !this.showPermissions)
      tools.push(<Button key="instructions" t={t} label="Edit AGENTS.md" bg={t.raised} onPress={() => this.manage("instructions")}
        tip={"The instructions every agent reads on " + this.host.label} />);
    tools.push(<View key="space" style={{ flex: 1 }} />);
    if (real && !this.showPermissions && !this.busy) {
      tools.push(this.width >= 470
        ? <Button key="add" t={t} bg={t.raised} accessibilityLabel="Add account" onPress={() => this.manage("add")} label={
          <View style={{ flexDirection: "row", alignItems: "center", gap: 5 }}><Svg svg={icons.add} size={14} color={t.foreground} /><Label t={t} size={12} weight="500">Add account</Label></View>
        } />
        : icon("add", "Add account", () => this.manage("add"), t.raised, t.foreground));
    }
    if (real && settings) tools.push(this.showPermissions
      ? <Button key="permissions" t={t} label="Done" bg={t.raised} onPress={() => { this.showPermissions = false; this.notify(); }} />
      : icon("settings", "Permissions", () => { this.showPermissions = true; this.notify(); }));
    if (real && !this.showPermissions && !this.busy)
      tools.push(icon("clean", "Clean scratch: review expired folders before cleanup", () => this.reviewScratch()));
    const content: ReactElement[] = [];
    if (this.pending) content.push(this.confirmation(t));
    if (!this.pending && settings && this.showPermissions) content.push(permissions(this, t));
    if (!this.pending && !(settings && this.showPermissions))
      for (const text of this.messages())
        content.push(<Label key={text} t={t} lines={0} color={text === this.problem ? t.amber : t.muted} style={{ paddingVertical: 18 }}>{text}</Label>);
    // Fleet without workers still has join requests, the queue and the event log.
    if (!this.pending && !(settings && this.showPermissions) && this.data) {
      if (this.view === "fleet" && this.data.rows.every(r => r.kind)) content.push(...this.fleet(t));
      else this.data.rows.forEach((r, i) => content.push(row(this, r, i, slim, t)));
    }
    // Screen readers hear about a wake from here, also while Accounts is on screen.
    const wake = this.wakes.get(this.host.id);
    const px = slim ? 8 : wideHeader ? 26 : 14;
    return (
      <View ref={this.root} style={{ flex: 1, minHeight: 0, overflow: "hidden", backgroundColor: t.surface }}
        onLayout={e => { this.width = e.nativeEvent.layout.width; this.notify(); }}>
        <View style={{ flexDirection: "row", alignItems: "center", gap: 2, paddingTop: wideHeader ? 16 : 8, paddingBottom: wideHeader ? 16 : 8,
          paddingHorizontal: px, borderBottomWidth: 1, borderColor: t.border }}>
          {docked ? <View ref={tip("Takt")} accessibilityLabel="Takt" style={{ marginRight: 6 }}><Svg svg={marks[t.dark ? "dark" : "light"]} size={24} /></View> : null}
          {views.map(view => (
            <Button key={view} t={t} label={view[0].toUpperCase() + view.slice(1)} accessibilityLabel={view[0].toUpperCase() + view.slice(1)}
              color={this.view === view ? undefined : t.muted} bg={this.view === view ? t.raised : undefined} weight={this.view === view ? "600" : "500"}
              style={{ flex: 1, height: 30 }} onPress={() => {
                if (view === this.view) return;
                this.reset(view);
                this.fetchData();
                this.notify();
              }} />
          ))}
          <View ref={tip(status)} accessible accessibilityLabel={status} style={{ marginLeft: 8, width: 7, height: 7, borderRadius: 4, backgroundColor: dot }} />
        </View>
        {real ? <View style={{ flexDirection: "row", alignItems: "center", gap: 4, paddingTop: 9, paddingHorizontal: px }}>{tools}</View> : null}
        <View style={{ flex: 1, minHeight: 0, marginTop: 9 }}>
          <ScrollView key={this.view} style={{ flex: 1 }} contentContainerStyle={{ paddingHorizontal: slim ? 10 : wideHeader ? 28 : 16 }}>{content}</ScrollView>
        </View>
        {this.view === "accounts" ? (
          <View style={{ flexDirection: "row", paddingHorizontal: 15, height: 37, alignItems: "center", gap: 6, borderTopWidth: 1, borderColor: t.border }}>
            <Label t={t} size={12} color={t.muted} style={{ flex: 1 }}>{this.notice || this.data?.summary || (this.busy ? "Loading…" : "")}</Label>
            {this.demo || this.data?.demo ? <Label t={t} size={12} color={t.amber}>Demo</Label> : null}
          </View>
        ) : null}
        <Text role="status" aria-live="polite" style={{ position: "absolute", width: 1, height: 1, overflow: "hidden" }}>
          {wake ? "Waking " + wake + "…" : ""}
        </Text>
      </View>
    );
  }
}
