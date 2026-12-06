import { afterEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";

import {
  MAX_OUTGOING_MESSAGES,
  SHOW_SENDING_DELAY_MS,
  SessionOutgoingStore,
  filterUnmatchedOutgoing,
  normalizeOutgoingText,
  outgoingMessagesFor,
  retryOutgoingMessage,
} from "./outgoingMessages";
import { MaybeDoneError, SendUnconfirmedError } from "./transport";
import type { SessionDetail, TurnView } from "./types";

function turn(partial: Partial<TurnView> & Pick<TurnView, "id" | "prompt">): TurnView {
  return {
    cause: "you",
    startedAt: 1_000,
    state: "done",
    blocks: [],
    ...partial,
  };
}

function detail(turns: TurnView[] = [], queued: SessionDetail["queued"] = []): SessionDetail {
  return { turns, queued, background: [] };
}

describe("SessionOutgoingStore", () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it("hides `发送中` for the first 0.6s and reveals it once the delay elapses", () => {
    vi.useFakeTimers();
    const store = new SessionOutgoingStore();
    const localId = store.startSend({ clientMsgId: "m1", text: "hello" });

    expect(store.getSnapshot()).toHaveLength(1);
    expect(store.get(localId)).toMatchObject({ status: "sending", showSendingLabel: false });

    vi.advanceTimersByTime(SHOW_SENDING_DELAY_MS - 1);
    expect(store.get(localId)?.showSendingLabel).toBe(false);

    vi.advanceTimersByTime(1);
    expect(store.get(localId)).toMatchObject({ status: "sending", showSendingLabel: true });

    // Resolving YES transitions cleanly to delivered without a label until transcript arrives.
    store.resolveSend(localId);
    expect(store.get(localId)).toMatchObject({ status: "delivered", showSendingLabel: false });
  });

  it("swaps in place when transcript arrives by clientMsgId or normalized text without duplicates", () => {
    const store = new SessionOutgoingStore();
    const prior = turn({ id: "t-old", prompt: "Fix tests", seqTo: 10 });
    const localId = store.startSend({
      clientMsgId: "m-new",
      text: "  Fix\n  tests  ",
      anchor: { detail: detail([prior]) },
    });

    // Matching an older turn or prepended loadEarlier history must NOT remove the new bubble.
    const withEarlier = detail([turn({ id: "t-earlier", prompt: "Fix tests", seqTo: 2 }), prior]);
    store.reconcile({ detail: withEarlier });
    expect(store.get(localId)).toBeDefined();

    // A matching clientMsgId anywhere replaces the bubble even before text comparison.
    const withClientMatch = detail([prior, turn({ id: "t-next", prompt: "different", clientMsgId: "m-new", seqTo: 12 })]);
    expect(filterUnmatchedOutgoing(store.getSnapshot(), { detail: withClientMatch })).toEqual([]);
    store.reconcile({ detail: withClientMatch });
    expect(store.getSnapshot()).toEqual([]);

    // Without clientMsgId, whitespace-normalized text matches only user items at/after send.
    const localFallback = store.startSend({
      clientMsgId: "m-text",
      text: "Check\t\nCI logs",
      anchor: { detail: withClientMatch },
    });
    expect(normalizeOutgoingText("Check\t\nCI logs")).toBe("Check CI logs");
    const nextDetail = detail([
      ...withClientMatch.turns,
      turn({ id: "t-after", prompt: "Check CI   logs", seqTo: 14 }),
    ]);
    expect(filterUnmatchedOutgoing(store.getSnapshot(), { detail: nextDetail })).toEqual([]);
    store.reconcile({ detail: nextDetail });
    expect(store.get(localFallback)).toBeUndefined();
  });

  it("handles NOT_SUBMITTED -> 重发 -> YES with retryOf and clears unsure/maybe on transcript match", async () => {
    const transport = new FakeTransport(SCENARIOS.default);
    const sendSpy = vi.spyOn(transport, "send");
    try {
      const store = outgoingMessagesFor(transport, "claude:l-login");
      const attachments = [{ blobId: "0123456789abcdef0123456789abcdef", name: "spec.txt", mime: "text/plain", size: 12 }];
      const id = store.startSend({
        clientMsgId: "orig-id",
        text: "Retry this",
        uploadedAttachments: attachments,
      });

      expect(store.failSend(id, new SendUnconfirmedError("可能没发出去", "not_submitted"))).toBe("handled");
      expect(store.get(id)).toMatchObject({ status: "unsure", retrying: false });

      // While retrying, double-tapping returns undefined and sends retryOf = originalClientMsgId with attachments.
      let resolveRetry!: () => void;
      sendSpy.mockImplementationOnce(() => new Promise<void>((res) => { resolveRetry = res; }));
      const p = retryOutgoingMessage(transport, "claude:l-login", id);
      expect(p).toBeDefined();
      expect(retryOutgoingMessage(transport, "claude:l-login", id)).toBeUndefined();
      expect(store.get(id)).toMatchObject({ status: "sending", retrying: true });
      const secondId = store.get(id)?.clientMsgIds[1];
      expect(secondId).toBeDefined();
      expect(secondId).not.toBe("orig-id");
      expect(sendSpy).toHaveBeenCalledWith(
        "claude:l-login",
        "Retry this",
        undefined,
        secondId,
        attachments,
        { retryOf: "orig-id" },
      );

      // Concurrent transcript arrival removes an unsure/retrying/maybe bubble immediately.
      resolveRetry();
      await p;
      expect(store.get(id)).toMatchObject({ status: "delivered", retrying: false });
      store.reconcile({ detail: detail([turn({ id: "t-1", prompt: "Retry this", clientMsgId: secondId })]) });
      expect(store.getSnapshot()).toEqual([]);

      // Unsure/maybe bubbles also disappear if the matching turn lands later.
      const id2 = store.startSend({ clientMsgId: "u2", text: "Maybe one" });
      expect(store.failSend(id2, new MaybeDoneError("可能已经发出去了"))).toBe("handled");
      expect(store.get(id2)).toMatchObject({ status: "maybe" });
      store.reconcile({ detail: detail([turn({ id: "t-2", prompt: "Maybe one" })]) });
      expect(store.get(id2)).toBeUndefined();
    } finally {
      transport.dispose();
    }
  });

  it("removes the bubble on delivery NONE refusal and on queue or interrupt-restore", () => {
    const store = new SessionOutgoingStore();
    const idNone = store.startSend({ clientMsgId: "n1", text: "Blocked by dialog" });
    expect(store.failSend(idNone, new Error("终端里有对话框挡着"))).toBe("restore");
    expect(store.get(idNone)).toBeUndefined();

    // Queued swap avoids showing both local bubble and QueuedList.
    const existingQueue = [{ id: "0:hello", text: "hello" }];
    const idQueued = store.startSend({
      clientMsgId: "q2",
      text: "hello",
      anchor: { detail: detail([], existingQueue) },
    });
    store.reconcile({ detail: detail([], existingQueue) });
    expect(store.get(idQueued)).toBeDefined();
    store.reconcile({ detail: detail([], [...existingQueue, { id: "1:hello", text: "hello" }]) });
    expect(store.get(idQueued)).toBeUndefined();

    // Interrupt-restore back to session.draft/composer removes matching bubble.
    const idRestored = store.startSend({
      clientMsgId: "r1",
      text: "Interrupted prompt",
      anchor: { draft: { text: "", at: 100, deviceName: "my-mac" } },
    });
    store.reconcile({ draft: { text: "Interrupted prompt", at: 200, deviceName: "my-mac" }, composerDraft: "" });
    expect(store.get(idRestored)).toBeDefined();
    store.reconcile({ draft: { text: "Interrupted prompt", at: 200, deviceName: "my-mac" }, composerDraft: "Interrupted prompt" });
    expect(store.get(idRestored)).toBeUndefined();
  });

  it("caps stored outgoing bubbles per session", () => {
    const store = new SessionOutgoingStore();
    for (let i = 0; i < MAX_OUTGOING_MESSAGES + 5; i++) {
      store.startSend({ clientMsgId: `m-${i}`, text: `msg ${i}` });
    }
    expect(store.getSnapshot()).toHaveLength(MAX_OUTGOING_MESSAGES);
    expect(store.getSnapshot()[0]?.text).toBe("msg 5");
  });

  it("drops unmatched delivered bubbles after 20 s not-working, keeps them while working, and never expires unsure/maybe", async () => {
    vi.useFakeTimers();
    let now = 10_000;
    const idleStore = new SessionOutgoingStore(() => now);
    const deliveredId = idleStore.startSend({
      clientMsgId: "slash-1",
      text: "/compact",
      anchor: { working: false },
    });
    const unsureId = idleStore.startSend({
      clientMsgId: "u-1",
      text: "unsure prompt",
      anchor: { working: false },
    });
    const maybeId = idleStore.startSend({
      clientMsgId: "m-1",
      text: "maybe prompt",
      anchor: { working: false },
    });

    idleStore.resolveSend(deliveredId);
    idleStore.failSend(unsureId, new SendUnconfirmedError("可能没发出去", "not_submitted"));
    idleStore.failSend(maybeId, new MaybeDoneError("可能已经发出去了"));

    // Still present right before 20 s idle elapses.
    now += 19_999;
    await vi.advanceTimersByTimeAsync(19_999);
    expect(idleStore.get(deliveredId)).toBeDefined();
    expect(idleStore.get(unsureId)).toBeDefined();
    expect(idleStore.get(maybeId)).toBeDefined();

    // Dropped at 20 s not-working; unsure and maybe stay until transcript match or cap.
    now += 1;
    await vi.advanceTimersByTimeAsync(1);
    expect(idleStore.get(deliveredId)).toBeUndefined();
    expect(idleStore.get(unsureId)).toBeDefined();
    expect(idleStore.get(maybeId)).toBeDefined();

    // Delivered while working stays past 20 s until work stops, then waits 20 s not-working.
    const workingStore = new SessionOutgoingStore(() => now);
    const workingId = workingStore.startSend({
      clientMsgId: "w-1",
      text: "queued by runtime",
      anchor: { working: true },
    });
    workingStore.resolveSend(workingId);

    now += 60_000;
    await vi.advanceTimersByTimeAsync(60_000);
    workingStore.reconcile({ working: true });
    expect(workingStore.get(workingId)).toBeDefined();

    workingStore.reconcile({ working: false });
    now += 19_999;
    await vi.advanceTimersByTimeAsync(19_999);
    expect(workingStore.get(workingId)).toBeDefined();

    now += 1;
    await vi.advanceTimersByTimeAsync(1);
    expect(workingStore.get(workingId)).toBeUndefined();

    // Injected clock advance also expires unmatched delivered entries during reconcile.
    const clockStore = new SessionOutgoingStore(() => now);
    const clockId = clockStore.startSend({ clientMsgId: "clk-1", text: "/model", anchor: { working: false } });
    clockStore.resolveSend(clockId);
    now += 19_999;
    clockStore.reconcile({ working: false });
    expect(clockStore.get(clockId)).toBeDefined();
    now += 1;
    clockStore.reconcile({ working: false });
    expect(clockStore.get(clockId)).toBeUndefined();

    idleStore.clear();
    workingStore.clear();
    clockStore.clear();
  });
});
