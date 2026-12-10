import { Collapsible as Base } from "@base-ui/react/collapsible";
import { useState, type ReactElement, type ReactNode } from "react";

import { cn } from "../cn";
import { Tooltip } from "../Tooltip";

/**
 * Accessible animated disclosure backed by Base UI `Collapsible` with
 * `hiddenUntilFound` (matching `ui/Disclosure.tsx`).
 *
 * When closed, folded content carries `hidden="until-found"` (UA
 * `content-visibility: hidden`), leaving the tab order and accessibility tree
 * while staying searchable by browser find-in-page (`beforematch` opens it).
 * Pass `tooltip` to wrap the trigger cleanly without breaking `aria-expanded`
 * forwarding onto the `<button>`.
 *
 * Pass `lazy` to skip mounting expensive children (e.g. diff tables or
 * `CodeBlock`) until the panel is opened for the first time.
 */
export function FoldSection({
  open,
  defaultOpen,
  onOpenChange,
  trigger,
  tooltip,
  children,
  lazy = false,
  className,
  panelClassName,
}: {
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  trigger: ReactElement;
  tooltip?: string;
  children: ReactNode;
  lazy?: boolean;
  className?: string;
  panelClassName?: string;
}) {
  const [uncontrolledOpen, setUncontrolledOpen] = useState(Boolean(defaultOpen));
  const isOpen = open ?? uncontrolledOpen;
  const [everOpened, setEverOpened] = useState(isOpen);

  if (isOpen && !everOpened) {
    setEverOpened(true);
  }

  const handleOpenChange = (next: boolean) => {
    if (next && !everOpened) setEverOpened(true);
    if (open === undefined) setUncontrolledOpen(next);
    onOpenChange?.(next);
  };

  const triggerNode = <Base.Trigger render={trigger} />;

  return (
    <Base.Root open={isOpen} onOpenChange={handleOpenChange} className={className}>
      {tooltip ? <Tooltip label={tooltip}>{triggerNode}</Tooltip> : triggerNode}
      <Base.Panel
        hiddenUntilFound
        className={cn(
          "motion-collapse [&[hidden]:not([hidden='until-found'])]:hidden",
          panelClassName,
        )}
      >
        {!lazy || everOpened ? children : null}
      </Base.Panel>
    </Base.Root>
  );
}
