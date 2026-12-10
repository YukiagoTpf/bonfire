// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import {
  HEADLESS_REPLACEMENT_KEEPER_ID,
  headlessMoveCompletedSnapshot,
  headlessMoveFailedSnapshot,
  headlessMoveOfferSnapshot,
  headlessMovePhaseSnapshot,
} from "@/dev/fixtures/headlessMove";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import {
  headlessMoveFailureReason,
  headlessMoveFailureText,
  headlessMoveStepInfo,
  isSessionAtWork,
} from "@/model/headlessMove";
import { TransportProvider } from "@/model/hub";
import type { HubSnapshot } from "@/model/types";
import { IconButton } from "@/ui/IconButton";
import { MoreIcon } from "@/ui/icons";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { Menu } from "@/ui/Menu";
import { PaneVisible } from "@/ui/paneVisible";
import { TooltipProvider } from "@/ui/Tooltip";

import { HeadlessMoveNotice, MovedFromLine } from "./HeadlessMoveNotice";
import { useSessionMenuActions } from "./SessionActions";
import { SessionView } from "./SessionView";

function makeTransport(snapshot: () => HubSnapshot) {
  return new FakeTransport({ title: "headless-move-test", snapshot });
}

function MenuHarness({ transport, sessionId }: { transport: FakeTransport; sessionId: string }) {
  const snap = transport.getSnapshot();
  const session = snap.sessions.find((s) => s.id === sessionId)!;
  const menu = useSessionMenuActions(snap.hub, session, () => {});
  return (
    <>
      <Menu trigger={<IconButton icon={MoreIcon} size="sm" variant="ghost" label="触发菜单" noTooltip />}>
        {menu.items}
      </Menu>
      {menu.sheet}
    </>
  );
}

function deferred<T = void>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

describe("headlessMove helpers", () => {
  it("maps every documented failure reason and old_running clause", () => {
    const cases: Array<[string | undefined, string]> = [
      ["old_busy", "这一轮 5 分钟还没结束"],
      ["target_unavailable", "无头环境接不了"],
      ["handoff_failed", "它没写好交接"],
      ["end_failed", "没能结束终端里的会话"],
      ["end_unconfirmed", "没能结束终端里的会话"],
      ["start_failed", "无头会话没起来"],
      ["hub_restarted", "Firelink 重启了"],
      ["old_changed", "会话自己结束了"],
      ["something_unexpected", "出错了"],
      [undefined, "出错了"],
    ];
    for (const [code, expected] of cases) {
      expect(headlessMoveFailureReason(code)).toBe(expected);
    }
    expect(headlessMoveFailureText({ phase: "failed", problem: "start_failed", oldRunning: true })).toBe(
      "没切成：无头会话没起来。旧会话照旧在跑",
    );
    expect(headlessMoveFailureText({ phase: "failed", problem: "end_unconfirmed", oldRunning: false })).toBe(
      "没切成：没能结束终端里的会话。旧会话已结束，可以恢复",
    );
  });

  it("computes 3 steps for RESUME and 4 steps for HANDOFF", () => {
    expect(headlessMoveStepInfo({ phase: "waiting", method: "resume" })).toEqual({ current: 1, total: 3 });
    expect(headlessMoveStepInfo({ phase: "ending", method: "resume" })).toEqual({ current: 2, total: 3 });
    expect(headlessMoveStepInfo({ phase: "starting", method: "resume" })).toEqual({ current: 3, total: 3 });
    expect(headlessMoveStepInfo({ phase: "waiting", method: "handoff" })).toEqual({ current: 1, total: 4 });
    expect(headlessMoveStepInfo({ phase: "handoff", method: "handoff" })).toEqual({ current: 2, total: 4 });
    expect(headlessMoveStepInfo({ phase: "ending", method: "handoff" })).toEqual({ current: 3, total: 4 });
    expect(headlessMoveStepInfo({ phase: "starting", method: "handoff" })).toEqual({ current: 4, total: 4 });
    expect(headlessMoveStepInfo({ phase: "succeeded" })).toBeUndefined();
  });

  it("distinguishes idle vs busy sessions", () => {
    const snap = headlessMoveOfferSnapshot();
    const keeper = snap.sessions.find((s) => s.id === "claude:k-acme")!;
    const leader = snap.sessions.find((s) => s.id === "claude:l-login")!;
    expect(isSessionAtWork(keeper, snap.details[keeper.id])).toBe(false);
    expect(isSessionAtWork(leader, snap.details[leader.id])).toBe(true);
    expect(isSessionAtWork({ ...keeper, hostBusy: true })).toBe(true);
  });
});

describe("HeadlessMoveNotice, confirm sheet, menu item, and transition jump", () => {
  let host: HTMLDivElement;
  let root: Root;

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
    if (!HTMLElement.prototype.scrollIntoView) {
      HTMLElement.prototype.scrollIntoView = () => {};
    }
    if (!Element.prototype.getAnimations) {
      Element.prototype.getAnimations = () => [];
    }
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  async function renderNode(transport: FakeTransport, node: React.ReactNode, visible = true) {
    await act(async () => {
      root.render(
        <TooltipProvider>
          <TransportProvider transport={transport}>
            <LiveRegionProvider>
              <PaneVisible value={visible}>{node}</PaneVisible>
            </LiveRegionProvider>
          </TransportProvider>
        </TooltipProvider>,
      );
    });
  }

  it("shows quiet offer notice for Keeper and Leader only, and hides it for solo / non-owner / missing cap", async () => {
    const transport = makeTransport(headlessMoveOfferSnapshot);
    const snap = transport.getSnapshot();
    const keeper = snap.sessions.find((s) => s.id === "claude:k-acme")!;
    const leader = snap.sessions.find((s) => s.id === "claude:l-login")!;
    const solo = snap.sessions.find((s) => s.id === "claude:s-slog")!;

    await renderNode(transport, <HeadlessMoveNotice session={keeper} />);
    expect(host.textContent).toContain("这个会话在终端里跑，切到无头更稳");
    expect(host.textContent).toContain("切到无头");
    expect(host.querySelector('[aria-label*="关闭"]')).toBeNull();

    await renderNode(transport, <HeadlessMoveNotice session={leader} />);
    expect(host.textContent).toContain("这个会话在终端里跑，切到无头更稳");

    // Solo session has no offer notice under header (only header menu item).
    await renderNode(transport, <HeadlessMoveNotice session={solo} />);
    expect(host.querySelector("[data-headless-move]")).toBeNull();

    // Non-owner sees nothing actionable.
    const limitedTransport = makeTransport(() => {
      const s = headlessMoveOfferSnapshot();
      s.hub.role = "limited";
      return s;
    });
    await renderNode(limitedTransport, <HeadlessMoveNotice session={keeper} />);
    expect(host.querySelector("[data-headless-move]")).toBeNull();

    // Missing capability hides offer notice.
    const legacyTransport = makeTransport(() => {
      const s = headlessMoveOfferSnapshot();
      s.hub.caps.headlessMove = false;
      return s;
    });
    await renderNode(legacyTransport, <HeadlessMoveNotice session={keeper} />);
    expect(host.querySelector("[data-headless-move]")).toBeNull();
  });

  it("renders notice copy and actions per phase (WAITING, HANDOFF, ENDING, STARTING, UNKNOWN, FAILED, SUCCEEDED)", async () => {
    // WAITING with interrupt=false shows 中断后切换 + 取消.
    const waitingT = makeTransport(() => headlessMovePhaseSnapshot("waiting"));
    const waitingS = waitingT.getSnapshot().sessions.find((s) => s.id === "claude:l-login")!;
    await renderNode(waitingT, <HeadlessMoveNotice session={waitingS} />);
    expect(host.textContent).toContain("切到无头 · 等这一轮结束…");
    expect(host.textContent).toContain("1/3");
    expect(host.textContent).toContain("中断后切换");
    expect(host.textContent).toContain("取消");

    // WAITING with interrupt=true omits 中断后切换, keeps 取消.
    const waitingInterruptT = makeTransport(() => headlessMovePhaseSnapshot("waiting", { interrupt: true }));
    const waitingInterruptS = waitingInterruptT.getSnapshot().sessions.find((s) => s.id === "claude:l-login")!;
    await renderNode(waitingInterruptT, <HeadlessMoveNotice session={waitingInterruptS} />);
    expect(host.textContent).toContain("切到无头 · 等这一轮结束…");
    expect(host.textContent).not.toContain("中断后切换");
    expect(host.textContent).toContain("取消");

    // HANDOFF (4 steps).
    const handoffT = makeTransport(() => headlessMovePhaseSnapshot("handoff"));
    const handoffS = handoffT.getSnapshot().sessions.find((s) => s.id === "agy:l-checkout")!;
    await renderNode(handoffT, <HeadlessMoveNotice session={handoffS} />);
    expect(host.textContent).toContain("切到无头 · 写交接…");
    expect(host.textContent).toContain("2/4");

    // ENDING.
    const endingT = makeTransport(() => headlessMovePhaseSnapshot("ending"));
    const endingS = endingT.getSnapshot().sessions.find((s) => s.id === "claude:k-acme")!;
    await renderNode(endingT, <HeadlessMoveNotice session={endingS} />);
    expect(host.textContent).toContain("切到无头 · 结束旧的…");
    expect(host.textContent).toContain("2/3");

    // STARTING.
    const startingT = makeTransport(() => headlessMovePhaseSnapshot("starting"));
    const startingS = startingT.getSnapshot().sessions.find((s) => s.id === "claude:k-acme")!;
    await renderNode(startingT, <HeadlessMoveNotice session={startingS} />);
    expect(host.textContent).toContain("切到无头 · 启动新的…");
    expect(host.textContent).toContain("3/3");

    // UNKNOWN.
    const unknownT = makeTransport(() => headlessMovePhaseSnapshot("unknown"));
    const unknownS = unknownT.getSnapshot().sessions.find((s) => s.id === "claude:k-acme")!;
    await renderNode(unknownT, <HeadlessMoveNotice session={unknownS} />);
    expect(host.textContent).toContain("切到无头 · 结果不明，在等电脑报上来");

    // FAILED with oldRunning=true and targetEnvId -> shows detail + 再试.
    const failedRunningT = makeTransport(() => headlessMoveFailedSnapshot(true));
    const failedRunningS = failedRunningT.getSnapshot().sessions.find((s) => s.id === "claude:k-acme")!;
    await renderNode(failedRunningT, <HeadlessMoveNotice session={failedRunningS} />);
    expect(host.textContent).toContain("没切成：无头环境接不了。旧会话照旧在跑");
    expect(host.textContent).toContain("runtime policy denies /home/me/acme-api");
    expect(host.textContent).toContain("再试");

    // FAILED with oldRunning=false and no targetEnvId -> shows 「旧会话已结束，可以恢复」 and no 再试.
    const failedEndedT = makeTransport(() => headlessMoveFailedSnapshot(false));
    const failedEndedS = failedEndedT.getSnapshot().sessions.find((s) => s.id === "claude:l-login")!;
    await renderNode(failedEndedT, <HeadlessMoveNotice session={failedEndedS} />);
    expect(host.textContent).toContain("没切成：没能结束终端里的会话。旧会话已结束，可以恢复");
    expect(host.textContent).toContain("pane did not exit within 30s");
    expect(host.textContent).not.toContain("再试");

    // SUCCEEDED old session shows 「已切到无头」 even for non-owners / without capability, and opens replacement on click.
    const onOpen = vi.fn();
    const completedNonOwnerT = makeTransport(() => {
      const s = headlessMoveCompletedSnapshot();
      s.hub.role = "readonly";
      s.hub.caps.headlessMove = false;
      return s;
    });
    const oldKeeper = completedNonOwnerT.getSnapshot().sessions.find((s) => s.id === "claude:k-acme")!;
    await renderNode(completedNonOwnerT, <HeadlessMoveNotice session={oldKeeper} onOpenSession={onOpen} />);
    expect(host.textContent).toContain("已切到无头");
    const linkBtn = host.querySelector<HTMLButtonElement>('[data-headless-move="succeeded"] button')!;
    await act(async () => {
      linkBtn.click();
    });
    expect(onOpen).toHaveBeenCalledWith(HEADLESS_REPLACEMENT_KEEPER_ID);

    // MovedFromLine on the new headless session opens the old session.
    const onOpenOld = vi.fn();
    const newKeeper = completedNonOwnerT.getSnapshot().sessions.find((s) => s.id === HEADLESS_REPLACEMENT_KEEPER_ID)!;
    await renderNode(completedNonOwnerT, <MovedFromLine session={newKeeper} onOpenSession={onOpenOld} />);
    expect(host.textContent).toContain("从终端切过来");
    await act(async () => {
      host.querySelector<HTMLButtonElement>("[data-moved-from] button")!.click();
    });
    expect(onOpenOld).toHaveBeenCalledWith("claude:k-acme");
  });

  async function readMenuItems(transport: FakeTransport, sessionId: string): Promise<string[]> {
    await renderNode(transport, <MenuHarness transport={transport} sessionId={sessionId} />);
    await act(async () => {
      host.querySelector<HTMLButtonElement>('button[aria-label="触发菜单"]')!.click();
      await Promise.resolve();
    });
    return [...document.querySelectorAll('[role="menuitem"]')].map((el) => el.textContent ?? "");
  }

  it("shows header menu item 「切到无头」 only with capability + offer + owner", async () => {
    // Owner + capability + offer on a Solo session -> menu item shown.
    const offerT = makeTransport(headlessMoveOfferSnapshot);
    expect(await readMenuItems(offerT, "claude:s-slog")).toContain("切到无头");

    // No offer -> hidden.
    const noOfferT = makeTransport(() => SCENARIOS.default.snapshot());
    expect(await readMenuItems(noOfferT, "claude:s-slog")).not.toContain("切到无头");

    // Non-owner -> hidden.
    const limitedT = makeTransport(() => {
      const s = headlessMoveOfferSnapshot();
      s.hub.role = "limited";
      return s;
    });
    expect(await readMenuItems(limitedT, "claude:s-slog")).not.toContain("切到无头");

    // Missing capability -> hidden.
    const noCapT = makeTransport(() => {
      const s = headlessMoveOfferSnapshot();
      s.hub.caps.headlessMove = false;
      return s;
    });
    expect(await readMenuItems(noCapT, "claude:s-slog")).not.toContain("切到无头");
  });

  async function openConfirm(transport: FakeTransport, sessionId: string) {
    const session = transport.getSnapshot().sessions.find((s) => s.id === sessionId)!;
    await renderNode(transport, <HeadlessMoveNotice session={session} />);
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-headless-move="offer"] button')!.click();
    });
    const dialog = document.querySelector('[role="dialog"][data-open]');
    expect(dialog).not.toBeNull();
    return dialog!;
  }

  it("shows RESUME copy and confirm buttons for an idle Keeper", async () => {
    const transport = makeTransport(headlessMoveOfferSnapshot);
    const dialog = await openConfirm(transport, "claude:k-acme");
    const dialogText = dialog.textContent ?? "";
    expect(dialogText).toContain("在无头运行时里接着同一段对话，上下文都在。");
    expect(dialogText).toContain("等这一轮结束 → 结束终端里的会话 → 在无头里接着");
    expect(dialogText).toContain("接不上时改成先写交接。");
    expect(dialogText).toContain("终端里的窗格会关掉；项目、角色、队伍和名字都保留。没切成时旧会话照旧在跑。");
    const idleButtons = [...dialog.querySelectorAll("button")].map((b) => b.textContent?.trim());
    expect(idleButtons).toContain("切到无头");
    expect(idleButtons).toContain("取消");
    expect(idleButtons).not.toContain("等这一轮结束再切");
    expect(idleButtons).not.toContain("中断后切换");
  });

  it("shows HANDOFF copy and confirm buttons for a busy Leader", async () => {
    const transport = makeTransport(headlessMoveOfferSnapshot);
    const dialog = await openConfirm(transport, "agy:l-checkout");
    const handoffText = dialog.textContent ?? "";
    expect(handoffText).toContain("它先在工作目录写 handoff.md，再在无头里开一个新会话读它接着做。");
    expect(handoffText).toContain("等这一轮结束 → 写交接 → 结束旧的 → 启动新的");
    expect(handoffText).not.toContain("接不上时改成先写交接。");
    const busyButtons = [...dialog.querySelectorAll("button")].map((b) => b.textContent?.trim());
    expect(busyButtons).toContain("等这一轮结束再切");
    expect(busyButtons).toContain("中断后切换");
    expect(busyButtons).toContain("取消");
  });

  it("submits an interrupt from the confirm sheet and surfaces hub errors in the notice", async () => {
    const transport = makeTransport(headlessMoveOfferSnapshot);
    const spy = vi.spyOn(transport, "moveToHeadless").mockRejectedValueOnce(new Error("目标运行时不在线"));
    const dialog = await openConfirm(transport, "claude:l-login");
    const interruptBtn = [...dialog.querySelectorAll("button")].find(
      (b) => b.textContent?.trim() === "中断后切换",
    );
    expect(interruptBtn).toBeDefined();
    await act(async () => {
      interruptBtn!.click();
    });
    expect(spy).toHaveBeenCalledWith("claude:l-login", { interrupt: true });
    expect(host.textContent).toContain("目标运行时不在线");
  });

  it("sends cancel and interrupt calls from WAITING notice and disables buttons while in flight", async () => {
    const transport = makeTransport(() => headlessMovePhaseSnapshot("waiting"));
    const session = transport.getSnapshot().sessions.find((s) => s.id === "claude:l-login")!;
    const pending = deferred();
    const spy = vi.spyOn(transport, "moveToHeadless").mockImplementationOnce(() => pending.promise);

    await renderNode(transport, <HeadlessMoveNotice session={session} />);
    const interruptBtn = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === "中断后切换")!;
    const cancelBtn = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === "取消")!;

    await act(async () => {
      interruptBtn.click();
    });
    expect(spy).toHaveBeenCalledWith("claude:l-login", { interrupt: true });
    expect(interruptBtn.disabled).toBe(true);
    expect(cancelBtn.disabled).toBe(true);

    await act(async () => {
      pending.resolve();
      await Promise.resolve();
    });
    expect(cancelBtn.disabled).toBe(false);

    spy.mockResolvedValueOnce();
    await act(async () => {
      cancelBtn.click();
      await Promise.resolve();
    });
    expect(spy).toHaveBeenLastCalledWith("claude:l-login", { cancel: true });
  });

  it("jumps to replacement ONLY on live transition into SUCCEEDED, never when opening an already-moved session", async () => {
    // 1. Opening an already-succeeded old session must NOT jump.
    const completedT = makeTransport(headlessMoveCompletedSnapshot);
    const onReplaceCompleted = vi.fn();
    await renderNode(
      completedT,
      <SessionView sessionId="claude:k-acme" onOpenSession={vi.fn()} onReplaceSession={onReplaceCompleted} />,
    );
    expect(onReplaceCompleted).not.toHaveBeenCalled();
    expect(host.textContent).toContain("已切到无头");

    // 2. Live transition from STARTING -> SUCCEEDED on screen triggers onReplaceSession once.
    const liveT = makeTransport(() => headlessMovePhaseSnapshot("starting"));
    const onReplaceLive = vi.fn();
    await renderNode(
      liveT,
      <SessionView sessionId="claude:k-acme" onOpenSession={vi.fn()} onReplaceSession={onReplaceLive} />,
    );
    expect(onReplaceLive).not.toHaveBeenCalled();

    // Mutate snapshot to SUCCEEDED via a real FakeTransport walk from offer.
    vi.useFakeTimers();
    try {
      const walkT = makeTransport(headlessMoveOfferSnapshot);
      const onReplaceWalk = vi.fn();
      await renderNode(
        walkT,
        <SessionView sessionId="claude:k-acme" onOpenSession={vi.fn()} onReplaceSession={onReplaceWalk} />,
      );
      expect(onReplaceWalk).not.toHaveBeenCalled();

      const movePromise = walkT.moveToHeadless("claude:k-acme", {});
      await act(async () => {
        await vi.advanceTimersByTimeAsync(200);
      });
      await movePromise;
      expect(host.textContent).toContain("切到无头 · 等这一轮结束…");
      expect(onReplaceWalk).not.toHaveBeenCalled();

      await act(async () => {
        await vi.advanceTimersByTimeAsync(3_000);
      });
      const oldAfter = walkT.getSnapshot().sessions.find((s) => s.id === "claude:k-acme")!;
      expect(oldAfter.headlessMove?.phase).toBe("succeeded");
      expect(oldAfter.headlessMove?.replacement).toBeTruthy();
      expect(onReplaceWalk).toHaveBeenCalledTimes(1);
      expect(onReplaceWalk).toHaveBeenCalledWith(oldAfter.headlessMove!.replacement);
    } finally {
      vi.useRealTimers();
    }
  });
});
