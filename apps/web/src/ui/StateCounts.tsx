import { StatusDot } from "./StatusDot";

/**
 * 「● 1 ● 2」: how many sessions wait, work and have news, a dot and a
 * number each; screen readers hear the words (ui-guidelines 4.3). Zeros
 * are left out (11.1). For a project row, a Keeper row, a narrow summary.
 */
export function StateCounts({ waiting, working, fresh }: { waiting: number; working: number; fresh: number }) {
  const items = [
    ["waiting", waiting, "件要你回答"],
    ["working", working, "个工作中"],
    ["new", fresh, "个新进展"],
  ] as const;
  return (
    <span className="inline-flex shrink-0 items-center gap-2 text-xs text-secondary tabular-nums">
      {items.map(([tone, n, word]) =>
        n ? (
          <span key={tone} className="inline-flex items-center gap-1">
            <StatusDot tone={tone} />
            {n}
            <span className="sr-only">{word}</span>
          </span>
        ) : null,
      )}
    </span>
  );
}
