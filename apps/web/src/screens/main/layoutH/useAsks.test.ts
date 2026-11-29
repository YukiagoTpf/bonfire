import { describe, expect, it } from "vitest";

import { baseSnapshot } from "@/dev/fixtures/base";

import { askTarget, sessionState } from "../layoutI/model";
import { ANSWERED_HOLD_MS, askKey, asking, asksUser, failedToRelease, repliesInWords, stillAnswered, writingOn } from "./useAsks";

const hub = baseSnapshot();
const get = (id: string) => {
  const s = hub.sessions.find((x) => x.id === id);
  if (!s) throw new Error(`fixture changed: no ${id}`);
  return s;
};

// Layouts H and I share one rule for who asks (docs/layout.md 12.1): a
// Worker's open card is a red dot on its Leader's row, whether or not the
// Leader itself waits.
describe("who asks, in layouts H and I", () => {
  const login = get("claude:l-login");

  it("puts a Worker's card on its working Leader's row", () => {
    expect(login.attention).toBe("working");
    expect(asksUser(hub, login)).toBe(true);
    // The same as layout I's marks.
    expect(sessionState(hub, login)).toBe("asks");
    const target = askTarget(hub, login);
    expect(target?.worker?.parentId).toBe(login.id);
    expect(target?.session.escalation?.card?.sessionId).toBe(target?.worker?.id);
  });

  it("keeps the time it asks from while the Worker goes on updating, so it is not read out or sorted again", () => {
    const at = askTarget(hub, login)?.session.escalation?.at;
    const worker = askTarget(hub, login)?.worker;
    expect(at).toBeDefined();
    const later = { ...hub, sessions: hub.sessions.map((s) => (s.id === worker?.id ? { ...s, updatedAt: s.updatedAt + 60_000 } : s)) };
    expect(askTarget(later, login)?.session.escalation?.at).toBe(at);
  });

  it("lists that Leader once, as the answer reads it, and never a Worker", () => {
    const rows = asking(hub);
    expect(rows.filter((s) => s.id === login.id)).toHaveLength(1);
    expect(rows.find((s) => s.id === login.id)?.escalation?.card).toBeDefined();
    expect(rows.some((s) => s.role === "worker")).toBe(false);
  });
});

const changed = (id: string, change: Partial<ReturnType<typeof get>>) => {
  const next = { ...hub, sessions: hub.sessions.map((s) => (s.id === id ? { ...s, ...change } : s)) };
  const s = next.sessions.find((x) => x.id === id);
  if (!s) throw new Error(`fixture changed: no ${id}`);
  return { next, s };
};

// A question asked in words (an escalation with no card) is answered from the row with a line of text (docs/web-ui.md 9).
describe("repliesInWords", () => {


  it("is a question with no card: the web-shop Smith passing up a Leader's question", () => {
    expect(repliesInWords(hub, get("codex:k-shop"))).toBe(true);
  });

  it("is not a card: its own, or a Worker's passed up through its Leader", () => {
    expect(repliesInWords(hub, get("claude:s-plan"))).toBe(false);
    expect(repliesInWords(hub, get("grok:l-ci"))).toBe(false);
    const target = askTarget(hub, get("claude:l-login"));
    expect(target && repliesInWords(hub, target.session)).toBe(false);
  });

  it("is not a session that does not wait", () => {
    expect(repliesInWords(hub, get("grok:s-research"))).toBe(false);
  });

  // Review M2: words typed into an agent that shows a menu would land in the menu.
  it("is never a session with a card waiting, even one not placed here yet or handled by its Leader", () => {
    const asked = changed("grok:s-research", { attention: "waiting", brief: { goal: "查", now: "停下来了", ask: "要继续吗？" } });
    expect(repliesInWords(asked.next, asked.s)).toBe(true);
    const counted = changed("grok:s-research", { attention: "waiting", brief: { goal: "查", now: "停下来了", ask: "要继续吗？" }, pendingCards: 1 });
    expect(repliesInWords(counted.next, counted.s)).toBe(false);
    // Its words and a card of its own in its turns, but the escalation does not name the card.
    const onboard = get("claude:s-onboard");
    const placed = changed("claude:s-onboard", { escalation: { text: onboard.escalation?.text ?? "", at: onboard.escalation?.at ?? 0 } });
    expect(repliesInWords(placed.next, placed.s)).toBe(false);
  });
});

// Review M3, L5: what a row asks is told apart by its time and words, so a new question starts empty and an answered one stays answered.
describe("askKey", () => {
  const shop = get("codex:k-shop");

  it("stays while the Firelink still shows the same question after it was answered", () => {
    const later = { ...hub, sessions: hub.sessions.map((s) => (s.id === shop.id ? { ...s, updatedAt: s.updatedAt + 5_000 } : s)) };
    expect(askKey(later, shop.id)).toBe(askKey(hub, shop.id));
    expect(askKey(hub, shop.id)).toBeDefined();
  });

  it("changes with a new question, and is gone once it stops waiting", () => {
    const asked = (change: Partial<typeof shop>) => ({ ...hub, sessions: hub.sessions.map((s) => (s.id === shop.id ? { ...s, ...change } : s)) });
    expect(askKey(asked({ escalation: { text: "新的问题", at: (shop.escalation?.at ?? 0) + 1 } }), shop.id)).not.toBe(askKey(hub, shop.id));
    expect(askKey(asked({ attention: "working", escalation: undefined }), shop.id)).toBeUndefined();
  });
});

// Review round 2, L1: an answer in words hides the red dot while the Firelink still shows the question, at most a minute (layout.md 12.3).
describe("stillAnswered", () => {
  const mark = { key: "1|要继续吗？", at: 1_000 };

  it("holds while the same question shows, up to a minute", () => {
    expect(stillAnswered(mark, mark.key, mark.at + ANSWERED_HOLD_MS - 1)).toBe(true);
    expect(stillAnswered(mark, mark.key, mark.at + ANSWERED_HOLD_MS)).toBe(false);
  });

  it("goes once the question changed or went", () => {
    expect(stillAnswered(mark, "2|别的", mark.at)).toBe(false);
    expect(stillAnswered(mark, undefined, mark.at)).toBe(false);
  });
});

// Review round 2, L3: a draft for a question that is gone keeps its words but holds nothing (no red dot, no send).
describe("writingOn", () => {
  const draft = { key: "1|要继续吗？", text: "先写一半", focused: false };

  it("holds the row while the question it answers is the one shown", () => {
    expect(writingOn(draft, draft.key)).toBe(true);
    expect(writingOn({ ...draft, text: "", focused: true }, draft.key)).toBe(true);
    expect(writingOn({ ...draft, text: "", focused: false }, draft.key)).toBe(false);
  });

  it("not once the question is gone or another one shows", () => {
    expect(writingOn(draft, undefined)).toBe(false);
    expect(writingOn(draft, "2|别的")).toBe(false);
  });
});

// Review round 2, M4: an answer that may have gone through holds its row only while that row is open on that question.
describe("failedToRelease", () => {
  const failed = [{ id: "a", key: "1|q", phase: "failed" as const }];

  it("lets go when another row opens or none is open", () => {
    expect(failedToRelease(failed, "b", () => "1|q")).toEqual(["a"]);
    expect(failedToRelease(failed, null, () => "1|q")).toEqual(["a"]);
  });

  it("lets go when a new question shows; keeps it open when the question just went", () => {
    expect(failedToRelease(failed, "a", () => "2|new")).toEqual(["a"]);
    expect(failedToRelease(failed, "a", () => undefined)).toEqual([]);
    expect(failedToRelease(failed, "a", () => "1|q")).toEqual([]);
  });

  it("never touches one still on its way or just answered", () => {
    expect(failedToRelease([{ id: "a", key: "1|q", phase: "sending" }], "b", () => undefined)).toEqual([]);
  });
});
