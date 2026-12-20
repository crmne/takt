import type { PluginClientContext } from "@getpaseo/plugin/client";
import { mark } from "./client/icons";
import { TaktScreen } from "./client/screen";
import { StatusRow } from "./client/status";

export default function contribute(client: PluginClientContext) {
  const cleanups = [
    client.addScreen({ id: "takt", title: "Takt", Component: TaktScreen }),
    client.addSidebarFooterItem({ id: "status", title: "Takt", Component: StatusRow }),
    client.addCommandCenterItem({
      id: "open", title: "Takt: Fleet and Accounts", icon: { svg: mark }, context: "global",
      onSelect({ openScreen }) {
        openScreen({ screenId: "takt" });
      },
    }),
  ];
  return () => cleanups.forEach(stop => stop());
}
