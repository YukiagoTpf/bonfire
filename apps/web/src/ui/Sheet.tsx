import type { ReactNode, RefObject } from "react";

import { CloseIcon } from "./icons";
import { IconButton } from "./IconButton";
import {
  OverlaySheet,
  OverlaySheetClose,
  OverlaySheetTitle,
  type OverlayFocusResolver,
} from "./Overlay";

/**
 * A panel over the page built on the unified Overlay system: draggable bottom
 * sheet on narrow windows, side sheet from the right on wide ones (design-system
 * 5.1, 7.3; ui-guidelines 8.7). `side="start"`: left navigation drawer at every width.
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
  initialFocus?: OverlayFocusResolver;
  finalFocus?: RefObject<HTMLElement | null>;
  belowTitleBar?: boolean;
  onClosed?: () => void;
}) {
  return (
    <OverlaySheet
      open={open}
      onOpenChange={onOpenChange}
      side={side}
      layout={layout}
      belowTitleBar={belowTitleBar}
      initialFocus={initialFocus}
      finalFocus={finalFocus}
      onClosed={onClosed}
      header={
        <div className="flex h-12 shrink-0 items-center gap-2 border-b-hairline border-border px-4">
          <OverlaySheetTitle className="min-w-0 flex-1 truncate text-lg font-medium text-text">
            {title}
          </OverlaySheetTitle>
          <OverlaySheetClose
            render={<IconButton icon={CloseIcon} label={closeLabel} size="sm" shape="round" variant="ghost" noTooltip />}
          />
        </div>
      }
    >
      {children}
    </OverlaySheet>
  );
}
