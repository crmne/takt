// Herdr's provider icons, one import each: Paseo bundles an SVG file as its
// markup. The Orca plugin carries the same files.
import amp from "./providers/amp.svg";
import antigravity from "./providers/antigravity.svg";
import claude from "./providers/claude.svg";
import codex from "./providers/codex.svg";
import copilot from "./providers/copilot.svg";
import cursor from "./providers/cursor.svg";
import grok from "./providers/grok.svg";
import opencode from "./providers/opencode.svg";
import pi from "./providers/pi.svg";
import { tinted } from "./svg";

// Codex keeps its colors, every other icon is a shape in the provider's tint.
const providerIcons: Record<string, string> = {
  codex, amp: tinted(amp), agy: tinted(antigravity), claude: tinted(claude), copilot: tinted(copilot),
  cursor: tinted(cursor), grok: tinted(grok), opencode: tinted(opencode), pi: tinted(pi),
};
export const providerIcon = (id: string) => providerIcons[id];

// The Takt mark (brand/final) for menus, and the Herdr mod's mark-dark.svg
// and mark-light.svg for the panel header.
export const mark = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32" fill="none" stroke-width="2.6" stroke-linecap="round"><path d="M5 24L9 12M11.5 24L15.5 12M24.5 24L28.5 12" stroke="currentColor"/><path d="M17 27L22.5 6" stroke="#ff7a2c"/></svg>`;

export const marks = {
  dark: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><defs><linearGradient id="takt-mark-dark" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#ff4d1a"/><stop offset="1" stop-color="#ffb23e"/></linearGradient></defs><path d="M5 24L9 12M11.5 24L15.5 12M24.5 24L28.5 12" stroke="#f3f1ea" stroke-width="2.6" stroke-linecap="round" fill="none"/><path d="M17 27L22.5 6" stroke="url(#takt-mark-dark)" stroke-width="2.6" stroke-linecap="round" fill="none"/></svg>`,
  light: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><defs><linearGradient id="takt-mark-light" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#ff4d1a"/><stop offset="1" stop-color="#ffb23e"/></linearGradient></defs><path d="M5 24L9 12M11.5 24L15.5 12M24.5 24L28.5 12" stroke="#141412" stroke-width="2.6" stroke-linecap="round" fill="none"/><path d="M17 27L22.5 6" stroke="url(#takt-mark-light)" stroke-width="2.6" stroke-linecap="round" fill="none"/></svg>`,
};
