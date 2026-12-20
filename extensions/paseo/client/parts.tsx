import type { ReactNode } from "react";
import { Pressable, Text, View, type StyleProp, type TextStyle, type ViewStyle } from "react-native";
import type { Meter, Stat } from "../shared/snapshot";
import { mono, type Palette } from "./theme";

export function Label({ t, children, muted, color, size, bold, code, lines = 1, style }: {
  t: Palette; children: ReactNode; muted?: boolean; color?: string; size?: number; bold?: boolean;
  code?: boolean; lines?: number; style?: StyleProp<TextStyle>;
}) {
  return (
    <Text numberOfLines={lines || undefined} style={[{
      color: color ?? (muted ? t.muted : t.text), fontSize: size ?? t.size.base,
      fontWeight: bold ? "600" : "400", fontFamily: code ? mono : undefined,
    }, style]}>{children}</Text>
  );
}

export function Button({ t, label, onPress, disabled, accent, raised, small, accessibilityLabel, style }: {
  t: Palette; label: ReactNode; onPress(): void; disabled?: boolean; accent?: boolean; raised?: boolean;
  small?: boolean; accessibilityLabel?: string; style?: StyleProp<ViewStyle>;
}) {
  return (
    <Pressable accessibilityRole="button" accessibilityLabel={accessibilityLabel} disabled={disabled} onPress={onPress}
      style={({ pressed }) => [{
        flexDirection: "row", alignItems: "center", justifyContent: "center", gap: 5,
        height: small ? 24 : 28, paddingHorizontal: small ? 7 : 10, borderRadius: 6,
        backgroundColor: accent ? t.accent : raised ? t.raised : "transparent",
        opacity: disabled ? 0.5 : pressed ? 0.7 : 1,
      }, style]}>
      {typeof label === "string"
        ? <Label t={t} size={t.size.sm} bold color={accent ? t.onAccent : undefined}>{label}</Label>
        : label}
    </Pressable>
  );
}

export function Dot({ color, size = 8 }: { color: string; size?: number }) {
  return <View style={{ width: size, height: size, borderRadius: size / 2, backgroundColor: color }} />;
}

export function Card({ t, children, style }: { t: Palette; children: ReactNode; style?: StyleProp<ViewStyle> }) {
  return <View style={[{ padding: 10, gap: 5, borderRadius: 8, backgroundColor: t.raised }, style]}>{children}</View>;
}

// A usage meter: the bar turns amber at 90%, ticks mark model allowances.
export function MeterBar({ m, tint, slim, t }: { m: Meter; tint: string; slim: boolean; t: Palette }) {
  const pct = Math.max(0, Math.min(100, m.used));
  const tone = pct >= 90 ? t.amber : tint;
  const detail = [m.name + " · " + pct.toFixed(1) + "% used", m.tooltip].filter(Boolean).join(" · ");
  return (
    <View accessible accessibilityLabel={detail} style={{ flexDirection: "row", alignItems: "center", gap: 7, height: 20 }}>
      <Label t={t} muted size={t.size.sm} style={{ width: slim ? 52 : 68 }}>{m.name}</Label>
      <View style={{ flex: 1, minWidth: 12, height: 5, borderRadius: 3, backgroundColor: t.border }}>
        <View style={{ height: 5, borderRadius: 3, width: `${pct}%`, backgroundColor: tone }} />
        {(m.markers || []).map(mark => (
          <View key={mark.name} style={{
            position: "absolute", top: -4, width: 3, height: 13, borderRadius: 2, backgroundColor: t.text,
            left: `${Math.min(98, Math.max(0, mark.used))}%`,
          }} />
        ))}
      </View>
      <Label t={t} size={t.size.sm} color={pct >= 90 ? tone : undefined} style={{ width: 36, textAlign: "right" }}>
        {Math.round(pct) + "%"}
      </Label>
      <Label t={t} muted size={t.size.sm} style={{ width: slim ? 48 : 62, textAlign: "right" }}>{m.hint || ""}</Label>
    </View>
  );
}

// Twenty samples of one reading, as in the web dashboard. Header readings
// stack user CPU, reads and downloads (blue) under system CPU, writes and
// uploads (orange). The detailed strip draws CPU orange over blue, and splits
// disk and network into reads above and writes below.
export function Spark({ stat, width, height, t, detailed = false }: { stat: Stat; width: number; height: number; t: Palette; detailed?: boolean }) {
  const io = stat.name === "DSK" || stat.name === "NET";
  const bar = detailed ? 2 : 1;
  const samples = (stat.samples || []).slice(-Math.floor((width + 1) / (bar + 1)));
  if (!samples.length) return <View style={{ width, height: 1, backgroundColor: t.border }} />;
  const c = t.chart;
  if (detailed && io) {
    const net = stat.name === "NET";
    const peak = Math.max(net ? 10240 : 524288, ...samples.flat()) * 1.08;
    const half = Math.floor(height / 2);
    const h = (n: number) => n ? Math.max(1, Math.round((half - 1) * n / peak)) : 0;
    return (
      <View style={{ width, height, flexDirection: "row", justifyContent: "flex-end", gap: 1 }}>
        {samples.map(([a, b], i) => (
          <View key={i} style={{ width: bar }}>
            <View style={{ height: half, justifyContent: "flex-end" }}>
              <View style={{ height: h(net ? b : a), backgroundColor: net ? c.blue : c.teal }} />
            </View>
            <View style={{ height: half }}><View style={{ height: h(net ? a : b), backgroundColor: c.orange }} /></View>
          </View>
        ))}
      </View>
    );
  }
  const scale = io ? Math.max(1, ...samples.map(([a, b]) => a + b)) : 100;
  const h = (n: number) => Math.max(0, Math.min(height, Math.round(height * n / scale)));
  const top = detailed ? c.blue : c.orange;
  const bottom = stat.name === "GPU" ? c.teal : detailed ? c.orange : c.blue;
  return (
    <View style={{ width, height, flexDirection: "row", alignItems: "flex-end", justifyContent: "flex-end", gap: 1 }}>
      {samples.map(([a, b], i) => (
        <View key={i} style={{ width: bar }}>
          <View style={{ height: Math.min(h(b), height - h(a)), backgroundColor: top }} />
          <View style={{ height: h(a), backgroundColor: bottom }} />
        </View>
      ))}
    </View>
  );
}

// Stripes for capacity kept free for interactive use or loading jobs.
export function Hatch({ percent, t }: { percent: number; t: Palette }) {
  return (
    <View style={{ width: `${percent}%`, flexDirection: "row", gap: 3, overflow: "hidden" }}>
      {Array.from({ length: Math.ceil(percent / 2) }, (_, i) => (
        <View key={i} style={{ width: 2, height: 10, backgroundColor: t.muted, opacity: 0.45 }} />
      ))}
    </View>
  );
}
