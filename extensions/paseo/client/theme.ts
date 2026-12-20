import type { PluginTheme } from "@getpaseo/plugin";
import { Platform } from "react-native";

// Paseo supplies surfaces, text, borders and status colors. Priority colors
// are Takt's own, as in Herdr, and history charts use the web dashboard's.
export interface Palette {
  dark: boolean;
  surface: string;
  raised: string;
  border: string;
  text: string;
  muted: string;
  accent: string;
  onAccent: string;
  green: string;
  amber: string;
  red: string;
  chart: { blue: string; orange: string; teal: string };
  wash: string;
  size: { sm: number; base: number };
}

export function palette(theme: PluginTheme): Palette {
  const c = theme.colors;
  const hex = /^#[0-9a-f]{6}/i.test(c.surface0) ? c.surface0.slice(1, 7) : "";
  const [r, g, b] = hex ? [0, 2, 4].map(i => parseInt(hex.slice(i, i + 2), 16))
    : (c.surface0.match(/\d+(\.\d+)?/g) ?? ["255", "255", "255"]).map(Number);
  const dark = r * .299 + g * .587 + b * .114 < 135;
  const f = theme.fontSize;
  return {
    dark, surface: c.surface0, raised: c.surface1, border: c.border,
    text: c.foreground, muted: c.foregroundMuted, accent: c.accent, onAccent: c.accentForeground,
    green: c.statusSuccess, amber: c.statusWarning, red: c.statusDanger,
    // --oma-s2, --oma-s1 and --oma-s3 in dashboard.html.
    chart: dark ? { blue: "#60a5fa", orange: "#ff6233", teal: "#2dd4bf" } : { blue: "#2563eb", orange: "#ff4d1a", teal: "#0d9488" },
    wash: dark ? "#ffffff0b" : "#0000000a",
    size: { sm: f?.sm ?? 12, base: f?.base ?? 14 },
  };
}

// Keep job colors consistent across themes and between cards and allocation bars.
const priorities: Record<string, string> = { P0: "#ff6938", P1: "#63aafa", P2: "#31c9bd", P3: "#939aa8" };
export const priorityColor = (p: string | undefined, t: Palette) => priorities[p ?? ""] ?? t.muted;

export const mono = Platform.select({ ios: "Menlo", android: "monospace", default: "ui-monospace, Menlo, Consolas, monospace" });
