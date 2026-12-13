import { StatusMark } from "@/ui/agent";
import { Button } from "@/ui/Button";
import { Popover } from "@/ui/Popover";

import type { FinishConfirmState } from "../layoutH/usePhoneFinish";

/**
 * Desktop Finish confirmation popover anchored to the triggering Finish button
 * (docs/layout.md 13.8, mockup v7 `.pop.fin`):
 * - No dimmed backdrop overlay sheet.
 * - Heading 「N 个还没做完」, one subtitle line 「完成会先中断它们，之后能恢复。」,
 *   unfinished member list, and quiet 「取消」 + light red-text 「中断并完成」
 *   (the only solid button on screen stays send, design-system 2.3).
 */
export function FinishConfirmPopover({
  state,
  anchor,
  onConfirm,
  onCancel,
}: {
  state: FinishConfirmState | null;
  anchor: HTMLElement | null;
  onConfirm: () => void;
  onCancel: () => void;
}) {
  const open = state !== null;
  const resolveAnchor = () => {
    if (anchor && anchor.isConnected) return anchor;
    return typeof document !== "undefined"
      ? document.querySelector("[data-task-header] [data-finish-task]")
      : null;
  };
  const count = state?.members.length ?? 0;

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        if (!next) onCancel();
      }}
      anchor={resolveAnchor}
      side="bottom"
      align="end"
      ariaLabel="确认完成"
      className="w-80"
    >
      {state ? (
        <div data-finish-confirm="" className="-m-1 flex flex-col">
          <p className="text-sm font-medium text-text">{count} 个还没做完</p>
          <p className="mt-1 text-xs text-secondary">完成会先中断它们，之后能恢复。</p>
          <ul aria-label="还没做完的成员" className="mt-2 flex flex-col gap-0.5">
            {state.members.map((member) => (
              <li key={member.sessionId} className="flex min-h-6 items-center gap-2 text-sm">
                <StatusMark state={member.state} leading />
                <span className="min-w-0 flex-1 truncate text-text">{member.title}</span>
                <span className="shrink-0 text-xs text-tertiary">{member.statusWord}</span>
              </li>
            ))}
          </ul>
          <div className="mt-3 flex items-center justify-end gap-1.5">
            <Button size="sm" variant="ghost" onClick={onCancel}>
              取消
            </Button>
            <button
              type="button"
              data-finish-confirm-submit=""
              onClick={onConfirm}
              className="press inline-flex h-ctl-sm shrink-0 cursor-pointer items-center justify-center rounded-md bg-control px-3 text-sm font-medium whitespace-nowrap text-danger outline-none select-none transition-colors duration-fast hover:bg-control-hover active:bg-control-pressed focus-visible:ring-2 focus-visible:ring-focus/45 focus-visible:ring-offset-2 focus-visible:ring-offset-bg"
            >
              中断并完成
            </button>
          </div>
        </div>
      ) : null}
    </Popover>
  );
}
