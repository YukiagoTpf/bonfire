import { describe, expect, it } from "vitest";

import { baseSnapshot, minutesAgo } from "@/dev/fixtures/base";

import { fleetBranches, soloCount, soloSplit, steadySplit } from "./fleet";

const ids = (list: ReadonlyArray<{ id: string }>) => list.map((s) => s.id);

// ui-guidelines 7.10: a row stays where it first was; a new turn does not move it.
describe("fleetBranches", () => {
  it("orders a Keeper's Leaders by when they started, not by their latest turn", () => {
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

  it("keeps a row the user is on (answering, writing) among the ones that ask, by the rule given", () => {
    const next = { ...hub, sessions: hub.sessions.map((s) => (s.id === "claude:s-plan" ? { ...s, attention: "working" as const, escalation: undefined } : s)) };
    expect(ids(soloSplit(next).asking)).not.toContain("claude:s-plan");
    expect(ids(soloSplit(next, (s) => s.id === "claude:s-plan").asking)).toEqual(["claude:s-plan"]);
  });
});

// Review M4 (7.10): while the pointer or the focus is in the group, its rows do not move.
describe("steadySplit", () => {
  const hub = baseSnapshot();
  const asksNow = (snapshot: typeof hub) => soloSplit(snapshot);

  it("keeps the rows where they were: one that stops asking stays, a new one comes in last", () => {
    const before = asksNow(hub);
    const keep = ids(before.asking);
    const next = {
      ...hub,
      sessions: hub.sessions.map((s) =>
        s.id === keep[0] ? { ...s, attention: "working" as const, escalation: undefined } : s.id === "grok:s-research" ? { ...s, attention: "waiting" as const, brief: { goal: "查", now: "停下来了", ask: "要继续吗？" } } : s,
      ),
    };
    const steady = steadySplit(asksNow(next), keep);
    expect(ids(steady.asking)).toEqual([...keep, "grok:s-research"]);
    expect(ids(steady.folded)).not.toContain(keep[0]);
    expect(ids(steady.folded)).not.toContain("grok:s-research");
  });

  it("lets go of an ended one, and is the live split when nothing holds it", () => {
    const keep = ids(asksNow(hub).asking);
    const next = { ...hub, sessions: hub.sessions.map((s) => (s.id === keep[1] ? { ...s, ended: true } : s)) };
    expect(ids(steadySplit(asksNow(next), keep).asking)).not.toContain(keep[1]);
    expect(steadySplit(asksNow(hub), null)).toEqual(asksNow(hub));
  });
});

// docs/layout.md 12.3: 「独行 · N 个会话 ›」 counts every solo session (it opens the whole list), asking ones too.
describe("soloCount", () => {
  it("counts the asking rows and the folded ones", () => {
    const split = soloSplit(baseSnapshot());
    expect(split.asking.length).toBeGreaterThan(0);
    expect(soloCount(split)).toBe(split.asking.length + split.folded.length);
  });

  it("is there while only asking ones are left", () => {
    expect(soloCount({ asking: soloSplit(baseSnapshot()).asking, folded: [] })).toBeGreaterThan(0);
  });
});
