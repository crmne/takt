import type { PluginPanelTarget, PluginTabPlacement, PluginWorkspaceLayout } from "@getpaseo/plugin/client";

// Opens a tab beside Takt, as a Herdr tab leaves the docked panel in view: in
// another main pane, or in a new one when Takt has the only one.
export function openBeside(layout: Pick<PluginWorkspaceLayout, "get" | "open" | "move">, takt: string, target: PluginPanelTarget) {
  const { panes } = layout.get();
  const own = panes.find(p => p.tabIds.includes(takt));
  const main = panes.filter(p => p.kind === "main"), other = main.find(p => p !== own);
  const placement: PluginTabPlacement | undefined = other ? { type: "pane", paneId: other.id }
    : main[0] && { type: "split", paneId: main[0].id, side: "right" };
  const tab = layout.open(target, placement && { placement });
  // Paseo may have given a new terminal its tab already, in the focused pane.
  // open() then shows that one where it is.
  if (placement && own && tab.paneId === own.id) layout.move(tab.tabId, placement);
}
