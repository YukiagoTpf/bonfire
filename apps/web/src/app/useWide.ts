import { useSyncExternalStore } from "react";

/**
 * Whether the window is at least `minPx` wide: panes follow the window's
 * width, never the device (ui-guidelines 8.7). Breakpoints match
 * Tailwind's: md 768, lg 1024, xl 1280.
 */
export function useWide(minPx: 768 | 1024 | 1280): boolean {
  const query = `(min-width: ${minPx}px)`;
  return useSyncExternalStore(
    (listener) => {
      const media = window.matchMedia(query);
      media.addEventListener("change", listener);
      return () => media.removeEventListener("change", listener);
    },
    () => window.matchMedia(query).matches,
    () => true,
  );
}
