// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { MaybeDoneError } from "@/model/transport";
import { APPROVAL_HOLD_MS } from "@/ui/agent";
import { ContextRing } from "@/ui/ContextRing";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { TooltipProvider } from "@/ui/Tooltip";

import { ConversationScreen, WorkerScreen } from "../main/layoutH/ConversationScreen";
import { FoldH } from "../main/layoutH/FoldH";
import { ANSWER_STALE_MS, PinnedAsk, pinnedItems } from "../main/layoutI/PinnedAsk";
import { SessionPane } from "../main/layoutI/Panes";
import { TerminalOverlay } from "../terminal/TerminalOverlay";
import { BackgroundTaskStopButton } from "./BackgroundHistory";
import { InteractionCard } from "./InteractionCard";
import { SessionModelPill } from "./ModelPill";
import { BriefLines, WorkerBanner } from "./SessionParts";
import { WorkerPane } from "./WorkerPane";

function setInputValue(input: HTMLInputElement | HTMLTextAreaElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(input), "value")?.set;
  setter?.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
}

describe("S7 session reskin: card zone, ApprovalCard integration, phone chrome, composer", () => {
  let host: HTMLDivElement;
  let root: Root;
  let transport: FakeTransport | undefined;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    vi.stubGlobal(
      "ResizeObserver",
      class {
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    );
    vi.stubGlobal(
      "IntersectionObserver",
      class {
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    );
    vi.stubGlobal("matchMedia", () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
    HTMLElement.prototype.scrollTo ??= () => {};
    HTMLElement.prototype.scrollIntoView ??= () => {};
    Element.prototype.getAnimations ??= () => [];
    vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue(null);
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    vi.useRealTimers();
    act(() => root.unmount());
    transport?.dispose();
    transport = undefined;
    host.remove();
    document.body.innerHTML = "";
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it("places 拒绝 left and 允许这一次 right, keeps all card buttons light, and supports 拒绝并说明…", async () => {
    const onRespond = vi.fn().mockResolvedValue(undefined);
    await act(async () => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <InteractionCard
              interaction={{
                kind: "permission",
                id: "perm-order",
                tool: "shell",
                summary: "npm test",
                scopes: ["once", "session"],
                rejectWithMessage: true,
                state: "pending",
              }}
              onRespond={onRespond}
            />
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });

    const buttons = Array.from(host.querySelectorAll<HTMLButtonElement>("button"));
    const denyBtn = buttons.find((b) => b.textContent?.trim() === "拒绝")!;
    const allowBtn = buttons.find((b) => b.textContent?.trim() === "允许这一次")!;
    expect(denyBtn).toBeTruthy();
    expect(allowBtn).toBeTruthy();
    // 拒绝 precedes 允许这一次 in DOM order (left to right).
    expect(denyBtn.compareDocumentPosition(allowBtn) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // All card buttons are light (no solid bg-ink primary button).
    for (const btn of buttons) {
      expect(btn.className).not.toContain("bg-ink ");
    }

    // Open 「拒绝并说明…」 and send a reason.
    await act(async () => {
      denyBtn.click();
      await Promise.resolve();
    });
    const explainItem = Array.from(document.body.querySelectorAll<HTMLElement>('[role="menuitem"]')).find(
      (el) => el.textContent?.trim() === "拒绝并说明…",
    )!;
    expect(explainItem).toBeTruthy();
    await act(async () => {
      explainItem.click();
      await Promise.resolve();
    });
    const whyInput = host.querySelector<HTMLInputElement>('input[placeholder="为什么拒绝，让它怎么做"]')!;
    expect(whyInput).toBeTruthy();
    await act(async () => {
      setInputValue(whyInput, "先跑单测再说");
    });
    const sendWhyBtn = host.querySelector<HTMLButtonElement>('button[aria-label="拒绝并发出说明"]')!;
    await act(async () => {
      sendWhyBtn.click();
      await Promise.resolve();
    });
    expect(onRespond).toHaveBeenCalledWith({ kind: "permission", allow: false, message: "先跑单测再说" });
  });

  it("omits one-tap allow when once is not offered until the user picks a scope", async () => {
    const onRespond = vi.fn().mockResolvedValue(undefined);
    await act(async () => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <InteractionCard
              interaction={{
                kind: "permission",
                id: "perm-wide-only",
                tool: "shell",
                summary: "curl https://example.com",
                scopes: ["session", "always"],
                state: "pending",
              }}
              onRespond={onRespond}
            />
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });

    const text = host.textContent ?? "";
    expect(text).toContain("选择允许范围");
    expect(text).not.toContain("允许这一次");
    expect(text).not.toContain("这个会话里都允许");
  });

  it("pages 1/N cards in PinnedAsk with max-h-dock, preserves drafts across paging, and settles into ApprovalReceipt", async () => {
    vi.useFakeTimers();
    const snap = SCENARIOS.default.snapshot();
    const leaderId = "claude:l-login";
    const detail = snap.details[leaderId]!;
    // Add two pending cards on the same Leader session to test 1/N paging + drafts + receipt.
    detail.turns.push({
      id: "t-multi-cards",
      cause: "you",
      prompt: "帮我检查部署脚本",
      startedAt: snap.now - 5_000,
      state: "running",
      blocks: [
        {
          kind: "interaction",
          id: "b-ix-1",
          interaction: {
            kind: "permission",
            id: "ix-dock-1",
            tool: "shell",
            summary: "npm run lint",
            scopes: ["once", "session"],
            state: "pending",
          },
        },
        {
          kind: "interaction",
          id: "b-ix-2",
          interaction: {
            kind: "question",
            id: "ix-dock-2",
            state: "pending",
            questions: [
              {
                header: "验证顺序",
                question: "先跑哪一步？",
                multiSelect: false,
                options: [{ label: "单测" }, { label: "构建" }],
              },
            ],
          },
        },
      ],
    });
    transport = new FakeTransport({ title: "multi-dock", snapshot: () => snap });
    const respondSpy = vi.spyOn(transport, "respond");
    const leader = transport.getSnapshot().sessions.find((s) => s.id === leaderId)!;

    await act(async () => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <TransportProvider transport={transport!}>
              <TerminalOverlay>
                <PinnedAsk session={leader} onOpenWorker={() => {}} />
              </TerminalOverlay>
            </TransportProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });

    expect(host.innerHTML).toContain("max-h-dock");
    expect(host.querySelector("[data-card-pager-count]")?.textContent).toMatch(/^1 \/ \d+$/u);

    // Go to card 2, type in 「自己写…」 draft, page back to 1, return to 2 -> draft survives!
    const nextBtn = host.querySelector<HTMLButtonElement>('button[aria-label="下一件"]')!;
    await act(async () => {
      nextBtn.click();
    });
    expect(host.querySelector("[data-card-pager-count]")?.textContent).toMatch(/^2 \/ \d+$/u);
    const ownBtn = Array.from(host.querySelectorAll<HTMLButtonElement>("button")).find((b) =>
      b.textContent?.includes("自己写"),
    );
    if (ownBtn) {
      await act(async () => {
        ownBtn.click();
      });
    }
    const ownInput = host.querySelector<HTMLInputElement>("input[type='text']")!;
    await act(async () => {
      setInputValue(ownInput, "先跑端到端");
    });

    await act(async () => {
      host.querySelector<HTMLButtonElement>('button[aria-label="上一件"]')!.click();
    });
    expect(host.querySelector("[data-card-pager-count]")?.textContent).toMatch(/^1 \/ \d+$/u);

    await act(async () => {
      host.querySelector<HTMLButtonElement>('button[aria-label="下一件"]')!.click();
    });
    expect(host.querySelector<HTMLInputElement>("input[type='text']")?.value).toBe("先跑端到端");

    // Answer card 2 -> shows ApprovalReceipt in card zone -> advances after APPROVAL_HOLD_MS.
    const submitBtn = Array.from(host.querySelectorAll<HTMLButtonElement>("button")).find(
      (b) => b.textContent?.trim() === "提交回答",
    )!;
    await act(async () => {
      submitBtn.click();
      await vi.advanceTimersByTimeAsync(520);
    });
    expect(respondSpy).toHaveBeenCalledWith(
      leaderId,
      "ix-dock-2",
      expect.objectContaining({ kind: "answer", text: "先跑端到端" }),
    );
    expect(host.querySelector("[data-approval-receipt]")?.textContent).toContain("已回答：先跑端到端");

    await act(async () => {
      vi.advanceTimersByTime(APPROVAL_HOLD_MS + 50);
    });
    expect(host.querySelector("[data-approval-receipt]")).toBeNull();
  });

  it("shows no continuous Spinner while loading models during a working turn", async () => {
    transport = new FakeTransport(SCENARIOS.default);
    // Keep listModels pending indefinitely to inspect loading state.
    vi.spyOn(transport, "listModels").mockReturnValue(new Promise(() => {}));
    const session = {
      ...transport.getSnapshot().sessions.find((s) => s.id === "claude:l-login")!,
      attention: "quiet" as const,
    };

    await act(async () => {
      root.render(
        <TooltipProvider>
          <TransportProvider transport={transport!}>
            <SessionModelPill session={session} working={false} onPick={async () => {}} />
          </TransportProvider>
        </TooltipProvider>,
      );
    });

    const pillBtn = host.querySelector<HTMLButtonElement>('button[aria-label^="换模型"]')!;
    await act(async () => {
      pillBtn.click();
      await Promise.resolve();
    });
    expect(document.body.textContent).toContain("正在读模型列表");
    expect(document.body.querySelector("[data-essential-motion]")).toBeNull();
  });

  it("renders single-row desktop SessionPane composer with one model pill, HearthFilament, and max-w-chat 736 reading column", async () => {
    transport = new FakeTransport(SCENARIOS.default);
    const leader = transport.getSnapshot().sessions.find((s) => s.id === "claude:l-login")!;
    await act(async () => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <TransportProvider transport={transport!}>
              <TerminalOverlay>
                <SessionPane session={leader} onWorker={() => {}} onOpen={() => {}} />
              </TerminalOverlay>
            </TransportProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });
    expect(host.innerHTML).toContain("max-w-chat");
    expect(host.innerHTML).not.toContain("max-w-180");
    expect(host.querySelector("[data-hearth-filament]")).toBeTruthy();
    expect(host.querySelector('button[aria-label^="换模型"]')).toBeTruthy();
  });

  it("exposes 检视, 改动, 终端, 切到无头, 结束 inside phone ⋯ menu and opens TeamTree + Activity from Worker sub-bar", async () => {
    const snap = SCENARIOS["headless-offer"].snapshot();
    transport = new FakeTransport({
      title: "phone-menu",
      snapshot: () => snap,
      fake: { terminalSessionIds: ["claude:l-login"] },
    });

    await act(async () => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <TransportProvider transport={transport!}>
              <TerminalOverlay>
                <ConversationScreen
                  sessionId="claude:l-login"
                  backLabel="acme-api"
                  onBack={() => {}}
                  onOpenSession={() => {}}
                  onOpenWorker={() => {}}
                  onOpenProject={() => {}}
                />
              </TerminalOverlay>
            </TransportProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });

    // Open single ⋯ menu -> verify all 5 core entries.
    const moreBtn = host.querySelector<HTMLButtonElement>('button[aria-label="修登录超时的更多操作"]')!;
    await act(async () => {
      moreBtn.click();
      await Promise.resolve();
    });
    const labels = Array.from(document.body.querySelectorAll('[role="menuitem"]')).map((el) => el.textContent?.trim());
    expect(labels).toContain("检视");
    expect(labels).toContain("改动");
    expect(labels).toContain("终端");
    expect(labels).toContain("切到无头");
    expect(labels).toContain("结束");

    // Close menu and open Worker sub-bar -> TeamTree + Activity inside sheet.
    await act(async () => {
      moreBtn.click();
      await Promise.resolve();
    });
    const subbarBtn = host.querySelector<HTMLButtonElement>("[data-workers-subbar] button")!;
    expect(subbarBtn.textContent).toContain("Worker");
    await act(async () => {
      subbarBtn.click();
      await Promise.resolve();
    });
    const sheet = document.body.querySelector("[data-workers-sheet]")!;
    expect(sheet).toBeTruthy();
    expect(sheet.querySelector("[data-team-tree]")).toBeTruthy();
    expect(sheet.querySelector("[data-activity-timeline]")).toBeTruthy();
  });

  it("keeps PermissionCard open with live buttons and error (no false receipt) when respond rejects, and allows retry", async () => {
    const onRespond = vi
      .fn()
      .mockRejectedValueOnce(new Error("连不上 Firelink"))
      .mockRejectedValueOnce(new MaybeDoneError("可能已经发过去了"))
      .mockResolvedValueOnce(undefined);

    await act(async () => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <InteractionCard
              interaction={{
                kind: "permission",
                id: "ix-fail-perm",
                tool: "shell",
                summary: "npm run test",
                scopes: ["once"],
                state: "pending",
              }}
              onRespond={onRespond}
            />
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });

    const allowBtn = () =>
      Array.from(host.querySelectorAll<HTMLButtonElement>("button")).find(
        (b) => b.textContent?.trim() === "允许这一次",
      );

    // First attempt fails -> no receipt, error shown, button stays live.
    await act(async () => {
      allowBtn()!.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(host.querySelector("[data-approval-receipt]")).toBeNull();
    expect(host.querySelector('[role="alert"]')?.textContent).toContain("连不上 Firelink");
    expect(allowBtn()).toBeTruthy();
    expect(allowBtn()!.disabled).toBe(false);

    // Second attempt rejects with MaybeDoneError -> still open, no false receipt.
    await act(async () => {
      allowBtn()!.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(host.querySelector("[data-approval-receipt]")).toBeNull();
    expect(host.querySelector('[role="alert"]')?.textContent).toContain("可能已经发过去了");
    expect(allowBtn()).toBeTruthy();

    // Third attempt succeeds.
    await act(async () => {
      allowBtn()!.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(onRespond).toHaveBeenCalledTimes(3);
  });

  it("wires WorkerPane TakeOver to transport, reflects taken_over only from snapshot, and hides button when hub lacks teams cap", async () => {
    vi.useFakeTimers();
    const snap = structuredClone(SCENARIOS.default.snapshot());
    transport = new FakeTransport({ title: "takeover-test", snapshot: () => snap });
    const takeOverSpy = vi.spyOn(transport, "takeOver");
    const getWorker = () => transport!.getSnapshot().sessions.find((s) => s.id === "codex:w-login-1")!;

    const renderWorker = async (current = getWorker()) => {
      await act(async () => {
        root.render(
          <TooltipProvider>
            <LiveRegionProvider>
              <TransportProvider transport={transport!}>
                <TerminalOverlay>
                  <WorkerPane worker={current} onClose={() => {}} />
                </TerminalOverlay>
              </TransportProvider>
            </LiveRegionProvider>
          </TooltipProvider>,
        );
      });
    };

    await renderWorker();
    expect(host.querySelector("[data-worker-subbar]")?.textContent).toContain("只读");
    const takeOverBtn = Array.from(host.querySelectorAll<HTMLButtonElement>("button")).find(
      (b) => b.textContent?.trim() === "接管",
    )!;
    expect(takeOverBtn).toBeTruthy();

    await act(async () => {
      takeOverBtn.click();
      await Promise.resolve();
    });
    const confirmBtn = Array.from(document.body.querySelectorAll<HTMLButtonElement>('[role="alertdialog"] button')).find(
      (b) => b.textContent?.trim() === "接管",
    )!;
    expect(confirmBtn).toBeTruthy();

    await act(async () => {
      confirmBtn.click();
      await vi.advanceTimersByTimeAsync(250);
    });
    expect(takeOverSpy).toHaveBeenCalledWith("codex:w-login-1");

    // Re-render with updated snapshot from FakeTransport (takenOver = true).
    await renderWorker(getWorker());
    expect(host.querySelector("[data-worker-subbar]")?.textContent).toContain("已接管");
    expect(
      Array.from(host.querySelectorAll<HTMLButtonElement>("button")).find((b) => b.textContent?.trim() === "接管"),
    ).toBeUndefined();

    // When hub lacks teams cap, 接管 button is hidden.
    const noTeamsSnap = structuredClone(SCENARIOS.default.snapshot());
    noTeamsSnap.hub.caps.teams = false;
    transport.dispose();
    transport = new FakeTransport({ title: "no-teams", snapshot: () => noTeamsSnap });
    await renderWorker(transport.getSnapshot().sessions.find((s) => s.id === "codex:w-login-1")!);
    expect(
      Array.from(host.querySelectorAll<HTMLButtonElement>("button")).find((b) => b.textContent?.trim() === "接管"),
    ).toBeUndefined();
  });

  it("preserves FormCard field values across PinnedAsk paging via InteractionDraftContext", async () => {
    const snap = structuredClone(SCENARIOS.default.snapshot());
    const leaderId = "claude:l-login";
    snap.details[leaderId]!.turns.push({
      id: "t-form-dock",
      cause: "you",
      prompt: "填表",
      startedAt: snap.now - 10_000,
      state: "running",
      blocks: [
        {
          kind: "interaction",
          id: "b-form-1",
          interaction: {
            kind: "form",
            id: "ix-form-1",
            title: "上线确认",
            state: "pending",
            schemaJson: JSON.stringify({
              type: "object",
              properties: { note: { type: "string", title: "变更说明" } },
              required: ["note"],
            }),
          },
        },
        {
          kind: "interaction",
          id: "b-perm-2",
          interaction: {
            kind: "permission",
            id: "ix-perm-2",
            tool: "shell",
            summary: "npm run lint",
            scopes: ["once"],
            state: "pending",
          },
        },
      ],
    });
    transport = new FakeTransport({ title: "form-draft", snapshot: () => snap });
    const leader = transport.getSnapshot().sessions.find((s) => s.id === leaderId)!;

    await act(async () => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <TransportProvider transport={transport!}>
              <TerminalOverlay>
                <PinnedAsk session={leader} onOpenWorker={() => {}} />
              </TerminalOverlay>
            </TransportProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });

    const input = host.querySelector<HTMLInputElement>("input[type='text']")!;
    await act(async () => {
      setInputValue(input, "保留这段表单草稿");
    });

    await act(async () => {
      host.querySelector<HTMLButtonElement>('button[aria-label="下一件"]')!.click();
    });
    expect(host.textContent).toContain("npm run lint");

    await act(async () => {
      host.querySelector<HTMLButtonElement>('button[aria-label="上一件"]')!.click();
    });
    expect(host.querySelector<HTMLInputElement>("input[type='text']")?.value).toBe("保留这段表单草稿");
  });

  it("keeps BriefLines brief.now visible when showAsk is false and preserves escalated Worker text when Worker details are unloaded", async () => {
    const snap = structuredClone(SCENARIOS.default.snapshot());
    const leader = snap.sessions.find((s) => s.id === "claude:l-login")!;
    leader.brief = { goal: "修登录超时", now: "正在查慢查询索引", ask: "是否重建索引？" };
    leader.escalation = {
      text: "Worker 问是否重建索引",
      card: { sessionId: "codex:w-unloaded", interactionId: "ix-unloaded" },
      at: snap.now - 5_000,
    };
    leader.attention = "waiting";
    transport = new FakeTransport({ title: "brief-and-escalation", snapshot: () => snap });

    // BriefLines keeps brief.now when showAsk={false}, hiding only the duplicate ask row.
    await act(async () => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <TransportProvider transport={transport!}>
              <BriefLines session={leader} showAsk={false} />
            </TransportProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });
    expect(host.textContent).toContain("正在查慢查询索引");
    expect(host.querySelector("[data-ask-line]")).toBeNull();

    // Unloaded escalated Worker card still produces a message item in pinnedItems.
    const items = pinnedItems(transport.getSnapshot(), leader);
    expect(items.some((i) => i.kind === "message")).toBe(true);
  });

  it("keeps locally answered cards out of PinnedAsk after 900 ms even if hub lags, keys by id, moves focus on settle, and shows new arrivals during receipt hold", async () => {
    vi.useFakeTimers();
    const snap = structuredClone(SCENARIOS.default.snapshot());
    const leaderId = "claude:l-login";
    const turn = {
      id: "t-pin-state",
      cause: "you" as const,
      prompt: "检查",
      startedAt: snap.now - 10_000,
      state: "running" as const,
      blocks: [
        {
          kind: "interaction" as const,
          id: "b-p1",
          interaction: {
            kind: "permission" as const,
            id: "ix-p1",
            tool: "shell" as const,
            summary: "cmd-one",
            scopes: ["once" as const],
            state: "pending" as const,
          },
        },
        {
          kind: "interaction" as const,
          id: "b-p2",
          interaction: {
            kind: "permission" as const,
            id: "ix-p2",
            tool: "shell" as const,
            summary: "cmd-two",
            scopes: ["once" as const],
            state: "pending" as const,
          },
        },
      ],
    };
    snap.details[leaderId]!.turns.push(turn);
    // Remove pre-existing worker asks so only ix-p1 and ix-p2 are in the dock.
    snap.details["codex:w-login-1"] = { queued: [], background: [], turns: [] };
    transport = new FakeTransport({ title: "pin-state", snapshot: () => snap });
    // Simulate a lagging hub: respond resolves immediately WITHOUT mutating the snapshot!
    vi.spyOn(transport, "respond").mockResolvedValue(undefined);
    const onReceiptSettled = vi.fn();
    const leader = transport.getSnapshot().sessions.find((s) => s.id === leaderId)!;

    await act(async () => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <TransportProvider transport={transport!}>
              <TerminalOverlay>
                <PinnedAsk session={leader} onOpenWorker={() => {}} onReceiptSettled={onReceiptSettled} />
              </TerminalOverlay>
            </TransportProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });

    // Answer ix-p1 -> receipt holds -> after APPROVAL_HOLD_MS ix-p1 stays answered (never comes back live) and focus moves to ix-p2.
    const allowBtn = Array.from(host.querySelectorAll<HTMLButtonElement>("button")).find(
      (b) => b.textContent?.trim() === "允许这一次",
    )!;
    await act(async () => {
      allowBtn.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(host.querySelector('[data-pinned-ask="receipt"]')?.textContent).toContain("cmd-one");

    await act(async () => {
      vi.advanceTimersByTime(APPROVAL_HOLD_MS + 50);
    });
    const pinnedText = host.querySelector("[data-pinned-ask]")?.textContent ?? "";
    expect(pinnedText).not.toContain("cmd-one");
    expect(pinnedText).toContain("cmd-two");
    expect(host.querySelector("[data-pinned-ask]")?.contains(document.activeElement)).toBe(true);

    // Answer ix-p2 -> during the 900 ms hold, a brand-new card ix-p3 arrives and is visible immediately!
    const allowTwo = Array.from(host.querySelectorAll<HTMLButtonElement>("button")).find(
      (b) => b.textContent?.trim() === "允许这一次",
    )!;
    await act(async () => {
      allowTwo.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(host.querySelector('[data-pinned-ask="receipt"]')?.textContent).toContain("cmd-two");

    // Inject brand-new ix-p3 during the hold.
    await act(async () => {
      const nextSnap = structuredClone(transport!.getSnapshot());
      nextSnap.details[leaderId]!.turns.at(-1)!.blocks.push({
        kind: "interaction",
        id: "b-p3",
        interaction: {
          kind: "permission",
          id: "ix-p3",
          tool: "shell",
          summary: "cmd-three-new",
          scopes: ["once"],
          state: "pending",
        },
      });
      // Replace transport snapshot via fake update by re-rendering with updated transport.
      transport!.dispose();
      transport = new FakeTransport({ title: "pin-state-2", snapshot: () => nextSnap });
      vi.spyOn(transport, "respond").mockResolvedValue(undefined);
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <TransportProvider transport={transport}>
              <TerminalOverlay>
                <PinnedAsk session={transport.getSnapshot().sessions.find((s) => s.id === leaderId)!} onOpenWorker={() => {}} onReceiptSettled={onReceiptSettled} />
              </TerminalOverlay>
            </TransportProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });
    expect(host.querySelector('[data-pinned-ask="receipt"]')?.textContent).toContain("cmd-two");
    expect(host.textContent).toContain("cmd-three-new");
  });

  it("shows phone header state line, Worker sheet trouble text, ghost background stop button, and ContextRing percentage", async () => {
    const snap = structuredClone(SCENARIOS.default.snapshot());
    const worker = snap.sessions.find((s) => s.id === "codex:w-login-1")!;
    worker.trouble = { kind: "stalled", sinceMs: snap.now - 10 * 60_000, step: 1, parentTold: false };
    transport = new FakeTransport({ title: "phone-state-and-trouble", snapshot: () => snap });

    await act(async () => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <TransportProvider transport={transport!}>
              <TerminalOverlay>
                <ConversationScreen
                  sessionId="claude:l-login"
                  backLabel="acme-api"
                  onBack={() => {}}
                  onOpenSession={() => {}}
                  onOpenWorker={() => {}}
                  onOpenProject={() => {}}
                />
              </TerminalOverlay>
            </TransportProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });

    // Phone header shows session state line next to project · role.
    expect(host.querySelector("[data-phone-session-header] [data-phone-session-state]")).toBeTruthy();

    // Open Worker sheet -> shows per-Worker trouble detail inside TeamTree.
    await act(async () => {
      host.querySelector<HTMLButtonElement>("[data-workers-subbar] button")!.click();
      await Promise.resolve();
    });
    expect(document.body.querySelector("[data-workers-sheet] [data-tree-detail]")?.textContent).toContain("10 分钟没有进展");

    // BackgroundTaskStopButton uses 「停止 <task>」 label; ContextRing shows visible percentage.
    await act(async () => {
      root.render(
        <TooltipProvider>
          <div>
            <BackgroundTaskStopButton
              task={{ id: "bg-1", kind: "shell", description: "go test ./...", state: "running", startedAt: 1000 }}
              stopping={null}
              onStop={() => {}}
            />
            <ContextRing used={86_000} window={200_000} />
          </div>
        </TooltipProvider>,
      );
    });
    expect(host.querySelector('button[aria-label="停止 go test ./..."]')).toBeTruthy();
    expect(host.querySelector("[data-context-ring]")?.textContent).toContain("43%");
  });

  it("switches a taken_over Worker into full SessionView (composer + cards, no 只读) on phone, fold, and desktop", async () => {
    vi.useFakeTimers();
    const snap = structuredClone(SCENARIOS.default.snapshot());
    const workerId = "codex:w-login-1";
    const leaderId = "claude:l-login";
    transport = new FakeTransport({ title: "takeover-all-layouts", snapshot: () => snap });

    // 1) Phone (WorkerScreen): starts read-only -> confirm TakeOver -> switches to full SessionView with composer & card zone.
    await act(async () => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <TransportProvider transport={transport!}>
              <TerminalOverlay>
                <WorkerScreen workerId={workerId} backLabel="修登录超时" onBack={() => {}} />
              </TerminalOverlay>
            </TransportProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });
    expect(host.querySelector("textarea")).toBeNull();
    expect(host.querySelector("[data-worker-subbar]")?.textContent).toContain("只读");

    await act(async () => {
      Array.from(host.querySelectorAll<HTMLButtonElement>("button"))
        .find((b) => b.textContent?.trim() === "接管")!
        .click();
      await Promise.resolve();
    });
    await act(async () => {
      Array.from(document.body.querySelectorAll<HTMLButtonElement>('[role="alertdialog"] button'))
        .find((b) => b.textContent?.trim() === "接管")!
        .click();
      await vi.advanceTimersByTimeAsync(250);
    });
    expect(host.querySelector("textarea")).toBeTruthy();
    expect(host.querySelector("[data-pinned-ask]")).toBeTruthy();
    expect(host.querySelector('[data-worker-subbar="taken-over"]')?.textContent).toContain("已接管");
    expect(host.querySelector("[data-worker-subbar]")?.textContent).not.toContain("只读");

    // 2) Fold (FoldH): opening the Worker inside TaskScreen's contained WorkerSheet shows full SessionView with composer & cards in the right pane (no 只读).
    await act(async () => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <TransportProvider transport={transport!}>
              <TerminalOverlay>
                <FoldH initial={{ page: "agents", session: leaderId }} />
              </TerminalOverlay>
            </TransportProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });
    await act(async () => {
      host.querySelector<HTMLButtonElement>("[data-worker-count-pill]")!.click();
      await Promise.resolve();
    });
    await act(async () => {
      host.querySelector<HTMLButtonElement>(`[data-worker-sheet-list] [data-worker-card="${workerId}"]`)!.click();
      await Promise.resolve();
    });
    expect(host.querySelector("[data-worker-sheet-contained]")).toBeTruthy();
    expect(host.querySelector("[data-worker-sheet-contained]")?.textContent).not.toContain("只读");
    expect(host.querySelector(`[data-worker-sheet-conversation="${workerId}"] textarea`)).toBeTruthy();
    expect(host.querySelector(`[data-worker-sheet-conversation="${workerId}"] [data-pinned-ask]`)).toBeTruthy();

    // 3) Desktop (SessionPane split pane): opening the taken_over Worker renders full SessionView with composer & cards beside Leader.
    const leader = transport.getSnapshot().sessions.find((s) => s.id === leaderId)!;
    await act(async () => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <TransportProvider transport={transport!}>
              <TerminalOverlay>
                <SessionPane session={leader} worker={workerId} onWorker={() => {}} onOpen={() => {}} />
              </TerminalOverlay>
            </TransportProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });
    const panes = Array.from(host.querySelectorAll<HTMLElement>("[data-pane]"));
    expect(panes.length).toBe(2);
    const workerSplit = panes[1]!;
    expect(workerSplit.querySelector('[data-worker-subbar="taken-over"]')?.textContent).toContain("已接管");
    expect(workerSplit.textContent).not.toContain("只读");
    expect(workerSplit.querySelector("textarea")).toBeTruthy();
    expect(workerSplit.querySelector("[data-pinned-ask]")).toBeTruthy();
  });

  it("requires confirmation in WorkerBanner before sending TakeOver", async () => {
    vi.useFakeTimers();
    const snap = structuredClone(SCENARIOS.default.snapshot());
    transport = new FakeTransport({ title: "banner-confirm", snapshot: () => snap });
    const takeOverSpy = vi.spyOn(transport, "takeOver");
    const worker = transport.getSnapshot().sessions.find((s) => s.id === "codex:w-login-1")!;

    await act(async () => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <TransportProvider transport={transport!}>
              <WorkerBanner session={worker} />
            </TransportProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });

    await act(async () => {
      Array.from(host.querySelectorAll<HTMLButtonElement>("button"))
        .find((b) => b.textContent?.trim() === "接管")!
        .click();
      await Promise.resolve();
    });
    expect(takeOverSpy).not.toHaveBeenCalled();
    const dialog = document.body.querySelector('[role="alertdialog"]');
    expect(dialog).toBeTruthy();

    await act(async () => {
      Array.from(dialog!.querySelectorAll<HTMLButtonElement>("button"))
        .find((b) => b.textContent?.trim() === "接管")!
        .click();
      await vi.advanceTimersByTimeAsync(250);
    });
    expect(takeOverSpy).toHaveBeenCalledWith("codex:w-login-1");
  });

  it("lands on card B after answering card X in [A, X, B], respects coarse pointer focus, and unhides stuck pending cards after 30 s", async () => {
    vi.useFakeTimers();
    const snap = structuredClone(SCENARIOS.default.snapshot());
    const leaderId = "claude:l-login";
    snap.details["codex:w-login-1"] = { queued: [], background: [], turns: [] };
    snap.details[leaderId]!.turns.push({
      id: "t-axb",
      cause: "you",
      prompt: "三件审批",
      startedAt: snap.now - 10_000,
      state: "running",
      blocks: [
        {
          kind: "interaction",
          id: "b-a",
          interaction: { kind: "permission", id: "ix-a", tool: "shell", summary: "cmd-A", scopes: ["once"], state: "pending" },
        },
        {
          kind: "interaction",
          id: "b-x",
          interaction: { kind: "permission", id: "ix-x", tool: "shell", summary: "cmd-X", scopes: ["once"], state: "pending" },
        },
        {
          kind: "interaction",
          id: "b-b",
          interaction: { kind: "permission", id: "ix-b", tool: "shell", summary: "cmd-B", scopes: ["once"], state: "pending" },
        },
      ],
    });
    transport = new FakeTransport({ title: "axb-coarse-stale", snapshot: () => snap });
    // Simulate hub accepting respond without dropping the card (tests both [A, X, B] -> B and 30 s stale unhide!).
    vi.spyOn(transport, "respond").mockResolvedValue(undefined);

    // Simulate a coarse-pointer touch phone.
    vi.stubGlobal("matchMedia", (q: string) => ({
      matches: q === "(pointer: coarse)",
      media: q,
      addEventListener() {},
      removeEventListener() {},
    }));

    const onReceiptSettled = vi.fn();
    const leader = transport.getSnapshot().sessions.find((s) => s.id === leaderId)!;
    await act(async () => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <TransportProvider transport={transport!}>
              <TerminalOverlay>
                <PinnedAsk session={leader} onOpenWorker={() => {}} onReceiptSettled={onReceiptSettled} />
              </TerminalOverlay>
            </TransportProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });

    // Page to card 2 (cmd-X) and answer it.
    await act(async () => {
      host.querySelector<HTMLButtonElement>('button[aria-label="下一件"]')!.click();
    });
    expect(host.querySelector("[data-card-pager-count]")?.textContent).toBe("2 / 3");
    expect(host.querySelector("[data-pinned-ask]")?.textContent).toContain("cmd-X");

    await act(async () => {
      Array.from(host.querySelectorAll<HTMLButtonElement>("button"))
        .find((b) => b.textContent?.trim() === "允许这一次")!
        .click();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(host.querySelector('[data-pinned-ask="receipt"]')?.textContent).toContain("cmd-X");

    // After 900 ms hold: lands on cmd-B (2 / 2), NOT cmd-A; coarse pointer moves focus to heading (tabIndex -1).
    await act(async () => {
      vi.advanceTimersByTime(APPROVAL_HOLD_MS + 50);
    });
    expect(host.querySelector("[data-card-pager-count]")?.textContent).toBe("2 / 2");
    expect(host.querySelector("[data-pinned-ask]")?.textContent).toContain("cmd-B");
    expect(document.activeElement?.getAttribute("data-card-heading")).toBe("");
    expect(document.activeElement?.getAttribute("tabindex")).toBe("-1");

    // Answer remaining two cards (B and A) on coarse pointer -> onReceiptSettled is NEVER called (never pops keyboard).
    for (let i = 0; i < 2; i++) {
      await act(async () => {
        Array.from(host.querySelectorAll<HTMLButtonElement>("button"))
          .find((b) => b.textContent?.trim() === "允许这一次")!
          .click();
        await Promise.resolve();
        await Promise.resolve();
      });
      await act(async () => {
        vi.advanceTimersByTime(APPROVAL_HOLD_MS + 50);
      });
    }
    expect(onReceiptSettled).not.toHaveBeenCalled();

    // Advance past ANSWER_STALE_MS (30 s): since hub never dropped the cards, they unhide with 「还在等电脑确认」.
    await act(async () => {
      vi.advanceTimersByTime(ANSWER_STALE_MS + 100);
    });
    expect(host.querySelector("[data-pinned-ask]")?.textContent).toContain("还在等电脑确认");
    expect(host.querySelector("[data-pinned-ask]")?.textContent).toContain("cmd-");
  });
});
