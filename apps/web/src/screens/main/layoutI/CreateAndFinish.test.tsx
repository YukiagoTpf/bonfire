// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { LocalMachine } from "@/model/localMachine";
import type { HubSnapshot } from "@/model/types";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { ToastProvider } from "@/ui/Toast";
import { TooltipProvider } from "@/ui/Tooltip";

import { TerminalOverlay } from "../../terminal/TerminalOverlay";
import { PcI } from "./PcI";

async function flushMicrotasks() {
  await act(async () => {
    await Promise.resolve();
    await Promise.resolve();
    await Promise.resolve();
  });
}

function setTextareaValue(el: HTMLTextAreaElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")?.set;
  setter?.call(el, value);
  el.dispatchEvent(new Event("input", { bubbles: true }));
}

describe("Desktop CreateSessionPopover, Finish + 5 s Undo, and Keys/Esc priority (layout 13.7-13.9)", () => {
  let host: HTMLDivElement;
  let root: Root;
  let transport: FakeTransport | undefined;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    if (!Element.prototype.getAnimations) {
      Element.prototype.getAnimations = () => [];
    }
    HTMLElement.prototype.scrollIntoView ??= () => {};
    HTMLElement.prototype.scrollTo ??= () => {};
    vi.stubGlobal(
      "ResizeObserver",
      class {
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    );
    Object.defineProperty(window, "matchMedia", {
      writable: true,
      configurable: true,
      value: vi.fn((query: string) => ({
        matches: query.includes("pointer: fine"),
        media: query,
        onchange: null,
        addEventListener: () => {},
        removeEventListener: () => {},
        dispatchEvent: () => false,
      })),
    });
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    transport?.dispose();
    transport = undefined;
    host.remove();
    document.body.innerHTML = "";
    vi.useRealTimers();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  function mountPcI(snap: HubSnapshot, session = "claude:l-login") {
    transport = new FakeTransport({
      title: "slice6-test",
      snapshot: () => snap,
      fake: { instantLaunchers: true },
    });
    act(() => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <ToastProvider>
              <LocalMachine value={{ spaceId: "s", machineId: "m-1", inDesktop: true }}>
                <TransportProvider transport={transport!}>
                  <TerminalOverlay>
                    <PcI initial={{ page: "agents", session }} />
                  </TerminalOverlay>
                </TransportProvider>
              </LocalMachine>
            </ToastProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });
    return transport;
  }

  it("opens + Leader and + Worker popovers with worktree labels, owner Leader selector, and ⌘↵ submit calling startLeader(taskId) / startWorker(parentId)", async () => {
    const snap = structuredClone(SCENARIOS.default.snapshot());
    const l1 = snap.sessions.find((s) => s.id === "claude:l-login")!;
    const l2 = {
      ...structuredClone(l1),
      id: "codex:l-login-2",
      agent: "codex" as const,
      title: "压测 Leader",
      titleByUser: true,
      brief: { goal: "压测 Leader", now: "" },
    };
    snap.sessions.push(l2);
    snap.details[l2.id] = { queued: [], background: [], turns: [] };
    snap.tasks = snap.tasks.map((t) =>
      t.id === "t-login" ? { ...t, leaderSessionIds: [l1.id, l2.id] } : t,
    );

    const tr = mountPcI(snap);
    const startLeaderSpy = vi.spyOn(tr, "startLeader");
    const startWorkerSpy = vi.spyOn(tr, "startWorker");

    // 1. Open + Leader popover -> worktree defaults to 「同一个 worktree」, ⌘↵ sends startLeader({ taskId }).
    act(() => {
      host.querySelector<HTMLButtonElement>("[data-add-leader]")!.click();
    });
    await flushMicrotasks();

    const leaderPop = document.body.querySelector('[data-create-session-popover="leader"]');
    expect(leaderPop).not.toBeNull();
    expect(leaderPop?.textContent).toContain("新建 Leader");
    expect(leaderPop?.querySelector("[data-create-owner-pill]")).toBeNull();
    expect(leaderPop?.querySelector("[data-start-worktree-pill]")?.textContent).toContain("同一个 worktree");
    // Send stays pinned bottom-right beside the wrapping pill group (never wraps to row 2 left).
    const leaderControls = leaderPop!.querySelector("[data-create-controls]")!;
    expect(leaderControls.className).toContain("items-end");
    expect(leaderControls.className).not.toContain("flex-wrap");
    expect(leaderControls.querySelector("[data-create-pills]")?.className).toContain("flex-wrap");
    expect(leaderControls.querySelector("[data-create-pills] [data-create-send]")).toBeNull();
    expect(leaderControls.querySelector("[data-create-send]")).not.toBeNull();

    const leaderInput = leaderPop!.querySelector<HTMLTextAreaElement>("[data-create-prompt]")!;
    act(() => {
      setTextareaValue(leaderInput, "补充回归测试");
    });
    await act(async () => {
      leaderInput.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", metaKey: true, bubbles: true }));
      await Promise.resolve();
    });
    await flushMicrotasks();

    expect(startLeaderSpy).toHaveBeenCalledTimes(1);
    expect(startLeaderSpy.mock.calls[0]?.[0]).toMatchObject({
      taskId: "t-login",
      prompt: "补充回归测试",
    });

    // 2. Open + Worker popover -> shows owner Leader picker for multi-Leader task + 「Leader 的 worktree」.
    act(() => {
      host.querySelector<HTMLButtonElement>("[data-add-worker]")!.click();
    });
    await flushMicrotasks();

    const workerPop = document.body.querySelector('[data-create-session-popover="worker"]');
    expect(workerPop).not.toBeNull();
    expect(workerPop?.textContent).toContain("新建 Worker");
    expect(workerPop?.querySelector("[data-start-worktree-pill]")?.textContent).toContain("Leader 的 worktree");

    // Pick second Leader as owner.
    act(() => {
      workerPop!.querySelector<HTMLButtonElement>("[data-create-owner-pill]")!.click();
    });
    await flushMicrotasks();
    act(() => {
      document.body.querySelector<HTMLButtonElement>(`[data-owner-leader-option="${l2.id}"]`)!.click();
    });
    await flushMicrotasks();

    const workerInput = workerPop!.querySelector<HTMLTextAreaElement>("[data-create-prompt]")!;
    act(() => {
      setTextareaValue(workerInput, "跑一次边界压测");
    });
    await act(async () => {
      workerInput.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", ctrlKey: true, bubbles: true }));
      await new Promise((r) => setTimeout(r, 160));
    });
    await flushMicrotasks();

    expect(startWorkerSpy).toHaveBeenCalledTimes(1);
    expect(startWorkerSpy.mock.calls[0]?.[0]).toMatchObject({
      parentId: l2.id,
      prompt: "跑一次边界压测",
    });
    // Creating a Worker opens the Worker right panel list.
    expect(host.querySelector('[data-worker-panel="list"]')).not.toBeNull();
  });

  it("holds Finish RPC for 5 s with Undo restoring open view, shows confirm for running members, and flushes on pagehide (Option A, 13.8)", async () => {
    vi.useFakeTimers();
    const snap = structuredClone(SCENARIOS.default.snapshot());
    const tr = mountPcI(snap);
    const finishSpy = vi.spyOn(tr, "finish");

    // 1. Task t-login has running/waiting members -> clicking Finish opens anchored FinishConfirmPopover (no dimmed overlay, no RPC yet).
    act(() => {
      host.querySelector<HTMLButtonElement>('[data-task-header="t-login"] [data-finish-task="t-login"]')!.click();
    });
    const confirmEl = document.body.querySelector("[data-finish-confirm]");
    expect(confirmEl).not.toBeNull();
    expect(confirmEl?.closest("[data-popover-popup]")).not.toBeNull();
    expect(document.body.querySelector("[data-overlay-backdrop]")).toBeNull();
    expect(confirmEl?.textContent).toContain("个还没做完");
    expect(confirmEl?.textContent).toContain("完成会先中断它们，之后能恢复。");
    expect(finishSpy).not.toHaveBeenCalled();

    // 「中断并完成」 is a light button with red text (lb dg), not a solid red button.
    const confirmBtn = confirmEl!.querySelector<HTMLButtonElement>("[data-finish-confirm-submit]")!;
    expect(confirmBtn.textContent?.trim()).toBe("中断并完成");
    expect(confirmBtn.className).toContain("bg-control");
    expect(confirmBtn.className).toContain("text-danger");
    expect(confirmBtn.className).not.toContain("bg-danger-solid");

    // Clicking 「取消」 dismisses the popover without sending Finish.
    const cancelBtn = Array.from(confirmEl!.querySelectorAll<HTMLButtonElement>("button")).find(
      (b) => b.textContent?.trim() === "取消",
    )!;
    act(() => {
      cancelBtn.click();
    });
    expect(document.body.querySelector("[data-finish-confirm]")).toBeNull();
    expect(finishSpy).not.toHaveBeenCalled();

    // Reopen and confirm -> enters 5 s undo window, hides task & returns to WelcomePage, STILL no RPC sent yet.
    act(() => {
      host.querySelector<HTMLButtonElement>('[data-task-header="t-login"] [data-finish-task="t-login"]')!.click();
    });
    const confirmBtnRun = document.body.querySelector<HTMLButtonElement>("[data-finish-confirm-submit]")!;
    act(() => {
      confirmBtnRun.click();
    });
    expect(finishSpy).not.toHaveBeenCalled();
    expect(host.querySelector("[data-welcome-page]")).not.toBeNull();
    const undoBar = document.body.querySelector("[data-finish-undo]")!;
    expect(undoBar.textContent).toContain("已完成「修登录超时」");

    // Click 「撤销」 inside 5 s -> cancels without sending Finish and restores the task page!
    const undoBtn = Array.from(undoBar.querySelectorAll<HTMLButtonElement>("button")).find(
      (b) => b.textContent?.trim() === "撤销",
    )!;
    act(() => {
      undoBtn.click();
    });
    expect(host.querySelector('[data-task-workspace="t-login"]')).not.toBeNull();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(6_000);
    });
    expect(finishSpy).not.toHaveBeenCalled();

    // 2. Confirm again and trigger pagehide inside the 5 s window -> flushes Finish immediately with confirm: true.
    act(() => {
      host.querySelector<HTMLButtonElement>('[data-task-header="t-login"] [data-finish-task="t-login"]')!.click();
    });
    const confirmBtn2 = Array.from(document.body.querySelectorAll<HTMLButtonElement>("button")).find(
      (b) => b.textContent?.trim() === "中断并完成",
    )!;
    act(() => {
      confirmBtn2.click();
    });
    expect(finishSpy).not.toHaveBeenCalled();

    await act(async () => {
      window.dispatchEvent(new Event("pagehide"));
      await Promise.resolve();
    });
    expect(finishSpy).toHaveBeenCalledTimes(1);
    expect(finishSpy.mock.calls[0]?.[0]).toMatchObject({
      taskId: "t-login",
      confirm: true,
    });
    expect(finishSpy.mock.calls[0]?.[0].requestId).toBeTruthy();
  });

  it("enforces Esc priority (destructive confirm -> empty busy composer interrupt -> close WorkerPanel) and global ⌘N (13.9)", async () => {
    const snap = structuredClone(SCENARIOS.default.snapshot());
    const leader = snap.sessions.find((s) => s.id === "claude:l-login")!;
    leader.attention = "working";
    leader.working = true;
    leader.caps.interrupt = true;

    // Make Worker 1's approval card destructive so step-2 confirm can be tested.
    const w1Detail = snap.details["codex:w-login-1"]!;
    for (const turn of w1Detail.turns) {
      for (const b of turn.blocks) {
        if (b.kind === "interaction" && b.interaction.kind === "permission") {
          b.interaction.destructive = true;
          b.interaction.destructiveReason = "会删除旧表";
        }
      }
    }

    const tr = mountPcI(snap);
    const interruptSpy = vi.spyOn(tr, "interrupt").mockResolvedValue();

    // Open WorkerPanel list so right panel is open while Leader still shows Worker 1's destructive approval card.
    act(() => {
      host.querySelector<HTMLButtonElement>("[data-worker-count-pill]")!.click();
    });
    expect(host.querySelector('[data-worker-panel="list"]')).not.toBeNull();

    // Enter step-2 destructive confirmation on Leader's approval card.
    const step1Btn = Array.from(host.querySelectorAll<HTMLButtonElement>("[data-pinned-ask] button")).find(
      (b) => b.textContent?.trim() === "核对并允许…",
    )!;
    expect(step1Btn).toBeDefined();
    act(() => {
      step1Btn.click();
    });
    expect(host.textContent).toContain("确认允许这一次");

    // 1. Esc cancels step-2 destructive confirm first (does NOT interrupt composer or close WorkerPanel).
    act(() => {
      window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
    });
    expect(host.textContent).not.toContain("确认允许这一次");
    expect(interruptSpy).not.toHaveBeenCalled();
    expect(host.querySelector('[data-worker-panel="list"]')).not.toBeNull();

    // 2. Focus empty busy Leader composer -> Esc interrupts this turn only (does NOT close WorkerPanel).
    const leaderTextarea = host.querySelector<HTMLTextAreaElement>('[data-leader-pane="claude:l-login"] textarea')!;
    act(() => {
      leaderTextarea.focus();
      leaderTextarea.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
    });
    expect(interruptSpy).toHaveBeenCalledTimes(1);
    expect(interruptSpy).toHaveBeenCalledWith("claude:l-login");
    expect(host.querySelector('[data-worker-panel="list"]')).not.toBeNull();

    // 3. Blur composer -> Esc closes WorkerPanel.
    act(() => {
      leaderTextarea.blur();
      window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
    });
    expect(host.querySelector("[data-worker-panel]")).toBeNull();

    // 4. Ctrl+N / ⌘N jumps to WelcomePage even when focused inside the composer.
    act(() => {
      leaderTextarea.focus();
      leaderTextarea.dispatchEvent(new KeyboardEvent("keydown", { key: "n", code: "KeyN", ctrlKey: true, bubbles: true, cancelable: true }));
    });
    expect(host.querySelector("[data-welcome-page]")).not.toBeNull();
  });
});
