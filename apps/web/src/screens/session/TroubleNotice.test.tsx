// @vitest-environment jsdom
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { baseSnapshot, minutesAgo } from "@/dev/fixtures/base";
import {
  hiddenPaneUnverifiedSnapshot,
  troubleBatchInterruptedSnapshot,
  troubleInterruptedSnapshot,
  troubleLegacyHubSnapshot,
  troubleStalledSnapshot,
} from "@/dev/fixtures/trouble";
import { TransportProvider } from "@/model/hub";
import { LocalMachine } from "@/model/localMachine";
import type { HubSnapshot } from "@/model/types";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { ToastProvider } from "@/ui/Toast";
import { TooltipProvider } from "@/ui/Tooltip";

import { AskPanel } from "../main/layoutH/AskPanel";
import { LeaderRow, type AskControls } from "../main/layoutH/rows";
import { RootList } from "../main/layoutH/RootList";
import { useAsks } from "../main/layoutH/useAsks";
import { MachinePage } from "../main/MachinePage";
import { SessionPane } from "../main/layoutI/Panes";
import { RepoSidebar } from "../main/layoutI/Sidebar";
import { buildDesktopModel } from "../main/layoutI/taskModel";
import { WelcomePage } from "../main/layoutI/WelcomePage";
import { ProjectTasksTab } from "../project/ProjectTasksTab";
import { TerminalOverlay } from "../terminal/TerminalOverlay";
import { SessionStateLine } from "./SessionParts";
import { SessionView } from "./SessionView";
import { SessionTroubleNotice } from "./TroubleNotice";
import { SessionStateWords, WorkerPane } from "./WorkerPane";
import { WorkerDisclosure } from "./WorkerDisclosure";

function stubEnvironment() {
  vi.stubGlobal(
    "matchMedia",
    vi.fn((query: string) => ({
      matches: query.includes("pointer: fine"),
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
  if (!Element.prototype.scrollIntoView) Element.prototype.scrollIntoView = () => {};
  if (!Element.prototype.getAnimations) Element.prototype.getAnimations = () => [];
}

async function flushMicrotasks() {
  await act(async () => {
    await Promise.resolve();
    await Promise.resolve();
    await Promise.resolve();
    await Promise.resolve();
  });
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function findButton(root: ParentNode, label: string): HTMLButtonElement | undefined {
  return Array.from(root.querySelectorAll<HTMLButtonElement>("button")).find(
    (b) => b.textContent?.trim() === label,
  );
}

const EMPTY_ASKS: AskControls = {
  askOf: () => undefined,
  held: () => false,
  answered: () => false,
  expanded: null,
  toggle: () => {},
  collapse: () => {},
};

const makeTransport = (snapshot: () => HubSnapshot, failActions = false) =>
  new FakeTransport({ title: "test", snapshot, fake: { failActions } });

const batchTwoLeftSnapshot = (): HubSnapshot => {
  const snap = troubleBatchInterruptedSnapshot();
  snap.sessions = snap.sessions.map((s) =>
    s.id === "claude:k-acme" ? { ...s, ended: false, attention: "quiet", trouble: undefined } : s,
  );
  return snap;
};

const batchOneLeftSnapshot = (): HubSnapshot => {
  const snap = batchTwoLeftSnapshot();
  snap.boards = [];
  snap.details = {};
  snap.sessions = snap.sessions.map((s) =>
    s.id === "grok:s-research"
      ? s
      : { ...s, ended: false, attention: "quiet" as const, escalation: undefined, trouble: undefined, pendingCards: 0 },
  );
  return snap;
};

const step2WorkerSnapshot = (): HubSnapshot => {
  const snap = baseSnapshot();
  snap.sessions = snap.sessions.map((s) =>
    s.id === "claude:w-login-2"
      ? {
          ...s,
          attention: "waiting",
          working: true,
          trouble: { kind: "stalled", sinceMs: minutesAgo(32), step: 2, parentTold: false },
        }
      : s,
  );
  return snap;
};

const keeperStep1AutoNudgeSnapshot = (): HubSnapshot => {
  const snap = baseSnapshot();
  snap.sessions = snap.sessions.map((s) =>
    s.id === "claude:k-acme"
      ? {
          ...s,
          attention: "working",
          working: true,
          trouble: {
            kind: "stalled",
            sinceMs: minutesAgo(12),
            step: 1,
            parentTold: false,
            nudgedAtMs: minutesAgo(0),
          },
        }
      : s,
  );
  return snap;
};

function renderTroubleRootList(onOpenDecision?: (key?: string) => void) {
  return (
    <RootList
      asks={EMPTY_ASKS}
      onOpenFireKeeper={() => {}}
      onJumpAsk={() => {}}
      onOpenDecision={onOpenDecision}
      onOpenProject={() => {}}
      onOpenSession={() => {}}
      onOpenSolo={() => {}}
      onDispatch={() => {}}
      onManage={() => {}}
      onOpenPlugins={() => {}}
    />
  );
}

describe("TroubleNotice & trouble UI integration", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    stubEnvironment();
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  const mountWith = async (transport: FakeTransport, node: ReactNode) => {
    await act(async () => {
      root.render(
        <TransportProvider transport={transport}>
          <LocalMachine value={{ spaceId: "personal", identity: { hubId: "hub-1", machineId: "m-1" }, machineId: "m-1" }}>
            <LiveRegionProvider>
              <TooltipProvider>
                <ToastProvider>
                  <TerminalOverlay>{node}</TerminalOverlay>
                </ToastProvider>
              </TooltipProvider>
            </LiveRegionProvider>
          </LocalMachine>
        </TransportProvider>,
      );
    });
    await flushMicrotasks();
  };

  it("renders stalled copy on SessionView, ticks live each minute, prevents double-tap, and toasts errors", async () => {
    vi.useFakeTimers();
    const transport = makeTransport(troubleStalledSnapshot);
    const d = deferred<void>();
    const nudgeSpy = vi.spyOn(transport, "nudgeSession").mockImplementation(() => d.promise);

    await mountWith(transport, <SessionView sessionId="claude:l-login" />);

    expect(host.textContent).toContain("12 分钟没有进展");
    expect(findButton(host, "打断并继续")).toBeDefined();
    expect(findButton(host, "结束")).toBeDefined();
    expect(findButton(host, "看终端")).toBeDefined();

    // Advance one minute: Elapsed re-renders live without parent re-render.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(60_000);
    });
    expect(host.textContent).toContain("13 分钟没有进展");

    // Rapid double-click sends NudgeSession exactly once and disables buttons while in flight.
    const nudgeBtn = findButton(host, "打断并继续")!;
    await act(async () => {
      nudgeBtn.click();
      nudgeBtn.click();
    });
    expect(nudgeSpy).toHaveBeenCalledTimes(1);
    expect(nudgeSpy).toHaveBeenCalledWith("claude:l-login");
    expect(nudgeBtn.disabled).toBe(true);
    expect(findButton(host, "结束")?.disabled).toBe(true);

    // Rejection surfaces via existing error toast.
    await act(async () => {
      d.reject(new Error("停不下来"));
    });
    await flushMicrotasks();
    expect(document.body.textContent).toContain("停不下来");
    expect(nudgeBtn.disabled).toBe(false);
    transport.dispose();
  });

  it("shows auto-nudged note, opens ConfirmDialog for 结束, and offers 打开会话 for runtime without terminal", async () => {
    const transport = makeTransport(troubleStalledSnapshot);
    const keeper = transport.getSnapshot().sessions.find((s) => s.id === "claude:k-acme")!;
    const endSpy = vi.spyOn(transport, "endSession").mockResolvedValue();
    const onOpen = vi.fn();

    function AskHarness() {
      const asks = useAsks({ announce: false });
      const ask = asks.askOf(keeper);
      if (!ask) return null;
      return <AskPanel ask={ask} onOpen={onOpen} onClose={() => {}} />;
    }

    await mountWith(transport, <AskHarness />);
    expect(host.textContent).toContain("1 小时 5 分钟没有进展");
    expect(host.textContent).toContain("已自动打断并继续过一次");
    expect(findButton(host, "看终端")).toBeUndefined();
    const openBtn = findButton(host, "打开会话");
    expect(openBtn).toBeDefined();
    await act(async () => {
      openBtn?.click();
    });
    expect(onOpen).toHaveBeenCalledTimes(1);

    await act(async () => {
      findButton(host, "结束")?.click();
    });
    expect(document.body.textContent).toContain(`结束「${keeper.project} Keeper」？`);
    const confirmBtns = Array.from(document.body.querySelectorAll<HTMLButtonElement>('[role="alertdialog"] button'));
    const confirmEnd = confirmBtns.find((b) => b.textContent?.trim() === "结束");
    expect(confirmEnd).toBeDefined();
    await act(async () => {
      confirmEnd?.click();
    });
    await flushMicrotasks();
    expect(endSpy).toHaveBeenCalledTimes(1);
    expect(endSpy).toHaveBeenCalledWith("claude:k-acme");
    transport.dispose();
  });

  it("shows quiet amber parent_told notes in rows, sidebar, worker disclosure, and session headers while staying working", async () => {
    const transport = makeTransport(troubleStalledSnapshot);
    const snap = transport.getSnapshot();
    const leader = snap.sessions.find((s) => s.id === "agy:l-checkout")!;
    const worker = snap.sessions.find((s) => s.id === "claude:w-login-2")!;
    const loginLeader = snap.sessions.find((s) => s.id === "claude:l-login")!;

    await mountWith(
      transport,
      <div>
        <LeaderRow leader={leader} asks={EMPTY_ASKS} onOpen={() => {}} />
        <SessionStateLine session={leader} />
        <SessionStateWords session={leader} />
        <WorkerDisclosure workers={[worker]} onOpenWorker={() => {}} open />
        <WorkerPane worker={worker} />
        <RepoSidebar view={{ kind: "fire-keeper" }} expanded={{ "web-shop": true }} onView={() => {}} />
      </div>,
    );

    expect(host.textContent).toContain("12 分钟没有进展 · 已告诉 Keeper");
    expect(host.textContent).toContain("14 分钟没有进展 · 已告诉 Leader");
    expect(host.querySelector('[data-mark="asks"][data-tree-session="agy:l-checkout"]')).toBeNull();
    // Leader's checkbox/askPanel shouldn't show trouble notice when parentTold is true.
    expect(host.querySelector(`[data-trouble-notice="${leader.id}"]`)).toBeNull();
    expect(loginLeader.id).toBe("claude:l-login");
    transport.dispose();
  });

  it("handles interrupted non-worker and interrupted Leader task actions (恢复会话 / 知道了 / 标为完成 / 放弃) without duplicate resume button", async () => {
    const transport = makeTransport(troubleInterruptedSnapshot);
    const snap = transport.getSnapshot();
    const solo = snap.sessions.find((s) => s.id === "grok:s-research")!;
    const leader = snap.sessions.find((s) => s.id === "claude:l-login")!;
    const project = snap.projects.find((p) => p.id === "acme-api")!;
    const resolveSpy = vi.spyOn(transport, "resolveTrouble").mockResolvedValue();

    // Standalone interrupted solo: 恢复会话 + 知道了, NO duplicate EndedBar 恢复
    await mountWith(transport, <SessionPane session={solo} onWorker={() => {}} onOpen={() => {}} />);
    expect(host.textContent).toContain("已中断 · 5 分钟前");
    expect(findButton(host, "知道了")).toBeDefined();
    expect(Array.from(host.querySelectorAll("button")).filter((b) => b.textContent?.includes("恢复"))).toHaveLength(1);
    await act(async () => {
      findButton(host, "知道了")?.click();
    });
    await flushMicrotasks();
    expect(resolveSpy).toHaveBeenCalledWith("grok:s-research");

    // Leader with INTERRUPTED task on SessionView: 恢复会话 + 标为完成 + 放弃 (with ConfirmDialog 「放弃这个任务？」)
    resolveSpy.mockClear();
    await mountWith(transport, <SessionView sessionId={leader.id} />);
    expect(host.textContent).toContain("已中断 · 8 分钟前");
    expect(findButton(host, "标为完成")).toBeDefined();
    expect(findButton(host, "放弃")).toBeDefined();
    expect(Array.from(host.querySelectorAll("button")).filter((b) => b.textContent?.includes("恢复"))).toHaveLength(1);

    await act(async () => {
      findButton(host, "标为完成")?.click();
    });
    await flushMicrotasks();
    expect(resolveSpy).toHaveBeenCalledWith("claude:l-login", "done");

    resolveSpy.mockClear();
    await act(async () => {
      findButton(host, "放弃")?.click();
    });
    expect(document.body.textContent).toContain("放弃这个任务？");
    const abandonConfirm = Array.from(document.body.querySelectorAll<HTMLButtonElement>('[role="alertdialog"] button')).find(
      (b) => b.textContent?.trim() === "放弃",
    );
    await act(async () => {
      abandonConfirm?.click();
    });
    await flushMicrotasks();
    expect(resolveSpy).toHaveBeenCalledWith("claude:l-login", "failed");

    // Interrupted task appears active with 「中断」 warning label and NOT in 「已完成」.
    await mountWith(transport, <ProjectTasksTab project={project} onOpenSession={() => {}} />);
    expect(host.textContent).toContain("中断");
    transport.dispose();
  });

  it("renders batch_size > 1 as one ordinary row with a single light 处理 button opening DecisionSheet at first member", async () => {
    const transport = makeTransport(troubleBatchInterruptedSnapshot);
    const openedRoot: Array<string | undefined> = [];

    await mountWith(
      transport,
      <div data-host-root="">
        {renderTroubleRootList((key) => openedRoot.push(key))}
      </div>,
    );

    const box = host.querySelector("[data-host-root]")!;
    const batchRow = box.querySelector('[data-batch-interrupted="batch:batch-herdr-restart"]');
    expect(batchRow).not.toBeNull();
    expect(batchRow?.textContent).toContain("herdr 重启，3 个会话已中断");
    // Subtitle names all members, no boxed 全部恢复 or per-row 恢复 buttons.
    expect(batchRow?.textContent).toContain("acme-api Keeper");
    expect(batchRow?.textContent).not.toContain("全部恢复");
    expect(batchRow?.querySelector(".bg-ink")).toBeNull();
    // Individual member rows are collapsed into the single batch row.
    expect(box.querySelector('[data-need-you="claude:k-acme"]')).toBeNull();
    expect(box.querySelector('[data-need-you="grok:l-ci"]')).toBeNull();
    expect(box.querySelector('[data-need-you="grok:s-research"]')).toBeNull();

    // Exactly one light action button (处理) beside the row button.
    const actionButtons = Array.from(batchRow!.querySelectorAll<HTMLButtonElement>("button")).filter(
      (b) => b.textContent?.trim() === "处理",
    );
    expect(actionButtons).toHaveLength(1);
    await act(async () => {
      actionButtons[0]!.click();
    });
    expect(openedRoot).toEqual(["claude:k-acme:error"]);
    transport.dispose();

    // Two remaining (even with stale batchSize: 3) -> counts actually listed 2 sessions.
    const twoLeftTransport = makeTransport(batchTwoLeftSnapshot);
    await mountWith(twoLeftTransport, renderTroubleRootList());
    expect(host.textContent).toContain("herdr 重启，2 个会话已中断");
    twoLeftTransport.dispose();

    // One remaining (even with stale batchSize: 3) -> degrades out of batch into a single row opening DecisionSheet.
    const oneLeftTransport = makeTransport(batchOneLeftSnapshot);
    const openedSingle: Array<string | undefined> = [];
    await mountWith(oneLeftTransport, renderTroubleRootList((key) => openedSingle.push(key)));
    expect(host.textContent).not.toContain("herdr 重启，");
    expect(host.querySelector("[data-batch-interrupted]")).toBeNull();
    const singleRow = host.querySelector('[data-need-you="grok:s-research"]');
    expect(singleRow).not.toBeNull();
    const singleTrigger = singleRow!.querySelector<HTMLButtonElement>("button");
    expect(singleTrigger).not.toBeNull();
    await act(async () => {
      singleTrigger?.click();
    });
    expect(openedSingle).toEqual(["grok:s-research:error"]);
    oneLeftTransport.dispose();
  });

  it("hides pane_unverified sessions everywhere except the quiet machine-page disclosure (no buttons)", async () => {
    const transport = makeTransport(hiddenPaneUnverifiedSnapshot);

    await mountWith(
      transport,
      <div>
        <div data-hidden-root="">
          <RootList
            asks={EMPTY_ASKS}
            onOpenFireKeeper={() => {}}
            onJumpAsk={() => {}}
            onOpenProject={() => {}}
            onOpenSession={() => {}}
            onOpenSolo={() => {}}
            onDispatch={() => {}}
            onManage={() => {}}
            onOpenPlugins={() => {}}
          />
        </div>
        <div data-hidden-sidebar="">
          <RepoSidebar view={{ kind: "local" }} onView={() => {}} />
        </div>
        <div data-hidden-welcome="">
          <WelcomePage
            onStarted={() => {}}
            onOpenProjectKeeper={() => {}}
            onOpenTask={() => {}}
            onSelectNeed={() => {}}
          />
        </div>
        <div data-hidden-machine="">
          <MachinePage name="my-mac" short={false} onBack={() => {}} />
        </div>
      </div>,
    );

    // Excluded from home, needs, welcome page, and sidebar.
    for (const sel of ["[data-hidden-root]", "[data-hidden-sidebar]", "[data-hidden-welcome]"]) {
      const area = host.querySelector(sel)!;
      expect(area.textContent).not.toContain("整理迁移脚本");
      expect(area.textContent).not.toContain("核对环境变量清单");
      expect(area.querySelector('[data-need-you="m-1/native/codex:unverified-1"]')).toBeNull();
    }

    // MachinePage shows the quiet disclosure line only.
    for (const sel of ["[data-hidden-machine]"]) {
      const area = host.querySelector(sel)!;
      expect(area.querySelector('[data-local-run-card="m-1/native/codex:unverified-1"]')).toBeNull();
      expect(area.querySelector('[data-local-run-card="m-1/native/codex:unverified-2"]')).toBeNull();
      const hiddenBox = area.querySelector<HTMLElement>('[data-hidden-sessions="2"]');
      expect(hiddenBox).not.toBeNull();
      const trigger = hiddenBox!.querySelector<HTMLButtonElement>("button");
      expect(trigger?.textContent).toContain("2 个会话认不出窗格，已隐藏");
      // Only the disclosure summary trigger button exists — no action buttons inside the expanded body.
      expect(hiddenBox!.querySelectorAll("button")).toHaveLength(1);

      await act(async () => {
        trigger!.click();
      });
      expect(hiddenBox!.textContent).toContain("整理迁移脚本");
      expect(hiddenBox!.textContent).toContain("核对环境变量清单");
      expect(hiddenBox!.textContent).toContain("在电脑上的 herdr 里打开它们");
      expect(hiddenBox!.querySelectorAll("button")).toHaveLength(1);
    }

    transport.dispose();
  });

  it("hides NudgeSession, ResolveTrouble, and trouble notices when hub did not announce trouble", async () => {
    const transport = makeTransport(troubleLegacyHubSnapshot);
    const legacySnap = transport.getSnapshot();
    const legacyLeader = legacySnap.sessions.find((s) => s.id === "claude:l-login")!;
    const legacyTold = legacySnap.sessions.find((s) => s.id === "agy:l-checkout")!;

    await mountWith(
      transport,
      <div>
        <RootList
          asks={EMPTY_ASKS}
          onOpenFireKeeper={() => {}}
          onJumpAsk={() => {}}
          onOpenProject={() => {}}
          onOpenSession={() => {}}
          onOpenSolo={() => {}}
          onDispatch={() => {}}
          onManage={() => {}}
          onOpenPlugins={() => {}}
        />
        <SessionTroubleNotice session={legacyLeader} />
        <SessionStateLine session={legacyTold} />
      </div>,
    );

    expect(host.textContent).not.toContain("打断并继续");
    expect(host.textContent).not.toContain("没有进展");
    expect(host.textContent).not.toContain("已告诉 Keeper");
    expect(host.textContent).not.toContain("已自动打断并继续过一次");
    const legacyBase = baseSnapshot();
    expect(legacyBase.hub.caps.trouble).toBe(true);
    transport.dispose();
  });

  it("shows stalled Worker at step 2 with parentTold=false in ask list and WorkerPane with 打断并继续, while parentTold=true has no ask", async () => {
    const toldTransport = makeTransport(troubleStalledSnapshot);
    expect(buildDesktopModel(toldTransport.getSnapshot()).needs.some((n) => n.sessionId === "claude:w-login-2")).toBe(false);
    toldTransport.dispose();

    const transport = makeTransport(step2WorkerSnapshot);
    const worker = transport.getSnapshot().sessions.find((s) => s.id === "claude:w-login-2")!;
    expect(buildDesktopModel(transport.getSnapshot()).needs.some((n) => n.sessionId === "claude:w-login-2")).toBe(true);
    const nudgeSpy = vi.spyOn(transport, "nudgeSession").mockResolvedValue();

    function WorkerAskHarness() {
      const asks = useAsks({ announce: false });
      const ask = asks.askOf(worker);
      return (
        <div>
          {ask ? <AskPanel ask={ask} onOpen={() => {}} onClose={() => {}} /> : null}
          <WorkerPane worker={worker} />
        </div>
      );
    }

    await mountWith(transport, <WorkerAskHarness />);
    expect(host.textContent).toContain("32 分钟没有进展");
    const nudgeBtns = Array.from(host.querySelectorAll<HTMLButtonElement>("button")).filter(
      (b) => b.textContent?.trim() === "打断并继续",
    );
    expect(nudgeBtns).toHaveLength(2);

    await act(async () => {
      nudgeBtns[0]?.click();
    });
    await flushMicrotasks();
    expect(nudgeSpy).toHaveBeenCalledTimes(1);
    expect(nudgeSpy).toHaveBeenCalledWith("claude:w-login-2");
    transport.dispose();
  });

  it("does not surface Keeper step 1 auto-nudge (parentTold=false, attention=working) as an ask or trouble notice", async () => {
    const transport = makeTransport(keeperStep1AutoNudgeSnapshot);
    const keeper = transport.getSnapshot().sessions.find((s) => s.id === "claude:k-acme")!;

    await mountWith(
      transport,
      <div>
        <RootList
          asks={EMPTY_ASKS}
          onOpenFireKeeper={() => {}}
          onJumpAsk={() => {}}
          onOpenProject={() => {}}
          onOpenSession={() => {}}
          onOpenSolo={() => {}}
          onDispatch={() => {}}
          onManage={() => {}}
          onOpenPlugins={() => {}}
        />
        <SessionTroubleNotice session={keeper} />
      </div>,
    );

    expect(host.querySelector('[data-need-you="claude:k-acme"]')).toBeNull();
    expect(host.querySelector('[data-trouble-notice="claude:k-acme"]')).toBeNull();
    expect(findButton(host, "打断并继续")).toBeUndefined();
    transport.dispose();
  });
});
