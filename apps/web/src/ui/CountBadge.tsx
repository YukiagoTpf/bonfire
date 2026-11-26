/** A red count on white digits, dark enough for 4.5:1 (ui-guidelines 4.1). */
export function CountBadge({ count, label }: { count: number; label: string }) {
  if (count <= 0) return null;
  return (
    <span
      aria-label={label}
      className="inline-flex h-4.5 min-w-4.5 items-center justify-center rounded-full bg-badge px-1 text-[11px] leading-none text-on-badge tabular-nums"
    >
      {count > 99 ? "99+" : count}
    </span>
  );
}
