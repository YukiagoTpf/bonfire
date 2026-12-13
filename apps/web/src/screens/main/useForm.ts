import { useSyncExternalStore } from "react";

function useMedia(query: string): boolean {
  return useSyncExternalStore(
    (listener) => {
      if (typeof window === "undefined" || typeof window.matchMedia !== "function") return () => undefined;
      const media = window.matchMedia(query);
      media.addEventListener("change", listener);
      return () => media.removeEventListener("change", listener);
    },
    () => (typeof window !== "undefined" && typeof window.matchMedia === "function" ? window.matchMedia(query).matches : false),
    () => false,
  );
}

/**
 * The main screen's three forms, by the window's width and input capability
 * (ui-guidelines 8.7, docs/layout.md sections 12 & 14.6):
 * - phone: < 600 px (Layout H stack)
 * - fold: 600–1099 px, OR >= 1100 px touch-only / iPad landscape (`pointer: coarse` and `hover: none`) (Layout H split view)
 * - pc: >= 1100 px with a fine pointer / hover (Layout I)
 */
export type Form = "phone" | "fold" | "pc";

export function useForm(): Form {
  const fold = useMedia("(min-width: 600px)");
  const pc = useMedia("(min-width: 1100px)");
  const touchOnly = useMedia("(pointer: coarse) and (hover: none)");
  return pc && !touchOnly ? "pc" : fold ? "fold" : "phone";
}

/** A short window (a Fold's cover or inner screen): 680 px high or less. */
export function useShort(): boolean {
  return useMedia("(max-height: 680px)");
}
