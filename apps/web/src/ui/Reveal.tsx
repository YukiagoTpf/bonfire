import { Collapsible as Base } from "@base-ui/react/collapsible";
import { useState, type ReactNode } from "react";

/**
 * Something that opens in place under a row, with no summary of its own
 * (the row is the switch): a line to dispatch, a question opened to be
 * answered. The height slides open and shut (duration-base, 9.1: it shows
 * something appearing or leaving); reduced motion makes it instant (9.2).
 * While it closes, it keeps showing what it showed last, so an answered
 * question folds away with its answer on it rather than empty.
 */
export function Reveal({ open, children }: { open: boolean; children: ReactNode }) {
  // What it showed while open, kept for the closing slide (state from props, set during render).
  const [last, setLast] = useState<ReactNode>(children);
  if (open && last !== children) setLast(children);
  return (
    <Base.Root open={open}>
      <Base.Panel className="h-(--collapsible-panel-height) overflow-hidden transition-[height] duration-base ease-standard data-ending-style:h-0 data-starting-style:h-0">
        {open ? children : last}
      </Base.Panel>
    </Base.Root>
  );
}
