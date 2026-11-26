// When the session page folds its pills into one line (docs/web-ui.md,
// SessionView's `compactControls`): short windows, and columns 400 to
// 500 px wide (a phone's outer screen, a Fold's session column), where a
// second row of pills would eat into the conversation.

export const COMPACT_MAX_HEIGHT = 700;
export const COMPACT_MIN_WIDTH = 400;
export const COMPACT_MAX_WIDTH = 500;

/** Whether a session page of this size folds its pills; 0 × 0 (not measured yet): no. */
export function composerIsCompact({ width, height }: { width: number; height: number }): boolean {
  if (width === 0 && height === 0) return false;
  return height < COMPACT_MAX_HEIGHT || (width >= COMPACT_MIN_WIDTH && width <= COMPACT_MAX_WIDTH);
}
