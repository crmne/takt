// The Herdr mod's building blocks (label, mono, button, meter, spark, ring,
// hatching and its switch rail) in React Native. Sizes and colors are the mod's.
import { Icon } from "@getpaseo/plugin/client/ui";
import { useId, useState, type ReactNode } from "react";
import { PixelRatio, Platform, Pressable, Text, View, type StyleProp, type TextStyle, type ViewStyle } from "react-native";
import type { Meter, Stat } from "../shared/snapshot";
import type { Palette } from "./theme";
import { lineHeight } from "./format";
import { ringSvg, withIDs } from "./svg";
import { tip as tipRef } from "./web";

// Herdr's code font, where the platform has it.
const monoFont = Platform.select({ ios: "Menlo", android: "monospace", default: "'JetBrains Mono', ui-monospace, Menlo, Consolas, monospace" });

// The mod's icons (extensions/herdr/desktop/mods/takt/icon-*.svg) and the Takt mark.
export const icons = {
  add: `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12h14M12 5v14"/></svg>`,
  clean: `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M19.5 3 13 11"/><path d="M10.2 9.6l4.7 3.8-1.4 1.8-4.8-3.8z"/><path d="M8.7 11.4c-.6 3-2.3 5.2-5.2 6.4l6.6 3.7c2.3-1.6 3.6-3.7 3.4-6.3"/><path d="M6.6 18.9l2-1.9M9.7 20.4l1.6-2.2"/></svg>`,
  settings: `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M10.3 5.0L10.5 2.5L13.5 2.5L13.7 5.0L15.7 5.8L17.6 4.2L19.8 6.4L18.2 8.3L19.0 10.3L21.5 10.5L21.5 13.5L19.0 13.7L18.2 15.7L19.8 17.6L17.6 19.8L15.7 18.2L13.7 19.0L13.5 21.5L10.5 21.5L10.3 19.0L8.3 18.2L6.4 19.8L4.2 17.6L5.8 15.7L5.0 13.7L2.5 13.5L2.5 10.5L5.0 10.3L5.8 8.3L4.2 6.4L6.4 4.2L8.3 5.8z"/><circle cx="12" cy="12" r="3"/></svg>`,
};

export function Svg({ svg, size, color }: { svg: string; size: number; color?: string }) {
  const id = useId();
  return <Icon icon={{ svg: withIDs(svg, id) }} size={size} color={color} />;
}

// label(): one truncated line.
export function Label({ t, children, size, color, weight, code, lines = 1, style, tip }: {
  t: Palette; children: ReactNode; size?: number; color?: string; weight?: "400" | "500" | "600";
  code?: boolean; lines?: number; style?: StyleProp<TextStyle>; tip?: string;
}) {
  const fontSize = size ?? (code ? 11 : 13);
  // An empty text keeps its line, as in GPUI.
  const line = lineHeight(fontSize, PixelRatio.get());
  return (
    <Text ref={tip === undefined ? undefined : tipRef(tip)} numberOfLines={lines || undefined} style={[{
      color: color ?? t.foreground, fontSize, lineHeight: line, minHeight: line, fontWeight: weight ?? "400",
      fontFamily: code ? monoFont : undefined, minWidth: 0,
    }, style]}>{children}</Text>
  );
}

// button(): 25 high, 12px medium text, the theme's hover.
export function Button({ t, label, onPress, color, bg, style, size = 12, weight = "500", accessibilityLabel, tip }: {
  t: Palette; label: ReactNode | ((over: boolean) => ReactNode); onPress(): void; color?: string; bg?: string;
  style?: StyleProp<ViewStyle>; size?: number; weight?: "500" | "600"; accessibilityLabel?: string; tip?: string;
}) {
  const [over, setOver] = useState(false);
  return (
    <Pressable ref={tip === undefined ? undefined : tipRef(tip)} accessibilityRole="button" accessibilityLabel={accessibilityLabel} onPress={onPress}
      onHoverIn={() => setOver(true)} onHoverOut={() => setOver(false)}
      style={[{ flexShrink: 0, flexDirection: "row", alignItems: "center", justifyContent: "center", borderRadius: 6,
        paddingHorizontal: 8, height: 25, backgroundColor: over ? t.hover : bg }, style]}>
      {typeof label === "string"
        ? <Label t={t} size={size} weight={weight} color={over ? t.foreground : color}>{label}</Label>
        : typeof label === "function" ? label(over) : label}
    </Pressable>
  );
}

// The 25×14 rail the mod draws inside Herdr's Switch.
export function Rail({ t, on }: { t: Palette; on: boolean }) {
  return (
    <View style={{ width: 25, height: 14, paddingHorizontal: 2, borderRadius: 7, flexDirection: "row", alignItems: "center",
      justifyContent: on ? "flex-end" : "flex-start", backgroundColor: on ? t.accent : t.muted }}>
      <View style={{ width: 10, height: 10, borderRadius: 5, backgroundColor: t.surface }} />
    </View>
  );
}

export function Dot({ color, size = 8 }: { color: string; size?: number }) {
  return <View style={{ width: size, height: size, borderRadius: size / 2, backgroundColor: color, flexShrink: 0 }} />;
}

export function MeterBar({ m, tint, slim, t }: { m: Meter; tint: string; slim: boolean; t: Palette }) {
  const pct = Math.max(0, Math.min(100, m.used));
  const tone = pct >= 90 ? t.amber : tint;
  const title = [m.name + " · " + pct.toFixed(1) + "% used", m.tooltip].filter(Boolean).join(" · ");
  return (
    <View ref={tipRef(title)} accessible accessibilityLabel={title}
      style={{ flexDirection: "row", alignItems: "center", gap: 7, height: 20 }}>
      <Label t={t} size={11.5} color={t.muted} style={{ width: slim ? 48 : 65 }}>{m.name}</Label>
      <View style={{ flex: 1, minWidth: 12, height: 5, borderRadius: 3, backgroundColor: t.border }}>
        <View style={{ height: 5, borderRadius: 3, width: `${pct}%`, backgroundColor: tone }} />
        {(m.markers || []).map(mark => (
          <View key={mark.name} style={{ position: "absolute", top: -4, width: 3, height: 13, borderRadius: 2,
            backgroundColor: t.foreground, left: `${Math.min(98, Math.max(0, mark.used))}%` }} />
        ))}
      </View>
      <Label t={t} size={11.5} color={pct >= 90 ? tone : t.foreground} style={{ width: 34, textAlign: "right" }}>{Math.round(pct) + "%"}</Label>
      <Label t={t} size={11.5} color={t.muted} style={{ width: slim ? 46 : 62, textAlign: "right" }}>{m.hint || ""}</Label>
    </View>
  );
}

// spark(): a reading's last samples. Clipped, as in the mod, so a row of
// rounded-up bars never grows over its label.
export function Spark({ stat, t, compact, detailed = false }: { stat: Stat; t: Palette; compact: boolean; detailed?: boolean }) {
  const io = stat.name === "DSK" || stat.name === "NET";
  const width = detailed ? (compact ? 21 : io || stat.name === "GPU" ? 36 : 42) : (compact ? 17 : 33);
  const h = detailed ? 22 : 15;
  const bar = detailed ? 2 : 1;
  const samples = (stat.samples || []).slice(-Math.floor((width + 1) / (bar + 1)));
  if (!samples.length) return <View style={{ height: 1, width, backgroundColor: t.border }} />;
  const chart: ViewStyle = { width, height: h, flexDirection: "row", justifyContent: "flex-end", alignItems: "flex-end", gap: 1, flexShrink: 0, overflow: "hidden" };
  if (detailed && io) {
    // Match the web strip: reads and uploads above, writes and downloads below.
    const floor = stat.name === "DSK" ? 524288 : 10240;
    const peak = Math.max(floor, ...samples.flat()) * 1.08;
    const height = (n: number) => n ? Math.max(1, Math.round(10 * n / peak)) : 0;
    const net = stat.name === "NET";
    return (
      <View style={chart}>
        {samples.map(([a, b], i) => (
          <View key={i} style={{ width: bar, flexShrink: 0 }}>
            <View style={{ height: 11, justifyContent: "flex-end" }}><View style={{ height: height(net ? b : a), backgroundColor: net ? "#66a8f3" : "#31c9bd" }} /></View>
            <View style={{ height: 11 }}><View style={{ height: height(net ? a : b), backgroundColor: "#ff743e" }} /></View>
          </View>
        ))}
      </View>
    );
  }
  const scale = io ? Math.max(1, ...samples.map(([a, b]) => a + b)) : 100;
  const height = (n: number) => Math.max(0, Math.min(h, Math.round(h * n / scale)));
  return (
    <View style={chart}>
      {samples.map(([a, b], i) => (
        <View key={i} style={{ width: bar, flexShrink: 0 }}>
          <View style={{ height: Math.min(height(b), h - height(a)), backgroundColor: detailed ? "#66a8f3" : "#ff743e" }} />
          <View style={{ height: height(a), backgroundColor: stat.name === "GPU" ? "#31c9bd" : detailed ? "#ff743e" : "#66a8f3" }} />
        </View>
      ))}
    </View>
  );
}

// ring(): the share in use as an arc over a full circle.
export function Ring({ percent, size, t }: { percent: number; size: number; t: Palette }) {
  return (
    <View style={{ width: size, height: size, flexShrink: 0 }}>
      <Svg svg={ringSvg(percent, size, t)} size={size} />
      {size > 24 ? (
        <View style={{ position: "absolute", inset: 0, alignItems: "center", justifyContent: "center" }}>
          <Label t={t} size={12} weight="600">{Math.round(percent) + "%"}</Label>
        </View>
      ) : null}
    </View>
  );
}

// hatching(): 2px stripes, as many as fill the kept share of a row this wide.
export function Hatch({ keep, width, t }: { keep: number; width: number; t: Palette }) {
  return (
    <View ref={tipRef("Reserved capacity")} accessibilityLabel="Reserved capacity" style={{ width: `${keep}%`, flexShrink: 0, flexDirection: "row", gap: 3, overflow: "hidden" }}>
      {Array.from({ length: Math.ceil(width * keep / 500) }, (_, i) => (
        <View key={i} style={{ width: 2, height: 10, flexShrink: 0, backgroundColor: t.muted, opacity: 0.45 }} />
      ))}
    </View>
  );
}
