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
import { TooltipProvider } from "@/ui/Tooltip";

import { TerminalOverlay } from "../../terminal/TerminalOverlay";
import { buildDesktopModel } from "./taskModel";
import { TaskWorkspace } from "./TaskWorkspace";

let mockLeaderAreaWidth = 960;

describe("TaskWorkspace (layout 13.5)", () => {
  let host: HTMLDivElement;
  let root: Root;
  let transport: FakeTransport | undefined;

  beforeEach(() => {
    mockLeaderAreaWidth = 960;
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    if (!Element.prototype.getAnimations) {
      Element.prototype.getAnimations = () => [];
    }
    HTMLElement.prototype.scrollIntoView ??= () => {};
    vi.stubGlobal(
      "ResizeObserver",
      class {
        cb: ResizeObserverCallback;
        constructor(cb: ResizeObserverCallback) {
          this.cb = cb;
        }
        observe(el: Element) {
          this.cb(
            [{ target: el, contentRect: { width: mockLeaderAreaWidth } as DOMRectReadOnly } as ResizeObserverEntry],
            this as unknown as ResizeObserver,
          );
        }
        unobserve() {}
        disconnect() {}
      },
    );
    Object.defineProperty(window, "matchMedia", {
      writable: true,
      configurable: true,
      value: vi.fn((query: string) => ({
        matches: false,
        media: query,
        onchange: null,
        addEventListener: () => {},
        removeEventListener: () => {},
        dispatchEvent: () => false,
      })),
    });
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
      if (this.hasAttribute("data-leader-area")) {
        return { width: mockLeaderAreaWidth, height: 600, top: 0, left: 0, bottom: 600, right: mockLeaderAreaWidth, x: 0, y: 0, toJSON: () => ({}) };
      }
      return { width: 320, height: 40, top: 0, left: 0, bottom: 40, right: 320, x: 0, y: 0, toJSON: () => ({}) };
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

  function renderWorkspace(
    snap: HubSnapshot,
    opts?: {
      taskId?: string;
      openWorkerId?: string;
      onOpenWorker?: (id: string) => void;
      onFocusWorker?: () => void;
      onAddLeader?: () => void;
      onAddWorker?: () => void;
      onFinishTask?: () => void;
    },
  ) {
    transport = new FakeTransport({ title: "task-page-test", snapshot: () => snap });
    const model = buildDesktopModel(transport.getSnapshot(), "m-1");
    const task = opts?.taskId ? model.taskById.get(opts.taskId)! : model.tasks[0]!;
    act(() => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <LocalMachine value={{ spaceId: "s", machineId: "m-1", inDesktop: true }}>
              <TransportProvider transport={transport!}>
                <TerminalOverlay>
                  <TaskWorkspace
                    task={task}
                    caps={model.caps}
                    openWorkerId={opts?.openWorkerId}
                    workerPanelOpen={Boolean(opts?.openWorkerId)}
                    onToggleWorkerPanel={() => {}}
                    onOpenWorker={opts?.onOpenWorker ?? (() => {})}
                    onFocusWorker={opts?.onFocusWorker}
                    onOpenSession={() => {}}
                    onAddLeader={opts?.onAddLeader}
                    onAddWorker={opts?.onAddWorker}
                    onFinishTask={opts?.onFinishTask}
                  />
                </TerminalOverlay>
              </TransportProvider>
            </LocalMachine>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });
    return { model, task };
  }

  it("renders 48 px header, hides Leader sub-header for single Leader, gates + Leader/+ Worker/Finish by caps, and renders origin bubble + inline Workers + waiting line", () => {
    const snap = structuredClone(SCENARIOS.default.snapshot());
    snap.hub.caps.taskGroups = true;
    snap.hub.caps.userLeaders = true;
    snap.hub.caps.userWorkers = true;

    const leader = snap.sessions.find((s) => s.id === "claude:l-login")!;
    leader.attention = "quiet";
    leader.working = false;
    leader.waitingForWorkers = true;
    leader.permissionMode = "auto";
    leader.caps.permissionModes = ["default", "acceptEdits", "auto"];
    leader.caps.livePermissionSwitch = true;
    leader.caps.liveEffortSwitch = true;
    leader.efforts = ["low", "medium", "high"];
    leader.effort = "high";

    const worker1 = snap.sessions.find((s) => s.id === "codex:w-login-1")!;
    const worker2 = snap.sessions.find((s) => s.id === "claude:w-login-2")!;
    worker2.finishedAt = snap.now - 1_000;
    worker2.ended = true;
    worker2.attention = "archived";

    const detail = snap.details[leader.id]!;
    detail.turns[0]!.launchedWorkers = [worker1.id, worker2.id];
    detail.turns.push({
      id: "t-wake-internal",
      cause: "wake",
      prompt: "worker finished",
      startedAt: snap.now - 500,
      state: "done",
      blocks: [],
    });

    const openedWorkers: string[] = [];
    renderWorkspace(snap, {
      taskId: "t-login",
      onOpenWorker: (id) => openedWorkers.push(id),
      onAddLeader: () => {},
      onAddWorker: () => {},
      onFinishTask: () => {},
    });

    // Header has title, branch pill, Worker count pill, + Leader, + Worker, Finish.
    const header = host.querySelector('[data-task-header="t-login"]')!;
    expect(header.className).toContain("h-12");
    expect(header.textContent).toContain("修登录超时");
    expect(header.querySelector("[data-worker-count-pill]")).not.toBeNull();
    expect(header.querySelector("[data-add-leader]")).not.toBeNull();
    expect(header.querySelector("[data-add-worker]")).not.toBeNull();
    expect(header.querySelector('[data-finish-task="t-login"]')).not.toBeNull();

    // Single Leader has NO sub-header or tab bar.
    expect(host.querySelector("[data-leader-header]")).toBeNull();
    expect(host.querySelector("[data-leader-tabs]")).toBeNull();

    // Keeper-started task shows left-aligned origin bubble, hides pure internal wake turn.
    expect(host.querySelector('[data-origin-bubble="keeper"]')).not.toBeNull();
    expect(host.textContent).not.toContain("worker finished");

    // Inline launched Workers: open Worker card + collapsed CompletedWorkersRow (1 done).
    const workerCard = host.querySelector<HTMLButtonElement>(`[data-worker-card="${worker1.id}"]`);
    expect(workerCard).not.toBeNull();
    // State word 待批准 must NOT be red (design-system 4.2).
    expect(workerCard!.innerHTML).not.toContain("text-waiting-text");
    expect(workerCard!.innerHTML).not.toContain("text-needs");
    expect(host.querySelector('[data-completed-workers="1"]')).not.toBeNull();
    act(() => {
      workerCard!.click();
    });
    expect(openedWorkers).toEqual([worker1.id]);

    // Leader-side Worker approval card shows a visible outline 「看对话」 light button when Worker is not open.
    const openChatBtn = Array.from(host.querySelectorAll<HTMLButtonElement>("[data-pinned-ask] button")).find(
      (btn) => btn.textContent?.trim() === "看对话",
    );
    expect(openChatBtn).toBeDefined();
    expect(openChatBtn!.className).toContain("bg-surface");
    act(() => {
      openChatBtn!.click();
    });
    expect(openedWorkers).toEqual([worker1.id, worker1.id]);

    // Waiting-for-workers line shown at bottom of timeline.
    expect(host.querySelector("[data-waiting-for-workers]")?.textContent).toContain("在等 Worker");

    // Standalone non-default permission pill uses warning tone for auto.
    const permPill = host.querySelector('[data-session-permission-pill="auto"]');
    expect(permPill?.getAttribute("data-permission-warning")).toBe("true");

    // Legacy hub (no taskGroups / no userWorkers) hides + Leader, + Worker, Finish, and hides WorkerCountPill when 0 Workers.
    const legacySnap = structuredClone(SCENARIOS.default.snapshot());
    legacySnap.hub.caps.taskGroups = false;
    legacySnap.hub.caps.userWorkers = false;
    legacySnap.sessions = legacySnap.sessions.filter((s) => s.parentId !== "claude:l-login");
    act(() => root.unmount());
    transport?.dispose();
    root = createRoot(host);
    renderWorkspace(legacySnap, {
      taskId: "t-login",
      onAddLeader: () => {},
      onAddWorker: () => {},
      onFinishTask: () => {},
    });
    expect(host.querySelector("[data-worker-count-pill]")).toBeNull();
    expect(host.querySelector("[data-add-leader]")).toBeNull();
    expect(host.querySelector("[data-add-worker]")).toBeNull();
    expect(host.querySelector("[data-finish-task]")).toBeNull();
  });

  it("renders multi-Leader side-by-side when wide and switches to Leader tabs below 420 px per Leader", () => {
    const snap = structuredClone(SCENARIOS.default.snapshot());
    const l1 = snap.sessions.find((s) => s.id === "claude:l-login")!;
    const l2 = {
      ...structuredClone(l1),
      id: "codex:l-login-2",
      agent: "codex" as const,
      title: "压测和验证",
      titleByUser: true,
      brief: { goal: "压测和验证", now: "" },
    };
    snap.sessions.push(l2);
    snap.details[l2.id] = { queued: [], background: [], turns: [] };
    snap.tasks = snap.tasks.map((t) =>
      t.id === "t-login" ? { ...t, leaderSessionIds: [l1.id, l2.id] } : t,
    );

    // Wide (960 px -> 480 px/Leader >= 420 px): side-by-side columns with per-Leader headers.
    mockLeaderAreaWidth = 960;
    renderWorkspace(snap, { taskId: "t-login" });
    expect(host.querySelector('[data-leader-area="columns"]')).not.toBeNull();
    expect(host.querySelectorAll("[data-leader-header]")).toHaveLength(2);
    expect(host.querySelector("[data-leader-tabs]")).toBeNull();

    // Narrow (720 px -> 360 px/Leader < 420 px): switches to tab bar with 1 rendered pane at a time.
    act(() => root.unmount());
    transport?.dispose();
    root = createRoot(host);
    mockLeaderAreaWidth = 720;
    renderWorkspace(snap, { taskId: "t-login" });
    expect(host.querySelector('[data-leader-area="tabs"]')).not.toBeNull();
    const tabs = host.querySelectorAll<HTMLButtonElement>('[role="tab"]');
    expect(tabs).toHaveLength(2);
    expect(host.querySelectorAll("[data-leader-pane]")).toHaveLength(1);

    act(() => {
      tabs[1]!.click();
    });
    expect(host.querySelector(`[data-leader-pane="${l2.id}"]`)).not.toBeNull();
  });

  it("collapses open Worker's approval card on Leader to a 1-line pointer and keeps 3-col ModelPill open across picks with full-width busy note", async () => {
    const snap = structuredClone(SCENARIOS.default.snapshot());
    const leader = snap.sessions.find((s) => s.id === "claude:l-login")!;
    leader.attention = "working";
    leader.working = true;
    leader.caps.liveModelSwitch = true;
    leader.caps.liveEffortSwitch = true;
    leader.caps.livePermissionSwitch = true;
    leader.caps.permissionModes = ["default", "acceptEdits", "auto"];
    leader.permissionMode = "default";
    leader.efforts = ["low", "medium", "high"];
    leader.effort = "high";

    const worker = snap.sessions.find((s) => s.id === "codex:w-login-1")!;
    const focused = vi.fn();
    renderWorkspace(snap, {
      taskId: "t-login",
      openWorkerId: worker.id,
      onFocusWorker: focused,
    });

    // When worker is open in right panel, Leader renders 1-line pointer instead of full approval card.
    const pointer = host.querySelector<HTMLButtonElement>(`[data-worker-ask-pointer="${worker.id}"]`);
    expect(pointer).not.toBeNull();
    expect(pointer?.textContent).toContain("待批准");
    act(() => {
      pointer!.click();
    });
    expect(focused).toHaveBeenCalledTimes(1);

    // Open 3-column ModelPill while working -> shows full-width bottom busy note and stays open when clicking permission.
    const modelBtn = host.querySelector<HTMLButtonElement>("[data-session-model-pill]")!;
    await act(async () => {
      modelBtn.click();
      await Promise.resolve();
    });
    expect(document.body.querySelector("[data-busy-lock-note]")?.textContent).toContain("这一轮做完再换");
    const autoOpt = document.body.querySelector<HTMLButtonElement>('[data-permission-option="auto"]')!;
    expect(autoOpt).not.toBeNull();
    expect(autoOpt.disabled).toBe(false);
    await act(async () => {
      autoOpt.click();
      await Promise.resolve();
    });
    // Popover stays open after picking permission so user can review/configure freely.
    expect(document.body.querySelector('[data-pill-column="permission"]')).not.toBeNull();
  });
});
