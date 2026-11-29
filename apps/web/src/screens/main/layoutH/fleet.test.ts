import { describe, expect, it } from "vitest";

import { baseSnapshot, minutesAgo } from "@/dev/fixtures/base";

import { fleetBranches, soloSplit } from "./fleet";

const ids = (list: ReadonlyArray<{ id: string }>) => list.map((s) => s.id);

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

// docs/layout.md 12.3: a solo session that waits on the user has a row of its own; the rest fold into 「独行 · N 个会话」.
describe("soloSplit", () => {
  const hub = baseSnapshot();

  it("gives the solo sessions that ask their own rows and folds every other one, new ones too", () => {
    const { asking, folded } = soloSplit(hub);
    expect(ids(asking).sort()).toEqual(["claude:s-onboard", "claude:s-plan", "pi:s-notes"]);
    expect(ids(folded)).toContain("claude:s-slog");
    expect(ids(folded)).toContain("grok:s-research");
    expect(folded.every((s) => s.role === "solo" && !s.ended && s.attention !== "waiting")).toBe(true);
    expect([...asking, ...folded].some((s) => s.role !== "solo")).toBe(false);
  });

  it("keeps a row it is answering on while the answer is said, after the session stopped asking", () => {
    const next = { ...hub, sessions: hub.sessions.map((s) => (s.id === "claude:s-plan" ? { ...s, attention: "working" as const, escalation: undefined } : s)) };
    expect(ids(soloSplit(next).asking)).not.toContain("claude:s-plan");
    expect(ids(soloSplit(next, (id) => id === "claude:s-plan").asking)).toContain("claude:s-plan");
  });
});
