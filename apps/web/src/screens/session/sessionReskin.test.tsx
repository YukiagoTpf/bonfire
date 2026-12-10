// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { APPROVAL_HOLD_MS } from "@/ui/agent";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { TooltipProvider } from "@/ui/Tooltip";

import { ConversationScreen } from "../main/layoutH/ConversationScreen";
import { PinnedAsk } from "../main/layoutI/PinnedAsk";
import { SessionPane } from "../main/layoutI/Panes";
import { TerminalOverlay } from "../terminal/TerminalOverlay";
import { InteractionCard } from "./InteractionCard";
import { SessionModelPill } from "./ModelPill";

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
});
