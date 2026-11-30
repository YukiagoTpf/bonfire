import { Dialog as Base } from "@base-ui/react/dialog";
import type { ReactNode, RefObject } from "react";

import { CloseIcon } from "./icons";
import { IconButton } from "./IconButton";

/**
 * A panel over the page: from the bottom on narrow windows, from the right
 * on wide ones (ui-guidelines 8.7: by width, not by device). One at a
 * time (8.3). `side="start"`: from the left at every width, for a
 * navigation drawer (项目 / 电脑 / 管理).
 */
export function Sheet({
  open,
  onOpenChange,
  title,
  children,
  side = "auto",
  closeLabel = `关闭${title}`,
  finalFocus,
  belowTitleBar = false,
  onClosed,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  children: ReactNode;
  side?: "auto" | "start";
  closeLabel?: string;
  finalFocus?: RefObject<HTMLElement | null>;
  belowTitleBar?: boolean;
  onClosed?: () => void;
}) {
  return (
    <Base.Root open={open} onOpenChange={onOpenChange} onOpenChangeComplete={onClosed ? (next) => { if (!next) onClosed(); } : undefined}>
      <Base.Portal>
        <Base.Backdrop data-sheet-below-titlebar={belowTitleBar || undefined} className="fixed inset-0 z-40 bg-overlay/40 transition-opacity duration-base data-[ending-style]:opacity-0 data-[starting-style]:opacity-0" />
        <Base.Popup
          finalFocus={finalFocus}
          data-sheet-below-titlebar={belowTitleBar || undefined}
          className={
            side === "start"
              ? "fixed inset-y-0 left-0 z-40 flex w-80 max-w-full flex-col rounded-r-xl border border-border bg-surface-raised shadow-lg outline-none transition-transform duration-base ease-standard data-[ending-style]:-translate-x-full data-[starting-style]:-translate-x-full"
              : "fixed inset-x-0 bottom-0 z-40 flex max-h-[85dvh] flex-col rounded-t-xl border border-border bg-surface-raised shadow-lg outline-none transition-transform duration-base ease-standard data-[ending-style]:translate-y-full data-[starting-style]:translate-y-full md:inset-y-0 md:right-0 md:left-auto md:max-h-none md:w-96 md:rounded-none md:rounded-l-xl md:data-[ending-style]:translate-x-full md:data-[ending-style]:translate-y-0 md:data-[starting-style]:translate-x-full md:data-[starting-style]:translate-y-0"
          }
        >
          <div className="flex items-center gap-2 border-b border-border py-2 pr-2 pl-4">
            <Base.Title className="min-w-0 flex-1 truncate text-base font-medium">{title}</Base.Title>
            <Base.Close render={<IconButton icon={CloseIcon} label={closeLabel} noTooltip />} />
          </div>
          <div className="min-h-0 flex-1 overflow-y-auto p-4">{children}</div>
        </Base.Popup>
      </Base.Portal>
    </Base.Root>
  );
}
