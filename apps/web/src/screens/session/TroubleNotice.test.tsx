// @vitest-environment jsdom
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { baseSnapshot, minutesAgo } from "@/dev/fixtures/base";
import {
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
import { NeedYouList } from "../main/NeedYouList";
import { SessionPane } from "../main/layoutI/Panes";
import { RepoSidebar } from "../main/layoutI/Sidebar";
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
  snap.sessions = snap.sessions.map((s) =>
    s.id === "grok:l-ci" ? { ...s, ended: false, attention: "quiet", trouble: undefined } : s,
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
    expect(host.textContent).toContain("工作中中断了 · 5 分钟前");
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
    expect(host.textContent).toContain("工作中中断了 · 8 分钟前");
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

  it("renders batch_size > 1 as one grouped notice with 全部恢复 and per-row 恢复, guarding against double taps", async () => {
    const transport = makeTransport(troubleBatchInterruptedSnapshot);
    const d1 = deferred<void>();
    const d2 = deferred<void>();
    const d3 = deferred<void>();
    const queue = [d1.promise, d2.promise, d3.promise];
    const resumeSpy = vi.spyOn(transport, "resumeSession").mockImplementation(() => queue.shift() ?? Promise.resolve());

    await mountWith(
      transport,
      <div>
        <NeedYouList onSelect={() => {}} />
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
      </div>,
    );

    expect(host.textContent).toContain("3 个会话中断了，可能是 herdr 重启");
    // Individual rows are replaced by the single grouped batch notice.
    expect(host.querySelector('[data-need-you="claude:k-acme"]')).toBeNull();
    expect(host.querySelector('[data-need-you="grok:l-ci"]')).toBeNull();
    expect(host.querySelector('[data-need-you="grok:s-research"]')).toBeNull();
    expect(host.querySelectorAll('[data-batch-item="claude:k-acme"]').length).toBeGreaterThanOrEqual(1);

    const bulkBtn = findButton(host, "全部恢复")!;
    expect(bulkBtn).toBeDefined();
    await act(async () => {
      bulkBtn.click();
      bulkBtn.click();
    });
    expect(resumeSpy).toHaveBeenCalledTimes(3);
    expect(bulkBtn.disabled).toBe(true);

    await act(async () => {
      d1.resolve();
      d2.reject(new Error("herdr 没在运行"));
      d3.resolve();
    });
    await flushMicrotasks();
    expect(document.body.textContent).toContain("herdr 没在运行");
    transport.dispose();

    // Two remaining (even with stale batchSize: 3) -> counts actually listed 2 sessions.
    const twoLeftTransport = makeTransport(batchTwoLeftSnapshot);
    await mountWith(twoLeftTransport, <NeedYouList onSelect={() => {}} />);
    expect(host.textContent).toContain("2 个会话中断了，可能是 herdr 重启");
    twoLeftTransport.dispose();

    // One remaining (even with stale batchSize: 3) -> normal interrupted ask instead of a group.
    const oneLeftTransport = makeTransport(batchOneLeftSnapshot);
    await mountWith(oneLeftTransport, <NeedYouList onSelect={() => {}} />);
    expect(host.textContent).not.toContain("个会话中断了，可能是 herdr 重启");
    expect(host.querySelector('[data-batch-interrupted]')).toBeNull();
    expect(host.querySelector('[data-need-you="grok:s-research"]')).not.toBeNull();
    expect(host.textContent).toContain("工作中中断了 · 3 分钟前");
    oneLeftTransport.dispose();
  });

  it("hides NudgeSession, ResolveTrouble, and trouble notices when hub did not announce trouble", async () => {
    const transport = makeTransport(troubleLegacyHubSnapshot);
    const legacySnap = transport.getSnapshot();
    const legacyLeader = legacySnap.sessions.find((s) => s.id === "claude:l-login")!;
    const legacyTold = legacySnap.sessions.find((s) => s.id === "agy:l-checkout")!;

    await mountWith(
      transport,
      <div>
        <NeedYouList onSelect={() => {}} />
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
    await mountWith(toldTransport, <NeedYouList onSelect={() => {}} />);
    expect(host.querySelector('[data-need-you="claude:w-login-2"]')).toBeNull();
    toldTransport.dispose();

    const transport = makeTransport(step2WorkerSnapshot);
    const worker = transport.getSnapshot().sessions.find((s) => s.id === "claude:w-login-2")!;
    const nudgeSpy = vi.spyOn(transport, "nudgeSession").mockResolvedValue();

    function WorkerAskHarness() {
      const asks = useAsks({ announce: false });
      const ask = asks.askOf(worker);
      return (
        <div>
          <NeedYouList onSelect={() => {}} />
          {ask ? <AskPanel ask={ask} onOpen={() => {}} onClose={() => {}} /> : null}
          <WorkerPane worker={worker} />
        </div>
      );
    }

    await mountWith(transport, <WorkerAskHarness />);
    expect(host.querySelector('[data-need-you="claude:w-login-2"]')).not.toBeNull();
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
        <NeedYouList onSelect={() => {}} />
        <SessionTroubleNotice session={keeper} />
      </div>,
    );

    expect(host.querySelector('[data-need-you="claude:k-acme"]')).toBeNull();
    expect(host.querySelector('[data-trouble-notice="claude:k-acme"]')).toBeNull();
    expect(findButton(host, "打断并继续")).toBeUndefined();
    transport.dispose();
  });
});
