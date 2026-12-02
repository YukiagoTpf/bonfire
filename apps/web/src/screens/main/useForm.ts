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
 * The main screen's three forms, by the window's width (ui-guidelines
 * 8.7, docs/layout.md section 12): a phone under 600 px, a Fold's inner
 * screen from 600 to 1100 (both layout H), a desktop from 1100 (layout I).
 */
export type Form = "phone" | "fold" | "pc";

export function useForm(): Form {
  const fold = useMedia("(min-width: 600px)");
  const pc = useMedia("(min-width: 1100px)");
  return pc ? "pc" : fold ? "fold" : "phone";
}

/** A short window (a Fold's cover or inner screen): 680 px high or less. */
export function useShort(): boolean {
  return useMedia("(max-height: 680px)");
}
