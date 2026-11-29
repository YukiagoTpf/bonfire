export type CapsuleTapResult = "open-sidebar" | "go-fire-keeper" | "go-agents";

/**
 * Resolves what tapping either side of the Layout H top-bar capsule should do
 * (docs/layout.md 12.3):
 * - Tapping the Fire Keeper avatar while already on the Fire Keeper page opens
 *   the collapsible sidebar (when one exists and is not already open).
 * - Tapping the Fire Keeper avatar from Agents switches to Fire Keeper.
 * - Tapping Agents switches to Agents.
 */
export function capsuleTapAction({
  currentPage,
  tappedPage,
  hasSidebar,
  sidebarOpen = false,
}: {
  currentPage: number;
  tappedPage: number;
  hasSidebar: boolean;
  sidebarOpen?: boolean;
}): CapsuleTapResult {
  if (tappedPage === 0) {
    if (currentPage === 0 && hasSidebar && !sidebarOpen) return "open-sidebar";
    return "go-fire-keeper";
  }
  return "go-agents";
}

/**
 * Linearly interpolates the sliding thumb's offset and width between the round
 * Fire Keeper avatar slot (progress 0) and the 「Agents」 slot (progress 1),
 * clamped to [0, 1] so pulling the sidebar in leaves the thumb parked on the avatar.
 */
export function capsuleThumbFrame(
  progress: number,
  leftX: number,
  leftWidth: number,
  rightX: number,
  rightWidth: number,
): { x: number; width: number } {
  const p = Math.min(1, Math.max(0, progress));
  return {
    x: leftX + p * (rightX - leftX),
    width: leftWidth + p * (rightWidth - leftWidth),
  };
}
