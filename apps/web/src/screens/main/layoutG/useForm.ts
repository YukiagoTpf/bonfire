import { useSyncExternalStore } from "react";

/**
 * Layout G's three forms, by the window's width (ui-guidelines 8.7):
 * a phone under 600 px, a Fold opened from 600 to 1100, a PC from 1100.
 */
export type Form = "phone" | "fold" | "pc";

function useMedia(query: string, server: boolean): boolean {
  return useSyncExternalStore(
    (listener) => {
      const media = window.matchMedia(query);
      media.addEventListener("change", listener);
      return () => media.removeEventListener("change", listener);
    },
    () => window.matchMedia(query).matches,
    () => server,
  );
}

export function useForm(): Form {
  const fold = useMedia("(min-width: 600px)", true);
  const pc = useMedia("(min-width: 1100px)", true);
  return pc ? "pc" : fold ? "fold" : "phone";
}

/** A short window (a Fold's cover or opened screen): at or under 680 px high. */
export function useShort(): boolean {
  return useMedia("(max-height: 680px)", false);
}
