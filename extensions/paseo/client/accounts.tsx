import { ProviderIcon } from "@getpaseo/plugin/client/ui";
import { Switch, View } from "react-native";
import type { Permission, Row, Snapshot } from "../shared/snapshot";
import type { Ask } from "./fleet";
import { thousands } from "./format";
import { Button, Label, MeterBar } from "./parts";
import type { Palette } from "./theme";

// Provider tints from the Herdr panel, readable on light and dark surfaces.
const tints: Record<string, [string, string]> = {
  claude: ["#f69a71", "#bd5128"], codex: ["#87acf9", "#3064ca"], opencode: ["#bca4fe", "#7249cc"], agy: ["#62ccab", "#037c61"],
};
const plain = ["pi", "copilot", "grok"];
const tint = (provider: string | undefined, t: Palette) =>
  plain.includes(provider ?? "") ? t.text : tints[provider ?? ""]?.[t.dark ? 0 : 1] ?? t.accent;

interface Props {
  data: Snapshot;
  t: Palette;
  ask: Ask;
  locked: boolean;
}

export function Accounts({ data, t, width, ask, locked }: Props & { width: number }) {
  const slim = width < 300;
  return (
    <View>
      {data.rows.map((r, i) => <Account key={r.provider + "/" + r.account + i} r={r} t={t} slim={slim} ask={ask} locked={locked} />)}
    </View>
  );
}

function Account({ r, t, slim, ask, locked }: { r: Row; t: Palette; slim: boolean; ask: Ask; locked: boolean }) {
  const color = tint(r.provider, t);
  const switchTo = () => ask("Switch " + r.title + " to " + (r.subtitle || r.account) + "?",
    { kind: "use", provider: r.provider!, account: r.account! }, r.impact);
  const auto = () => ask("Turn " + (r.auto ? "off" : "on") + " automatic account switching for " + r.title + "?",
    { kind: "auto", provider: r.provider!, on: !r.auto }, r.impact);
  return (
    <View style={{ gap: 5, paddingVertical: 13, borderBottomWidth: 1, borderColor: t.border }}>
      <View style={{ flexDirection: "row", alignItems: "center", gap: 8 }}>
        {r.provider ? <ProviderIcon provider={r.provider === "agy" ? "antigravity" : r.provider} size={21} color={color} /> : null}
        <View style={{ flex: 1, minWidth: 0 }}>
          <View style={{ flexDirection: "row", alignItems: "center", gap: 6 }}>
            <Label t={t} bold style={{ flex: 1 }}>{r.title}</Label>
            {typeof r.auto === "boolean" && !locked ? (
              <View style={{ flexDirection: "row", alignItems: "center", gap: 6 }}>
                <Label t={t} muted size={t.size.sm}>Auto switch</Label>
                <Switch value={r.auto} onValueChange={auto} accessibilityLabel={"Auto switch " + r.title}
                  trackColor={{ true: t.accent, false: t.border }} />
              </View>
            ) : null}
          </View>
          <View style={{ flexDirection: "row", alignItems: "center", gap: 5, minHeight: 24 }}>
            {r.highlight ? <Label t={t} bold color={t.green} style={{ fontSize: 13 }}>✓</Label> : null}
            <Label t={t} size={t.size.sm} muted={!r.highlight} style={{ flex: 1 }}>{r.subtitle || r.account}</Label>
            {r.switch && !r.reauth && !locked ? <Button t={t} small raised label="Switch" onPress={switchTo} /> : null}
          </View>
        </View>
      </View>
      {typeof r.credits === "number" ? <Label t={t} size={t.size.sm}>{thousands(r.credits) + " credits left"}</Label> : null}
      {(r.meters || []).map(m => <MeterBar key={m.name} m={m} tint={color} slim={slim} t={t} />)}
      {r.detail ? <Label t={t} muted size={t.size.sm}>{r.detail}</Label> : null}
      {r.warning ? <Label t={t} size={t.size.sm} color={t.amber} lines={0}>{r.warning}</Label> : null}
      {r.reauth ? (
        <Label t={t} size={t.size.sm} color={t.amber} lines={0}>
          {"Sign in again on this host: takt accounts manage login " + r.provider + " " + r.account}
        </Label>
      ) : null}
    </View>
  );
}

export function Permissions({ data, t, host, ask, locked }: Props & { host: string }) {
  const toggle = (p: Permission) => ask((p.skip ? "Use default permissions for " : "Skip permissions for ") + p.name + "?",
    { kind: "permissions", agent: p.id, skip: !p.skip },
    p.skip ? "New sessions will use the agent's defaults."
      : "New sessions can run commands and edit files without asking." + (p.id === "codex" ? " This also disables the Codex sandbox." : ""));
  return (
    <View>
      <Label t={t} bold style={{ paddingVertical: 10 }}>Skip permissions</Label>
      <Label t={t} muted size={t.size.sm} lines={0}>
        {"Applies to new sessions on " + host + ". Agents can run commands and edit files without asking."}
      </Label>
      {(data.permissions || []).map(p => (
        <View key={p.id} style={{ flexDirection: "row", alignItems: "center", paddingVertical: 10, borderBottomWidth: 1, borderColor: t.border }}>
          <Label t={t} style={{ flex: 1 }}>{p.name}</Label>
          {p.supported ? (
            <Switch value={p.skip} disabled={locked} onValueChange={() => toggle(p)} accessibilityLabel={"Skip permissions for " + p.name}
              trackColor={{ true: t.accent, false: t.border }} />
          ) : <Label t={t} muted size={t.size.sm}>Agent defaults</Label>}
        </View>
      ))}
    </View>
  );
}
