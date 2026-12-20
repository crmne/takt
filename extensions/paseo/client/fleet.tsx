// Fleet's rows, ported from the Herdr mod's module functions (expandedJob,
// jobCard, allocation, vramBar, historyStrip, drawer, lane) under the same names.
import { Pressable, View } from "react-native";
import { useState, type ReactElement, type ReactNode } from "react";
import type { Row, Stat, VRAMBar } from "../shared/snapshot";
import { allocationCaption, clock, jobColumns, jobFields, jobInfo, machineNotes, memory, queueLabel, reasonWidth, shares, statSpace, summaryStats } from "./format";
import { Button, Dot, Hatch, Label, Ring, Spark } from "./parts";
import { priorityColor, type Palette } from "./theme";
import type { Takt } from "./panel";
import { tip } from "./web";

const wash = (t: Palette) => (t.dark ? "#ffffff0b" : "#0000000a");
const stripe = (j: Row, t: Palette) => (
  <View style={{ position: "absolute", left: 0, top: 0, width: 3, height: 32, borderRadius: 2, backgroundColor: priorityColor(j.priority, t) }} />
);
const mono = (t: Palette, text: ReactNode, style?: object, color?: string, size?: number, weight?: "600") => (
  <Label t={t} code size={size} color={color} weight={weight} style={style}>{text}</Label>
);

export function expandedJob(j: Row, width: number, t: Palette) {
  const stacked = width <= 640;
  const line = (
    <View style={[{ flexDirection: "row", flexWrap: "wrap", alignItems: "center", gap: 6 }, !stacked && { flex: 1, minWidth: 0 }]}>
      <View style={{ paddingHorizontal: 5, paddingVertical: 2, borderRadius: 4, backgroundColor: priorityColor(j.priority, t) }}>
        {mono(t, j.priority, undefined, "#14171c")}
      </View>
      <Label t={t} weight="600" lines={0}>{j.title}</Label>
      {j.who ? <Label t={t} size={12} color={t.muted} lines={0}>{j.who}</Label> : null}
      {(j.tags || []).map(tag => (
        <View key={tag} style={{ borderWidth: 1, borderColor: t.border, borderRadius: 4, paddingHorizontal: 5, paddingVertical: 2 }}>
          <Label t={t} size={10} color={t.muted}>{tag}</Label>
        </View>
      ))}
    </View>
  );
  const meta = (
    <View style={{ flexDirection: "row", flexWrap: "wrap", alignItems: "center", gap: 10 }}>
      {j.kind === "recent" ? <Label t={t} size={11} color={j.badge === "done" ? t.green : t.amber}>{j.badge}</Label> : null}
      {j.wait_short || j.warning ? <Label t={t} size={11} color={t.muted} lines={0}>{j.wait_short || j.warning}</Label> : null}
      {!j.job?.shares && (j.memory || j.measured_mem)
        ? mono(t, +(j.cpu || 0).toFixed(1) + (j.cpu === 1 ? " core " : " cores ") + memory(j.memory || 0), undefined, t.muted) : null}
      {j.hint ? mono(t, j.hint.replace(/^wait /, ""), undefined, t.muted) : null}
      {j.kind === "recent" && j.at ? mono(t, [j.machine, clock(j.at)].filter(Boolean).join(" · "), undefined, t.muted) : null}
    </View>
  );
  return (
    <View style={{ gap: 8, paddingHorizontal: 10, paddingVertical: 6, borderRadius: 6, backgroundColor: wash(t) }}>
      <View style={stacked ? { gap: 8 } : { flexDirection: "row", alignItems: "center", gap: 10 }}>{line}{meta}</View>
      <View style={{ gap: stacked ? 5 : 3, paddingHorizontal: 10, paddingVertical: 8, borderRadius: 6, backgroundColor: t.raised }}>
        {jobFields(j).map(([name, value], i) => (
          <View key={name + i} style={stacked ? { gap: 1 } : { flexDirection: "row", gap: 12, alignItems: "flex-start" }}>
            {name ? mono(t, name, { width: 60, flexShrink: 0 }, t.muted) : null}
            <Label t={t} code lines={0} style={stacked ? undefined : { flex: 1 }}>{value}</Label>
          </View>
        ))}
      </View>
      {stripe(j, t)}
    </View>
  );
}

// The collapsed row hovers like a Herdr row.
function JobLine({ j, width, t }: { j: Row; width: number; t: Palette }) {
  const [over, setOver] = useState(false);
  const columns = jobColumns(j, width);
  const recent = j.kind === "recent";
  return (
    <View ref={tip(jobInfo(j).join("\n"))} onPointerEnter={() => setOver(true)} onPointerLeave={() => setOver(false)}>
      <View style={{ flexDirection: "row", alignItems: "center", height: 32, gap: 10, paddingHorizontal: 10, borderRadius: 6, backgroundColor: over ? t.hover : wash(t) }}>
        <Label t={t} weight="500" style={{ flex: 1 }}>{j.title}</Label>
        {columns.owner ? <Label t={t} size={12} color={t.muted} style={{ width: columns.owner }}>{j.who || ""}</Label> : null}
        {recent ? <Label t={t} size={11} color={j.badge === "done" ? t.green : t.amber}>{j.badge}</Label> : null}
        {j.kind === "queue" ? <Label t={t} size={11} color={t.muted} style={{ width: reasonWidth(width), flexShrink: 0 }}>{queueLabel(j)}</Label>
          : j.warning ? <Label t={t} color={t.amber} style={{ maxWidth: 160 }}>{width >= 560 ? j.warning : "!"}</Label>
          : columns.size ? (
            <>
              {mono(t, j.memory ? +(j.cpu || 0).toFixed(1) + (j.cpu === 1 ? " core" : " cores") : "shared", { width: 65, textAlign: "right" }, t.muted)}
              {mono(t, j.memory ? memory(j.memory) : "", { width: 40, textAlign: "right" }, t.muted)}
            </>
          ) : null}
        {j.hint ? mono(t, j.hint.replace(/^wait /, ""), { width: 51, flexShrink: 0, textAlign: "right" }, t.muted) : null}
      </View>
      {stripe(j, t)}
    </View>
  );
}

export function jobCard(j: Row, width: number, t: Palette) {
  return <JobLine j={j} width={width} t={t} />;
}

function Bar({ t, width, title, caption, children, code = false, label = "" }: {
  t: Palette; width: number; title: string; caption: string; children: ReactNode; code?: boolean; label?: string;
}) {
  const head = <Label t={t} size={12} style={{ width: 57 }}>{title}</Label>;
  // GPUI clips to the rectangle: the track has round corners, its fill square ones.
  const track = (
    <View style={{ flex: 1, minWidth: 0, height: 10, overflow: "hidden", flexDirection: "row" }}>
      <View style={{ position: "absolute", inset: 0, borderRadius: 4, backgroundColor: t.border }} />
      {children}
    </View>
  );
  // A label covers the whole bar. Without one, only the caption has a tooltip.
  const text = <Label t={t} code={code} size={11} color={t.muted} tip={label ? undefined : caption}>{caption}</Label>;
  if (width <= 640) {
    return (
      <View style={{ gap: 2 }}>
        <View ref={tip(label)} accessible={!!label} accessibilityLabel={label} style={{ flexDirection: "row", alignItems: "center", gap: 7 }}>{head}{track}</View>
        <View style={{ marginLeft: 64 }}>{text}</View>
      </View>
    );
  }
  return <View ref={tip(label)} accessible={!!label} accessibilityLabel={label} style={{ flexDirection: "row", alignItems: "center", gap: 7 }}>{head}{track}{text}</View>;
}

export function allocation(key: "cpu" | "memory", total: number, jobs: Row[], m: Row, width: number, t: Palette) {
  const h = m.host!;
  const { widths, keep } = shares(key, total, jobs, h);
  return (
    <Bar key={key} t={t} width={width} title={key === "memory" ? "Memory" : "CPU"} caption={allocationCaption(key, total, jobs, h)}>
      {widths.map((value, i) => value > 0 ? (
        <View key={i} ref={tip(jobs[i].title + " · " + jobs[i].detail)} accessibilityLabel={jobs[i].title + " · " + jobs[i].detail}
          style={{ flexShrink: 0, height: 10, width: `${value}%`, backgroundColor: priorityColor(jobs[i].priority, t), borderRightWidth: 1, borderColor: t.surface }} />
      ) : null)}
      {keep > 0 ? <><View style={{ flex: 1 }} /><Hatch keep={keep} width={width} t={t} /></> : null}
    </Bar>
  );
}

export function vramBar(card: VRAMBar, index: number, count: number, width: number, t: Palette) {
  const total = card.total_mb, held = card.held_mb || 0;
  const free = Math.max(0, total - card.used_mb - held);
  const title = card.number ? "VRAM " + card.number : count > 1 ? "VRAM " + (index + 1) : "VRAM";
  const caption = memory(card.used_mb) + " of " + memory(total) + " used" + (card.usage_only ? "" : " · " + memory(free) + " available");
  return (
    <Bar key={"vram" + index} t={t} width={width} title={title} caption={caption} code
      label={[card.name, caption, held && memory(held) + " kept free or held for loading jobs"].filter(Boolean).join(" · ")}>
      <View style={{ height: 10, width: `${Math.min(100, 100 * card.used_mb / total)}%`, backgroundColor: "#31c9bd" }} />
      <View style={{ flex: 1 }} />
      {held ? <Hatch keep={100 * held / total} width={width} t={t} /> : null}
    </Bar>
  );
}

// Keep the full set of histories above the bars, including devices
// that do not fit in the machine heading. Each row has fixed columns.
export function historyStrip(stats: Stat[], width: number, t: Palette, close: () => void) {
  const columns = Math.max(1, Math.min(stats.length, width <= 640 ? 2 : 5, Math.floor((width - 12) / 151)));
  const compact = (width - 20) / columns < 175;
  const rows: ReactElement[] = [];
  for (let i = 0; i < stats.length; i += columns) {
    const cells: ReactElement[] = [];
    for (let k = 0; k < columns; k++) {
      const stat = stats[i + k];
      if (!stat) { cells.push(<View key={k} style={{ flex: 1 }} />); continue; }
      const text = [stat.name, stat.value, stat.hint].filter(Boolean).join(" · ");
      cells.push(
        <View key={k} ref={tip(text)} accessible accessibilityLabel={text}
          style={{ flex: 1, minWidth: 0, flexDirection: "row", gap: 5, alignItems: "center" }}>
          <View>{[...stat.name].map((c, n) => <View key={n} style={{ height: 9 }}><Label t={t} size={8} color={t.muted}>{c}</Label></View>)}</View>
          <Spark stat={stat} t={t} compact={compact} detailed />
          <View style={{ flex: 1, minWidth: 0 }}>
            {mono(t, stat.value, undefined, undefined, 10, "600")}
            {mono(t, stat.hint || "", undefined, t.muted, 10)}
          </View>
        </View>,
      );
    }
    rows.push(<View key={i} style={{ flexDirection: "row", gap: 10 }}>{cells}</View>);
  }
  return (
    <Pressable key="history" accessibilityRole="button" accessibilityLabel="Hide details" onPress={close}
      style={{ gap: 8, paddingVertical: 7, paddingHorizontal: 9, borderWidth: 1, borderColor: t.border, borderRadius: 8 }}>
      {rows}
    </Pressable>
  );
}

export function drawer(cards: NonNullable<NonNullable<Row["host"]>["metrics"]>, width: number, t: Palette) {
  const cols = width <= 640 ? 1 : Math.max(1, Math.floor((width - 16) / 270));
  const rows: ReactElement[] = [];
  for (let i = 0; i < cards.length; i += cols) {
    rows.push(
      <View key={i} style={{ flexDirection: "row", alignItems: "flex-start", gap: 10 }}>
        {cards.slice(i, i + cols).map((card, k) => (
          <View key={k} style={{ flex: 1, minWidth: 0, gap: 8, padding: 10, borderWidth: 1, borderColor: t.border, backgroundColor: t.surface, borderRadius: 8 }}>
            <View style={{ flexDirection: "row", alignItems: "center", gap: 7 }}>
              <Label t={t} size={10} weight="600">{card.title.toUpperCase()}</Label>
              <Label t={t} size={12} color={t.muted} style={{ flex: 1, textAlign: "right" }} tip={card.hint || ""}>{card.hint || ""}</Label>
            </View>
            {card.cores?.length ? (
              <View style={{ flexDirection: "row", flexWrap: "wrap", gap: 4 }}>
                {card.cores.map((v, k) => <View key={k} ref={tip("Core " + k + " · " + Math.round(v) + "%")} accessibilityLabel={"Core " + k + " · " + Math.round(v) + "%"}><Ring percent={v} size={16} t={t} /></View>)}
              </View>
            ) : null}
            {card.rings?.length ? (
              <View style={{ flexDirection: "row", flexWrap: "wrap", justifyContent: "space-around", gap: 5 }}>
                {card.rings.map((r, k) => (
                  <View key={k} style={{ gap: 3, alignItems: "center" }}>
                    <Ring percent={r.used} size={56} t={t} />
                    <Label t={t} size={11}>{r.name}</Label>
                    <Label t={t} size={10} color={t.muted}>{r.hint || ""}</Label>
                  </View>
                ))}
              </View>
            ) : null}
            {(card.lines || []).map((line, k) => <Label key={k} t={t} size={12} lines={0}>{line}</Label>)}
          </View>
        ))}
      </View>,
    );
  }
  return <View key="drawer" style={{ gap: 8, borderRadius: 10, borderWidth: 1, borderColor: t.border, padding: 10 }}>{rows}</View>;
}

export function lane(panel: Takt, machine: Row, jobs: Row[], width: number, t: Palette) {
  const h = machine.host;
  const open = panel.drawers.has(machine.title);
  const draining = machine.badge === "draining";
  const dot = draining || h?.paused ? (t.dark ? "#86aee0" : "#3b6ea8") : machine.highlight ? t.green : h?.readiness?.length ? t.amber : t.muted;
  const toggle = () => {
    if (open) panel.drawers.delete(machine.title);
    else panel.drawers.add(machine.title);
    panel.notify();
  };
  let status: ReactElement;
  if (open && h?.online) {
    status = <Label t={t} size={12} color={t.muted}>{[h.os, h.coordinator && "Coordinator", draining && "draining"].filter(Boolean).join(" · ")}</Label>;
  } else if (!open && machine.highlight && machine.stats?.length) {
    const room = statSpace(width, machine.title);
    const stats = summaryStats(machine.stats, room);
    const compact = room < 306 && (room < 204 || stats.length > 2);
    status = (
      <View style={{ flexShrink: 0, flexDirection: "row", alignItems: "center", gap: 12 }}>
        {stats.map(stat => {
          const text = [stat.name, stat.value, stat.hint].filter(Boolean).join(" · ");
          return <View key={stat.name} ref={tip(text)} accessible accessibilityLabel={text}
            style={{ flexShrink: 0, flexDirection: "row", gap: 4, alignItems: "center" }}>
            {mono(t, stat.name, { flexShrink: 0 }, t.muted)}
            {room >= 86 ? <Spark stat={stat} t={t} compact={compact} /> : null}
            {mono(t, stat.value.split(" · ")[0], { flexShrink: 0, width: stat.name === "NET" ? 84 : stat.name === "DSK" ? 74 : 28 })}
          </View>;
        })}
      </View>
    );
  } else {
    status = <Label t={t} size={12} color={h?.readiness?.length ? t.amber : t.muted}>{machine.highlight ? jobs.length ? "Running" : "Idle" : machine.badge}</Label>;
  }
  const label = [machine.title, h?.os, h?.coordinator && "Coordinator", h?.overflow && "Overflow worker", open ? "Hide details" : "Show details"].filter(Boolean).join(" · ");
  const cards = (h?.vram || []).filter(v => !v.reserved);
  const showHardware = panel.hardware.has(machine.title);
  return (
    <View key={"lane-" + machine.title} style={{ gap: 4, paddingVertical: 9, borderBottomWidth: 1, borderColor: t.border }}>
      <View onPointerEnter={() => { panel.hovered = machine.title; panel.notify(); }}
        onPointerLeave={() => { if (panel.hovered === machine.title) panel.hovered = null; panel.notify(); }}
        style={{ flexDirection: "row", alignItems: "center", gap: 6, height: 28 }}>
        <Pressable ref={tip(label)} accessibilityRole="button" accessibilityLabel={label} onPress={toggle}
          style={{ flex: 1, minWidth: 0, flexDirection: "row", alignItems: "center", gap: 6 }}>
          <Dot color={dot} />
          <Label t={t} weight="600" size={14} style={{ flex: 1 }}>{machine.title}</Label>
          {status}
        </Pressable>
        {h?.can_wake && !panel.demo && (open || panel.hovered === machine.title)
          ? <Button t={t} label="Wake" onPress={() => panel.machineAction(machine, "Wake", { kind: "wake", machine: machine.title })} /> : null}
        {h ? <Button t={t} label="•••" color={t.muted} accessibilityLabel="Machine settings" tip="Machine settings" onPress={() => { panel.openMenu(machine); panel.notify(); }} /> : null}
      </View>
      {panel.menu === machine.title && h ? panel.settings(machine, t) : null}
      {h?.upgrade ? <Label t={t} size={12} color={t.muted}>{h.upgrade}</Label> : null}
      {machineNotes(h, open).map((item, i) => <Label key={i} t={t} size={12} color={t.amber} lines={0}>{item}</Label>)}
      {open && h && !h.online ? (() => {
        const info = [h.os, h.coordinator && "Coordinator", machine.at && "Asleep since " + clock(machine.at).slice(0, 5),
          h.auto_sleep && "Auto-sleep", h.interactive && "Interactive"].filter(Boolean);
        return info.length ? <Label t={t} size={12} color={t.muted} lines={0}>{info.join(" · ")}</Label> : null;
      })() : null}
      {open && h?.online ? (
        <>
          {machine.stats?.length ? historyStrip(machine.stats, width, t, () => { panel.drawers.delete(machine.title); panel.notify(); }) : null}
          {machine.cores ? allocation("cpu", machine.cores, jobs, machine, width, t) : null}
          {machine.total_mb ? allocation("memory", machine.total_mb, jobs, machine, width, t) : null}
          {cards.map((v, i) => vramBar(v, i, cards.length, width, t))}
          {h.metrics?.length ? (
            <>
              <View style={{ flexDirection: "row" }}>
                <Button t={t} label={(showHardware ? "▾ " : "▸ ") + "Hardware details"} color={t.muted} onPress={() => {
                  if (showHardware) panel.hardware.delete(machine.title);
                  else panel.hardware.add(machine.title);
                  panel.notify();
                }} />
              </View>
              {showHardware ? drawer(h.metrics, width, t) : null}
            </>
          ) : null}
        </>
      ) : null}
      {jobs.map((j, i) => panel.job(j, i, t, width))}
      {(h?.pressure || []).map((text, i) => <Label key={i} t={t} color={t.amber} lines={0}>{text}</Label>)}
    </View>
  );
}

