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
import { buildDesktopModel } from "./taskModel";
import { WorkerPanel, type WorkerPanelMode } from "./WorkerPanel";

describe("WorkerPanel & PcI right-panel integration (layout 13.6)", () => {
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
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  function renderPanel(
    snap: HubSnapshot,
    mode: WorkerPanelMode,
    opts?: {
      onModeChange?: (next: WorkerPanelMode) => void;
      onClose?: () => void;
      onAddWorker?: () => void;
      onFinishWorker?: (id: string) => void;
    },
  ) {
    transport = new FakeTransport({ title: "worker-panel-test", snapshot: () => snap });
    const model = buildDesktopModel(transport.getSnapshot(), "m-1");
    const task = model.taskById.get("t-login")!;
    act(() => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <ToastProvider>
              <LocalMachine value={{ spaceId: "s", machineId: "m-1", inDesktop: true }}>
                <TransportProvider transport={transport!}>
                  <TerminalOverlay>
                    <WorkerPanel
                      task={task}
                      mode={mode}
                      caps={model.caps}
                      focused={mode.kind === "worker"}
                      onModeChange={opts?.onModeChange ?? (() => {})}
                      onClose={opts?.onClose ?? (() => {})}
                      onAddWorker={opts?.onAddWorker}
                      onFinishWorker={opts?.onFinishWorker}
                      onOpenSession={() => {}}
                    />
                  </TerminalOverlay>
                </TransportProvider>
              </LocalMachine>
            </ToastProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });
    return { model, task, transport: transport! };
  }

  it("renders list mode sorted by error > needs > working > stopped with 已完成 N fold and gated + button", () => {
    const snap = structuredClone(SCENARIOS.default.snapshot());
    const w1 = snap.sessions.find((s) => s.id === "codex:w-login-1")!; // needs approval
    const w2 = snap.sessions.find((s) => s.id === "claude:w-login-2")!; // working
    const wErr = {
      ...structuredClone(w2),
      id: "pi:w-login-err",
      agent: "pi" as const,
      title: "检查数据库迁移",
      attention: "quiet" as const,
      working: false,
    };
    const wStopped = {
      ...structuredClone(w2),
      id: "agy:w-login-stopped",
      agent: "agy" as const,
      title: "清理旧脚本",
      attention: "quiet" as const,
      working: false,
      trouble: { kind: "interrupted" as const, sinceMs: snap.now - 2_000, step: 2, parentTold: false },
    };
    const wDone = {
      ...structuredClone(w2),
      id: "grok:w-login-done",
      agent: "grok" as const,
      title: "补单测夹具",
      ended: true,
      finishedAt: snap.now - 5_000,
      attention: "archived" as const,
      working: false,
    };
    snap.sessions.push(wErr, wStopped, wDone);
    snap.details[wErr.id] = {
      queued: [],
      background: [],
      turns: [
        {
          id: "t-err-1",
          cause: "team",
          prompt: "执行迁移校验",
          startedAt: snap.now - 4_000,
          endedAt: snap.now - 3_000,
          state: "done",
          blocks: [{ id: "b-err", kind: "notice", tone: "error", text: "连接超时" }],
        },
      ],
    };
    snap.details[wStopped.id] = { queued: [], background: [], turns: [] };
    snap.details[wDone.id] = { queued: [], background: [], turns: [] };

    const modes: WorkerPanelMode[] = [];
    const added = vi.fn();
    renderPanel(snap, { kind: "list" }, { onModeChange: (m) => modes.push(m), onAddWorker: added });

    const panel = host.querySelector('[data-worker-panel="list"]')!;
    expect(panel).not.toBeNull();
    expect(panel.className).toContain("w-worker-panel");
    expect(panel.querySelector("[data-panel-add-worker]")).not.toBeNull();

    // Open cards ordered: error -> needs -> working -> stopped.
    const cards = Array.from(panel.querySelectorAll<HTMLButtonElement>("[data-worker-card]"));
    expect(cards.map((c) => c.getAttribute("data-worker-card"))).toEqual([wErr.id, w1.id, w2.id, wStopped.id]);
    // Completed Workers collapsed under 「已完成 1」.
    const fold = panel.querySelector('[data-completed-workers="1"]');
    expect(fold?.textContent).toContain("已完成 1");

    // Clicking a card switches to conversation mode.
    act(() => {
      cards[1]!.click();
    });
    expect(modes).toEqual([{ kind: "worker", workerId: w1.id }]);

    // Clicking + invokes onAddWorker.
    act(() => {
      panel.querySelector<HTMLButtonElement>("[data-panel-add-worker]")!.click();
    });
    expect(added).toHaveBeenCalledTimes(1);
  });

  it("renders conversation mode with Leader origin bubble, direct send without takeover, Back to list, and Finish", async () => {
    const snap = structuredClone(SCENARIOS.default.snapshot());
    const w1 = snap.sessions.find((s) => s.id === "codex:w-login-1")!;
    const detail = snap.details[w1.id]!;
    if (detail.turns.length === 0) {
      detail.turns.push({
        id: "t-w1-init",
        cause: "team",
        prompt: "先跑一下测试定位超时原因",
        startedAt: snap.now - 10_000,
        state: "running",
        blocks: [],
      });
    } else {
      detail.turns[0]!.prompt = "先跑一下测试定位超时原因";
    }

    const modes: WorkerPanelMode[] = [];
    const finished = vi.fn();
    const { transport: tr } = renderPanel(
      snap,
      { kind: "worker", workerId: w1.id },
      { onModeChange: (m) => modes.push(m), onFinishWorker: finished },
    );

    const sendSpy = vi.spyOn(tr, "send");

    const panel = host.querySelector(`[data-worker-panel="${w1.id}"]`)!;
    expect(panel.getAttribute("data-worker-panel-mode")).toBe("conversation");
    // Shows Leader origin bubble on first turn.
    expect(panel.querySelector('[data-origin-bubble="leader"]')?.textContent).toContain("先跑一下测试定位超时原因");
    // Shows monochrome agent mark and full agent name.
    expect(panel.querySelector('[data-agent-mark="codex"]')).not.toBeNull();
    expect(panel.querySelector("[data-worker-agent-name]")?.textContent).toBe("Codex");
    // No takeover banner or button.
    expect(panel.textContent).not.toContain("接管");

    // Composer placeholder says 「跟 Worker 说…」 and submits via transport.send directly on Enter.
    const textarea = panel.querySelector<HTMLTextAreaElement>('textarea[placeholder="跟 Worker 说…"]')!;
    expect(textarea).not.toBeNull();
    const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")?.set;
    act(() => {
      setter?.call(textarea, "顺便看一下重试日志");
      textarea.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => {
      textarea.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", code: "Enter", bubbles: true }));
      await Promise.resolve();
    });
    expect(sendSpy).toHaveBeenCalledTimes(1);
    expect(sendSpy.mock.calls[0]?.slice(0, 2)).toEqual([w1.id, "顺便看一下重试日志"]);

    // Finish button fires onFinishWorker.
    act(() => {
      panel.querySelector<HTMLButtonElement>(`[data-finish-worker="${w1.id}"]`)!.click();
    });
    expect(finished).toHaveBeenCalledWith(w1.id, expect.any(HTMLElement));

    // Back button returns to list mode.
    act(() => {
      panel.querySelector<HTMLButtonElement>("[data-worker-panel-back]")!.click();
    });
    expect(modes).toEqual([{ kind: "list" }]);
  });

  it("wires WorkerPanel and IInspector mutually exclusively inside PcI and gates header buttons by caps", () => {
    transport = new FakeTransport(SCENARIOS.default);
    act(() => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <ToastProvider>
              <LocalMachine value={{ spaceId: "s", machineId: "m-1", inDesktop: true }}>
                <TransportProvider transport={transport!}>
                  <TerminalOverlay>
                    <PcI initial={{ page: "agents", session: "claude:l-login" }} />
                  </TerminalOverlay>
                </TransportProvider>
              </LocalMachine>
            </ToastProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });

    // Full caps (default scenario) shows + Leader, + Worker, and Finish in task header.
    expect(host.querySelector("[data-add-leader]")).not.toBeNull();
    expect(host.querySelector("[data-add-worker]")).not.toBeNull();
    expect(host.querySelector('[data-finish-task="t-login"]')).not.toBeNull();

    // Clicking WorkerCountPill opens WorkerPanel list mode.
    const pill = host.querySelector<HTMLButtonElement>("[data-worker-count-pill]")!;
    act(() => {
      pill.click();
    });
    expect(host.querySelector('[data-worker-panel="list"]')).not.toBeNull();
    expect(host.querySelector("[data-inspector]")).toBeNull();

    // Clicking a Worker opens conversation mode and collapses Leader-side approval card to 1-line pointer.
    const wCard = host.querySelector<HTMLButtonElement>('[data-worker-panel="list"] [data-worker-card="codex:w-login-1"]')!;
    act(() => {
      wCard.click();
    });
    expect(host.querySelector('[data-worker-panel="codex:w-login-1"]')).not.toBeNull();
    expect(host.querySelector('[data-worker-ask-pointer="codex:w-login-1"]')).not.toBeNull();

    // Pressing ⌘I / Ctrl+I opens IInspector and closes WorkerPanel (mutually exclusive).
    act(() => {
      window.dispatchEvent(new KeyboardEvent("keydown", { key: "i", code: "KeyI", ctrlKey: true, bubbles: true }));
    });
    expect(host.querySelector("[data-inspector]")).not.toBeNull();
    expect(host.querySelector("[data-worker-panel]")).toBeNull();

    // Opening WorkerPanel again closes IInspector.
    act(() => {
      host.querySelector<HTMLButtonElement>("[data-worker-count-pill]")!.click();
    });
    expect(host.querySelector('[data-worker-panel="list"]')).not.toBeNull();
    expect(host.querySelector("[data-inspector]")).toBeNull();

    // Legacy hub scenario hides + Leader, + Worker, and Finish.
    act(() => root.unmount());
    transport.dispose();
    transport = new FakeTransport(SCENARIOS["legacy-tasks"]);
    root = createRoot(host);
    act(() => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <ToastProvider>
              <LocalMachine value={{ spaceId: "s", machineId: "m-1", inDesktop: true }}>
                <TransportProvider transport={transport!}>
                  <TerminalOverlay>
                    <PcI initial={{ page: "agents", session: "claude:l-login" }} />
                  </TerminalOverlay>
                </TransportProvider>
              </LocalMachine>
            </ToastProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });
    expect(host.querySelector("[data-add-leader]")).toBeNull();
    expect(host.querySelector("[data-add-worker]")).toBeNull();
    expect(host.querySelector("[data-finish-task]")).toBeNull();
  });
});
