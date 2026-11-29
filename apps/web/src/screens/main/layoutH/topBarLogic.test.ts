import { describe, expect, it } from "vitest";

import { capsuleTapAction, capsuleThumbFrame } from "./topBarLogic";

describe("topBarLogic", () => {
  it("opens the sidebar only when tapping the Fire Keeper avatar while already on the Fire Keeper page", () => {
    expect(capsuleTapAction({ currentPage: 0, tappedPage: 0, hasSidebar: true })).toBe("open-sidebar");
    expect(capsuleTapAction({ currentPage: 0, tappedPage: 0, hasSidebar: false })).toBe("go-fire-keeper");
    expect(capsuleTapAction({ currentPage: 0, tappedPage: 0, hasSidebar: true, sidebarOpen: true })).toBe("go-fire-keeper");
    expect(capsuleTapAction({ currentPage: 1, tappedPage: 0, hasSidebar: true })).toBe("go-fire-keeper");
    expect(capsuleTapAction({ currentPage: 0, tappedPage: 1, hasSidebar: true })).toBe("go-agents");
    expect(capsuleTapAction({ currentPage: 1, tappedPage: 1, hasSidebar: true })).toBe("go-agents");
  });

  it("interpolates and clamps the capsule thumb frame between asymmetric slots", () => {
    expect(capsuleThumbFrame(0, 4, 36, 40, 84)).toEqual({ x: 4, width: 36 });
    expect(capsuleThumbFrame(1, 4, 36, 40, 84)).toEqual({ x: 40, width: 84 });
    expect(capsuleThumbFrame(0.5, 4, 36, 40, 84)).toEqual({ x: 22, width: 60 });
    // Sidebar sliding in (progress < 0) keeps thumb parked on the Fire Keeper avatar.
    expect(capsuleThumbFrame(-0.6, 4, 36, 40, 84)).toEqual({ x: 4, width: 36 });
    // Rubber-banding past Agents (progress > 1) keeps thumb on Agents.
    expect(capsuleThumbFrame(1.3, 4, 36, 40, 84)).toEqual({ x: 40, width: 84 });
  });
});
