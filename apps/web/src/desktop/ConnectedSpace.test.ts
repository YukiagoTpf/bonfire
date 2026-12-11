import { describe, expect, it } from "vitest";

import { baseSnapshot } from "@/dev/fixtures/base";
import { hiddenPaneUnverifiedSnapshot } from "@/dev/fixtures/trouble";

import { spaceAttentionCounts } from "./ConnectedSpace";

describe("spaceAttentionCounts (W2)", () => {
  it("excludes pane_unverified sessions from global waiting and local working/waiting tray counts", () => {
    const clean = baseSnapshot();
    const cleanLocalOnly = {
      ...clean,
      sessions: clean.sessions.map((s) => ({
        ...s,
        attention: "quiet" as const,
        working: false,
        escalation: undefined,
        trouble: undefined,
      })),
    };
    const template = cleanLocalOnly.sessions[0]!;
    const withTwoHiddenWaiting = {
      ...cleanLocalOnly,
      sessions: [
        ...cleanLocalOnly.sessions,
        {
          ...template,
          id: "m-1/native/codex:hidden-1",
          machineId: "m-1",
          ended: false,
          sleeping: false,
          attention: "waiting" as const,
          paneUnverified: true,
        },
        {
          ...template,
          id: "m-1/native/codex:hidden-2",
          machineId: "m-1",
          ended: false,
          sleeping: false,
          attention: "waiting" as const,
          paneUnverified: true,
        },
        {
          ...template,
          id: "m-1/native/codex:hidden-work",
          machineId: "m-1",
          ended: false,
          sleeping: false,
          attention: "working" as const,
          paneUnverified: true,
        },
      ],
    };

    // Two hidden waiting + one hidden working Codex session must leave tray/dock counts at 0.
    expect(spaceAttentionCounts(withTwoHiddenWaiting, "m-1")).toEqual({
      waiting: 0,
      localWorking: 0,
      localWaiting: 0,
    });

    // Adding pane-unverified sessions onto the full fixture never changes any count.
    expect(spaceAttentionCounts(hiddenPaneUnverifiedSnapshot(), "m-1")).toEqual(
      spaceAttentionCounts(baseSnapshot(), "m-1"),
    );
  });
});
