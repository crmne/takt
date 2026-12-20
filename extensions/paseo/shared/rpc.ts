import { defineRpc } from "@getpaseo/plugin";
import { z } from "zod";
import { validAction, type Action } from "./actions";
import { isSnapshot, views, type Snapshot } from "./snapshot";

export const panelRpc = defineRpc({
  name: "takt.panel",
  input: z.object({ view: z.enum(views), demo: z.boolean().default(false) }),
  output: z.custom<Snapshot>(isSnapshot, "Takt sent an unexpected panel"),
});

// Cleanup reports a count only. Folder paths stay on the daemon host. A
// wake still running answers with `waking`.
export const actionRpc = defineRpc({
  name: "takt.action",
  input: z.custom<Action>(validAction, "Takt can't run this change"),
  output: z.object({ removed: z.number().optional(), waking: z.boolean().optional() }),
});

