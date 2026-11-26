import { Dialog as Base } from "@base-ui/react/dialog";
import { useState } from "react";

import { Button } from "./Button";

/**
 * Before something that cannot be undone (ui-guidelines 6.1): what it acts
 * on and what happens, a red button with the verb, and 取消. Tapping the
 * backdrop or pressing Escape cancels; while it runs it cannot be closed
 * (6.3).
 */
export function ConfirmDialog({
  open,
  onOpenChange,
  title,
  description,
  confirmLabel,
  onConfirm,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description?: string;
  /** A verb: 「结束」「删除」「解散」. */
  confirmLabel: string;
  onConfirm: () => Promise<void> | void;
}) {
  const [busy, setBusy] = useState(false);
  const confirm = async () => {
    setBusy(true);
    try {
      await onConfirm();
      onOpenChange(false);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Base.Root
      open={open}
      onOpenChange={(next) => {
        if (!busy) onOpenChange(next);
      }}
    >
      <Base.Portal>
        <Base.Backdrop className="fixed inset-0 z-50 bg-overlay/40 transition-opacity duration-base data-[ending-style]:opacity-0 data-[starting-style]:opacity-0" />
        <Base.Popup
          role="alertdialog"
          // oxlint-disable-next-line bonfire/spacing-scale -- 20 px inside the dialog: off the 2.4 scale; moving it changes the layout, so it waits for a decision
          className="fixed top-1/2 left-1/2 z-50 w-[min(24rem,calc(100vw-2rem))] -translate-x-1/2 -translate-y-1/2 rounded-xl border border-border bg-surface-raised p-5 shadow-lg outline-none transition-[opacity,scale] duration-base data-[ending-style]:scale-95 data-[ending-style]:opacity-0 data-[starting-style]:scale-95 data-[starting-style]:opacity-0"
        >
          <Base.Title className="text-base font-medium text-text">{title}</Base.Title>
          {description ? <Base.Description className="mt-2 text-sm text-secondary">{description}</Base.Description> : null}
          {/* oxlint-disable-next-line bonfire/spacing-scale -- 20 px above the dialog's buttons: off the 2.4 scale; moving it changes the layout, so it waits for a decision */}
          <div className="mt-5 flex justify-end gap-2">
            <Button variant="ghost" onClick={() => onOpenChange(false)} disabled={busy}>
              取消
            </Button>
            <Button variant="danger" busy={busy} onClick={confirm}>
              {confirmLabel}
            </Button>
          </div>
        </Base.Popup>
      </Base.Portal>
    </Base.Root>
  );
}
