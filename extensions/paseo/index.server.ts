import type { PluginServerContext } from "@getpaseo/plugin/server";
import { actionRpc, panelRpc } from "./shared/rpc";
import { action, panel } from "./server/takt";

export default function contribute(server: PluginServerContext) {
  server.handle(panelRpc, panel);
  server.handle(actionRpc, action);
  return () => {};
}
