import { useSyncExternalStore } from "react";

/**
 * Layout F's three forms, by the window's width (ui-guidelines 8.7): a
 * phone under 600 px, a Fold open from 600 to 1100, a desktop from 1100.
 */
export type Form = "phone" | "fold" | "pc";

export const FOLD_MIN_PX = 600;
export const PC_MIN_PX = 1100;
/** At or below this height the pills fold into one line and headers shrink (19-pick, agy note 3). */
export const SHORT_MAX_PX = 680;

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
  const fold = useMedia(`(min-width: ${FOLD_MIN_PX}px)`, true);
  const pc = useMedia(`(min-width: ${PC_MIN_PX}px)`, true);
  return pc ? "pc" : fold ? "fold" : "phone";
}

export function useShort(): boolean {
  return useMedia(`(max-height: ${SHORT_MAX_PX}px)`, false);
}
