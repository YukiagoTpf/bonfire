import { describe, expect, it } from "vitest";

import { baseSnapshot } from "@/dev/fixtures/base";

import { askTarget, sessionState } from "../layoutI/model";
import { asking, asksUser, repliesInWords } from "./useAsks";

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

// A question asked in words (an escalation with no card) is answered from the row with a line of text (docs/web-ui.md 9).
describe("repliesInWords", () => {
  it("is a question with no card: the web-shop Smith passing up a Leader's question", () => {
    expect(repliesInWords(get("codex:k-shop"))).toBe(true);
  });

  it("is not a card: its own, or a Worker's passed up through its Leader", () => {
    expect(repliesInWords(get("claude:s-plan"))).toBe(false);
    expect(repliesInWords(get("grok:l-ci"))).toBe(false);
    const target = askTarget(hub, get("claude:l-login"));
    expect(target && repliesInWords(target.session)).toBe(false);
  });

  it("is not a session that does not wait", () => {
    expect(repliesInWords(get("grok:s-research"))).toBe(false);
  });
});
