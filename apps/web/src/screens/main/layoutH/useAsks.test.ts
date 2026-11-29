import { describe, expect, it } from "vitest";

import { baseSnapshot } from "@/dev/fixtures/base";

import { askTarget, sessionState } from "../layoutI/model";
import { askKey, asking, asksUser, repliesInWords } from "./useAsks";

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
