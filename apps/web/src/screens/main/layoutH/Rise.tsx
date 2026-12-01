import { useState, type ReactNode } from "react";

import { usePaneVisible, useShellProgress } from "@/ui/ShellPager";

/**
 * Whether the strip has started to bring `page` in, once: true from the
 * first move towards it (the finger, a press on the switch) and for good
 * after. Outside a strip, or already on screen, it is true at once.
 */
export function useArrived(page: number): boolean {
  const visible = usePaneVisible();
  const [arrived, setArrived] = useState(visible);
  if (visible && !arrived) setArrived(true);
  useShellProgress((p) => {
    if (Math.abs(p - page) < 0.98) setArrived(true);
  });
  return arrived;
}

/**
 * A group of a list that rises into place the first time its page comes
 * in, a little after the one before (the list's first load only; 9.1:
 * it shows things appearing). Uses motion-appear semantics (4 px rise,
 * duration-base ease-out); reduced motion makes it instant (9.2).
 */
export function Rise({ arrived, index, children }: { arrived: boolean; index: number; children: ReactNode }) {
  return (
    <div
      className={arrived ? "transition duration-base ease-out" : "translate-y-1 opacity-0"}
      style={arrived ? { transitionDelay: `${Math.min(index, 5) * 50}ms` } : undefined}
    >
      {children}
    </div>
  );
}
