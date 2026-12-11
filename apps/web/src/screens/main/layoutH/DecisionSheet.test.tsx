// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { troubleBatchInterruptedSnapshot, troubleInterruptedSnapshot } from "@/dev/fixtures/trouble";
import { TransportProvider } from "@/model/hub";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { TooltipProvider } from "@/ui/Tooltip";

import { DECISION_RECEIPT_MS, DecisionSheet } from "./DecisionSheet";

function setInputValue(input: HTMLInputElement | HTMLTextAreaElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(input), "value")?.set;
  setter?.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
}

const counterText = () => document.body.querySelector("[data-decision-counter]")?.textContent;
const nextBtn = () => document.body.querySelector<HTMLButtonElement>('button[aria-label="下一张"]')!;
const prevBtn = () => document.body.querySelector<HTMLButtonElement>('button[aria-label="上一张"]')!;

describe("DecisionSheet", () => {
  let host: HTMLDivElement;
  let root: Root;
  let transport: FakeTransport;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    vi.useRealTimers();
    act(() => root.unmount());
    transport?.dispose();
    host.remove();
    document.body.innerHTML = "";
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it("shows 1/N cards, preserves per-card drafts across paging, and advances after a receipt", async () => {
    vi.useFakeTimers();
    transport = new FakeTransport(SCENARIOS.default);
    const respondSpy = vi.spyOn(transport, "respond").mockResolvedValue(undefined);

    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <TooltipProvider>
            <LiveRegionProvider>
              <DecisionSheet open onOpenChange={() => {}} onOpenSession={() => {}} />
            </LiveRegionProvider>
          </TooltipProvider>
        </TransportProvider>,
      );
    });

    expect(counterText()).toMatch(/^1\/\d+$/u);

    // Move to the question card (grok:l-ci, card 3/N) and type a custom draft in 「自己写…」.
    act(() => nextBtn().click());
    expect(counterText()).toMatch(/^2\/\d+$/u);
    act(() => nextBtn().click());
    expect(counterText()).toMatch(/^3\/\d+$/u);

    // Type into the free-text field on card 3, page back to card 2, then return to card 3: draft survives.
    const ownBtn = Array.from(document.body.querySelectorAll<HTMLButtonElement>("button")).find(
      (b) => b.textContent?.includes("自己写"),
    );
    if (ownBtn) {
      act(() => ownBtn.click());
    }
    const ownInput = document.body.querySelector<HTMLInputElement>("input[type='text']");
    expect(ownInput).not.toBeNull();
    act(() => setInputValue(ownInput!, "先用 Actions cache 试试"));

    act(() => prevBtn().click());
    expect(counterText()).toMatch(/^2\/\d+$/u);
    act(() => nextBtn().click());
    expect(counterText()).toMatch(/^3\/\d+$/u);

    const restored = document.body.querySelector<HTMLInputElement>("input[type='text']");
    expect(restored?.value).toBe("先用 Actions cache 试试");

    // Submit the answer -> receipt appears -> after DECISION_RECEIPT_MS advances to the next card.
    const submitBtn = Array.from(document.body.querySelectorAll<HTMLButtonElement>("button")).find(
      (b) => b.textContent === "提交回答",
    )!;
    await act(async () => {
      submitBtn.click();
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(respondSpy).toHaveBeenCalledWith(
      "grok:l-ci",
      "ix-grok-cache",
      expect.objectContaining({ kind: "answer", text: "先用 Actions cache 试试" }),
    );
    expect(document.body.querySelector("[data-decision-receipt]")?.textContent).toContain("已回答");

    act(() => {
      vi.advanceTimersByTime(DECISION_RECEIPT_MS + 50);
    });
    expect(document.body.querySelector("[data-decision-receipt]")).toBeNull();
  });

  it("shows empty completion state when there are no pending decisions", () => {
    transport = new FakeTransport(SCENARIOS.empty);
    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <TooltipProvider>
            <LiveRegionProvider>
              <DecisionSheet open onOpenChange={() => {}} onOpenSession={() => {}} />
            </LiveRegionProvider>
          </TooltipProvider>
        </TransportProvider>,
      );
    });
    expect(document.body.querySelector("[data-decision-empty]")?.textContent).toContain("全部处理完毕");
  });

  it("keeps a card marked answered when respond resolves before the fleet updates, and does not re-show a word-answered card while waiting (item 5)", async () => {
    vi.useFakeTimers();
    const snap = SCENARIOS.default.snapshot();
    // Keep exactly two waiting sessions: one interaction card (grok:l-ci) and one word-only escalation (claude:s-plan).
    snap.sessions = snap.sessions.map((s) => {
      if (s.id === "grok:l-ci") return s;
      if (s.id === "claude:s-plan") {
        return { ...s, attention: "waiting" as const, escalation: { text: "要不要先发一版？", at: snap.now - 10_000 } };
      }
      return { ...s, attention: "quiet" as const, escalation: undefined, trouble: undefined };
    });
    snap.details = { "grok:l-ci": snap.details["grok:l-ci"]! };
    transport = new FakeTransport({ title: "double-answer-guard", snapshot: () => snap });
    // Both respond and send resolve immediately WITHOUT mutating the snapshot (simulating stale fleet).
    const respondSpy = vi.spyOn(transport, "respond").mockResolvedValue(undefined);
    const sendSpy = vi.spyOn(transport, "send").mockResolvedValue(undefined);

    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <TooltipProvider>
            <LiveRegionProvider>
              <DecisionSheet open onOpenChange={() => {}} onOpenSession={() => {}} />
            </LiveRegionProvider>
          </TooltipProvider>
        </TransportProvider>,
      );
    });

    // Card 1/2 is grok:l-ci; item 15: only ONE waiting status mark inside the card (no duplicate ring in sheet header).
    expect(counterText()).toBe("1/2");
    expect(document.body.querySelector('[data-decision-card="grok:l-ci"]')).not.toBeNull();
    expect(document.body.querySelectorAll('[data-decision-card="grok:l-ci"] [data-status-mark="needs"]').length).toBe(1);

    // Answer card 1/2 while fleet stays stale -> receipt -> advances to card 2 (claude:s-plan), never re-showing grok:l-ci.
    const ownBtn = Array.from(document.body.querySelectorAll<HTMLButtonElement>("button")).find((b) =>
      b.textContent?.includes("自己写"),
    );
    if (ownBtn) act(() => ownBtn.click());
    const ownInput = document.body.querySelector<HTMLInputElement>("input[type='text']")!;
    act(() => setInputValue(ownInput, "保留缓存"));
    const submitBtn = Array.from(document.body.querySelectorAll<HTMLButtonElement>("button")).find(
      (b) => b.textContent === "提交回答",
    )!;
    await act(async () => {
      submitBtn.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(respondSpy).toHaveBeenCalledTimes(1);
    act(() => {
      vi.advanceTimersByTime(DECISION_RECEIPT_MS + 50);
    });
    expect(document.body.querySelector('[data-decision-card="grok:l-ci"]')).toBeNull();
    expect(document.body.querySelector('[data-decision-card="claude:s-plan"]')).not.toBeNull();

    // Send word answer on claude:s-plan while session remains waiting -> must stay marked answered, never re-show empty field.
    const wordInput = document.body.querySelector<HTMLTextAreaElement | HTMLInputElement>('textarea, input[type="text"]')!;
    act(() => setInputValue(wordInput, "先发一版"));
    const sendWordBtn = document.body.querySelector<HTMLButtonElement>('button[aria-label="发送回复"]')!;
    await act(async () => {
      sendWordBtn.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(sendSpy).toHaveBeenCalledWith("claude:s-plan", "先发一版", undefined, expect.any(String));
    act(() => {
      vi.advanceTimersByTime(DECISION_RECEIPT_MS + 50);
    });
    expect(document.body.querySelector('[data-decision-card="claude:s-plan"]')).toBeNull();
    expect(document.body.querySelector("[data-decision-empty]")?.textContent).toContain("全部处理完毕");
  });

  it("uses ApprovalCard two-step 「核对并允许…」 for destructive commands instead of one-tap allow (item 16)", async () => {
    const snap = SCENARIOS.default.snapshot();
    snap.sessions = snap.sessions.map((s) =>
      s.id === "grok:l-ci" ? s : { ...s, attention: "quiet" as const, escalation: undefined, trouble: undefined },
    );
    snap.details = {
      "grok:l-ci": {
        queued: [],
        background: [],
        turns: [
          {
            id: "t-danger",
            cause: "you",
            prompt: "清理旧数据",
            startedAt: snap.now - 5000,
            state: "running",
            blocks: [
              {
                kind: "interaction",
                id: "b-danger",
                interaction: {
                  id: "ix-danger",
                  kind: "permission",
                  state: "pending",
                  tool: "shell",
                  summary: "rm -rf /tmp/old-cache",
                  scopes: ["once"],
                  destructive: true,
                  destructiveReason: "不可逆删除目录",
                },
              },
            ],
          },
        ],
      },
    };
    transport = new FakeTransport({ title: "destructive-decision", snapshot: () => snap });
    const respondSpy = vi.spyOn(transport, "respond").mockResolvedValue(undefined);

    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <TooltipProvider>
            <LiveRegionProvider>
              <DecisionSheet open onOpenChange={() => {}} onOpenSession={() => {}} />
            </LiveRegionProvider>
          </TooltipProvider>
        </TransportProvider>,
      );
    });

    expect(document.body.querySelector('[data-approval-card="destructive"]')).not.toBeNull();
    const reviewBtn = Array.from(document.body.querySelectorAll<HTMLButtonElement>("button")).find(
      (b) => b.textContent === "核对并允许…",
    )!;
    expect(reviewBtn).toBeDefined();
    // Step 1 click only opens inline confirmation, does NOT call transport.respond.
    act(() => reviewBtn.click());
    expect(respondSpy).not.toHaveBeenCalled();

    const confirmBtn = Array.from(document.body.querySelectorAll<HTMLButtonElement>("button")).find(
      (b) => b.textContent === "确认允许这一次",
    )!;
    expect(confirmBtn).toBeDefined();
    await act(async () => {
      confirmBtn.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(respondSpy).toHaveBeenCalledWith("grok:l-ci", "ix-danger", { kind: "permission", allow: true, scope: "once" });
  });

  it("shows a new word question on the same session when its subtitle changes (rev2 item 4)", async () => {
    vi.useFakeTimers();
    const snap = SCENARIOS.default.snapshot();
    snap.sessions = snap.sessions.map((s) =>
      s.id === "claude:s-plan"
        ? { ...s, attention: "waiting" as const, escalation: { text: "先改后端还是前端？", at: snap.now - 10_000 } }
        : { ...s, attention: "quiet" as const, escalation: undefined, trouble: undefined },
    );
    snap.details = {};
    transport = new FakeTransport({ title: "new-word-question", snapshot: () => snap });
    vi.spyOn(transport, "send").mockResolvedValue(undefined);

    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <TooltipProvider>
            <LiveRegionProvider>
              <DecisionSheet open onOpenChange={() => {}} onOpenSession={() => {}} />
            </LiveRegionProvider>
          </TooltipProvider>
        </TransportProvider>,
      );
    });

    const input = document.body.querySelector<HTMLTextAreaElement | HTMLInputElement>('textarea, input[type="text"]')!;
    act(() => setInputValue(input, "先改后端"));
    await act(async () => {
      document.body.querySelector<HTMLButtonElement>('button[aria-label="发送回复"]')!.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    act(() => vi.advanceTimersByTime(DECISION_RECEIPT_MS + 50));
    expect(document.body.querySelector("[data-decision-empty]")).not.toBeNull();

    // A new question with different text arrives on the same session: must NOT be hidden.
    const nextSnap = {
      ...snap,
      sessions: snap.sessions.map((s) =>
        s.id === "claude:s-plan"
          ? { ...s, attention: "waiting" as const, escalation: { text: "要不要顺便跑迁移？", at: snap.now } }
          : s,
      ),
    };
    act(() => {
      root.render(
        <TransportProvider transport={new FakeTransport({ title: "new-word-question-2", snapshot: () => nextSnap })}>
          <TooltipProvider>
            <LiveRegionProvider>
              <DecisionSheet open onOpenChange={() => {}} onOpenSession={() => {}} />
            </LiveRegionProvider>
          </TooltipProvider>
        </TransportProvider>,
      );
    });
    expect(document.body.querySelector('[data-decision-card="claude:s-plan"]')?.textContent).toContain("要不要顺便跑迁移？");
  });

  it("omits allow when a destructive card offers no allow scope and keeps the card open with an error notice on failure (rev2 item 5)", async () => {
    const snap = SCENARIOS.default.snapshot();
    snap.sessions = snap.sessions.map((s) =>
      s.id === "grok:l-ci" ? s : { ...s, attention: "quiet" as const, escalation: undefined, trouble: undefined },
    );
    snap.details = {
      "grok:l-ci": {
        queued: [],
        background: [],
        turns: [
          {
            id: "t-danger-err",
            cause: "you",
            prompt: "清理",
            startedAt: snap.now - 5000,
            state: "running",
            blocks: [
              {
                kind: "interaction",
                id: "b-danger-err",
                interaction: {
                  id: "ix-danger-err",
                  kind: "permission",
                  state: "pending",
                  tool: "shell",
                  summary: "rm -rf /tmp/old",
                  scopes: ["once"],
                  destructive: true,
                },
              },
            ],
          },
        ],
      },
    };
    transport = new FakeTransport({ title: "destructive-error", snapshot: () => snap });
    vi.spyOn(transport, "respond").mockRejectedValue(new Error("连接已断开"));

    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <TooltipProvider>
            <LiveRegionProvider>
              <DecisionSheet open onOpenChange={() => {}} onOpenSession={() => {}} />
            </LiveRegionProvider>
          </TooltipProvider>
        </TransportProvider>,
      );
    });

    act(() => {
      Array.from(document.body.querySelectorAll<HTMLButtonElement>("button")).find((b) => b.textContent === "核对并允许…")!.click();
    });
    await act(async () => {
      Array.from(document.body.querySelectorAll<HTMLButtonElement>("button")).find((b) => b.textContent === "确认允许这一次")!.click();
      await Promise.resolve();
      await Promise.resolve();
    });

    // Card stays open (no receipt) and shows a visible formatted error notice.
    expect(document.body.querySelector("[data-decision-receipt]")).toBeNull();
    expect(document.body.querySelector('[data-approval-card="destructive"]')).not.toBeNull();
    expect(document.body.textContent).toContain("连接已断开");

    // When a destructive card offers no allow scope, 「核对并允许…」 is hidden (only 拒绝).
    const noScopeSnap = structuredClone(snap);
    const block = noScopeSnap.details["grok:l-ci"]!.turns[0]!.blocks[0]!;
    if (block.kind === "interaction" && block.interaction.kind === "permission") {
      block.interaction.scopes = [];
    }
    act(() => root.unmount());
    root = createRoot(host);
    transport.dispose();
    transport = new FakeTransport({ title: "destructive-no-scope", snapshot: () => noScopeSnap });
    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <TooltipProvider>
            <LiveRegionProvider>
              <DecisionSheet open onOpenChange={() => {}} onOpenSession={() => {}} />
            </LiveRegionProvider>
          </TooltipProvider>
        </TransportProvider>,
      );
    });
    expect(Array.from(document.body.querySelectorAll<HTMLButtonElement>("button")).some((b) => b.textContent === "核对并允许…")).toBe(false);
    expect(Array.from(document.body.querySelectorAll<HTMLButtonElement>("button")).some((b) => b.textContent === "拒绝")).toBe(true);
  });

  it("renders single interrupted card with 知道了 (left) and 恢复会话 (right) calling resolveTrouble and resumeSession", async () => {
    const transport1 = new FakeTransport({ title: "interrupted-dismiss", snapshot: troubleInterruptedSnapshot });
    const resolveSpy = vi.spyOn(transport1, "resolveTrouble").mockResolvedValue();

    act(() => {
      root.render(
        <TransportProvider transport={transport1}>
          <TooltipProvider>
            <LiveRegionProvider>
              <DecisionSheet open initialKey="grok:s-research:error" onOpenChange={() => {}} onOpenSession={() => {}} />
            </LiveRegionProvider>
          </TooltipProvider>
        </TransportProvider>,
      );
    });

    const card = document.body.querySelector<HTMLElement>('[data-decision-interrupted="grok:s-research"]');
    expect(card).not.toBeNull();
    const labels = Array.from(card!.querySelectorAll<HTMLButtonElement>("button")).map((b) => b.textContent?.trim());
    expect(labels).toEqual(["知道了", "恢复会话"]);
    expect(card!.querySelector(".bg-ink")).toBeNull();

    await act(async () => {
      Array.from(card!.querySelectorAll<HTMLButtonElement>("button")).find((b) => b.textContent?.trim() === "知道了")!.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(resolveSpy).toHaveBeenCalledWith("grok:s-research");
    expect(document.body.querySelector("[data-decision-receipt]")).not.toBeNull();

    act(() => root.unmount());
    root = createRoot(host);
    transport1.dispose();

    const transport2 = new FakeTransport({ title: "interrupted-resume", snapshot: troubleInterruptedSnapshot });
    const resumeSpy = vi.spyOn(transport2, "resumeSession").mockResolvedValue();
    act(() => {
      root.render(
        <TransportProvider transport={transport2}>
          <TooltipProvider>
            <LiveRegionProvider>
              <DecisionSheet open initialKey="grok:s-research:error" onOpenChange={() => {}} onOpenSession={() => {}} />
            </LiveRegionProvider>
          </TooltipProvider>
        </TransportProvider>,
      );
    });
    const card2 = document.body.querySelector<HTMLElement>('[data-decision-interrupted="grok:s-research"]')!;
    await act(async () => {
      Array.from(card2.querySelectorAll<HTMLButtonElement>("button")).find((b) => b.textContent?.trim() === "恢复会话")!.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(resumeSpy).toHaveBeenCalledWith("grok:s-research");
    transport2.dispose();
  });

  it("renders quiet batch actions 都知道了 and 全部恢复 for batch members and calls transport on the whole batch", async () => {
    const tResume = new FakeTransport({ title: "batch-resume", snapshot: troubleBatchInterruptedSnapshot });
    const resumeSpy = vi.spyOn(tResume, "resumeSession").mockResolvedValue();

    act(() => {
      root.render(
        <TransportProvider transport={tResume}>
          <TooltipProvider>
            <LiveRegionProvider>
              <DecisionSheet open initialKey="claude:k-acme:error" onOpenChange={() => {}} onOpenSession={() => {}} />
            </LiveRegionProvider>
          </TooltipProvider>
        </TransportProvider>,
      );
    });

    const card = document.body.querySelector<HTMLElement>('[data-decision-interrupted="claude:k-acme"]');
    expect(card).not.toBeNull();
    const labels = Array.from(card!.querySelectorAll<HTMLButtonElement>("button")).map((b) => b.textContent?.trim());
    expect(labels).toEqual(["知道了", "恢复会话", "都知道了", "全部恢复"]);
    expect(card!.querySelector(".bg-ink")).toBeNull();

    await act(async () => {
      Array.from(card!.querySelectorAll<HTMLButtonElement>("button")).find((b) => b.textContent?.trim() === "全部恢复")!.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(resumeSpy).toHaveBeenCalledTimes(3);
    expect(resumeSpy).toHaveBeenCalledWith("claude:k-acme");
    expect(resumeSpy).toHaveBeenCalledWith("grok:l-ci");
    expect(resumeSpy).toHaveBeenCalledWith("grok:s-research");

    act(() => root.unmount());
    root = createRoot(host);
    tResume.dispose();

    const tDismiss = new FakeTransport({ title: "batch-dismiss", snapshot: troubleBatchInterruptedSnapshot });
    const resolveSpy = vi.spyOn(tDismiss, "resolveTrouble").mockResolvedValue();
    act(() => {
      root.render(
        <TransportProvider transport={tDismiss}>
          <TooltipProvider>
            <LiveRegionProvider>
              <DecisionSheet open initialKey="claude:k-acme:error" onOpenChange={() => {}} onOpenSession={() => {}} />
            </LiveRegionProvider>
          </TooltipProvider>
        </TransportProvider>,
      );
    });

    const card2 = document.body.querySelector<HTMLElement>('[data-decision-interrupted="claude:k-acme"]')!;
    await act(async () => {
      Array.from(card2.querySelectorAll<HTMLButtonElement>("button")).find((b) => b.textContent?.trim() === "都知道了")!.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(resolveSpy).toHaveBeenCalledTimes(3);
    expect(resolveSpy).toHaveBeenCalledWith("claude:k-acme");
    expect(resolveSpy).toHaveBeenCalledWith("grok:l-ci");
    expect(resolveSpy).toHaveBeenCalledWith("grok:s-research");
    tDismiss.dispose();
  });
});
