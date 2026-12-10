import { useState } from "react";

import { Button } from "./Button";
import { OverlayDescription, OverlayDialog, OverlayTitle } from "./Overlay";

/**
 * Before something that cannot be undone (ui-guidelines 6.1): built on the
 * unified Overlay system. Tapping the backdrop or pressing Escape cancels;
 * while it runs it cannot be closed (6.3).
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
    <OverlayDialog open={open} onOpenChange={onOpenChange} variant="alert" dismissible={!busy}>
      <OverlayTitle className="text-lg font-medium text-text">{title}</OverlayTitle>
      {description ? <OverlayDescription className="mt-2 text-base text-secondary">{description}</OverlayDescription> : null}
      <div className="mt-6 flex justify-end gap-2">
        <Button variant="secondary" size="md" onClick={() => onOpenChange(false)} disabled={busy}>
          取消
        </Button>
        <Button variant={tone} size="md" busy={busy} onClick={confirm}>
          {confirmLabel}
        </Button>
      </div>
    </OverlayDialog>
  );
}
