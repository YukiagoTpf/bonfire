import { StatusMark } from "@/ui/agent";
import { Button } from "@/ui/Button";
import { OverlaySheet, OverlaySheetTitle } from "@/ui/Overlay";

import type { ActiveFinishUndo, FinishConfirmState } from "./usePhoneFinish";

/**
 * Confirmation sheet when finishing a task/Leader/Worker that still has running
 * or waiting members (docs/layout.md 13.8, 14.5; ui-guidelines 6.1, 6.3).
 */
export function FinishConfirmSheet({
  state,
  onConfirm,
  onCancel,
}: {
  state: FinishConfirmState | null;
  onConfirm: () => void;
  onCancel: () => void;
}) {
  const count = state?.members.length ?? 0;
  return (
    <OverlaySheet
      open={state !== null}
      onOpenChange={(open) => {
        if (!open) onCancel();
      }}
      side="auto"
      header={
        <div className="flex flex-col gap-1 px-4 pt-3 pb-2">
          <OverlaySheetTitle>{count} 个还没做完</OverlaySheetTitle>
          <p className="text-sm text-secondary">完成会先中断它们，之后能恢复。</p>
        </div>
      }
    >
      {state ? (
        <div data-finish-confirm="" className="flex flex-col gap-4 px-4 pb-4">
          <ul aria-label="还没做完的成员" className="flex flex-col divide-y divide-border rounded-lg border-hairline border-border bg-surface">
            {state.members.map((member) => (
              <li key={member.sessionId} className="flex min-h-ctl-row items-center gap-2 px-3">
                <StatusMark state={member.state} />
                <span className="min-w-0 flex-1 truncate text-sm font-medium text-text">{member.title}</span>
                <span className="shrink-0 text-xs text-secondary">{member.statusWord}</span>
              </li>
            ))}
          </ul>
          <div className="flex items-center justify-end gap-2">
            <Button variant="secondary" onClick={onCancel}>
              取消
            </Button>
            <Button variant="danger" onClick={onConfirm}>
              中断并完成
            </Button>
          </div>
        </div>
      ) : null}
    </OverlaySheet>
  );
}

/**
 * Top undo toast shown during the 5 s Finish hold window (docs/layout.md 13.8, 14.5).
 */
export function FinishUndoBar({ undo }: { undo: ActiveFinishUndo | null }) {
  if (!undo) return null;
  return (
    <output
      data-finish-undo=""
      aria-live="polite"
      className="pointer-events-none fixed inset-x-4 top-14 z-50 flex justify-center"
    >
      <div className="motion-toast pointer-events-auto flex max-w-full items-center gap-3 rounded-lg bg-ink px-4 py-2 text-sm text-on-ink shadow-popover select-none">
        <span className="min-w-0 truncate">已完成「{undo.title}」</span>
        <button
          type="button"
          onClick={undo.undo}
          className="press shrink-0 cursor-pointer rounded-md px-2 py-1 text-sm font-medium text-on-ink outline-none hover:bg-on-ink/15 focus-visible:ring-2 focus-visible:ring-on-ink/60"
        >
          撤销
        </button>
      </div>
    </output>
  );
}
