import type { ReactNode } from "react";

/** A page in the stack: covered ones stay mounted but inert and out of the reading order (ui-guidelines 10.3). */
export function Layer({ hidden = false, over = false, children }: { hidden?: boolean; over?: boolean; children: ReactNode }) {
  return (
    // Each layer is its own stacking context: a card's raised buttons must not show through the page above it.
    <div inert={hidden} aria-hidden={hidden ? true : undefined} className={over ? "motion-fade absolute inset-0 isolate z-10 bg-bg" : "isolate h-full min-h-0"}>
      {children}
    </div>
  );
}
