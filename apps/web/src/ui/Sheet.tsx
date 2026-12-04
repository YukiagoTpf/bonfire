import { Dialog as Base } from "@base-ui/react/dialog";
import { useRef, type ComponentProps, type ReactNode, type RefObject } from "react";

import { useBackHandler } from "./back";
import { CloseIcon } from "./icons";
import { IconButton } from "./IconButton";

type PopupInitialFocus = ComponentProps<typeof Base.Popup>["initialFocus"];
type OpenInteraction = Parameters<Extract<PopupInitialFocus, (...args: never) => unknown>>[0];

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
  layout = "scroll",
  closeLabel = `关闭${title}`,
  initialFocus,
  finalFocus,
  belowTitleBar = false,
  onClosed,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  children: ReactNode;
  side?: "auto" | "start";
  /** `"scroll"` hugs shorter forms and scrolls the body; `"fill"` sizes a column so `flex-1` children fill the sheet. */
  layout?: "scroll" | "fill";
  closeLabel?: string;
  initialFocus?: PopupInitialFocus | ((openType: OpenInteraction, panel: HTMLElement | null) => HTMLElement | boolean | null | void);
  finalFocus?: RefObject<HTMLElement | null>;
  belowTitleBar?: boolean;
  onClosed?: () => void;
}) {
  const popupRef = useRef<HTMLDivElement>(null);
  useBackHandler(open, () => { onOpenChange(false); return true; });
  const resolvedInitialFocus: PopupInitialFocus =
    typeof initialFocus === "function"
      ? (openType) => initialFocus(openType, popupRef.current)
      : initialFocus;
  return (
    <Base.Root open={open} onOpenChange={onOpenChange} onOpenChangeComplete={onClosed ? (next) => { if (!next) onClosed(); } : undefined}>
      <Base.Portal>
        <Base.Backdrop data-sheet-below-titlebar={belowTitleBar || undefined} className="fixed inset-0 z-40 bg-scrim motion-scrim" />
        <Base.Popup
          ref={popupRef}
          initialFocus={resolvedInitialFocus}
          finalFocus={finalFocus}
          data-sheet-below-titlebar={belowTitleBar || undefined}
          className={
            side === "start"
              ? "fixed inset-y-0 left-0 z-40 flex w-80 max-w-full flex-col rounded-r-xl border border-border bg-surface-raised shadow-dialog outline-none motion-sheet-start"
              : layout === "fill"
                ? "fixed inset-x-0 bottom-0 z-40 flex h-[85dvh] max-h-[85dvh] flex-col rounded-t-xl border border-border bg-surface-raised shadow-dialog outline-none motion-sheet-bottom md:inset-y-0 md:right-0 md:left-auto md:h-auto md:max-h-none md:w-96 md:rounded-none md:rounded-l-xl md:motion-sheet-end"
                : "fixed inset-x-0 bottom-0 z-40 flex max-h-[85dvh] flex-col rounded-t-xl border border-border bg-surface-raised shadow-dialog outline-none motion-sheet-bottom md:inset-y-0 md:right-0 md:left-auto md:max-h-none md:w-96 md:rounded-none md:rounded-l-xl md:motion-sheet-end"
          }
        >
          {side === "auto" ? (
            <div aria-hidden className="flex shrink-0 justify-center pt-2 md:hidden">
              <span className="h-1 w-9 rounded-full bg-border-strong" />
            </div>
          ) : null}
          <div className="flex h-12 shrink-0 items-center gap-2 border-b border-border px-4">
            <Base.Title className="min-w-0 flex-1 truncate text-lg font-medium text-text">{title}</Base.Title>
            <Base.Close render={<IconButton icon={CloseIcon} label={closeLabel} size="sm" shape="round" variant="ghost" noTooltip />} />
          </div>
          <div className={layout === "fill" ? "flex min-h-0 flex-1 flex-col overflow-y-auto p-4" : "min-h-0 flex-1 overflow-y-auto p-4"}>
            {children}
          </div>
        </Base.Popup>
      </Base.Portal>
    </Base.Root>
  );
}
