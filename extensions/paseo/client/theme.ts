import type { PluginTheme } from "@getpaseo/plugin";

// palette() in the Herdr mod (extensions/herdr/desktop/mods/takt/main.js):
// Paseo supplies the surfaces, text, borders and accent, as Herdr supplies its
// own. Status, provider, priority and chart colors are Takt's.
export const providers = ["claude", "codex", "pi", "opencode", "copilot", "grok", "agy", "cursor", "amp"];

export interface Palette {
  dark: boolean;
  surface: string;
  background: string;
  raised: string;
  hover: string;
  border: string;
  foreground: string;
  muted: string;
  accent: string;
  green: string;
  amber: string;
  tint(id: string | undefined): string;
}

export function palette(theme: PluginTheme): Palette {
  const c = theme.colors;
  const hex = /^#[0-9a-f]{6}/i.test(c.surface0) ? c.surface0.slice(1, 7) : "";
  const rgb = hex ? (hex.match(/../g) ?? []).map(x => parseInt(x, 16))
    : (c.surface0.match(/\d+(\.\d+)?/g) ?? ["255", "255", "255"]).map(Number);
  const dark = rgb[0] * .299 + rgb[1] * .587 + rgb[2] * .114 < 135;
  const t = {
    dark, surface: c.surface0, background: c.surface0, raised: c.surface1, hover: c.surface2,
    border: c.border, foreground: c.foreground, muted: c.foregroundMuted, accent: c.accent,
  };
  const colors = dark
    ? ["#f69a71", "#87acf9", t.foreground, "#bca4fe", t.foreground, t.foreground, "#62ccab"]
    : ["#bd5128", "#3064ca", t.foreground, "#7249cc", t.foreground, t.foreground, "#037c61"];
  return { ...t, green: dark ? "#73d6a4" : "#097347", amber: dark ? "#ffb360" : "#ab5205",
    tint: id => colors[providers.indexOf(id ?? "")] ?? t.accent };
}

// Keep job colors consistent across themes and between cards and allocation bars.
const priorities: Record<string, string> = { P0: "#ff6938", P1: "#63aafa", P2: "#31c9bd", P3: "#939aa8" };
export const priorityColor = (p: string | undefined, t: Palette) => priorities[p ?? ""] || t.muted;
