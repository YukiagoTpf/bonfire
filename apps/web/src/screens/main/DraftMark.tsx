/**
 * Quiet inline draft indicator for session rows and board cards (ui-guidelines 11.8).
 * Plain muted text instead of a neutral Badge so it stays legible on both `bg-bg` and `bg-surface-sunken`.
 */
export function DraftMark() {
  return (
    <span data-draft-mark="" className="shrink-0 text-xs font-medium text-secondary">
      草稿
    </span>
  );
}
