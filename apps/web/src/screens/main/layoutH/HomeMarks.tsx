import type { HomeMark, NeedKind } from "@/model/home";
import { homeMarkToStatus, StatusMark, TaskRing } from "@/ui/agent";

/** Leading 16 px mark for a 「需要你」 row (design-system 3.5, 4.2, 6). */
export function NeedMark({ kind }: { kind: NeedKind }) {
  return <StatusMark state={kind === "error" ? "error" : "needs"} pop />;
}

/** Machine online/offline mark in section headers (design-system 4.2, 6). */
export function MachineOnlineMark({ online }: { online: boolean }) {
  return <StatusMark state={online ? "online" : "offline"} slot={false} />;
}

/**
 * Rollup status mark on a project row (design-system 4.2, 4.3, 6).
 * Matches text to the mark: 「出错」 or 「出错 · N 等你」 on error, 「N 等你」 on needs.
 */
export function ProjectRollupMark({ mark, waitingCount = 0 }: { mark: HomeMark; waitingCount?: number }) {
  if (mark === "none") return null;
  const state = homeMarkToStatus(mark);
  if (mark === "error") {
    const text = waitingCount > 0 ? `出错 · ${waitingCount} 等你` : "出错";
    return (
      <span className="inline-flex shrink-0 items-center gap-1 text-xs text-secondary tabular-nums">
        <StatusMark state={state} slot={false} />
        <span>{text}</span>
      </span>
    );
  }
  if (mark === "needs" && waitingCount > 0) {
    return (
      <span className="inline-flex shrink-0 items-center gap-1 text-xs text-secondary tabular-nums">
        <StatusMark state={state} slot={false} pop />
        <span>{`${waitingCount} 等你`}</span>
      </span>
    );
  }
  return <StatusMark state={state} slot={false} pop={mark === "needs"} />;
}

/** Compact task progress ring (`3/5`) on project rows (design-system 6, 7.1). */
export function InlineTaskRing({ done, total, active }: { done: number; total: number; active: boolean }) {
  if (total <= 0) return null;
  return <TaskRing done={done} total={total} active={active} size={18} />;
}
