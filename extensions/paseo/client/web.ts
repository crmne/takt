// The panel's only DOM code. Herdr's tooltips: Paseo offers plugins no tooltip
// and React Native Web drops a `title` prop, so a ref sets the element's own.
// Phones and tablets have no hover: tip() does nothing there.
import { Platform } from "react-native";

export const tip = (text: string | undefined) =>
  Platform.OS === "web" ? (node: unknown) => { if (node) (node as { title: string }).title = text ?? ""; } : undefined;

// Paseo hides a workspace or tab in the browser without unmounting it, and an
// element that isn't displayed has no boxes. Other platforms can't tell.
export const laidOut = (node: unknown) =>
  Platform.OS !== "web" || !!(node as { getClientRects(): ArrayLike<unknown> } | null)?.getClientRects().length;
