// Accounts rows and the permissions list, ported from the Herdr mod's
// row() and permissions() methods.
import { Icon, TextInput } from "@getpaseo/plugin/client/ui";
import { useState } from "react";
import { Pressable, View } from "react-native";
import type { Row } from "../shared/snapshot";
import { thousands } from "./format";
import { providerIcon } from "./icons";
import { Button, Label, MeterBar, Rail, Svg } from "./parts";
import { providers, type Palette } from "./theme";
import type { Takt } from "./panel";
import { tip } from "./web";

// The avatar turns into a remove mark while the pointer is over it.
function Avatar({ panel, r, tint, editable, t }: { panel: Takt; r: Row; tint: string; editable: boolean; t: Palette }) {
  const [over, setOver] = useState(false);
  const body = editable && over
    ? <Label t={t} size={20} color={t.amber}>×</Label>
    : <Svg svg={providerIcon(r.provider!)} size={21} color={tint} />;
  if (!editable) return <View style={{ width: 22, height: 22, flexShrink: 0, alignItems: "center", justifyContent: "center" }}>{body}</View>;
  return (
    <Pressable ref={tip("Remove account…")} accessibilityRole="button" accessibilityLabel="Remove account…" onPress={() => panel.manage("remove", r)}
      onHoverIn={() => setOver(true)} onHoverOut={() => setOver(false)}
      style={{ width: 22, height: 22, flexShrink: 0, alignItems: "center", justifyContent: "center" }}>
      {body}
    </Pressable>
  );
}

export function row(panel: Takt, r: Row, i: number, slim: boolean, t: Palette) {
  const provider = providers.includes(r.provider ?? "");
  const tint = provider ? t.tint(r.provider) : t.accent;
  const editable = !panel.demo && !panel.data?.demo && !panel.busy && !panel.pending;
  const key = r.provider + "/" + r.account;
  const edit = panel.rename!;
  const naming = provider && !panel.pending && panel.rename?.key === key;
  const leave = () => {
    if (panel.rename !== edit) return;
    panel.rename = null;
    panel.notify();
  };
  const named = <Label t={t} size={12} color={r.highlight ? t.foreground : t.muted}>{r.subtitle || r.account}</Label>;
  // The key follows the account, so a refresh that moves a row keeps its name field.
  return (
    <View key={r.account ? key : i} style={{ gap: 5, paddingVertical: 13, borderBottomWidth: 1, borderColor: t.border }}>
      <View style={{ flexDirection: "row", alignItems: "center", gap: 8 }}>
        {provider ? <Avatar panel={panel} r={r} tint={tint} editable={editable} t={t} /> : null}
        <View style={{ flex: 1, minWidth: 0 }}>
          <View style={{ flexDirection: "row", alignItems: "center", gap: 6 }}>
            <Label t={t} size={13.5} weight="600" style={{ flex: 1 }}>{r.title}</Label>
            {editable && typeof r.auto === "boolean" ? (
              <Pressable ref={tip("Switch accounts when " + r.title + " reaches its usage limit")} accessibilityRole="switch" accessibilityState={{ checked: r.auto }} accessibilityLabel={"Auto switch " + r.title}
                accessibilityHint={"Switch accounts when " + r.title + " reaches its usage limit"}
                onPress={() => panel.ask(r, true)} style={{ flexDirection: "row", alignItems: "center", gap: 6 }}>
                <Label t={t} size={11.5} color={t.muted}>Auto switch</Label>
                <Rail t={t} on={r.auto} />
              </Pressable>
            ) : null}
          </View>
          <View style={{ flexDirection: "row", alignItems: "center", gap: 5, minHeight: 23 }}>
            {r.highlight ? <View ref={tip("Selected account")} accessible accessibilityLabel="Selected account" style={{ flexShrink: 0 }}><Label t={t} size={13} weight="600" color={t.green}>✓</Label></View> : null}
            {naming ? (
              <TextInput autoFocus value={edit.value} placeholder={edit.name} placeholderTextColor={t.muted} accessibilityLabel="Rename"
                onChangeText={v => { edit.value = v; panel.notify(); }} onSubmitEditing={() => panel.finishRename(edit)}
                onBlur={leave} onKeyPress={e => { if (e.nativeEvent.key === "Escape") leave(); }}
                style={{ flex: 1, minWidth: 0, height: 22, paddingHorizontal: 4, paddingVertical: 0, borderRadius: 4, backgroundColor: t.background, color: t.foreground, fontSize: 12 }} />
            ) : editable && provider && typeof r.name === "string" ? (
              <Pressable ref={tip("Rename")} accessibilityRole="button" accessibilityHint="Rename" onPress={() => panel.startRename(r)} style={{ flex: 1, minWidth: 0 }}>{named}</Pressable>
            ) : <View style={{ flex: 1, minWidth: 0 }}>{named}</View>}
            {editable && r.reauth ? <Button t={t} label="Sign in again" bg={t.raised} style={{ height: 22 }} onPress={() => panel.manage("login", r)} />
              : editable && r.switch ? <Button t={t} label="Switch" bg={t.raised} style={{ height: 22 }} onPress={() => panel.ask(r, false)} /> : null}
            {editable && !r.reauth ? (
              <Button t={t} style={{ height: 22 }} accessibilityLabel={"Start " + r.title + " with " + r.account} tip={"Start " + r.title + " with this account"}
                label={<Icon name="Terminal" size={14} color={t.muted} />} onPress={() => panel.manage("start", r)} />
            ) : null}
          </View>
        </View>
      </View>
      {typeof r.credits === "number" ? <Label t={t} size={12}>{thousands(r.credits) + " credits left"}</Label> : null}
      {(r.meters ?? []).map((m, k) => <MeterBar key={k} m={m} tint={tint} slim={slim} t={t} />)}
      {r.detail ? <View ref={tip(r.hint || r.detail)} accessible accessibilityLabel={r.hint || r.detail}><Label t={t} size={12} color={t.muted}>{r.detail}</Label></View> : null}
      {r.warning ? <Label t={t} size={12} color={t.amber} lines={0}>{r.warning}</Label> : null}
    </View>
  );
}

export function permissions(panel: Takt, t: Palette) {
  return (
    <View key="permissions">
      <Label t={t} weight="600" style={{ paddingVertical: 10 }}>Skip permissions</Label>
      <Label t={t} size={12} color={t.muted} lines={0}>
        {"Applies to new sessions on " + panel.host.label + ". Agents can run commands and edit files without asking."}
      </Label>
      {(panel.data?.permissions || []).map(p => (
        <View key={p.id} style={{ flexDirection: "row", alignItems: "center", paddingVertical: 10, borderBottomWidth: 1, borderColor: t.border }}>
          <Label t={t} style={{ flex: 1 }}>{p.name}</Label>
          {p.supported ? (
            <Pressable accessibilityRole="switch" accessibilityState={{ checked: p.skip }} accessibilityLabel={"Skip permissions for " + p.name}
              onPress={() => panel.askPermission(p)}>
              <Rail t={t} on={p.skip} />
            </Pressable>
          ) : <Label t={t} size={12} color={t.muted}>Agent defaults</Label>}
        </View>
      ))}
    </View>
  );
}
