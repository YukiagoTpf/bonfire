import { describe, expect, it } from "vitest";

import { baseSnapshot, minutesAgo } from "@/dev/fixtures/base";

import { fleetBranches } from "./fleet";

// ui-guidelines 7.10: a row stays where it first was; a new turn does not move it.
describe("fleetBranches", () => {
  it("orders a Smith's Leaders by when they started, not by their latest turn", () => {
    const hub = baseSnapshot();
    const leadersOf = (snapshot: typeof hub) =>
      fleetBranches(snapshot)
        .flatMap((b) => b.keepers)
        .find((k) => k.leaders.length > 1)?.leaders.map((l) => l.id) ?? [];
    const before = leadersOf(hub);
    expect(before.length).toBeGreaterThan(1);
    // The first Leader starts a new turn now: it stays first.
    const first = before[0];
    const next = { ...hub, sessions: hub.sessions.map((s) => (s.id === first ? { ...s, turnStartedAt: minutesAgo(0) } : s)) };
    expect(leadersOf(next)).toEqual(before);
  });
});
