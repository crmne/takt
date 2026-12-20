import type { PluginClientContext, PluginWorkspaceCommandContext, PluginWorkspaceLayout, PluginWorkspacePanelProps } from "@getpaseo/plugin/client";
import { usePaseo, useRpc, useWorkspaceLayout } from "@getpaseo/plugin/client";
import { z } from "zod";
import { mark } from "./client/icons";
import { TaktPanel } from "./client/panel";
import { actionRpc, panelRpc } from "./shared/rpc";

// The Herdr mod's props: a view, synthetic data, and whether the panel is
// docked, which shows the mark. Paseo passes them as strings.
const params = z.object({
  view: z.enum(["fleet", "accounts"]).optional(),
  demo: z.enum(["true", "false"]).optional(),
  docked: z.enum(["true", "false"]).optional(),
});
type Params = z.infer<typeof params>;

function Panel({ theme, host, workspaceId, tab, params: p }: PluginWorkspacePanelProps<Params>) {
  const load = useRpc(panelRpc);
  const run = useRpc(actionRpc);
  const paseo = usePaseo();
  const layout = useWorkspaceLayout(workspaceId);
  const demo = p.demo === "true";
  // Herdr has one docked panel for all spaces, and every other panel is its own.
  const panelKey = !p.view && !inMain(layout, tab.id) ? "docked" : workspaceId + " " + tab.id;
  // A host, a workspace or a data source of its own starts a fresh panel, as
  // Herdr resets on another space's machine.
  return (
    <TaktPanel key={[host.id, workspaceId, p.view, demo].join(" ")} host={host} theme={theme} workspaceId={workspaceId}
      view={p.view} demo={demo} docked={p.docked ? p.docked === "true" : !p.view} load={load} run={run} paseo={paseo} layout={layout} tabId={tab.id} panelKey={panelKey} />
  );
}

// A panel outside the main panes is in the Explorer, shown or not.
function inMain(layout: PluginWorkspaceLayout, tabId: string) {
  return layout.get().panes.some(p => p.kind === "main" && p.tabIds.includes(tabId));
}

// The mod's palette entries: Takt Accounts and Takt Fleet split the focused
// pane to the right, and Takt Sidebar adds or removes the docked panel,
// here in the workspace's Explorer. Their keywords are the words in mod.json.
function split(view: "accounts" | "fleet") {
  return ({ workspaceLayout }: PluginWorkspaceCommandContext) => {
    const pane = workspaceLayout.get().focusedPaneId;
    workspaceLayout.open({ panelId: "takt", params: { view } }, pane ? { intent: "new", placement: { type: "split", paneId: pane, side: "right" } } : { intent: "new" });
  };
}

function sidebar({ workspaceLayout }: PluginWorkspaceCommandContext) {
  const docked = workspaceLayout.get().tabs.find(tab => tab.panelId.endsWith("/takt") && !tab.params.view && tab.locations.includes("explorer") && !inMain(workspaceLayout, tab.id));
  if (docked) return workspaceLayout.close(docked.id);
  workspaceLayout.open({ panelId: "takt" }, { placement: { type: "explorer" } });
  workspaceLayout.explorer.show();
}

export default function contribute(client: PluginClientContext) {
  const cleanups = [
    client.addWorkspacePanel({ id: "takt", title: "Takt", icon: { svg: mark }, locations: ["explorer", "workspace"], minWidth: 260,
      params, identity: p => [p.view, p.demo, p.docked].join(" "), Component: Panel }),
    client.addCommandCenterItem({ id: "accounts", title: "Takt Accounts", keywords: ["usage", "switch", "limits"], icon: { svg: mark }, context: "workspace", onSelect: split("accounts") }),
    client.addCommandCenterItem({ id: "fleet", title: "Takt Fleet", keywords: ["jobs", "machines", "queue"], icon: { svg: mark }, context: "workspace", onSelect: split("fleet") }),
    client.addCommandCenterItem({ id: "sidebar", title: "Takt Sidebar", keywords: ["add", "toggle", "remove", "dock", "shared", "layout"], icon: { svg: mark }, context: "workspace", onSelect: sidebar }),
  ];
  return () => cleanups.forEach(stop => stop());
}
