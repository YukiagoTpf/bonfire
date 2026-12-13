// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { homeModelOf } from "@/model/homeSnapshot";
import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { Demo } from "@/dev/gallery/Demo";
import { TransportProvider } from "@/model/hub";
import { keeperHome } from "@/model/selectors";
import { MachinePage } from "@/screens/main/MachinePage";
import { FoldH } from "@/screens/main/layoutH/FoldH";
import { RootList } from "@/screens/main/layoutH/RootList";
import type { AskControls } from "@/screens/main/layoutH/rows";
import { asking, needYouItems } from "@/screens/main/layoutH/useAsks";
import { reposOf, soloSessionsOf, treeReposOf } from "@/screens/main/layoutI/model";
import { PcI } from "@/screens/main/layoutI/PcI";
import { RepoSidebar } from "@/screens/main/layoutI/Sidebar";
import { SidebarNeedYou } from "@/screens/main/layoutI/SidebarNeedYou";
import { spaceHasWaiting } from "@/spaces/waiting";
import { LiveRegionProvider } from "@/ui/LiveRegion";

import { BoardPage } from "./BoardPage";
import { droppableTargets, initialLaneIndex } from "./boardState";

const noop = () => {};
const isBoardSession = (id: string) => id.startsWith("m-1/plugin:plaza/");
const EMPTY_ASKS: AskControls = {
  askOf: () => undefined,
  held: () => false,
  answered: () => false,
  expanded: null,
  toggle: noop,
  collapse: noop,
};

describe("Board state, entries, and interactions", () => {
  let root: Root;
  let host: HTMLDivElement;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    if (!Element.prototype.getAnimations) {
      Element.prototype.getAnimations = () => [];
    }
    vi.stubGlobal(
      "ResizeObserver",
      class {
        observe = noop;
        unobserve = noop;
        disconnect = noop;
      },
    );
    Object.defineProperty(window, "matchMedia", {
      writable: true,
      configurable: true,
      value: vi.fn((query: string) => ({
        matches: false,
        media: query,
        onchange: null,
        addEventListener: noop,
        removeEventListener: noop,
        dispatchEvent: () => false,
      })),
    });
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.unstubAllGlobals();
  });

  it("excludes board env sessions from home lists while counting them in asking and 待处理 badges", () => {
    const snap = SCENARIOS["android-parity"].snapshot();
    const board = snap.boards[0]!;
    expect(board.id).toBe("m-1/plugin:plaza");
    expect(board.waiting).toBe(1);

    const home = keeperHome(snap);
    expect([...home.waiting, ...home.keepers, ...home.solo].some((s) => isBoardSession(s.id))).toBe(false);
    expect(reposOf(snap).flatMap((r) => [...r.smiths ?? [], ...r.leaders, ...r.solo]).some((s) => isBoardSession(s.id))).toBe(false);
    expect(treeReposOf(snap).some((r) => r.project === "Plaza")).toBe(false);
    expect(soloSessionsOf(snap).some((s) => isBoardSession(s.id))).toBe(false);

    const nonBoardNeedYou = needYouItems(snap);
    expect(nonBoardNeedYou.some((item) => isBoardSession(item.session.id))).toBe(false);
    expect(asking(snap).some((s) => isBoardSession(s.id))).toBe(true);
    expect(spaceHasWaiting(snap)).toBe(true);

    const expectedBadge = nonBoardNeedYou.length + snap.boards.filter((b) => b.waiting > 0).length;
    const homeModel = homeModelOf(snap);
    const homeAllNeeds = [...homeModel.needYou.visible, ...homeModel.needYou.overflow];
    expect(homeAllNeeds.some((row) => row.kind === "board" && row.targetSessionId === board.id)).toBe(true);
    const rootHtml = renderToStaticMarkup(
      <Demo scenario={SCENARIOS["android-parity"]}>
        <LiveRegionProvider>
          <RootList
            asks={EMPTY_ASKS}
            onOpenFireKeeper={noop}
            onJumpAsk={noop}
            onOpenProject={noop}
            onOpenSession={noop}
            onOpenSolo={noop}
            onOpenBoard={noop}
            onDispatch={noop}
            onManage={noop}
            onOpenPlugins={noop}
          />
        </LiveRegionProvider>
      </Demo>,
    );
    expect(rootHtml).toContain(`>${homeAllNeeds.length}<`);
    // When fewer than 3 higher-priority session items wait, the waiting board row is visible in 需要你.
    const boardOnlySnap = {
      ...snap,
      sessions: snap.sessions.map((s) => (isBoardSession(s.id) ? s : { ...s, attention: "quiet" as const, escalation: undefined })),
      details: {},
    };
    const boardOnlyRootHtml = renderToStaticMarkup(
      <TransportProvider transport={new FakeTransport({ title: "board-only", snapshot: () => boardOnlySnap })}>
        <LiveRegionProvider>
          <RootList
            asks={EMPTY_ASKS}
            onOpenFireKeeper={noop}
            onJumpAsk={noop}
            onOpenProject={noop}
            onOpenSession={noop}
            onOpenSolo={noop}
            onOpenBoard={noop}
            onDispatch={noop}
            onManage={noop}
            onOpenPlugins={noop}
          />
        </LiveRegionProvider>
      </TransportProvider>,
    );
    expect(boardOnlyRootHtml).toContain("Plaza：1 项待处理");
    expect(boardOnlyRootHtml).toContain('data-need-you-board="m-1/plugin:plaza"');

    const sidebarHtml = renderToStaticMarkup(
      <Demo scenario={SCENARIOS["android-parity"]}>
        <RepoSidebar view={{ kind: "fire-keeper" }} onView={noop} />
      </Demo>,
    );
    expect(sidebarHtml).toContain("Plaza：1 项待处理");
    expect(sidebarHtml).toContain(`>${expectedBadge}<`);

    const machineHtml = renderToStaticMarkup(
      <Demo scenario={SCENARIOS["android-parity"]}>
        <LiveRegionProvider>
          <MachinePage name="my-mac" short={false} onBack={noop} onOpenBoard={noop} />
        </LiveRegionProvider>
      </Demo>,
    );
    expect(machineHtml).toContain("Plaza：1 项待处理");

    // Idle board (waiting === 0) renders 「<env>：看板」 outside 需要你.
    const idleSnap = {
      ...snap,
      boards: snap.boards.map((b) => ({ ...b, waiting: 0 })),
      sessions: snap.sessions.map((s) => (isBoardSession(s.id) && s.attention === "waiting" ? { ...s, attention: "quiet" as const } : s)),
    };
    const idleTreeHtml = renderToStaticMarkup(
      <TransportProvider transport={new FakeTransport({ title: "idle-board", snapshot: () => idleSnap })}>
        <SidebarNeedYou onSelect={noop} onSelectBoard={noop} />
        <RepoSidebar view={{ kind: "fire-keeper" }} onView={noop} />
      </TransportProvider>,
    );
    expect(idleTreeHtml).toContain("Plaza：看板");
  });

  it("counts waiting boards as one row per board across HomeModel, RootList, and SidebarNeedYou even with multiple waiting cards", () => {
    const snap = SCENARIOS["android-parity"].snapshot();
    const board = snap.boards[0]!;
    const boardCard = snap.sessions.find((s) => isBoardSession(s.id) && s.attention === "waiting")!;
    const wtSession = snap.sessions.find((s) => s.id === "claude:l-login")!;
    const secondBoardCard = { ...boardCard, id: "m-1/plugin:plaza/codex:preview-2", title: "第二张待审卡" };
    const multiSnap = {
      ...snap,
      hub: { ...snap.hub, caps: { ...snap.hub.caps, userLeaders: true } },
      boards: [
        {
          ...board,
          waiting: 2,
          total: board.total + 1,
          lanes: board.lanes.map((lane) =>
            lane.column.id === "review"
              ? { ...lane, waiting: lane.waiting + 1, cards: [...lane.cards, secondBoardCard] }
              : lane,
          ),
        },
      ],
      sessions: [
        { ...wtSession, ended: true, attention: "waiting" as const, escalation: undefined, trouble: undefined, worktree: { state: "ask" as const, branch: "feat/demo", dir: "/home/me/acme-api/.bonfire/worktrees/demo" } },
        boardCard,
        secondBoardCard,
      ],
      details: {},
    };

    const model = homeModelOf(multiSnap);
    expect(model.fireKeeper.waiting).toBe(2);
    expect([...model.needYou.visible, ...model.needYou.overflow]).toHaveLength(2);
    expect(model.machines.reduce((sum, m) => sum + m.waiting, 0)).toBe(2);

    const rootHtml = renderToStaticMarkup(
      <TransportProvider transport={new FakeTransport({ title: "one-unit-root", snapshot: () => multiSnap })}>
        <LiveRegionProvider>
          <RootList
            asks={EMPTY_ASKS}
            onOpenFireKeeper={noop}
            onJumpAsk={noop}
            onOpenProject={noop}
            onOpenSession={noop}
            onOpenSolo={noop}
            onOpenBoard={noop}
            onDispatch={noop}
            onManage={noop}
            onOpenPlugins={noop}
          />
        </LiveRegionProvider>
      </TransportProvider>,
    );
    expect(rootHtml).toContain("Plaza：2 项待处理");
    expect(rootHtml).toContain(">2<");

    const sidebarHtml = renderToStaticMarkup(
      <TransportProvider transport={new FakeTransport({ title: "one-unit-sidebar", snapshot: () => multiSnap })}>
        <SidebarNeedYou onSelect={noop} onSelectBoard={noop} />
      </TransportProvider>,
    );
    expect(sidebarHtml).toContain("Plaza：2 项待处理");
    expect(sidebarHtml).toContain(">2<");
  });

  it("picks initial phone column with waiting cards first, excludes non-droppable/current/stray move targets, and shows confirm + Notice errors", async () => {
    const snap = SCENARIOS["android-parity"].snapshot();
    const board = snap.boards[0]!;
    expect(initialLaneIndex(board.lanes)).toBe(2); // "review" has 1 waiting card
    expect(initialLaneIndex(board.lanes.map((l) => ({ ...l, waiting: 0 })))).toBe(0); // first non-empty

    // Moving from "review": only "todo" and "done" are droppable (not "working", not current "review", not stray "").
    expect(droppableTargets(board, "review").map((c) => c.id)).toEqual(["todo", "done"]);
    expect(droppableTargets(board, "").map((c) => c.id)).toEqual(["todo", "review", "done"]);

    const phoneHtml = renderToStaticMarkup(
      <Demo scenario={SCENARIOS["android-parity"]}>
        <BoardPage boardId="m-1/plugin:plaza" layout="phone" onOpenSession={noop} onBack={noop} />
      </Demo>,
    );
    expect(phoneHtml).toContain('data-board-layout="phone"');
    expect(phoneHtml).toContain('role="tablist"');
    expect(phoneHtml).toContain("检查新版结账页");
    expect(phoneHtml).toContain("草稿");

    const transport = new FakeTransport(SCENARIOS["android-parity"]);
    const moveSpy = vi.spyOn(transport, "moveCard").mockRejectedValueOnce(new Error("网络超时"));

    await act(async () => {
      root.render(
        <TransportProvider transport={transport}>
          <LiveRegionProvider>
            <BoardPage boardId="m-1/plugin:plaza" layout="wide" onOpenSession={noop} />
          </LiveRegionProvider>
        </TransportProvider>,
      );
    });

    expect(host.querySelector('[data-board-layout="wide"]')).not.toBeNull();
    expect(host.querySelectorAll('[data-board-column]').length).toBe(5); // 4 columns + stray 没分列

    const previewCard = host.querySelector('[data-board-card="m-1/plugin:plaza/codex:preview"]')!;
    const moveBtn = previewCard.querySelector('button[aria-label="检查新版结账页 移到…"]') as HTMLButtonElement;
    await act(async () => {
      moveBtn.click();
      await Promise.resolve();
    });

    const menuItems = Array.from(document.body.querySelectorAll('[role="menuitem"]')).map((el) => el.textContent);
    expect(menuItems).toEqual(["待处理", "完成"]); // "进行中" excluded!

    // Clicking confirm column "完成" opens ConfirmDialog instead of calling moveCard directly.
    const doneItem = Array.from(document.body.querySelectorAll('[role="menuitem"]')).find((el) => el.textContent === "完成") as HTMLElement;
    await act(async () => {
      doneItem.click();
      await Promise.resolve();
    });
    expect(moveSpy).not.toHaveBeenCalled();
    expect(document.body.textContent).toContain("把「检查新版结账页」移到「完成」？");

    const confirmBtn = Array.from(document.body.querySelectorAll("button")).find((b) => b.textContent === "移到完成")!;
    await act(async () => {
      confirmBtn.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(moveSpy).toHaveBeenCalledWith("m-1/plugin:plaza/codex:preview", "done");
    expect(host.textContent).toContain("网络超时");
  });

  it("opens tapped board card session in PcI right split pane alongside the wide board", async () => {
    const transport = new FakeTransport(SCENARIOS["android-parity"]);
    await act(async () => {
      root.render(
        <TransportProvider transport={transport}>
          <LiveRegionProvider>
            <PcI initial={{ page: "agents", board: "m-1/plugin:plaza" }} />
          </LiveRegionProvider>
        </TransportProvider>,
      );
    });

    const cardBtn = host.querySelector('[data-board-card="m-1/plugin:plaza/codex:preview"] button') as HTMLButtonElement;
    await act(async () => {
      cardBtn.click();
      await Promise.resolve();
    });

    const pane = host.querySelector('[data-board-session-pane]');
    expect(pane).not.toBeNull();
    expect(pane?.textContent).toContain("检查新版结账页");
  });

  it("keeps FoldH wide board touch-scrollable horizontally, inline counts visible, and scrolls waiting column into view", async () => {
    const base = SCENARIOS["android-parity"].snapshot();
    // Simulate a board where 待处理 is empty and the waiting card sits in 进行中 (column 1).
    const baseBoard = base.boards[0]!;
    const card = baseBoard.lanes[2]!.cards.find((c) => c.attention === "waiting")!;
    const movedCard = { ...card, boardColumn: "working" };
    const snap = {
      ...base,
      boards: [
        {
          ...baseBoard,
          lanes: [
            { column: baseBoard.lanes[0]!.column, cards: [], waiting: 0 },
            { column: baseBoard.lanes[1]!.column, cards: [movedCard], waiting: 1 },
            ...baseBoard.lanes.slice(2),
          ],
        },
      ],
    };

    Object.defineProperty(window, "matchMedia", {
      writable: true,
      configurable: true,
      value: vi.fn((query: string) => ({
        matches: query === "(min-width: 600px)",
        media: query,
        onchange: null,
        addEventListener: noop,
        removeEventListener: noop,
        dispatchEvent: () => false,
      })),
    });

    const transport = new FakeTransport({ title: "fold-board-scroll", snapshot: () => snap });
    await act(async () => {
      root.render(
        <TransportProvider transport={transport}>
          <LiveRegionProvider>
            <FoldH initial={{ page: "agents", board: "m-1/plugin:plaza" }} />
          </LiveRegionProvider>
        </TransportProvider>,
      );
    });

    // Ancestor NavStack must not lock touch-action to pan-y (blocks horizontal touch pan in Android WebView).
    for (const stack of Array.from(host.querySelectorAll("[data-nav-stack]"))) {
      expect(stack.className).not.toContain("touch-pan-y");
    }

    const scroller = host.querySelector("[data-board-columns]") as HTMLDivElement | null;
    expect(scroller).not.toBeNull();
    expect(scroller!.className).toContain("overflow-x-auto");
    expect(scroller!.className).toContain("overflow-y-hidden");

    // Inner column vertical scroller must keep touch-manipulation so swiping on cards pans horizontally.
    const workingCol = host.querySelector('[data-board-column="working"]') as HTMLElement | null;
    expect(workingCol).not.toBeNull();
    expect(workingCol!.querySelector(".overflow-y-auto")?.className).toContain("touch-manipulation");

    // Column headers place title + count inline instead of right-aligning past a partially clipped pane.
    const workingHeading = workingCol!.querySelector("h2");
    expect(workingHeading?.parentElement?.textContent).toBe("进行中1");

    // Re-render standalone BoardPage with mocked geometry and verify initial scroll effect reveals 进行中.
    const getRectSpy = vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
      if (this.hasAttribute("data-board-columns")) {
        return { left: 0, right: 527, top: 0, bottom: 560, width: 527, height: 560, x: 0, y: 0, toJSON: () => ({}) };
      }
      if (this.getAttribute("data-board-column") === "working") {
        return { left: 320, right: 608, top: 16, bottom: 540, width: 288, height: 524, x: 320, y: 16, toJSON: () => ({}) };
      }
      return { left: 16, right: 304, top: 16, bottom: 540, width: 288, height: 524, x: 16, y: 16, toJSON: () => ({}) };
    });
    const cwSpy = vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockImplementation(function (this: HTMLElement) {
      return this.hasAttribute("data-board-columns") ? 527 : 288;
    });
    const swSpy = vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockImplementation(function (this: HTMLElement) {
      return this.hasAttribute("data-board-columns") ? 1500 : 288;
    });
    const computedSpy = vi.spyOn(window, "getComputedStyle").mockImplementation(
      () => ({ paddingLeft: "16px" }) as unknown as CSSStyleDeclaration,
    );

    await act(async () => {
      root.render(
        <TransportProvider transport={transport}>
          <LiveRegionProvider>
            <BoardPage boardId="m-1/plugin:plaza" layout="wide" onOpenSession={noop} />
          </LiveRegionProvider>
        </TransportProvider>,
      );
    });

    const boardCols = host.querySelector("[data-board-columns]") as HTMLDivElement;
    expect(boardCols.scrollLeft).toBeGreaterThanOrEqual(300);

    getRectSpy.mockRestore();
    cwSpy.mockRestore();
    swSpy.mockRestore();
    computedSpy.mockRestore();
  });
});
