import { TextInput } from "@getpaseo/plugin/client/ui";
import { useState, type ReactElement, type ReactNode } from "react";
import { Pressable, View } from "react-native";
import { amounts, joinCode, type Action } from "../shared/actions";
import type { Row, Snapshot, Stat } from "../shared/snapshot";
import { allocationCaption, clock, cores, filterLog, jobFields, logSummary, memory, ownSize, queueLabel, shares, type LogFilter } from "./format";
import { Button, Card, Dot, Hatch, Label, Spark } from "./parts";
import { priorityColor, type Palette } from "./theme";

export interface Ask {
  (title: string, action: Action, impact?: string): void;
}

interface Props {
  data: Snapshot;
  t: Palette;
  width: number;
  ask: Ask;
  // Demo data and an open confirmation disable every control.
  locked: boolean;
}

export function Fleet({ data, t, width, ask, locked }: Props) {
  const [menu, setMenu] = useState<string | null>(null);
  const [hideIntro, setHideIntro] = useState(false);
  const hosts = data.rows.filter(r => r.kind === "machine");
  const running = data.rows.filter(r => r.kind === "job");
  const queue = data.rows.filter(r => r.kind === "queue");
  const needs = hosts.filter(m => m.host?.readiness?.length);
  const wide = width > 980;
  const laneWidth = wide ? width - 320 - 28 : width;
  const queueWidth = wide ? 305 : width;
  const machineAction = (m: Row, title: string, action: Action) => ask(title + " on " + m.title + "?", action);
  const job = (j: Row, w: number) => (
    <JobCard key={j.kind + "-" + j.id} j={j} t={t} width={w} />
  );
  const lanes = (
    <View style={{ flex: wide ? 1 : undefined, minWidth: 0 }}>
      {hosts.map(m => (
        <Lane key={m.title} m={m} t={t} width={laneWidth} locked={locked} menu={menu === m.title} onMenu={() => setMenu(menu === m.title ? null : m.title)}
          group={hosts.filter(r => r.group === m.group)} panelActions={!!data.panel_actions}
          act={(title, action) => machineAction(m, title, action)}
          jobs={running.filter(j => j.machine === m.title)} job={j => job(j, laneWidth)} />
      ))}
      {running.filter(j => !hosts.some(m => m.title === j.machine)).map(j => job(j, laneWidth))}
    </View>
  );
  const waiting = (
    <View style={[{ gap: 4, paddingVertical: 9 }, wide && { width: 320, paddingLeft: 14, borderLeftWidth: 1, borderColor: t.border }]}>
      <View style={{ height: 28, flexDirection: "row", alignItems: "center", gap: 10, paddingHorizontal: 10 }}>
        <Label t={t} muted bold size={t.size.sm} style={{ flex: 1 }}>{"QUEUE  " + queue.length}</Label>
        {queue.length ? <Label t={t} muted size={11} style={{ width: Math.min(155, queueWidth * .32) }}>Waiting for</Label> : null}
        {queue.length ? <Label t={t} muted size={11} style={{ width: 51, textAlign: "right" }}>Waited</Label> : null}
      </View>
      {queue.length ? queue.map(j => job(j, queueWidth))
        : <View style={{ height: 32, justifyContent: "center" }}><Label t={t} muted size={t.size.sm}>No jobs waiting</Label></View>}
    </View>
  );
  return (
    <View style={{ gap: 8 }}>
      <View style={{ flexDirection: "row", flexWrap: "wrap", justifyContent: "space-between", gap: 4 }}>
        <Label t={t} bold size={t.size.sm}>{running.length + " running · " + queue.length + " queued"}</Label>
        <Label t={t} muted size={t.size.sm}>{data.wait || ""}</Label>
      </View>
      {data.draining ? <Label t={t} color={t.amber}>Draining · no new jobs start</Label> : null}
      {data.pending_pairs ? <Pairs data={data} t={t} locked={locked} ask={ask} /> : null}
      {needs.length ? (
        <Card t={t}>
          <Label t={t} bold color={t.amber}>Needs you</Label>
          {needs.map(m => <Label key={m.title} t={t} size={t.size.sm} lines={0}>{m.title + " · " + m.host!.readiness![0]}</Label>)}
        </Card>
      ) : null}
      {data.git_fix ? <Label t={t} color={t.amber} lines={0}>{data.git_fix}</Label> : null}
      {!hideIntro && hosts.length && (hosts.length === 1 || !(queue.length || running.length || data.log?.length)) ? (
        <Card t={t}>
          <View style={{ flexDirection: "row", alignItems: "center" }}>
            <Label t={t} style={{ flex: 1 }}>{"Your fleet is running on " + (hosts.find(m => m.host?.coordinator) || hosts[0]).title}</Label>
            <Button t={t} label="Hide" onPress={() => setHideIntro(true)} />
          </View>
          <Label t={t} size={t.size.sm} lines={0}>1  Run a first job: takt run -- echo hello</Label>
          <Label t={t} size={t.size.sm} lines={0}>2  Add a machine: takt join &lt;host&gt;</Label>
          <Label t={t} size={t.size.sm} lines={0}>{data.taught ? "3  Start a new agent session." : "3  Teach your agents Takt: takt skill install"}</Label>
        </Card>
      ) : null}
      {/* One container at every width, so lanes keep their state across the breakpoint. */}
      <View style={wide ? { flexDirection: "row", gap: 28, alignItems: "flex-start" } : { gap: 8 }}>{lanes}{waiting}</View>
      <EventLog data={data} t={t} width={width} locked={locked} ask={ask} />
    </View>
  );
}

function Pairs({ data, t, locked, ask }: { data: Snapshot; t: Palette; locked: boolean; ask: Ask }) {
  const [code, setCode] = useState<string | null>(null);
  const [invalid, setInvalid] = useState(false);
  const decide = (approve: boolean) => {
    const value = joinCode(code ?? "");
    setInvalid(!value);
    if (!value) return;
    setCode(null);
    ask(approve ? "Allow the machine with this code to join?" : "Deny this request?", { kind: "join", code: value, approve });
  };
  return (
    <Card t={t}>
      <Label t={t} color={t.amber}>{data.pending_pairs + " waiting to join"}</Label>
      {!data.admin ? <Label t={t} size={t.size.sm}>Review on the coordinator.</Label>
        : code === null ? <View style={{ flexDirection: "row" }}><Button t={t} raised label="Review request" disabled={locked} onPress={() => setCode("")} /></View>
        : (
          <>
            <Label t={t} size={t.size.sm} lines={0}>Enter the code from the machine you want to join.</Label>
            <TextInput value={code} onChangeText={setCode} autoCapitalize="characters" autoCorrect={false}
              placeholder="Code on the joining machine" placeholderTextColor={t.muted} accessibilityLabel="Join code"
              style={{ height: 32, paddingHorizontal: 8, borderRadius: 6, backgroundColor: t.surface, color: t.text, borderWidth: 1, borderColor: t.border }} />
            {invalid ? <Label t={t} size={t.size.sm} color={t.amber}>Use the six characters shown by the installer.</Label> : null}
            <View style={{ flexDirection: "row", gap: 6 }}>
              <Button t={t} raised label="Deny" disabled={locked} onPress={() => decide(false)} />
              <Button t={t} raised label="Approve" disabled={locked} onPress={() => decide(true)} />
            </View>
          </>
        )}
    </Card>
  );
}

// Same reading slots as dashboard.html: wider rows show more of them.
function summaryStats(stats: Stat[], room: number): Stat[] {
  const limit: Record<string, number> = { CPU: 0, MEM: 170, GPU: 250, DSK: 450, NET: 600 };
  if (!stats.some(s => s.name === "GPU")) { limit.DSK -= 100; limit.NET -= 100; }
  if (!stats.some(s => s.name === "DSK")) limit.NET -= 145;
  const selected: Stat[] = [];
  for (const name of ["CPU", "MEM", "GPU", "DSK", "NET"]) {
    const choices = stats.filter(s => s.name === name);
    if (!choices.length) continue;
    if (room < limit[name]) break;
    selected.push(choices.reduce((a, b) => (parseFloat(b.value) > parseFloat(a.value) ? b : a)));
  }
  return selected;
}

interface LaneProps {
  m: Row; t: Palette; width: number; locked: boolean; menu: boolean; onMenu(): void; group: Row[]; panelActions: boolean;
  act(title: string, action: Action): void; jobs: Row[]; job(j: Row): ReactElement;
}

function Lane({ m, t, width, locked, menu, onMenu, group, panelActions, act, jobs, job }: LaneProps) {
  const [open, setOpen] = useState(false);
  const [hardware, setHardware] = useState(false);
  const onToggle = () => setOpen(!open);
  const onHardware = () => setHardware(!hardware);
  const h = m.host;
  const draining = m.badge === "draining";
  // As in the dashboard, an offline machine has no menu unless it sleeps
  // with a known time, has jobs turned off or is draining.
  const settable = !!h && (h.online || !!m.at || h.paused || draining);
  const dot = draining || h?.paused ? (t.dark ? "#86aee0" : "#3b6ea8") : m.highlight ? t.green : h?.readiness?.length ? t.amber : t.muted;
  // Leave the dot, the name and the ••• button their space. The same
  // thresholds as the dashboard's readings container and Herdr's lanes.
  const room = width - 50 - Math.min(m.title.length * 7.5, width * .32);
  let status: ReactElement;
  if (open && h?.online) {
    status = <Label t={t} muted size={t.size.sm}>{[h.os, h.coordinator && "Coordinator", draining && "draining"].filter(Boolean).join(" · ")}</Label>;
  } else if (!open && m.highlight && m.stats?.length) {
    const stats = summaryStats(m.stats, room);
    const compact = room < 306 && (room < 204 || stats.length > 2);
    status = (
      <View style={{ flexDirection: "row", alignItems: "center", gap: 12 }}>
        {stats.map(stat => (
          <View key={stat.name} accessible accessibilityLabel={[stat.name, stat.value, stat.hint].filter(Boolean).join(" · ")}
            style={{ flexDirection: "row", alignItems: "center", gap: 4 }}>
            <Label t={t} muted code size={11}>{stat.name}</Label>
            {room >= 86 ? <Spark stat={stat} width={compact ? 17 : 33} height={15} t={t} /> : null}
            <Label t={t} code size={11}>{stat.value.split(" · ")[0]}</Label>
          </View>
        ))}
      </View>
    );
  } else {
    status = <Label t={t} size={t.size.sm} color={h?.readiness?.length ? t.amber : t.muted}>{m.highlight ? (jobs.length ? "Running" : "Idle") : m.badge === "asleep" ? "Asleep" : m.badge}</Label>;
  }
  return (
    <View style={{ gap: 4, paddingVertical: 9, borderBottomWidth: 1, borderColor: t.border }}>
      <View style={{ flexDirection: "row", alignItems: "center", gap: 6, minHeight: 28 }}>
        <Pressable accessibilityRole="button" accessibilityLabel={(open ? "Hide details for " : "Show details for ") + m.title}
          onPress={onToggle} style={{ flex: 1, minWidth: 0, flexDirection: "row", alignItems: "center", gap: 6 }}>
          <Dot color={dot} />
          <Label t={t} bold style={{ flexShrink: 1 }}>{m.title}</Label>
          <View style={{ flex: 1 }} />
          {status}
        </Pressable>
        {h?.can_wake && !locked ? <Button t={t} small raised label="Wake" onPress={() => act("Wake", { kind: "wake", machine: m.title })} /> : null}
        {settable ? <Button t={t} small label="•••" accessibilityLabel={"Settings for " + m.title} onPress={onMenu} /> : null}
      </View>
      {menu && settable ? <MachineSettings m={m} t={t} locked={locked} group={group} panelActions={panelActions} act={act} /> : null}
      {(h?.readiness || []).map(item => <Label key={item} t={t} size={t.size.sm} color={t.amber} lines={0}>{item}</Label>)}
      {open && h && !h.online ? (
        <Label t={t} muted size={t.size.sm}>{[h.os, h.coordinator && "Coordinator", m.at && "Asleep since " + clock(m.at).slice(0, 5),
          h.auto_sleep && "Auto-sleep", h.interactive && "Interactive"].filter(Boolean).join(" · ")}</Label>
      ) : null}
      {open && h?.online ? (
        <>
          {m.stats?.length ? <History stats={m.stats} t={t} width={width} /> : null}
          {m.cores ? <Allocation kind="cpu" total={m.cores} jobs={jobs} m={m} t={t} width={width} /> : null}
          {m.total_mb ? <Allocation kind="memory" total={m.total_mb} jobs={jobs} m={m} t={t} width={width} /> : null}
          {(h.vram || []).filter(v => !v.reserved).map((v, i, cards) => {
            const free = Math.max(0, v.total_mb - v.used_mb - (v.held_mb || 0));
            const caption = memory(v.used_mb) + " of " + memory(v.total_mb) + " used" + (v.usage_only ? "" : " · " + memory(free) + " available");
            return (
              <Bar key={i} t={t} width={width} title={v.number ? "VRAM " + v.number : cards.length > 1 ? "VRAM " + (i + 1) : "VRAM"} caption={caption}>
                <View style={{ height: 10, width: `${Math.min(100, 100 * v.used_mb / v.total_mb)}%`, backgroundColor: "#31c9bd" }} />
                <View style={{ flex: 1 }} />
                {v.held_mb ? <Hatch percent={100 * v.held_mb / v.total_mb} t={t} /> : null}
              </Bar>
            );
          })}
          {h.metrics?.length ? (
            <>
              <View style={{ flexDirection: "row" }}>
                <Button t={t} small label={(hardware ? "▾ " : "▸ ") + "Hardware details"} onPress={onHardware} />
              </View>
              {hardware ? (
                <View style={{ flexDirection: "row", flexWrap: "wrap", gap: 8 }}>
                  {h.metrics.map(card => (
                    <View key={card.title} style={{ flexGrow: 1, flexBasis: 240, gap: 4, padding: 10, borderRadius: 8, borderWidth: 1, borderColor: t.border }}>
                      <View style={{ flexDirection: "row", gap: 7 }}>
                        <Label t={t} bold size={10}>{card.title.toUpperCase()}</Label>
                        <Label t={t} muted size={11} style={{ flex: 1, textAlign: "right" }}>{card.hint || ""}</Label>
                      </View>
                      {card.cores?.length ? <Label t={t} code size={11} lines={0}>{card.cores.map(v => Math.round(v) + "%").join(" ")}</Label> : null}
                      {(card.rings || []).map(r => <Label key={r.name} t={t} size={t.size.sm}>{[r.name, Math.round(r.used) + "%", r.hint].filter(Boolean).join(" · ")}</Label>)}
                      {(card.lines || []).map(line => <Label key={line} t={t} size={t.size.sm} lines={0}>{line}</Label>)}
                    </View>
                  ))}
                </View>
              ) : null}
            </>
          ) : null}
        </>
      ) : null}
      {jobs.map(job)}
      {(h?.pressure || []).map(text => <Label key={text} t={t} color={t.amber} lines={0}>{text}</Label>)}
    </View>
  );
}

function History({ stats, t, width }: { stats: Stat[]; t: Palette; width: number }) {
  const columns = Math.max(1, Math.min(stats.length, width <= 640 ? 2 : 5, Math.floor((width - 12) / 151)));
  return (
    <View style={{ flexDirection: "row", flexWrap: "wrap", rowGap: 8, paddingVertical: 7, paddingHorizontal: 9, borderWidth: 1, borderColor: t.border, borderRadius: 8 }}>
      {stats.map((stat, i) => (
        <View key={stat.name + i} accessible accessibilityLabel={[stat.name, stat.value, stat.hint].filter(Boolean).join(" · ")}
          style={{ width: `${100 / columns}%`, flexDirection: "row", alignItems: "center", gap: 5, paddingRight: 8 }}>
          <Label t={t} muted code size={9}>{stat.name}</Label>
          <Spark stat={stat} width={36} height={22} t={t} detailed />
          <View style={{ flex: 1, minWidth: 0 }}>
            <Label t={t} bold code size={10}>{stat.value}</Label>
            <Label t={t} muted code size={10}>{stat.hint || ""}</Label>
          </View>
        </View>
      ))}
    </View>
  );
}

function Bar({ t, width, title, caption, children }: { t: Palette; width: number; title: string; caption: string; children: ReactNode }) {
  const row = (
    <View style={{ flexDirection: "row", alignItems: "center", gap: 7 }}>
      <Label t={t} size={t.size.sm} style={{ width: 57 }}>{title}</Label>
      <View style={{ flex: 1, minWidth: 0, height: 10, borderRadius: 4, overflow: "hidden", backgroundColor: t.border, flexDirection: "row" }}>{children}</View>
      {width > 640 ? <Label t={t} muted size={11}>{caption}</Label> : null}
    </View>
  );
  if (width > 640) return row;
  return <View style={{ gap: 2 }}>{row}<Label t={t} muted size={11} style={{ marginLeft: 64 }}>{caption}</Label></View>;
}

function Allocation({ kind, total, jobs, m, t, width }: { kind: "cpu" | "memory"; total: number; jobs: Row[]; m: Row; t: Palette; width: number }) {
  const h = m.host!;
  const { widths, keep } = shares(kind, total, jobs, h);
  return (
    <Bar t={t} width={width} title={kind === "memory" ? "Memory" : "CPU"} caption={allocationCaption(kind, total, jobs, h)}>
      {widths.map((w, i) => w > 0 ? (
        <View key={i} style={{ height: 10, width: `${w}%`, backgroundColor: priorityColor(jobs[i].priority, t), borderRightWidth: 1, borderColor: t.surface }} />
      ) : null)}
      {keep > 0 ? <><View style={{ flex: 1 }} /><Hatch percent={keep} t={t} /></> : null}
    </Bar>
  );
}

function MachineSettings({ m, t, locked, group, panelActions, act }: {
  m: Row; t: Palette; locked: boolean; group: Row[]; panelActions: boolean; act(title: string, action: Action): void;
}) {
  const h = m.host!;
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const set = (setting: string, value: string) => ({ kind: "set", machine: m.title, setting, value }) as const;
  const toggle = (name: string, key: string, on: boolean, reason?: string) => (
    <View key={key} style={{ gap: 2 }}>
      <View style={{ flexDirection: "row", alignItems: "center", gap: 6 }}>
        <Label t={t} size={t.size.sm} style={{ flex: 1 }}>{name}</Label>
        {reason ? <Label t={t} muted size={t.size.sm}>Unavailable</Label>
          : <Button t={t} small label={on ? "On" : "Off"} disabled={locked} accessibilityLabel={"Turn " + name + (on ? " off" : " on")}
            style={{ backgroundColor: t.surface }} onPress={() => act("Turn " + name + (on ? " off" : " on"), set(key, on ? "off" : "on"))} />}
      </View>
      {reason ? <Label t={t} muted size={t.size.sm} lines={0}>{reason}</Label> : null}
    </View>
  );
  const adjust = (key: string, name: string, current: number) => {
    const draft = drafts[key] ?? "";
    return (
      <View key={key} style={{ flexDirection: "row", alignItems: "center", gap: 4 }}>
        <Label t={t} size={t.size.sm} style={{ flex: 1 }}>{name}</Label>
        <TextInput value={draft} onChangeText={v => setDrafts(d => ({ ...d, [key]: v }))} placeholder={String(current)}
          placeholderTextColor={t.muted} keyboardType="number-pad" accessibilityLabel={name}
          style={{ width: 58, height: 25, paddingHorizontal: 4, borderRadius: 4, backgroundColor: t.surface, color: t.text }} />
        <Button t={t} small label="Set" disabled={locked || !/^[0-9]{1,7}$/.test(draft.trim())}
          onPress={() => act("Set " + name + " to " + draft.trim(), set(key, draft.trim() + amounts[key]))} />
        <Button t={t} small label="Reset" disabled={locked} onPress={() => act("Reset " + name, set(key, "default"))} />
      </View>
    );
  };
  const vms: Record<string, string> = { windows_vms: "windows", macos_vms: "macos", linux_vm: "linux-vm" };
  const index = group.indexOf(m);
  return (
    <Card t={t} style={{ gap: 6 }}>
      {toggle("Take jobs", "jobs", !h.paused)}
      {toggle("Interactive", "interactive", h.interactive)}
      {adjust("interactive-cores", "Keep cores", h.keep_cores)}
      {adjust("interactive-mem", "Keep MB", h.keep_mem)}
      {!h.coordinator ? toggle("Submit jobs", "submit", h.submit) : null}
      {!h.coordinator ? toggle("Auto-sleep", "auto-sleep", h.auto_sleep, h.sleep_block) : null}
      {!h.coordinator && !h.sleep_block ? adjust("auto-sleep-after", "Idle minutes", Math.round(h.sleep_after / 60)) : null}
      {(h.runs || []).filter(c => vms[c.key]).map(c => toggle(c.label, vms[c.key], c.on, c.why_not))}
      <View style={{ flexDirection: "row", flexWrap: "wrap", gap: 6 }}>
        {h.online ? <Button t={t} small label="Check again" disabled={locked} style={{ backgroundColor: t.surface }}
          onPress={() => act("Check readiness", { kind: "check", machine: m.title })} /> : null}
        {h.online && !h.coordinator && !h.sleep_block ? <Button t={t} small label="Sleep" disabled={locked} style={{ backgroundColor: t.surface }}
          onPress={() => act("Request sleep", { kind: "sleep", machine: m.title })} /> : null}
        {panelActions && index > 0 ? <Button t={t} small label="↑" accessibilityLabel="Move up" disabled={locked}
          onPress={() => act("Move up", { kind: "move", machine: m.title, direction: "up" })} /> : null}
        {panelActions && index >= 0 && index < group.length - 1 ? <Button t={t} small label="↓" accessibilityLabel="Move down" disabled={locked}
          onPress={() => act("Move down", { kind: "move", machine: m.title, direction: "down" })} /> : null}
      </View>
    </Card>
  );
}

// Job states in the dashboard's colors.
function badgeColor(badge: string | undefined, t: Palette) {
  return badge === "done" ? t.green : badge === "failed" || badge === "lost" ? t.red : t.amber;
}

function JobCard({ j, t, width }: { j: Row; t: Palette; width: number }) {
  const [open, setOpen] = useState(false);
  const onPress = () => setOpen(!open);
  const recent = j.kind === "recent";
  const stripe = <View style={{ position: "absolute", left: 0, top: 0, width: 3, height: 32, borderRadius: 2, backgroundColor: priorityColor(j.priority, t) }} />;
  const hint = j.hint?.replace(/^wait /, "");
  const pressable = (body: ReactElement) => j.id ? (
    <Pressable accessibilityRole="button" accessibilityLabel={j.title + (open ? ", hide details" : ", show details")} onPress={onPress}>{body}</Pressable>
  ) : body;
  if (!open) {
    // Keep each collapsed job on one line, dropping optional fields at the
    // dashboard's container widths. Short names keep them longer.
    const short = j.title.length <= 16;
    const owner = width <= 329 || width <= 509 && !short ? 0 : width <= 659 ? Math.min(112, width * .22) : 140;
    const size = j.kind !== "queue" && !j.warning && width > 269 && (short || width > 399) && !(recent && width <= 369);
    // Narrow rows tighten their gaps and let the size columns shrink.
    const narrow = width <= 659;
    return pressable(
      <View style={{ borderRadius: 6, overflow: "hidden" }}>
        <View style={{ flexDirection: "row", alignItems: "center", height: 32, gap: narrow ? 6 : 10, paddingHorizontal: 10, borderRadius: 6, backgroundColor: t.wash }}>
          <Label t={t} style={{ flex: 1, fontWeight: "500" }}>{j.title}</Label>
          {owner ? <Label t={t} muted size={t.size.sm} style={{ width: owner, flexShrink: 1 }}>{j.who || ""}</Label> : null}
          {recent ? <Label t={t} size={11} color={badgeColor(j.badge, t)}>{j.badge}</Label> : null}
          {j.kind === "queue" ? <Label t={t} muted size={11} style={{ width: Math.min(155, width * .32) }}>{queueLabel(j)}</Label>
            : j.warning ? <Label t={t} color={t.amber} style={{ maxWidth: 155 }}>{width > 659 ? j.warning : "!"}</Label>
            : size ? (
              <>
                <Label t={t} muted code size={11} style={narrow ? undefined : { width: 65, textAlign: "right" }}>{ownSize(j) ? cores(j.cpu || 0) : "shared"}</Label>
                <Label t={t} muted code size={11} style={narrow ? undefined : { width: 40, textAlign: "right" }}>{ownSize(j) ? memory(j.memory || 0) : ""}</Label>
              </>
            ) : null}
          {hint ? <Label t={t} muted code size={11} style={{ width: 51, textAlign: "right" }}>{hint}</Label> : null}
        </View>
        {stripe}
      </View>,
    );
  }
  const stacked = width <= 640;
  return pressable(
    <View style={{ gap: 8, paddingHorizontal: 10, paddingVertical: 6, borderRadius: 6, backgroundColor: t.wash }}>
      <View style={{ flexDirection: "row", flexWrap: "wrap", alignItems: "center", gap: 6 }}>
        <View style={{ paddingHorizontal: 5, paddingVertical: 2, borderRadius: 4, backgroundColor: priorityColor(j.priority, t) }}>
          <Label t={t} code size={11} color="#14171c">{j.priority || ""}</Label>
        </View>
        <Label t={t} bold lines={0}>{j.title}</Label>
        {j.who ? <Label t={t} muted size={t.size.sm}>{j.who}</Label> : null}
        {(j.tags || []).map(tag => (
          <View key={tag} style={{ borderWidth: 1, borderColor: t.border, borderRadius: 4, paddingHorizontal: 5, paddingVertical: 2 }}>
            <Label t={t} muted size={10}>{tag}</Label>
          </View>
        ))}
      </View>
      <View style={{ flexDirection: "row", flexWrap: "wrap", gap: 10 }}>
        {recent ? <Label t={t} size={11} color={badgeColor(j.badge, t)}>{j.badge}</Label> : null}
        {j.wait_short || j.warning ? <Label t={t} muted size={11} lines={0}>{j.wait_short || j.warning}</Label> : null}
        {ownSize(j) ? <Label t={t} muted code size={11}>{cores(j.cpu || 0) + " " + memory(j.memory || 0)}</Label> : null}
        {hint ? <Label t={t} muted code size={11}>{hint}</Label> : null}
        {recent && j.at ? <Label t={t} muted code size={11}>{[j.machine, clock(j.at)].filter(Boolean).join(" · ")}</Label> : null}
      </View>
      <View style={{ gap: stacked ? 5 : 3, paddingHorizontal: 10, paddingVertical: 8, borderRadius: 6, backgroundColor: t.raised }}>
        {jobFields(j).map(([name, value], i) => (
          <View key={name + i} style={stacked ? { gap: 1 } : { flexDirection: "row", gap: 12 }}>
            {name ? <Label t={t} muted code size={11} style={{ width: 66 }}>{name}</Label> : null}
            <Label t={t} code size={11} lines={0} style={{ flex: stacked ? undefined : 1 }}>{value}</Label>
          </View>
        ))}
      </View>
    </View>,
  );
}

const filters: LogFilter[] = ["all", "done", "failed", "cancelled"];

function EventLog({ data, t, width, locked, ask }: { data: Snapshot; t: Palette; width: number; locked: boolean; ask: Ask }) {
  const log = data.log || [];
  const recent = log.filter(r => r.kind === "recent").length;
  // Open by default for a young fleet, as Herdr does. Once touched, it stays as chosen.
  const [touched, setTouched] = useState<boolean | null>(null);
  const expanded = touched ?? (recent > 0 && recent < 20);
  // The dashboard starts on failed jobs.
  const [filter, setFilter] = useState<LogFilter>("failed");
  const [query, setQuery] = useState("");
  const matches = filterLog(log, filter, query);
  const summary = logSummary(log, matches, filter);
  return (
    <View style={{ gap: 6, marginTop: 12, padding: 10, borderWidth: 1, borderColor: t.border, borderRadius: 8 }}>
      <Pressable accessibilityRole="button" onPress={() => setTouched(!expanded)} style={{ flexDirection: "row", alignItems: "center", gap: 6 }}>
        <Label t={t} bold>{(expanded ? "▾ " : "▸ ") + "Event log"}</Label>
        <Label t={t} muted size={11} style={{ flex: 1, textAlign: "right" }}>{summary}</Label>
      </Pressable>
      {expanded ? (
        <>
          <View style={[{ gap: 6 }, width > 640 && { flexDirection: "row", justifyContent: "space-between", alignItems: "center" }]}>
            <TextInput value={query} onChangeText={setQuery} placeholder="Filter by job, project, machine, agent…" placeholderTextColor={t.muted}
              accessibilityLabel="Filter the event log"
              style={[{ height: 30, paddingHorizontal: 8, borderRadius: 6, borderWidth: 1, borderColor: t.border, color: t.text }, width > 640 && { width: 250 }]} />
            <View style={{ flexDirection: "row", flexWrap: "wrap", gap: 4 }}>
              {filters.map(name => (
                <Button key={name} t={t} small label={name[0].toUpperCase() + name.slice(1)} onPress={() => setFilter(name)}
                  raised={filter === name} style={{ borderWidth: 1, borderColor: t.border }} />
              ))}
            </View>
          </View>
          {!matches.length ? <Label t={t} muted>No matching jobs</Label> : null}
          {matches.map(r => r.kind === "event" ? (
            <View key={"event-" + r.id} style={{ gap: 3, paddingVertical: 6 }}>
              <Label t={t} color={t.amber}>{r.title + " · " + clock(r.at ?? 0)}</Label>
              <Label t={t} lines={0}>{r.detail}</Label>
              {data.panel_actions && !locked ? (
                <View style={{ flexDirection: "row", gap: 6 }}>
                  {r.retryable ? <Button t={t} small raised label="Retry now" onPress={() => ask("Retry " + r.title + "?", { kind: "event", id: r.id!, action: "retry" })} /> : null}
                  <Button t={t} small raised label="Dismiss" onPress={() => ask("Dismiss " + r.title + "?", { kind: "event", id: r.id!, action: "dismiss" })} />
                </View>
              ) : null}
            </View>
          ) : (
            <JobCard key={"recent-" + r.id} j={r} t={t} width={width - 22} />
          ))}
        </>
      ) : null}
    </View>
  );
}
