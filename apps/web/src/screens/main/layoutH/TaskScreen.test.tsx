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
import { PhoneH } from "./PhoneH";
import { buildPhoneHomeModel } from "./phoneModel";
import { formatWorkerElapsed } from "./PhoneWorkerCard";
import { TaskScreen } from "./TaskScreen";

function stubEnvironment() {
  vi.stubGlobal(
    "matchMedia",
    vi.fn((query: string) => ({
      matches: query.includes("pointer: coarse"),
      media: query,
      onchange: null,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => false,
    })),
  );
  if (typeof window.ResizeObserver === "undefined") {
    vi.stubGlobal(
      "ResizeObserver",
      class {
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    );
  }
  if (!Element.prototype.scrollIntoView) {
    Element.prototype.scrollIntoView = () => {};
  }
  if (!Element.prototype.scrollTo) {
    Element.prototype.scrollTo = () => {};
  }
  if (!Element.prototype.getAnimations) {
    Element.prototype.getAnimations = () => [];
  }
}

async function flushMicrotasks() {
  await act(async () => {
    await Promise.resolve();
    await Promise.resolve();
    await Promise.resolve();
  });
}

function makeMultiLeaderTaskSnapshot(opts?: {
  taskGroups?: boolean;
  userLeaders?: boolean;
  userWorkers?: boolean;
  withWorkers?: boolean;
  byKeeper?: boolean;
}): HubSnapshot {
  const snap: HubSnapshot = structuredClone(SCENARIOS.default.snapshot());
  const now = snap.now;
  snap.hub.caps.taskGroups = opts?.taskGroups ?? true;
  snap.hub.caps.userLeaders = opts?.userLeaders ?? true;
  snap.hub.caps.userWorkers = opts?.userWorkers ?? true;

  const leader1 = snap.sessions.find((s) => s.id === "claude:l-login")!;
  leader1.taskId = "t-auth";
  leader1.title = "方案和实现";
  leader1.titleByUser = true;
  leader1.projectId = "acme-api";
  leader1.project = "acme-api";
  leader1.machineId = "m-1";
  leader1.machine = "my-mac";
  leader1.attention = "quiet";
  leader1.waitingForWorkers = opts?.withWorkers ?? true;
  leader1.userDriven = !(opts?.byKeeper ?? false);

  const leader2 = structuredClone(leader1);
  leader2.id = "codex:l-review";
  leader2.agent = "codex";
  leader2.title = "审每个 diff";
  leader2.titleByUser = true;
  leader2.attention = "quiet";
  leader2.waitingForWorkers = false;
  snap.sessions.push(leader2);
  snap.details[leader2.id] = {
    turns: [
      {
        id: "t-rev-1",
        cause: "you",
        prompt: "审一下每个 diff",
        startedAt: now - 30_000,
        endedAt: now - 10_000,
        state: "done",
        blocks: [{ id: "b-rev-1", kind: "text", text: "目前看着没问题。" }],
      },
    ],
    queued: [],
    background: [],
    hasEarlier: false,
  };

  if (opts?.byKeeper) {
    snap.details[leader1.id] = {
      turns: [
        {
          id: "t-k-1",
          cause: "team",
          prompt: "把 auth 会话层换成短期 token",
          startedAt: now - 90_000,
          endedAt: now - 25_000,
          state: "done",
          launchedWorkers: opts?.withWorkers === false ? [] : ["codex:w-login-1", "claude:w-done-1"],
          blocks: [{ id: "b-k-1", kind: "text", text: "拆成两件交给 Worker。" }],
        },
      ],
      queued: [],
      background: [],
      hasEarlier: false,
    };
  } else {
    const firstTurn = snap.details[leader1.id]?.turns[0];
    if (firstTurn) {
      firstTurn.launchedWorkers = opts?.withWorkers === false ? [] : ["codex:w-login-1", "claude:w-done-1"];
    }
  }

  if (opts?.withWorkers === false) {
    snap.sessions = snap.sessions.filter((s) => s.parentId !== leader1.id);
  } else {
    const w1 = snap.sessions.find((s) => s.id === "codex:w-login-1")!;
    w1.taskId = "t-auth";
    w1.title = "写迁移脚本";
    w1.titleByUser = true;
    w1.parentId = leader1.id;
    w1.machineId = "m-1";
    w1.machine = "my-mac";
    w1.model = "gpt-5.4";
    w1.effort = "high";
    w1.turnStartedAt = now - 41_000;
    const w1Detail = snap.details[w1.id];
    if (w1Detail?.turns[0]) {
      w1Detail.turns[0].cause = "team";
      w1Detail.turns[0].prompt = "把 sessions_legacy 的数据迁到 refresh_tokens";
    }

    const wDone = structuredClone(w1);
    wDone.id = "claude:w-done-1";
    wDone.agent = "claude";
    wDone.title = "加 token.go";
    wDone.titleByUser = true;
    wDone.attention = "quiet";
    wDone.ended = true;
    wDone.finishedAt = now - 5_000;
    wDone.pendingCards = 0;
    snap.sessions.push(wDone);
    snap.details[wDone.id] = {
      turns: [
        {
          id: "t-wd-1",
          cause: "team",
          prompt: "新增 token.go",
          startedAt: now - 120_000,
          endedAt: now - 50_000,
          state: "done",
          blocks: [{ id: "b-wd-1", kind: "text", text: "已新增 token.go" }],
        },
      ],
      queued: [],
      background: [],
      hasEarlier: false,
    };
  }

  snap.tasks = [
    {
      id: "t-auth",
      projectId: "acme-api",
      dir: "/home/me/acme-api",
      rev: 1,
      goal: "重构 auth 会话层",
      state: "waiting",
      leaderSessionId: leader1.id,
      leaderSessionIds: [leader1.id, leader2.id],
      acceptance: { criteria: [], tools: [], evidence: [] },
      createdAt: now - 300_000,
      updatedAt: now - 5_000,
    },
  ];
  return snap;
}

describe("TaskScreen & WorkerSheet (layout 14.2)", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    stubEnvironment();
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    document.body.innerHTML = "";
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  function renderScreen(transport: FakeTransport, ui: React.ReactNode) {
    act(() => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <ToastProvider>
              <LocalMachine value={{ spaceId: "default", machineId: "m-1" }}>
                <TransportProvider transport={transport}>
                  <TerminalOverlay>{ui}</TerminalOverlay>
                </TransportProvider>
              </LocalMachine>
            </ToastProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });
  }

  it("formats elapsed seconds as m:ss and h:mm:ss", () => {
    expect(formatWorkerElapsed(41)).toBe("0:41");
    expect(formatWorkerElapsed(65)).toBe("1:05");
    expect(formatWorkerElapsed(3665)).toBe("1:01:05");
  });

  it("renders 56 px header, segmented Leader tabs, inline Worker cards, completed fold, and WaitingForWorkers line", async () => {
    const snap = makeMultiLeaderTaskSnapshot({ byKeeper: true });
    const transport = new FakeTransport({ title: "task-multi-leader", snapshot: () => snap });
    const model = buildPhoneHomeModel(transport.getSnapshot());
    const task = model.tasks.find((t) => t.id === "t-auth")!;

    renderScreen(
      transport,
      <TaskScreen
        task={task}
        canFinish
        onBack={() => {}}
        onOpenSession={() => {}}
        onOpenProject={() => {}}
        onAddLeader={() => {}}
        onAddWorker={() => {}}
        onFinishTask={() => {}}
        onFinishSession={() => {}}
      />,
    );
    await flushMicrotasks();

    // Header title + 「computer · project」 subtitle + Worker count pill.
    expect(host.querySelector("h1")?.textContent).toBe("重构 auth 会话层");
    expect(host.querySelector("header")?.textContent).toContain("my-mac · acme-api");
    const countPill = host.querySelector<HTMLButtonElement>("[data-worker-count-pill]");
    expect(countPill).toBeTruthy();

    // Segmented Leader tabs when >1 Leader.
    const tabs = host.querySelectorAll<HTMLButtonElement>('[data-leader-tabs] [role="tab"]');
    expect(tabs.length).toBe(2);
    expect(tabs[0]?.getAttribute("aria-selected")).toBe("true");
    expect(tabs[0]?.textContent).toContain("方案和实现");
    expect(tabs[1]?.textContent).toContain("审每个 diff");

    // Keeper origin bubble, inline Worker card (with owner Leader at end of meta line), completed Workers fold, and 「在等 Worker」 line.
    expect(host.querySelector('[data-origin-prompt="keeper"]')?.textContent).toContain("acme-api Keeper");
    const inlineWorker = host.querySelector('[data-turn-workers] [data-worker-card="codex:w-login-1"]');
    expect(inlineWorker).toBeTruthy();
    const inlineMeta = inlineWorker?.querySelector("[data-worker-meta]");
    const inlineOwner = inlineMeta?.querySelector("[data-worker-owner-leader]");
    expect(inlineOwner?.textContent).toBe("方案和实现");
    expect((inlineMeta?.children.length ?? 0) >= 3).toBe(true);
    expect(inlineMeta?.lastElementChild).toBe(inlineOwner);

    const completedFold = host.querySelector('[data-completed-workers="inline"]');
    expect(completedFold).toBeTruthy();
    act(() => {
      completedFold?.querySelector<HTMLButtonElement>("button")?.click();
    });
    await flushMicrotasks();
    const foldedWorker = host.querySelector('[data-completed-workers="inline"] [data-worker-card="claude:w-done-1"]');
    expect(foldedWorker).toBeTruthy();
    const foldedMeta = foldedWorker?.querySelector("[data-worker-meta]");
    const foldedOwner = foldedMeta?.querySelector("[data-worker-owner-leader]");
    expect(foldedOwner?.textContent).toBe("方案和实现");
    expect(foldedMeta?.lastElementChild).toBe(foldedOwner);
    expect(host.querySelector("[data-waiting-for-workers]")?.textContent).toContain("在等 Worker");

    // Switch to second Leader tab updates transcript.
    act(() => {
      tabs[1]!.click();
    });
    await flushMicrotasks();
    expect(host.textContent).toContain("目前看着没问题");

    transport.dispose();
  });

  it("omits owner Leader name on inline Worker cards when the task has only one Leader", async () => {
    const snap = makeMultiLeaderTaskSnapshot({ byKeeper: true });
    snap.sessions = snap.sessions.filter((s) => s.id !== "codex:l-review");
    delete snap.details["codex:l-review"];
    snap.tasks[0]!.leaderSessionIds = ["claude:l-login"];
    const transport = new FakeTransport({ title: "task-single-leader", snapshot: () => snap });
    const model = buildPhoneHomeModel(transport.getSnapshot());
    const task = model.tasks.find((t) => t.id === "t-auth")!;

    renderScreen(
      transport,
      <TaskScreen
        task={task}
        canFinish
        onBack={() => {}}
        onOpenSession={() => {}}
        onOpenProject={() => {}}
      />,
    );
    await flushMicrotasks();

    expect(host.querySelector("[data-leader-tabs]")).toBeNull();
    const inlineWorker = host.querySelector('[data-turn-workers] [data-worker-card="codex:w-login-1"]');
    expect(inlineWorker).toBeTruthy();
    expect(inlineWorker?.querySelector("[data-worker-owner-leader]")).toBeNull();

    const completedFold = host.querySelector('[data-completed-workers="inline"]');
    act(() => {
      completedFold?.querySelector<HTMLButtonElement>("button")?.click();
    });
    await flushMicrotasks();
    const foldedWorker = host.querySelector('[data-completed-workers="inline"] [data-worker-card="claude:w-done-1"]');
    expect(foldedWorker).toBeTruthy();
    expect(foldedWorker?.querySelector("[data-worker-owner-leader]")).toBeNull();

    transport.dispose();
  });

  it("hides Worker count pill when task has zero Workers and gates ⋯ menu by capabilities", async () => {
    const snap = makeMultiLeaderTaskSnapshot({
      withWorkers: false,
      taskGroups: false,
      userLeaders: false,
      userWorkers: false,
    });
    const transport = new FakeTransport({ title: "task-no-workers-legacy", snapshot: () => snap });
    const model = buildPhoneHomeModel(transport.getSnapshot());
    const task = model.tasks.find((t) => t.id === "t-auth")!;

    renderScreen(
      transport,
      <TaskScreen
        task={task}
        canFinish={false}
        onBack={() => {}}
        onOpenSession={() => {}}
        onOpenProject={() => {}}
        onAddLeader={() => {}}
        onAddWorker={() => {}}
        onFinishTask={() => {}}
      />,
    );
    await flushMicrotasks();

    expect(host.querySelector("[data-worker-count-pill]")).toBeNull();
    expect(host.querySelector("[data-waiting-for-workers]")).toBeNull();

    // Open ⋯ menu: 新建 Leader / 新建 Worker / 完成任务 must be absent on legacy hub.
    const moreBtn = host.querySelector<HTMLButtonElement>('button[aria-label*="更多操作"]')!;
    act(() => {
      moreBtn.click();
    });
    await flushMicrotasks();
    const menuText = Array.from(document.body.querySelectorAll('[role="menuitem"]'))
      .map((el) => el.textContent?.trim())
      .join("|");
    expect(menuText).not.toContain("新建 Leader");
    expect(menuText).not.toContain("新建 Worker");
    expect(menuText).not.toContain("完成任务");
    expect(menuText).toContain("结束会话");

    transport.dispose();
  });

  it("opens Worker sheet list -> conversation with Leader origin bubble and sends via transport.send without takeOver", async () => {
    const snap = makeMultiLeaderTaskSnapshot();
    const transport = new FakeTransport({ title: "worker-sheet-flow", snapshot: () => snap });
    const sendSpy = vi.spyOn(transport, "send");
    const takeOverSpy = vi.spyOn(transport, "takeOver");
    const finishSpy = vi.fn();
    const model = buildPhoneHomeModel(transport.getSnapshot());
    const task = model.tasks.find((t) => t.id === "t-auth")!;

    renderScreen(
      transport,
      <TaskScreen
        task={task}
        containedSheets
        canFinish
        onBack={() => {}}
        onOpenSession={() => {}}
        onOpenProject={() => {}}
        onAddWorker={() => {}}
        onFinishSession={finishSpy}
      />,
    );
    await flushMicrotasks();

    // Open Worker sheet via top-bar count pill.
    act(() => {
      host.querySelector<HTMLButtonElement>("[data-worker-count-pill]")!.click();
    });
    await flushMicrotasks();
    expect(host.querySelector("[data-worker-sheet-contained]")).toBeTruthy();
    expect(host.querySelector('[data-worker-sheet-header="list"]')?.textContent).toContain("Worker");
    expect(host.querySelector('[data-completed-workers="sheet"]')?.textContent).toContain("已完成 1");
    const sheetMeta = host.querySelector('[data-worker-sheet-list] [data-worker-card="codex:w-login-1"] [data-worker-meta]');
    const sheetOwner = sheetMeta?.querySelector("[data-worker-owner-leader]");
    expect(sheetOwner?.textContent).toBe("方案和实现");
    expect(sheetMeta?.lastElementChild).toBe(sheetOwner);

    // Tap active Worker card -> switches to full-height Worker conversation.
    act(() => {
      host.querySelector<HTMLButtonElement>('[data-worker-sheet-list] [data-worker-card="codex:w-login-1"]')!.click();
    });
    await flushMicrotasks();
    expect(host.querySelector('[data-worker-sheet-header="conversation"]')?.textContent).toContain("写迁移脚本");
    expect(host.querySelector('[data-worker-sheet-header="conversation"]')?.textContent).toContain("Codex · my-mac");
    expect(host.querySelector('[data-worker-sheet-conversation="codex:w-login-1"] [data-origin-prompt="leader"]')?.textContent).toContain("方案和实现");

    // Composer placeholder is 「跟 Worker 说…」 and sends directly via transport.send (never takeOver).
    const textarea = host.querySelector<HTMLTextAreaElement>('[data-worker-sheet-conversation="codex:w-login-1"] textarea')!;
    expect(textarea).toBeTruthy();
    expect(textarea.placeholder).toBe("跟 Worker 说…");

    act(() => {
      const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
      setter.call(textarea, "先别删旧表");
      textarea.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await flushMicrotasks();
    const sendBtn = host.querySelector<HTMLButtonElement>('[data-worker-sheet-conversation="codex:w-login-1"] button[aria-label="发送消息"]')!;
    act(() => {
      sendBtn.click();
    });
    await flushMicrotasks();

    expect(sendSpy).toHaveBeenCalledTimes(1);
    expect(sendSpy.mock.calls[0]?.slice(0, 2)).toEqual(["codex:w-login-1", "先别删旧表"]);
    expect(takeOverSpy).not.toHaveBeenCalled();

    // Header Finish button triggers finish callback for the Worker.
    act(() => {
      host.querySelector<HTMLButtonElement>('button[aria-label="完成 Worker 写迁移脚本"]')!.click();
    });
    expect(finishSpy).toHaveBeenCalledWith("codex:w-login-1", "写迁移脚本");

    transport.dispose();
  });

  it("navigates PhoneH from Home into TaskScreen and restores it if Finish is undone within 5 s", async () => {
    vi.useFakeTimers();
    const snap = makeMultiLeaderTaskSnapshot({ withWorkers: false });
    const l1 = snap.sessions.find((s) => s.id === "claude:l-login")!;
    l1.pendingCards = 0;
    l1.draft = undefined;
    snap.details[l1.id] = { turns: [], queued: [], background: [], hasEarlier: false };
    const transport = new FakeTransport({ title: "phone-task-finish-undo", snapshot: () => snap });
    const finishSpy = vi.spyOn(transport, "finish");

    renderScreen(transport, <PhoneH initial={{ page: "fire-keeper" }} />);
    await flushMicrotasks();

    const row = host.querySelector<HTMLButtonElement>('[data-task-row="t-auth"] button')!;
    expect(row).toBeTruthy();
    act(() => {
      row.click();
    });
    await flushMicrotasks();
    expect(host.querySelector('[data-task-screen="t-auth"]')).toBeTruthy();

    // Finish from ⋯ menu -> pops back to Home with 5 s undo bar and no RPC yet.
    const moreBtn = host.querySelector<HTMLButtonElement>('[data-task-screen="t-auth"] button[aria-label*="更多操作"]')!;
    act(() => {
      moreBtn.click();
    });
    await flushMicrotasks();
    const finishItem = Array.from(document.body.querySelectorAll<HTMLElement>('[role="menuitem"]')).find((el) =>
      el.textContent?.includes("完成任务"),
    )!;
    act(() => {
      finishItem.click();
      vi.advanceTimersByTime(350);
    });
    await flushMicrotasks();

    expect(finishSpy).not.toHaveBeenCalled();
    expect(host.querySelector('[data-task-screen="t-auth"]')).toBeNull();
    const undoBtn = host.querySelector<HTMLButtonElement>("[data-finish-undo] button")!;
    expect(undoBtn).toBeTruthy();

    // Undo restores the open TaskScreen and never sends transport.finish.
    act(() => {
      undoBtn.click();
    });
    await flushMicrotasks();
    expect(host.querySelector('[data-task-screen="t-auth"]')).toBeTruthy();
    act(() => {
      vi.advanceTimersByTime(6000);
    });
    expect(finishSpy).not.toHaveBeenCalled();

    transport.dispose();
    vi.useRealTimers();
  });
});
