import type { MachineView, SetupItem } from "@/model/types";
import { cn } from "@/ui/cn";
import { CloseIcon, DoneIcon } from "@/ui/icons";
import { Spinner } from "@/ui/Spinner";

import { CopyableCommand } from "./CopyableCommand";

export type SetupItemStatus = "ok" | "problem" | "missing";

/** Three visual states of a doctor check row (docs/protocol.md §5.8). */
export function setupItemStatus(item: SetupItem): SetupItemStatus {
  if (item.ok) return "ok";
  return item.fix.trim() ? "problem" : "missing";
}

/** Number of actionable setup problems for a machine. */
export function setupProblemsCount(machine: Pick<MachineView, "setup" | "setupProblems"> | undefined): number {
  if (!machine) return 0;
  if (machine.setupProblems > 0) return machine.setupProblems;
  return machine.setup?.filter((item) => setupItemStatus(item) === "problem").length ?? 0;
}

/**
 * Environment readiness checklist (`bonfire doctor` results): ready items,
 * actionable problems with a copyable fix line, and unblocking missing tools.
 */
export function SetupList({
  items,
  checking = false,
}: {
  items?: readonly SetupItem[];
  /** When true, renders a loading row instead of nothing while waiting for first check. */
  checking?: boolean;
}) {
  if (!items || items.length === 0) {
    if (!checking) return null;
    return (
      <div data-setup-list="" className="flex items-center gap-3 rounded-lg bg-surface-sunken px-4 py-3 text-sm text-secondary">
        <Spinner size="sm" />
        <span>正在检查这台电脑…</span>
      </div>
    );
  }

  return (
    <div data-setup-list="" className="rounded-lg bg-surface-sunken py-1">
      <ul className="flex flex-col divide-y divide-border">
        {items.map((item) => {
          const status = setupItemStatus(item);
          return (
            <li key={item.name} data-setup-item={item.name} data-setup-status={status} className="flex items-start gap-3 px-4 py-3">
              <span aria-hidden className="mt-0.5 flex size-5 shrink-0 items-center justify-center">
                {status === "ok" ? (
                  <DoneIcon className="size-4 text-new-text" />
                ) : status === "problem" ? (
                  <CloseIcon className="size-4 text-danger" />
                ) : (
                  <span className="inline-block h-0.5 w-2.5 rounded-full bg-tertiary" />
                )}
              </span>
              <div className="flex min-w-0 flex-1 flex-col gap-2">
                <div className="flex items-baseline justify-between gap-2">
                  <span className={cn("min-w-0 truncate text-base font-medium", status === "missing" ? "text-secondary" : "text-text")}>
                    {item.name}
                  </span>
                  {item.detail ? (
                    <span className={cn("shrink-0 text-xs tabular-nums", status === "problem" ? "text-danger" : "text-secondary")}>
                      {item.detail}
                    </span>
                  ) : null}
                </div>
                {status === "problem" ? <CopyableCommand command={item.fix} label={`${item.name} 修复命令`} /> : null}
              </div>
            </li>
          );
        })}
      </ul>
    </div>
  );
}
