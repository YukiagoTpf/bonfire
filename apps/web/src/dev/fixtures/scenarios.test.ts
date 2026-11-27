import { describe, expect, it } from "vitest";

import type { HubSnapshot, InteractionView } from "@/model/types";

import { SCENARIOS } from "./scenarios";

const leaders = (snap: HubSnapshot) => snap.sessions.filter((s) => s.role === "leader");

/** The pending cards the home page's red dots point at, by kind. */
function waitingKinds(snap: HubSnapshot): Set<InteractionView["kind"]> {
  const kinds = new Set<InteractionView["kind"]>();
  for (const s of snap.sessions) {
    const card = s.escalation?.card;
    if (!card) continue;
    for (const turn of snap.details[card.sessionId]?.turns ?? []) {
      for (const block of turn.blocks) {
        if (block.kind === "interaction" && block.interaction.id === card.interactionId && block.interaction.state === "pending") kinds.add(block.interaction.kind);
      }
    }
  }
  return kinds;
}

describe("fixtures", () => {
  it("the default day has 3 projects, 6 Leaders and a permission, a single-choice question and a plan waiting", () => {
    const snap = SCENARIOS.default.snapshot();
    expect(snap.projects.length).toBeGreaterThanOrEqual(3);
    expect(leaders(snap).length).toBeGreaterThanOrEqual(6);
    const kinds = waitingKinds(snap);
    for (const kind of ["permission", "question", "plan"] as const) expect(kinds.has(kind), kind).toBe(true);
    const question = snap.details["grok:l-ci"]?.turns.flatMap((t) => t.blocks).find((b) => b.kind === "interaction" && b.interaction.kind === "question");
    expect(question?.kind === "interaction" && question.interaction.kind === "question" && question.interaction.questions.length === 1 && !question.interaction.questions[0]?.multiSelect).toBe(true);
  });

  it("every Leader says what it is doing now", () => {
    for (const name of ["default", "many"] as const) {
      for (const leader of leaders(SCENARIOS[name].snapshot())) {
        expect(leader.recent?.length, leader.id).toBeGreaterThan(0);
        expect(leader.todos?.length, leader.id).toBeGreaterThan(0);
        expect(leader.linesAdded, leader.id).toBeTypeOf("number");
        expect(leader.linesRemoved, leader.id).toBeTypeOf("number");
        expect(leader.workers, leader.id).toBeDefined();
        expect(leader.startedAt, leader.id).toBeGreaterThan(0);
      }
    }
  });

  it("many has about 12 projects and 40 Leaders in 200 sessions, ids unique, generated Workers under their Leaders", () => {
    const snap = SCENARIOS.many.snapshot();
    expect(snap.projects).toHaveLength(12);
    expect(leaders(snap)).toHaveLength(40);
    expect(snap.sessions).toHaveLength(200);
    const ids = new Set(snap.sessions.map((s) => s.id));
    expect(ids.size).toBe(snap.sessions.length);
    for (const s of snap.sessions) {
      if (s.role === "leader" || s.role === "worker") expect(ids.has(s.parentId ?? ""), s.id).toBe(true);
    }
    for (const leader of leaders(snap).filter((l) => l.id.includes(":l-gen-"))) {
      const workers = snap.sessions.filter((s) => s.parentId === leader.id && s.role === "worker");
      expect(workers.length, leader.id).toBe(leader.workers?.total);
    }
  });
});
