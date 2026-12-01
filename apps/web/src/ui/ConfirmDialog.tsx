import { Dialog as Base } from "@base-ui/react/dialog";
import { useState } from "react";

import { useBackHandler } from "./back";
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
  tone = "danger",
  onConfirm,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description?: string;
  /** A verb: 「结束」「删除」「解散」. */
  confirmLabel: string;
  tone?: "danger" | "primary";
  onConfirm: () => Promise<void> | void;
}) {
  const [busy, setBusy] = useState(false);
  useBackHandler(open, () => {
    if (!busy) onOpenChange(false);
    return true;
  });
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
        <Base.Backdrop className="fixed inset-0 z-50 bg-scrim motion-scrim" />
        <Base.Popup
          role="alertdialog"
          className="fixed inset-0 z-50 m-auto h-fit max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] max-w-dialog overflow-y-auto rounded-xl border border-border bg-surface-raised p-6 shadow-dialog outline-none motion-dialog"
        >
          <Base.Title className="text-lg font-medium text-text">{title}</Base.Title>
          {description ? <Base.Description className="mt-2 text-base text-secondary">{description}</Base.Description> : null}
          <div className="mt-6 flex justify-end gap-2">
            <Button variant="secondary" size="md" onClick={() => onOpenChange(false)} disabled={busy}>
              取消
            </Button>
            <Button variant={tone} size="md" busy={busy} onClick={confirm}>
              {confirmLabel}
            </Button>
          </div>
        </Base.Popup>
      </Base.Portal>
    </Base.Root>
  );
}
