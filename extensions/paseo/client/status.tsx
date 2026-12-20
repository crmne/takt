import type { PluginSidebarItemProps } from "@getpaseo/plugin/client";
import { useRpc } from "@getpaseo/plugin/client";
import { SidebarRow } from "@getpaseo/plugin/client/ui";
import { useQuery } from "@tanstack/react-query";
import { Text, View } from "react-native";
import { panelRpc } from "../shared/rpc";
import { jobCounts } from "./format";
import { mark } from "./icons";
import { panelQuery } from "./screen";

// A footer row with the fleet's running and queued jobs. It reads Fleet less
// often than the open screen does, under its own key so a confirmation on
// the screen never waits for it, and shows no count when no coordinator answers.
export function StatusRow({ theme, host, currentScreen, openScreen }: PluginSidebarItemProps) {
  const load = useRpc(panelRpc);
  const { data, isError } = useQuery({
    queryKey: panelQuery(host.id, "status"),
    queryFn: () => load({ view: "fleet", demo: false }),
    refetchInterval: 60000,
    retry: false,
  });
  // After a failed refresh the cached counts are stale: show none, as the
  // screen shows its error instead of old data.
  const live = isError ? undefined : data;
  const { running, queued, attention } = jobCounts(live);
  const label = live ? "Takt · " + running + " running · " + queued + " queued" : "Takt";
  const count = running + queued;
  const trailing = live && (count || attention) ? (
    <View accessible accessibilityLabel={attention ? "Needs you" : count + " jobs"}
      style={{ minWidth: 20, height: 18, paddingHorizontal: 5, borderRadius: 9, alignItems: "center", justifyContent: "center",
        backgroundColor: attention ? theme.colors.statusWarning : theme.colors.accent }}>
      <Text style={{ color: theme.colors.accentForeground, fontSize: theme.fontSize?.sm ?? 11, fontWeight: "600" }}>
        {count || "!"}
      </Text>
    </View>
  ) : undefined;
  return (
    <SidebarRow icon={{ svg: mark }} label={label} trailing={trailing} active={currentScreen?.screenId === "takt"}
      onPress={() => openScreen({ screenId: "takt" })} />
  );
}
