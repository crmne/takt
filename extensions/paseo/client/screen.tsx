import type { PluginScreenProps } from "@getpaseo/plugin/client";
import { useRpc } from "@getpaseo/plugin/client";
import { Icon, Modal, ScrollView, useToast } from "@getpaseo/plugin/client/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useMemo, useState } from "react";
import { Pressable, View } from "react-native";
import { commandText, type Action } from "../shared/actions";
import { actionRpc, panelRpc } from "../shared/rpc";
import { views, type View as TaktView } from "../shared/snapshot";
import { Accounts, Permissions } from "./accounts";
import { Fleet } from "./fleet";
import { broom, mark } from "./icons";
import { Button, Dot, Label } from "./parts";
import { palette } from "./theme";

interface Pending {
  title: string;
  action: Action;
  impact?: string;
}

// Fleet every two seconds and Accounts every ten while the screen is open,
// as in Herdr. Provider usage checks keep their own schedule on the host.
const refresh = { fleet: 2000, accounts: 10000 };

// After a failed read, wait ten seconds before the next, as Herdr does.
const retryAfter = 10000;

// Each host has its own snapshots: a cached one never shows on another host.
export function panelQuery(host: string, view: TaktView | "status", demo = false) {
  return ["takt", host, view, demo] as const;
}

// A confirmation, open details and inputs belong to one host and one data
// source: another host, or a switch to or from demo data, starts a fresh screen.
export function TaktScreen(props: PluginScreenProps) {
  return <Screen key={props.host.id + (props.params.demo === "true" ? " demo" : "")} {...props} />;
}

function Screen({ theme, host, params }: PluginScreenProps) {
  const t = useMemo(() => palette(theme), [theme]);
  const demo = params.demo === "true";
  const [view, setView] = useState<TaktView>(params.view === "accounts" ? "accounts" : "fleet");
  const [width, setWidth] = useState(360);
  const [pending, setPending] = useState<Pending | null>(null);
  const [showPermissions, setShowPermissions] = useState(false);
  const toast = useToast();
  const queries = useQueryClient();
  const load = useRpc(panelRpc);
  const run = useRpc(actionRpc);

  // A confirmation expires, so an old snapshot can't be confirmed later.
  useEffect(() => {
    if (!pending) return;
    const timer = setTimeout(() => setPending(null), 30000);
    return () => clearTimeout(timer);
  }, [pending]);

  const query = useQuery({
    queryKey: panelQuery(host.id, view, demo),
    queryFn: () => load({ view, demo }),
    // Refreshes never run over a confirmation.
    enabled: !pending,
    refetchInterval: q => q.state.status === "error" ? retryAfter : refresh[view],
    retry: false,
  });
  const data = query.data;
  const sample = demo || !!data?.demo;

  // A confirmation freezes the panel: a read already under way is dropped,
  // and no new one starts until it closes.
  function open(p: Pending) {
    void queries.cancelQueries({ queryKey: panelQuery(host.id, view, demo) });
    setPending(p);
  }

  const change = useMutation({
    mutationFn: (action: Action) => run(action),
    onSuccess: (result, a) => {
      if (a.kind === "gc" && a.preview) {
        if (result.removed) {
          open({ title: "Clean up expired scratch?", action: { kind: "gc", preview: false },
            impact: result.removed + " eligible now. Takt rechecks all folders before cleanup and leaves running sessions alone." });
        } else toast.show("No expired scratch", { variant: "info" });
        return;
      }
      if (a.kind === "wake" && result.waking) toast.show("Waking " + a.machine + ". Fleet shows it when it's back.", { variant: "info" });
      else toast.show(a.kind === "gc" ? "Folders removed: " + (result.removed ?? 0) : "Done", { variant: "success" });
    },
    onError: (error) => toast.error(problem(error) || "Takt couldn't make this change."),
    // A gc preview changes nothing, and a refresh now would run under its confirmation.
    onSettled: (_result, _error, a) => a.kind === "gc" && a.preview ? undefined : queries.invalidateQueries({ queryKey: ["takt", host.id] }),
  });

  // Sample data, an open confirmation and a change still running disable every control.
  const locked = sample || !!pending || change.isPending;
  const ask = (title: string, action: Action, impact?: string) => {
    if (!locked) open({ title, action, impact });
  };
  const confirm = () => {
    const p = pending;
    setPending(null);
    // Sample data never runs a change, even one asked before it arrived.
    if (p && !sample) change.mutate(p.action);
  };

  const [dot, status] = sample ? [t.amber, "Demo"]
    : query.isError ? [t.amber, "Refresh failed"]
    : !data ? [t.muted, "Connecting"]
    : [t.green, "Live · checks " + (view === "accounts" ? "accounts every 10" : "Fleet every 2") + " seconds"];
  // The dashboard's page padding: 16 on phones, 28 on wide screens.
  const pad = width < 300 ? 10 : width > 980 ? 28 : 16;
  const real = view === "accounts" && !!data && !sample;
  const tools = real && !pending;
  const permissions = real && showPermissions && !!data.permissions?.length;
  const message = query.isError ? problem(query.error) || "Can't load " + view + "." : data?.empty;

  return (
    <View style={{ flex: 1, minHeight: 0, backgroundColor: t.surface }} onLayout={e => setWidth(e.nativeEvent.layout.width)}>
      <View style={{ flexDirection: "row", alignItems: "center", gap: 2, paddingHorizontal: pad, paddingVertical: 8, borderBottomWidth: 1, borderColor: t.border }}>
        <View style={{ marginRight: 6 }}><Icon icon={{ svg: mark }} size={22} color={t.text} /></View>
        {views.map(v => (
          <Pressable key={v} accessibilityRole="tab" accessibilityState={{ selected: view === v }}
            onPress={() => { if (v !== view) { setView(v); setPending(null); setShowPermissions(false); } }}
            style={{ flex: 1, height: 30, borderRadius: 6, alignItems: "center", justifyContent: "center", backgroundColor: view === v ? t.raised : "transparent" }}>
            <Label t={t} bold={view === v} muted={view !== v}>{v === "fleet" ? "Fleet" : "Accounts"}</Label>
          </Pressable>
        ))}
        <View accessible accessibilityLabel={status} style={{ marginLeft: 8 }}><Dot color={dot} size={7} /></View>
      </View>
      {tools ? (
        <View style={{ flexDirection: "row", alignItems: "center", gap: 4, paddingTop: 9, paddingHorizontal: pad }}>
          <View style={{ flex: 1 }} />
          {data.permissions?.length ? (
            showPermissions ? <Button t={t} raised label="Done" onPress={() => setShowPermissions(false)} />
              : <Button t={t} label={<Icon name="Settings" size={15} color={t.muted} />} accessibilityLabel="Permissions" onPress={() => setShowPermissions(true)} />
          ) : null}
          {!showPermissions ? (
            <Button t={t} label={<Icon icon={{ svg: broom }} size={15} color={t.muted} />} disabled={change.isPending}
              accessibilityLabel="Clean scratch: review expired folders before cleanup" onPress={() => change.mutate({ kind: "gc", preview: true })} />
          ) : null}
        </View>
      ) : null}
      <ScrollView style={{ flex: 1 }} contentContainerStyle={{ paddingHorizontal: pad, paddingVertical: 9 }}>
        {message ? <Label t={t} lines={0} color={query.isError ? t.amber : t.muted} style={{ paddingVertical: 18 }}>{message}</Label> : null}
        {!data && !query.isError ? <Label t={t} muted style={{ paddingVertical: 18 }}>Loading…</Label> : null}
        {permissions ? <Permissions data={data} t={t} host={host.label} ask={ask} locked={locked} />
          : data?.view === "fleet" ? <Fleet data={data} t={t} width={width - 2 * pad} ask={ask} locked={locked} />
          : data?.rows.length ? <Accounts data={data} t={t} width={width - 2 * pad} ask={ask} locked={locked} />
          : null}
      </ScrollView>
      {view === "accounts" ? (
        <View style={{ flexDirection: "row", alignItems: "center", gap: 6, height: 37, paddingHorizontal: 15, borderTopWidth: 1, borderColor: t.border }}>
          <Label t={t} muted size={t.size.sm} style={{ flex: 1 }}>{data?.summary || (query.isFetching ? "Loading…" : "")}</Label>
          {sample ? <Label t={t} size={t.size.sm} color={t.amber}>Demo</Label> : null}
        </View>
      ) : null}
      <Modal title={pending?.title ?? ""} open={!!pending} onOpenChange={open => { if (!open) setPending(null); }}>
        <Modal.Content>
          <Label t={t} muted size={t.size.sm}>{host.label}</Label>
          {pending?.impact ? <Label t={t} lines={0}>{pending.impact}</Label> : null}
          {pending ? <Label t={t} muted code size={t.size.sm} lines={0}>{commandText(pending.action)}</Label> : null}
          <View style={{ flexDirection: "row", justifyContent: "flex-end", gap: 6 }}>
            <Button t={t} raised label="Cancel" onPress={() => setPending(null)} />
            <Button t={t} accent label="Confirm" onPress={confirm} />
          </View>
        </Modal.Content>
      </Modal>
    </View>
  );
}

// Paseo wraps a handler's error in "Request failed: … requestType=… code=…".
function problem(error: unknown): string {
  if (!(error instanceof Error)) return "";
  return error.message.replace(/^Request failed: /, "").replace(/\s+requestType=\S+(\s+code=\S+)?$/, "");
}
