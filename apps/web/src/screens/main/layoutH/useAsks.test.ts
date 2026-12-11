import { describe, expect, it } from "vitest";

import { baseSnapshot, minutesAgo } from "@/dev/fixtures/base";
import { hasParentToldTrouble, hasUserTrouble } from "@/model/trouble";
import {
  troubleBatchInterruptedSnapshot,
  troubleInterruptedSnapshot,
  troubleLegacyHubSnapshot,
  troubleStalledSnapshot,
} from "@/dev/fixtures/trouble";

import { askTarget, projectTreeAskCount, repoAskCount, sessionState, treeReposOf } from "../layoutI/model";
import {
  ANSWERED_HOLD_MS,
  askKey,
  asking,
  asksUser,
  failedToRelease,
  needYouItems,
  partitionNeedYou,
  repliesInWords,
  stillAnswered,
  writingOn,
} from "./useAsks";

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


  it("is a question with no card: the web-shop Keeper passing up a Leader's question", () => {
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

describe("trouble ask building", () => {
  it("builds stalled user asks, suppresses parent_told asks while keeping working, and honors caps.trouble", () => {
    const stalled = troubleStalledSnapshot();
    const userStalled = stalled.sessions.find((s) => s.id === "claude:l-login")!;
    const keeperNudged = stalled.sessions.find((s) => s.id === "claude:k-acme")!;
    const parentToldLeader = stalled.sessions.find((s) => s.id === "agy:l-checkout")!;
    const parentToldWorker = stalled.sessions.find((s) => s.id === "claude:w-login-2")!;

    expect(asksUser(stalled, userStalled)).toBe(true);
    expect(asksUser(stalled, keeperNudged)).toBe(true);
    expect(sessionState(stalled, userStalled)).toBe("asks");
    expect(sessionState(stalled, keeperNudged)).toBe("asks");
    expect(repliesInWords(stalled, keeperNudged)).toBe(false);

    // parent_told keeps working with zero ask / red dot.
    expect(asksUser(stalled, parentToldLeader)).toBe(false);
    expect(asksUser(stalled, parentToldWorker)).toBe(false);
    expect(sessionState(stalled, parentToldLeader)).toBe("working");
    expect(sessionState(stalled, parentToldWorker)).toBe("working");
    expect(asking(stalled).some((s) => s.id === parentToldLeader.id || s.id === parentToldWorker.id)).toBe(false);

    const items = needYouItems(stalled);
    expect(items.find((i) => i.session.id === userStalled.id)?.question).toBe("12 分钟没有进展");
    expect(items.find((i) => i.session.id === keeperNudged.id)?.question).toBe("1 小时 5 分钟没有进展");

    // Old hub without trouble capability shows nothing new.
    const legacy = troubleLegacyHubSnapshot();
    expect(hasUserTrouble(legacy, legacy.sessions.find((s) => s.id === "claude:l-login")!)).toBe(false);
    expect(hasUserTrouble(legacy, legacy.sessions.find((s) => s.id === "claude:k-acme")!)).toBe(false);
    expect(hasParentToldTrouble(legacy, legacy.sessions.find((s) => s.id === "agy:l-checkout")!)).toBe(false);
    expect(needYouItems(legacy).some((i) => i.trouble !== undefined)).toBe(false);
  });

  it("includes ended interrupted non-worker sessions in asks and groups batch_size > 1 once", () => {
    const interrupted = troubleInterruptedSnapshot();
    const solo = interrupted.sessions.find((s) => s.id === "grok:s-research")!;
    const leader = interrupted.sessions.find((s) => s.id === "claude:l-login")!;
    expect(solo.ended).toBe(true);
    expect(asksUser(interrupted, solo)).toBe(true);
    expect(asksUser(interrupted, leader)).toBe(true);
    expect(sessionState(interrupted, solo)).toBe("asks");
    expect(sessionState(interrupted, leader)).toBe("asks");

    const singleItems = needYouItems(interrupted);
    expect(singleItems.find((i) => i.session.id === solo.id)?.question).toBe("工作中中断了 · 5 分钟前");
    expect(singleItems.find((i) => i.session.id === leader.id)?.question).toBe("工作中中断了 · 8 分钟前");

    // Interrupted worker never surfaces in the user's asks.
    const workerIntr = {
      ...interrupted,
      sessions: interrupted.sessions.map((s) =>
        s.id === "claude:w-login-2"
          ? {
              ...s,
              ended: true,
              attention: "working" as const,
              trouble: { kind: "interrupted" as const, sinceMs: minutesAgo(4), step: 0, parentTold: true },
            }
          : s,
      ),
    };
    expect(asksUser(workerIntr, workerIntr.sessions.find((s) => s.id === "claude:w-login-2")!)).toBe(false);

    const batch = troubleBatchInterruptedSnapshot();
    const batchItems = needYouItems(batch);
    const partitioned = partitionNeedYou(batchItems, batch);
    const batchEntry = partitioned.find((e) => e.kind === "batch");
    expect(batchEntry).toBeDefined();
    if (batchEntry?.kind === "batch") {
      expect(batchEntry.group.count).toBe(3);
      expect(batchEntry.group.items.map((i) => i.session.id)).toEqual(["claude:k-acme", "grok:l-ci", "grok:s-research"]);
    }
    expect(partitioned.filter((e) => e.kind === "item" && e.item.trouble?.batchId === "batch-herdr-restart")).toHaveLength(0);

    // When one session in the batch leaves (while batchSize on the remaining 2 still says 3), count reflects the 2 listed sessions.
    const twoLeft = {
      ...batch,
      sessions: batch.sessions.map((s) =>
        s.id === "claude:k-acme" ? { ...s, ended: false, attention: "quiet" as const, trouble: undefined } : s,
      ),
    };
    const twoPartitioned = partitionNeedYou(needYouItems(twoLeft), twoLeft);
    const twoBatch = twoPartitioned.find((e) => e.kind === "batch");
    expect(twoBatch?.kind === "batch" ? twoBatch.group.count : undefined).toBe(2);
    expect(twoBatch?.kind === "batch" ? twoBatch.group.items.map((i) => i.session.id) : []).toEqual(["grok:l-ci", "grok:s-research"]);

    // When only one session remains (even with stale batchId/batchSize > 1), render a normal interrupted ask instead of a group.
    const oneLeft = {
      ...twoLeft,
      sessions: twoLeft.sessions.map((s) =>
        s.id === "grok:l-ci" ? { ...s, ended: false, attention: "quiet" as const, trouble: undefined } : s,
      ),
    };
    const onePartitioned = partitionNeedYou(needYouItems(oneLeft), oneLeft);
    expect(onePartitioned.some((e) => e.kind === "batch")).toBe(false);
    expect(onePartitioned.find((e) => e.kind === "item" && e.item.session.id === "grok:s-research")).toBeDefined();
  });

  it("shows stalled Worker at step >= 2 with parentTold=false in asks while keeping parentTold=true Workers out", () => {
    const toldSnap = troubleStalledSnapshot();
    const toldWorker = toldSnap.sessions.find((s) => s.id === "claude:w-login-2")!;
    expect(hasUserTrouble(toldSnap, toldWorker)).toBe(false);
    expect(asksUser(toldSnap, toldWorker)).toBe(false);
    expect(sessionState(toldSnap, toldWorker)).toBe("working");
    expect(needYouItems(toldSnap).some((i) => i.session.id === toldWorker.id)).toBe(false);
    expect(
      partitionNeedYou(needYouItems(toldSnap), toldSnap).some(
        (e) => e.kind === "item" && e.item.session.id === toldWorker.id,
      ),
    ).toBe(false);

    const step2Snap = baseSnapshot();
    step2Snap.sessions = step2Snap.sessions.map((s) =>
      s.id === "claude:w-login-2"
        ? {
            ...s,
            attention: "waiting" as const,
            working: true,
            trouble: {
              kind: "stalled" as const,
              sinceMs: minutesAgo(32),
              step: 2,
              parentTold: false,
            },
          }
        : s,
    );
    const worker = step2Snap.sessions.find((s) => s.id === "claude:w-login-2")!;
    expect(hasUserTrouble(step2Snap, worker)).toBe(true);
    expect(asksUser(step2Snap, worker)).toBe(true);
    expect(sessionState(step2Snap, worker)).toBe("asks");

    const items = needYouItems(step2Snap);
    const entry = items.find((i) => i.session.id === worker.id);
    expect(entry).toMatchObject({ where: "acme-api · Worker", question: "32 分钟没有进展" });
    expect(
      partitionNeedYou(items, step2Snap).some(
        (e) => e.kind === "item" && e.item.session.id === worker.id,
      ),
    ).toBe(true);

    const acmeRepo = treeReposOf(step2Snap).find((r) => r.project === "acme-api")!;
    const baseRepo = treeReposOf(baseSnapshot()).find((r) => r.project === "acme-api")!;
    expect(projectTreeAskCount(step2Snap, acmeRepo)).toBe(projectTreeAskCount(baseSnapshot(), baseRepo) + 1);
    expect(repoAskCount(step2Snap, acmeRepo)).toBe(repoAskCount(baseSnapshot(), baseRepo) + 1);
  });

  it("keeps Keeper step 1 auto-nudge (parentTold=false, attention=working) out of asks", () => {
    const keeperStep1Snap = baseSnapshot();
    keeperStep1Snap.sessions = keeperStep1Snap.sessions.map((s) =>
      s.id === "claude:k-acme"
        ? {
            ...s,
            attention: "working" as const,
            working: true,
            trouble: {
              kind: "stalled" as const,
              sinceMs: minutesAgo(12),
              step: 1,
              parentTold: false,
              nudgedAtMs: minutesAgo(0),
            },
          }
        : s,
    );
    const keeper = keeperStep1Snap.sessions.find((s) => s.id === "claude:k-acme")!;
    expect(hasUserTrouble(keeperStep1Snap, keeper)).toBe(false);
    expect(asksUser(keeperStep1Snap, keeper)).toBe(false);
    expect(sessionState(keeperStep1Snap, keeper)).toBe("working");
    expect(asking(keeperStep1Snap).some((s) => s.id === keeper.id)).toBe(false);
    expect(needYouItems(keeperStep1Snap).some((i) => i.session.id === keeper.id)).toBe(false);
    expect(
      partitionNeedYou(needYouItems(keeperStep1Snap), keeperStep1Snap).some(
        (e) => e.kind === "item" && e.item.session.id === keeper.id,
      ),
    ).toBe(false);
  });

  it("falls back to a visible Worker asking when its Leader is hidden as pane_unverified (W4)", () => {
    const snap = baseSnapshot();
    // Hide Leader claude:l-login while keeping its Worker codex:w-login-1 (which has a pending permission card) visible.
    snap.sessions = snap.sessions.map((s) =>
      s.id === "claude:l-login" ? { ...s, paneUnverified: true } : s,
    );
    const hiddenLeader = snap.sessions.find((s) => s.id === "claude:l-login")!;
    const visibleWorker = snap.sessions.find((s) => s.id === "codex:w-login-1")!;

    expect(askTarget(snap, hiddenLeader)).toBeUndefined();
    const target = askTarget(snap, visibleWorker);
    expect(target?.session.id).toBe("codex:w-login-1");
    expect(target?.worker?.id).toBe("codex:w-login-1");
    expect(asking(snap).some((s) => s.id === "codex:w-login-1")).toBe(true);

    const items = needYouItems(snap);
    expect(items.some((i) => i.session.id === "claude:l-login")).toBe(false);
    const workerItem = items.find((i) => i.session.id === "codex:w-login-1");
    expect(workerItem).toBeDefined();
    expect(workerItem?.where).toBe("acme-api · Worker");

    const acmeRepo = treeReposOf(snap).find((r) => r.project === "acme-api")!;
    expect(projectTreeAskCount(snap, acmeRepo)).toBeGreaterThanOrEqual(1);
  });

  it("ranks destructive permissions in the same top tier as trouble/error, ahead of older normal asks (W8)", () => {
    const snap = baseSnapshot();
    const olderNormalTime = minutesAgo(30);
    const newerDestructiveTime = minutesAgo(2);
    const olderTroubleTime = minutesAgo(5);
    snap.sessions = snap.sessions.map((s) => {
      if (s.id === "grok:l-ci") {
        return { ...s, attention: "waiting" as const, updatedAt: olderNormalTime, escalation: { text: "用哪个镜像？", at: olderNormalTime }, trouble: undefined };
      }
      if (s.id === "claude:s-plan") {
        return { ...s, attention: "waiting" as const, updatedAt: newerDestructiveTime, escalation: undefined, trouble: undefined };
      }
      if (s.id === "grok:s-research") {
        return {
          ...s,
          ended: true,
          attention: "waiting" as const,
          updatedAt: olderTroubleTime,
          escalation: undefined,
          trouble: { kind: "interrupted" as const, sinceMs: olderTroubleTime, step: 0, parentTold: false },
        };
      }
      return { ...s, attention: "quiet" as const, escalation: undefined, trouble: undefined };
    });
    snap.details = {
      "claude:s-plan": {
        queued: [],
        background: [],
        turns: [
          {
            id: "t-dest",
            cause: "you",
            prompt: "清理",
            startedAt: newerDestructiveTime,
            state: "running",
            blocks: [
              {
                kind: "interaction",
                id: "b-dest",
                interaction: {
                  id: "ix-dest",
                  kind: "permission",
                  state: "pending",
                  tool: "shell",
                  summary: "rm -rf build",
                  scopes: ["once"],
                  destructive: true,
                },
              },
            ],
          },
        ],
      },
    };
    // Make claude:s-plan's escalation point to its destructive card (as mapping does).
    snap.sessions = snap.sessions.map((s) =>
      s.id === "claude:s-plan"
        ? { ...s, escalation: { text: "要运行 rm -rf build", card: { sessionId: "claude:s-plan", interactionId: "ix-dest" }, at: newerDestructiveTime } }
        : s,
    );

    const orderedIds = needYouItems(snap).map((i) => i.session.id);
    // Trouble (5m ago) and destructive (2m ago) share tier 0 (sorted by age), both ahead of 30m-old normal ask.
    expect(orderedIds).toEqual(["grok:s-research", "claude:s-plan", "grok:l-ci"]);
  });

  it("ranks a session by the highest-tier pending card even when an older ordinary question is its escalationCard (X2)", () => {
    const snap = baseSnapshot();
    const oldestNormalAsk = minutesAgo(30);
    const olderQuestionOnMixed = minutesAgo(10);
    snap.sessions = snap.sessions.map((s) => {
      if (s.id === "grok:l-ci") {
        return { ...s, attention: "waiting" as const, updatedAt: oldestNormalAsk, escalation: { text: "用哪个镜像？", at: oldestNormalAsk }, trouble: undefined };
      }
      if (s.id === "claude:s-plan") {
        return {
          ...s,
          attention: "waiting" as const,
          updatedAt: olderQuestionOnMixed,
          // escalationCard points at the older ordinary question (tier 1), NOT the newer destructive permission (tier 0).
          escalation: { text: "先改哪边？", card: { sessionId: "claude:s-plan", interactionId: "ix-old-q" }, at: olderQuestionOnMixed },
          trouble: undefined,
        };
      }
      return { ...s, attention: "quiet" as const, escalation: undefined, trouble: undefined };
    });
    snap.details = {
      "claude:s-plan": {
        queued: [],
        background: [],
        turns: [
          {
            id: "t-mixed-1",
            cause: "you",
            prompt: "重构",
            startedAt: olderQuestionOnMixed,
            state: "running",
            blocks: [
              {
                kind: "interaction",
                id: "b-old-q",
                interaction: {
                  id: "ix-old-q",
                  kind: "question",
                  state: "pending",
                  questions: [{ header: "方向", question: "先改哪边？", multiSelect: false, options: [{ label: "前端" }, { label: "后端" }] }],
                },
              },
              {
                kind: "interaction",
                id: "b-new-dest",
                interaction: {
                  id: "ix-new-dest",
                  kind: "permission",
                  state: "pending",
                  tool: "shell",
                  summary: "rm -rf dist",
                  scopes: ["once"],
                  destructive: true,
                },
              },
            ],
          },
        ],
      },
    };

    const orderedIds = needYouItems(snap).map((i) => i.session.id);
    // claude:s-plan has a pending destructive permission alongside an older ordinary question -> tier 0, ahead of 30m-old grok:l-ci.
    expect(orderedIds).toEqual(["claude:s-plan", "grok:l-ci"]);
  });
});
