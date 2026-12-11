// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { DesktopFrame } from "@/desktop/DesktopFrame";
import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { LocalMachine } from "@/model/localMachine";
import type { HubSnapshot } from "@/model/types";
import { TeamTree } from "@/ui/agent";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { TooltipProvider } from "@/ui/Tooltip";

import { DispatchDraftProvider } from "../place";
import { buildFolderTarget, pickInitialTarget, startProjectTargets } from "../start/startModel";
import type { StartPageSeed } from "../start/StartPage";
import { DesktopDispatchSheet } from "./DesktopDispatchSheet";
import { IInspector, sessionChangeFiles } from "./Inspector";
import { keyAction } from "./keys";
import { pickOverviewMachine, recentFoldersOnMachine } from "./localOverview";
import { LocalOverviewPage } from "./LocalOverviewPage";
import { SessionPane } from "./Panes";
import { PcI } from "./PcI";
import { RepoSidebar } from "./Sidebar";
import { SidebarNeedYou, decisionKeyForNeedItem } from "./SidebarNeedYou";

function makeWaitingSnap(ids: string[]): HubSnapshot {
  const next = SCENARIOS.default.snapshot();
  const keep = new Set(ids);
  next.sessions = next.sessions.map((s) =>
    keep.has(s.id) ? { ...s, attention: "waiting" as const } : { ...s, attention: "quiet" as const, escalation: undefined, trouble: undefined },
  );
  next.boards = [];
  next.details = {};
  return next;
}

describe("S4 desktop 本机 page, sidebar, header, inspector, and shortcuts", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    if (!Element.prototype.getAnimations) {
      Element.prototype.getAnimations = () => [];
    }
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
        matches: false,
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
    host.remove();
    vi.unstubAllGlobals();
  });

  it("opens PcI on 本机 by default with pinned local machine and collapsed other computers (D3, design-system 7.4)", () => {
    const transport = new FakeTransport(SCENARIOS.default);
    act(() => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <DispatchDraftProvider>
              <LocalMachine value={{ spaceId: "s4-test", machineId: "m-1", inDesktop: true }}>
                <TransportProvider transport={transport}>
                  <PcI />
                </TransportProvider>
              </LocalMachine>
            </DispatchDraftProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });

    expect(host.querySelector("[data-local-overview]")).not.toBeNull();
    expect(host.querySelector("h1")?.textContent).toBe("本机 · my-mac");
    // Sidebar has local machine pinned and expanded, other computers collapsed.
    const otherToggle = host.querySelector<HTMLButtonElement>('[data-machine-toggle="m-2/native"]');
    expect(otherToggle).not.toBeNull();
    expect(otherToggle?.getAttribute("aria-expanded")).toBe("false");
    // No solid primary button in the main overview area.
    expect(host.querySelector("[data-local-overview] button.bg-ink")).toBeNull();
  });

  it("routes Fire Keeper notification / deep link to Fire Keeper instead of 本机 (rev1 #1)", () => {
    const transport = new FakeTransport(SCENARIOS.default);
    const superSession = transport.getSnapshot().sessions.find((s) => s.role === "super")!;
    act(() => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <DispatchDraftProvider>
              <LocalMachine value={{ spaceId: "s4-fk", machineId: "m-1", inDesktop: true }}>
                <TransportProvider transport={transport}>
                  <PcI initial={{ page: "agents", session: superSession.id }} />
                </TransportProvider>
              </LocalMachine>
            </DispatchDraftProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });

    expect(host.querySelector("[data-local-overview]")).toBeNull();
    expect(host.querySelector("h1")?.textContent).toBe("Fire Keeper");
  });

  it("renders 本机 overview cards with Rhythm (最近几步), TaskRing, Activity, recent folders, normal borders, and no solid buttons", () => {
    const transport = new FakeTransport(SCENARIOS.default);
    const html = renderToStaticMarkup(
      <LocalMachine value={{ spaceId: "s4-test", machineId: "m-1", inDesktop: true }}>
        <TransportProvider transport={transport}>
          <LocalOverviewPage
            onOpenSession={() => {}}
            onOpenFireKeeper={() => {}}
            onStartFolder={() => {}}
            onOpenLocalDrawer={() => {}}
          />
        </TransportProvider>
      </LocalMachine>,
    );
    expect(html).toContain("本机 · my-mac");
    expect(html).toContain("data-machine-chip=");
    expect(html).toContain("data-rhythm=");
    expect(html).toContain("最近几步");
    expect(html).not.toContain("近 10 分钟");
    expect(html).toContain("data-task-ring=");
    expect(html).toContain("data-activity-timeline=");
    expect(html).toContain("最近文件夹");
    expect(html).toContain("在这里开会话");
    expect(html).not.toContain("bg-ink text-on-ink");
    // Rev1 #12: needs-you cards keep normal border (no full red border).
    expect(html).not.toContain("border-waiting/");
  });

  it("renders explicit empty states and distinguishes Electron other-space from real browser (rev1 #7)", () => {
    // 1. Nothing running on local machine
    const idleTransport = new FakeTransport({
      title: "idle-local",
      snapshot: () => {
        const snap = SCENARIOS.default.snapshot();
        snap.sessions = snap.sessions.filter((s) => s.machine !== "my-mac" || s.role === "super");
        return snap;
      },
    });
    const idleHtml = renderToStaticMarkup(
      <LocalMachine value={{ spaceId: "s4-idle", machineId: "m-1", inDesktop: true }}>
        <TransportProvider transport={idleTransport}>
          <LocalOverviewPage onOpenSession={() => {}} onOpenFireKeeper={() => {}} />
        </TransportProvider>
      </LocalMachine>,
    );
    expect(idleHtml).toContain("本机现在没有在跑的会话");

    // 2. Daemon offline
    const offlineTransport = new FakeTransport({
      title: "offline-local",
      snapshot: () => {
        const snap = SCENARIOS.default.snapshot();
        snap.machines = snap.machines.map((m) => (m.id === "m-1" ? { ...m, online: false } : m));
        return snap;
      },
    });
    const offlineHtml = renderToStaticMarkup(
      <LocalMachine value={{ spaceId: "s4-off", machineId: "m-1", inDesktop: true }}>
        <TransportProvider transport={offlineTransport}>
          <LocalOverviewPage onOpenSession={() => {}} onOpenFireKeeper={() => {}} onOpenLocalDrawer={() => {}} />
        </TransportProvider>
      </LocalMachine>,
    );
    expect(offlineHtml).toContain("本机服务离线");
    expect(offlineHtml).toContain("查看本机状态");

    // 3. Electron viewing a different space (inDesktop: true, no machineId): shows active computer WITHOUT browser note.
    const snap = SCENARIOS.default.snapshot();
    const electronOther = pickOverviewMachine(snap, undefined, { inDesktop: true });
    expect(electronOther.isLocal).toBe(false);
    expect(electronOther.isBrowser).toBe(false);
    expect(electronOther.machine).toBeDefined();

    const electronOtherHtml = renderToStaticMarkup(
      <LocalMachine value={{ spaceId: "other-space", inDesktop: true }}>
        <TransportProvider transport={new FakeTransport(SCENARIOS.default)}>
          <LocalOverviewPage onOpenSession={() => {}} onOpenFireKeeper={() => {}} />
        </TransportProvider>
      </LocalMachine>,
    );
    expect(electronOtherHtml).toContain(electronOther.machine!.name);
    expect(electronOtherHtml).not.toContain("当前在浏览器中查看");

    // 4. Browser web without local machine -> shows most recently active computer WITH browser note.
    const browserPicked = pickOverviewMachine(snap, undefined);
    expect(browserPicked.isLocal).toBe(false);
    expect(browserPicked.isBrowser).toBe(true);
    expect(browserPicked.machine).toBeDefined();

    const webHtml = renderToStaticMarkup(
      <TransportProvider transport={new FakeTransport(SCENARIOS.default)}>
        <LocalOverviewPage onOpenSession={() => {}} onOpenFireKeeper={() => {}} />
      </TransportProvider>,
    );
    expect(webHtml).toContain("当前在浏览器中查看，没有连接本机服务");
    expect(webHtml).toContain(browserPicked.machine!.name);
  });

  it("SidebarNeedYou counts boards per board, unfreezes on blur/visibility/empty, fills free slots while frozen, and opens first hidden item (rev1 #2)", () => {
    const snap = SCENARIOS["android-parity"].snapshot();
    // Bump board waiting to 4 to verify badge counts boards 1 per board (not +4).
    snap.boards = snap.boards.map((b) => ({ ...b, waiting: 4 }));
    const transport = new FakeTransport({ title: "s4-need-rev1", snapshot: () => snap });
    const selected: string[] = [];
    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <SidebarNeedYou onSelect={(item) => selected.push(item.session.id)} onSelectBoard={(id) => selected.push(id)} />
        </TransportProvider>,
      );
    });

    const section = host.querySelector<HTMLElement>("[data-sidebar-needs]");
    expect(section).not.toBeNull();
    const visibleIds = Array.from(section!.querySelectorAll("[data-need-you]")).map((el) => el.getAttribute("data-need-you"));
    expect(visibleIds.length).toBeLessThanOrEqual(3);
    // Overflow button opens the first hidden item (not one of the already visible rows).
    const overflowBtn = section!.querySelector<HTMLButtonElement>("[data-needs-overflow]");
    expect(overflowBtn).not.toBeNull();
    act(() => {
      overflowBtn!.click();
    });
    expect(selected.length).toBe(1);
    expect(visibleIds).not.toContain(selected[0]);

    // Hover freezes silently (no visible 「已冻结」 text), then window blur clears freeze.
    act(() => {
      section!.dispatchEvent(new MouseEvent("mouseenter", { bubbles: false }));
    });
    expect(section!.getAttribute("data-frozen")).toBe("true");
    expect(section!.textContent).not.toContain("已冻结");
    act(() => {
      window.dispatchEvent(new Event("blur"));
    });
    expect(section!.getAttribute("data-frozen")).toBeNull();

    // While frozen with < 3 rows, newly arrived asks fill free slots instead of being hidden.
    const twoAskBase = SCENARIOS.default.snapshot();
    const waitingSessions = twoAskBase.sessions.filter(
      (s) => s.attention === "waiting" && s.role !== "super" && s.role !== "worker",
    );
    const first = waitingSessions[0]!;
    const second = waitingSessions[1]!;
    const t1 = new FakeTransport({ title: "one-ask", snapshot: () => makeWaitingSnap([first.id]) });
    act(() => {
      root.render(
        <TransportProvider transport={t1}>
          <SidebarNeedYou onSelect={() => {}} />
        </TransportProvider>,
      );
    });
    const sec1 = host.querySelector<HTMLElement>("[data-sidebar-needs]")!;
    act(() => {
      sec1.dispatchEvent(new MouseEvent("mouseenter", { bubbles: false }));
    });
    expect(sec1.getAttribute("data-frozen")).toBe("true");
    // New ask arrives while frozen with only 1 slot occupied -> fills slot 2 immediately.
    const t2 = new FakeTransport({ title: "two-asks", snapshot: () => makeWaitingSnap([first.id, second.id]) });
    act(() => {
      root.render(
        <TransportProvider transport={t2}>
          <SidebarNeedYou onSelect={() => {}} />
        </TransportProvider>,
      );
    });
    expect(host.querySelectorAll("[data-need-you]").length).toBe(2);

    // Dropping to 0 rows unmounts and clears freeze when rows return later.
    const t0 = new FakeTransport({ title: "no-asks", snapshot: () => makeWaitingSnap([]) });
    act(() => {
      root.render(
        <TransportProvider transport={t0}>
          <SidebarNeedYou onSelect={() => {}} />
        </TransportProvider>,
      );
    });
    expect(host.querySelector("[data-sidebar-needs]")).toBeNull();
    act(() => {
      root.render(
        <TransportProvider transport={t1}>
          <SidebarNeedYou onSelect={() => {}} />
        </TransportProvider>,
      );
    });
    expect(host.querySelector("[data-sidebar-needs]")?.getAttribute("data-frozen")).toBeNull();
  });

  it("opens shared DecisionSheet from desktop sidebar 处理 button on a batch interrupted row", () => {
    const transport = new FakeTransport(SCENARIOS["trouble-batch"]);
    act(() => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <DispatchDraftProvider>
              <LocalMachine value={{ spaceId: "s4-batch", machineId: "m-1", inDesktop: true }}>
                <TransportProvider transport={transport}>
                  <PcI />
                </TransportProvider>
              </LocalMachine>
            </DispatchDraftProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });

    const batchRow = host.querySelector('[data-batch-interrupted="batch:batch-herdr-restart"]');
    expect(batchRow).not.toBeNull();
    const handleBtn = Array.from(batchRow!.querySelectorAll<HTMLButtonElement>("button")).find(
      (b) => b.textContent?.trim() === "处理",
    );
    expect(handleBtn).toBeDefined();
    act(() => {
      handleBtn!.click();
    });
    const card = document.body.querySelector('[data-decision-interrupted="claude:k-acme"]');
    expect(card).not.toBeNull();
    expect(card?.textContent).toContain("都知道了");
    expect(card?.textContent).toContain("全部恢复");
    transport.dispose();
  });

  it("derives DecisionSheet keys from the home model (W7), opens DecisionSheet for overflow batch rows (W9a), and opens detached Workers directly (W4)", () => {
    // W7: decisionKeyForNeedItem uses the home model's interaction key (ix:<id>) when a session has a pending interaction or re-targeted Worker ask.
    const snap = SCENARIOS.default.snapshot();
    const loginLeader = snap.sessions.find((s) => s.id === "claude:l-login")!;
    const loginWorker = snap.sessions.find((s) => s.id === "codex:w-login-1")!;
    const keyFromWorker = decisionKeyForNeedItem(
      [
        {
          targetSessionId: loginLeader.id,
          kind: "approval",
          since: 100,
          interactionId: "ix-worker-perm",
          interactionSessionId: loginWorker.id,
          worker: { id: loginWorker.id, title: loginWorker.title },
          canAllowOnce: false,
        },
      ],
      { session: loginWorker, worker: loginWorker, title: loginWorker.title, where: "acme-api · Worker", question: "要你允许" },
    );
    expect(keyFromWorker).toBe("ix:ix-worker-perm");

    // W9a: when the first overflow entry in SidebarNeedYou is a batch interrupted group, clicking overflow opens DecisionSheet instead of onSelect.
    const overflowBatchSnap = SCENARIOS.default.snapshot();
    const older = overflowBatchSnap.now - 30 * 60_000;
    const newer = overflowBatchSnap.now - 1 * 60_000;
    overflowBatchSnap.boards = [];
    overflowBatchSnap.details = {};
    overflowBatchSnap.sessions = overflowBatchSnap.sessions.map((s) => {
      // 3 older standalone troubles fill the 3 visible slots so the newer batch lands at overflow[0].
      if (s.id === "claude:l-login" || s.id === "codex:k-shop" || s.id === "claude:s-plan") {
        return {
          ...s,
          ended: true,
          attention: "waiting" as const,
          escalation: undefined,
          trouble: { kind: "interrupted" as const, sinceMs: older, step: 0, parentTold: false },
        };
      }
      if (s.id === "claude:k-acme" || s.id === "grok:s-research") {
        return {
          ...s,
          ended: true,
          attention: "waiting" as const,
          escalation: undefined,
          trouble: { kind: "interrupted" as const, sinceMs: newer, step: 0, parentTold: false, batchId: "b-over", batchSize: 2 },
        };
      }
      return { ...s, attention: "quiet" as const, escalation: undefined, trouble: undefined };
    });
    const tOverflow = new FakeTransport({ title: "overflow-batch", snapshot: () => overflowBatchSnap });
    const selectedItems: string[] = [];
    const openedDecisions: Array<string | undefined> = [];
    act(() => {
      root.render(
        <TransportProvider transport={tOverflow}>
          <SidebarNeedYou
            onSelect={(item) => selectedItems.push(item.session.id)}
            onOpenDecision={(key) => openedDecisions.push(key)}
          />
        </TransportProvider>,
      );
    });
    const overflowBtn = host.querySelector<HTMLButtonElement>("[data-needs-overflow]")!;
    expect(overflowBtn).not.toBeNull();
    act(() => {
      overflowBtn.click();
    });
    expect(selectedItems).toEqual([]);
    expect(openedDecisions).toEqual(["claude:k-acme:error"]);
    tOverflow.dispose();

    // W4: hidden Leader -> visible Worker asking appears in desktop sidebar and opens directly in PcI.
    const hiddenLeaderSnap = SCENARIOS.default.snapshot();
    hiddenLeaderSnap.sessions = hiddenLeaderSnap.sessions.map((s) =>
      s.id === "claude:l-login" ? { ...s, paneUnverified: true } : s,
    );
    const tDetached = new FakeTransport({ title: "detached-worker", snapshot: () => hiddenLeaderSnap });
    act(() => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <DispatchDraftProvider>
              <LocalMachine value={{ spaceId: "s4-detached", machineId: "m-1", inDesktop: true }}>
                <TransportProvider transport={tDetached}>
                  <PcI />
                </TransportProvider>
              </LocalMachine>
            </DispatchDraftProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });
    const workerRow = host.querySelector<HTMLButtonElement>('[data-need-you="codex:w-login-1"]');
    expect(workerRow).not.toBeNull();
    act(() => {
      workerRow!.click();
    });
    expect(host.querySelector('[data-pane][data-focused]')).not.toBeNull();
    expect(host.textContent).toContain(loginWorker.title);
    tDetached.dispose();
  });

  it("carries folder dir and WSL env from 「在这里开会话」 into StartPageSeed and startModel (rev1 #3)", () => {
    const snap = SCENARIOS.default.snapshot();
    snap.envs.push({
      machineId: "m-1",
      machineName: "my-mac",
      envId: "wsl:Ubuntu",
      name: "Ubuntu",
      hostKind: "runtime",
      hostState: "ready",
      launchable: true,
      online: true,
      caps: ["worktrees", "folders"],
    });
    snap.sessions.push({
      ...snap.sessions.find((s) => s.role === "solo")!,
      id: "m-1/wsl:Ubuntu/claude:solo-wsl",
      title: "修 WSL 脚本",
      machineId: "m-1",
      machine: "my-mac",
      envId: "wsl:Ubuntu",
      cwd: "/home/me/wsl-tools",
      projectId: "",
      project: "",
      updatedAt: snap.now - 1000,
    });
    const folders = recentFoldersOnMachine(snap, snap.machines.find((m) => m.id === "m-1"));
    const wslFolder = folders.find((f) => f.dir === "/home/me/wsl-tools");
    expect(wslFolder).toBeDefined();
    expect(wslFolder?.envId).toBe("wsl:Ubuntu");
    expect(wslFolder?.wsl).toBe("Ubuntu");

    const captured: StartPageSeed[] = [];
    const transport = new FakeTransport({ title: "wsl-folder", snapshot: () => snap });
    act(() => {
      root.render(
        <LocalMachine value={{ spaceId: "s4-wsl", machineId: "m-1", inDesktop: true }}>
          <TransportProvider transport={transport}>
            <LocalOverviewPage
              onOpenSession={() => {}}
              onOpenFireKeeper={() => {}}
              onStartFolder={(seed) => captured.push(seed)}
            />
          </TransportProvider>
        </LocalMachine>,
      );
    });

    const wslCard = host.querySelector<HTMLElement>('[data-recent-folder="/home/me/wsl-tools"]')?.closest("[data-card]")?.querySelector("button");
    expect(wslCard).not.toBeNull();
    act(() => {
      wslCard!.click();
    });
    expect(captured[0]).toMatchObject({
      machineId: "m-1",
      envId: "wsl:Ubuntu",
      dir: "/home/me/wsl-tools",
      role: "session",
    });

    const synthetic = buildFolderTarget(
      snap,
      { machineId: captured[0]!.machineId, envId: captured[0]!.envId, dir: captured[0]!.dir! },
      "m-1",
    );
    expect(synthetic).toBeDefined();
    expect(synthetic?.dir).toBe("/home/me/wsl-tools");
    expect(synthetic?.envId).toBe("wsl:Ubuntu");
    const picked = pickInitialTarget([synthetic!, ...startProjectTargets(snap, "m-1")], {
      machineId: captured[0]!.machineId,
      envId: captured[0]!.envId,
      dir: captured[0]!.dir,
    });
    expect(picked?.dir).toBe("/home/me/wsl-tools");
    expect(picked?.envId).toBe("wsl:Ubuntu");
  });

  it("aggregates multiple edits per file with normalized paths and \\n@@\\n diffs, and resets Inspector tab per session (rev1 #4, #9)", () => {
    const snap = SCENARIOS.default.snapshot();
    const leader = snap.sessions.find((s) => s.id === "claude:l-login")!;
    const solo = snap.sessions.find((s) => s.role === "solo")!;
    const session = { ...leader, cwd: "/home/me/acme-api" };
    snap.details[session.id] = {
      queued: [],
      background: [],
      turns: [
        {
          id: "t-1",
          cause: "you",
          state: "done",
          startedAt: snap.now - 10_000,
          prompt: "fix auth",
          blocks: [
            {
              kind: "tools",
              id: "b-1",
              calls: [
                { id: "c-1", kind: "edit", summary: "/home/me/acme-api/src/auth.ts", added: 5, removed: 2, diff: "@@ -1,2 +1,5 @@\n+first" },
                { id: "c-2", kind: "edit", summary: "src/auth.ts", added: 3, removed: 1, diff: "@@ -10,1 +13,3 @@\n+second\n" },
                { id: "c-3", kind: "edit", summary: "src/auth.ts", added: 99, removed: 99, failed: true, diff: "ignored" },
              ],
            },
          ],
        },
      ],
    };
    const files = sessionChangeFiles(snap, session, []);
    expect(files).toHaveLength(1);
    expect(files[0]?.path).toBe("src/auth.ts");
    expect(files[0]?.added).toBe(8);
    expect(files[0]?.removed).toBe(3);
    expect(files[0]?.diff).toBe("@@ -1,2 +1,5 @@\n+first\n@@\n@@ -10,1 +13,3 @@\n+second");

    // Switching sessions resets Inspector tab to the new session's default (Leader -> tasks, solo -> changes).
    const transport = new FakeTransport({ title: "insp-reset", snapshot: () => snap });
    act(() => {
      root.render(
        <TooltipProvider>
          <TransportProvider transport={transport}>
            <IInspector session={leader} onOpen={() => {}} onClose={() => {}} />
          </TransportProvider>
        </TooltipProvider>,
      );
    });
    const teamTab = Array.from(host.querySelectorAll<HTMLButtonElement>('[role="tab"]')).find((b) => b.textContent === "团队")!;
    act(() => {
      teamTab.click();
    });
    expect(teamTab.getAttribute("aria-selected")).toBe("true");

    act(() => {
      root.render(
        <TooltipProvider>
          <TransportProvider transport={transport}>
            <IInspector session={solo} onOpen={() => {}} onClose={() => {}} />
          </TransportProvider>
        </TooltipProvider>,
      );
    });
    const changesTab = Array.from(host.querySelectorAll<HTMLButtonElement>('[role="tab"]')).find((b) => b.textContent?.startsWith("改动"))!;
    expect(changesTab.getAttribute("aria-selected")).toBe("true");
  });

  it("keeps local WSL under 本机, limits Fire Keeper row to its own state, and auto-opens 已完成 for ended Leaders (rev1 #5, #8, #9, #10)", () => {
    const snap = SCENARIOS.default.snapshot();
    // Ensure Fire Keeper is quiet while other sessions are working.
    snap.sessions = snap.sessions.map((s) => (s.role === "super" ? { ...s, attention: "quiet" as const, draft: undefined } : s));
    snap.envs.push({
      machineId: "m-1",
      machineName: "my-mac",
      envId: "wsl:Ubuntu",
      name: "Ubuntu",
      hostKind: "runtime",
      hostState: "ready",
      launchable: true,
      online: true,
      caps: [],
    });
    snap.projects.push({
      id: "proj-wsl",
      name: "wsl-app",
      dirs: ["/home/me/wsl-app"],
      machines: ["my-mac"],
      locations: [{ machineId: "m-1", machineName: "my-mac", envId: "wsl:Ubuntu", dir: "/home/me/wsl-app" }],
      keys: [],
      rev: 1,
      createdAt: snap.now - 1000,
    });
    const transport = new FakeTransport({ title: "s4-wsl-sidebar", snapshot: () => snap });

    act(() => {
      root.render(
        <TooltipProvider>
          <LocalMachine value={{ spaceId: "s4-wsl-sb", machineId: "m-1", inDesktop: true }}>
            <TransportProvider transport={transport}>
              <RepoSidebar view={{ kind: "local" }} onView={() => {}} />
            </TransportProvider>
          </LocalMachine>
        </TooltipProvider>,
      );
    });

    // Rev1 #8: local WSL sits inside 本机, NOT inside 其他电脑.
    const otherSection = host.querySelector('[data-list="其他电脑"]');
    expect(otherSection?.textContent).not.toContain("wsl-app");
    const localSection = host.querySelector('[data-machine-group="m-1/native"]');
    expect(localSection?.textContent).toContain("wsl-app");

    // Rev1 #10: Fire Keeper row has no working dot when Fire Keeper itself is idle.
    const fkRow = host.querySelector("[data-fire-keeper-row]");
    expect(fkRow?.querySelector('[data-status-mark="working"]')).toBeNull();

    // Rev1 #9: selecting an ended Leader dynamically opens 「已完成」 in TeamTree.
    act(() => {
      root.render(
        <TeamTree
          variant="compact"
          bare
          nodes={[{ id: "k-1", role: "keeper", title: "Keeper", status: "idle" }]}
          completed={[{ id: "ended-1", title: "旧任务", badge: <span data-test-draft="">草稿</span> }]}
          selectedId="k-1"
          onSelect={() => {}}
        />,
      );
    });
    const doneTrigger = () => Array.from(host.querySelectorAll<HTMLButtonElement>("button")).find((b) => b.textContent?.includes("已完成 1"));
    expect(doneTrigger()?.getAttribute("aria-expanded")).toBe("false");
    act(() => {
      root.render(
        <TeamTree
          variant="compact"
          bare
          nodes={[{ id: "k-1", role: "keeper", title: "Keeper", status: "idle" }]}
          completed={[{ id: "ended-1", title: "旧任务", badge: <span data-test-draft="">草稿</span> }]}
          selectedId="ended-1"
          onSelect={() => {}}
        />,
      );
    });
    expect(doneTrigger()?.getAttribute("aria-expanded")).toBe("true");
    expect(host.querySelector('[data-tree-session="ended-1"]')).not.toBeNull();
    expect(host.querySelector("[data-test-draft]")).not.toBeNull();
  });

  it("shows MachineChip in SessionPane header only when session is NOT local and keeps max-w-chat (736 px)", () => {
    const transport = new FakeTransport(SCENARIOS.default);
    const snap = transport.getSnapshot();
    const localLeader = snap.sessions.find((s) => s.id === "claude:l-login")!;
    const remoteLeader = snap.sessions.find((s) => s.id === "grok:l-ci")!;

    const localHtml = renderToStaticMarkup(
      <LocalMachine value={{ spaceId: "s4-hdr", machineId: "m-1", inDesktop: true }}>
        <TransportProvider transport={transport}>
          <LiveRegionProvider>
            <SessionPane session={{ ...localLeader, machineId: "m-1" }} onWorker={() => {}} onOpen={() => {}} onOpenSmith={() => {}} />
          </LiveRegionProvider>
        </TransportProvider>
      </LocalMachine>,
    );
    expect(localHtml).toContain("max-w-chat");
    expect(localHtml).not.toContain("data-machine-chip=");

    const remoteHtml = renderToStaticMarkup(
      <LocalMachine value={{ spaceId: "s4-hdr", machineId: "m-1", inDesktop: true }}>
        <TransportProvider transport={transport}>
          <LiveRegionProvider>
            <SessionPane session={{ ...remoteLeader, machineId: "m-2" }} onWorker={() => {}} onOpen={() => {}} onOpenSmith={() => {}} />
          </LiveRegionProvider>
        </TransportProvider>
      </LocalMachine>,
    );
    expect(remoteHtml).toContain("data-machine-chip=");
    expect(remoteHtml).toContain("dev-box");
  });

  it("renders DesktopFrame title bar search (⌘K) wired to PcI Palette and unified DesktopDispatchSheet 给 Keeper / 自己开", () => {
    const transport = new FakeTransport(SCENARIOS.default);
    act(() => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <DispatchDraftProvider>
              <DesktopFrame platform="mac" localStatus="online" onLocal={() => {}}>
                <LocalMachine value={{ spaceId: "s4-frame", machineId: "m-1", inDesktop: true }}>
                  <TransportProvider transport={transport}>
                    <PcI />
                  </TransportProvider>
                </LocalMachine>
              </DesktopFrame>
            </DispatchDraftProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });

    const searchBtn = host.querySelector<HTMLButtonElement>("[data-desktop-search]");
    expect(searchBtn).not.toBeNull();
    act(() => {
      searchBtn!.click();
    });
    expect(document.body.querySelector('[role="dialog"][aria-label="跳到"]')).not.toBeNull();

    // Render DesktopDispatchSheet directly to verify unified DispatchSheet 给 Keeper / 自己开 modes.
    act(() => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <DispatchDraftProvider>
              <TransportProvider transport={transport}>
                <DesktopDispatchSheet open onOpenChange={() => {}} onOpen={() => {}} />
              </TransportProvider>
            </DispatchDraftProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });
    const dialog = document.body.querySelector('[role="dialog"]');
    expect(dialog?.textContent).toContain("给 Keeper");
    expect(dialog?.textContent).toContain("自己开");
    expect(document.body.querySelector("[data-dispatch-sheet]")).not.toBeNull();
  });

  it("never binds global Enter or Escape to approve or reject (ui-guidelines 8.11)", () => {
    const base = { metaKey: false, ctrlKey: false, altKey: false, shiftKey: false };
    expect(keyAction({ ...base, key: "Enter", code: "Enter" }, true)).toBeNull();
    expect(keyAction({ ...base, key: "Escape", code: "Escape" }, true)).toBeNull();
    expect(keyAction({ ...base, key: "Enter", code: "Enter", metaKey: true }, true)).toBeNull();
  });

  it("keeps 本机 offline/empty without mislabelling another computer when local machineId is missing from fleet (rev2 #1)", () => {
    const snap = SCENARIOS.default.snapshot();
    const transport = new FakeTransport({ title: "missing-local", snapshot: () => snap });
    act(() => {
      root.render(
        <TooltipProvider>
          <LocalMachine value={{ spaceId: "s4-missing", machineId: "m-missing", inDesktop: true }}>
            <TransportProvider transport={transport}>
              <RepoSidebar view={{ kind: "local" }} onView={() => {}} />
            </TransportProvider>
          </LocalMachine>
        </TooltipProvider>,
      );
    });

    const localNav = host.querySelector<HTMLButtonElement>("[data-local-nav]");
    expect(localNav?.textContent?.trim()).toBe("本机");
    expect(localNav?.textContent).not.toContain("my-mac");
    expect(localNav?.textContent).not.toContain("dev-box");
    const localSection = host.querySelector('[data-machine-group="local"]');
    expect(localSection?.hasAttribute("data-machine-offline")).toBe(true);
    expect(localSection?.textContent).toContain("本机服务离线");

    // Both fleet machines stay under 其他电脑.
    const otherSection = host.querySelector('[data-list="其他电脑"]');
    expect(otherSection?.textContent).toContain("my-mac");
    expect(otherSection?.textContent).toContain("dev-box");
  });

  it("never falls back to another computer in buildFolderTarget and preserves projectId for worktree folders (rev2 #2, #3)", () => {
    const snap = SCENARIOS.default.snapshot();
    // Rev2 #2: explicit unknown machineId must return undefined, never silently targeting m-1 or another computer.
    expect(buildFolderTarget(snap, { machineId: "m-nonexistent", dir: "/home/me/tmp" }, "m-1")).toBeUndefined();

    // Rev2 #3: recent folder inside a project worktree carries projectId onto the synthetic target.
    const wtTarget = buildFolderTarget(
      snap,
      {
        projectId: "acme-api",
        machineId: "m-1",
        dir: "/home/me/acme-api/.bonfire/worktrees/fix-1",
        name: "acme-api",
        branch: "fix-1",
      },
      "m-1",
    );
    expect(wtTarget).toBeDefined();
    expect(wtTarget?.projectId).toBe("acme-api");
    expect(wtTarget?.dir).toBe("/home/me/acme-api/.bonfire/worktrees/fix-1");
    expect(wtTarget?.branch).toBe("fix-1");
  });

  it("excludes project-less synthetic folder targets when picking a Keeper target in DispatchSheet (rev2 #4)", () => {
    const transport = new FakeTransport(SCENARIOS.default);
    act(() => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <DispatchDraftProvider>
              <LocalMachine value={{ spaceId: "s4-keeper-filter", machineId: "m-1", inDesktop: true }}>
                <TransportProvider transport={transport}>
                  <DesktopDispatchSheet
                    open
                    initialMode="keeper"
                    seed={{ machineId: "m-1", dir: "/home/me/unregistered-folder", folderName: "unregistered-folder", role: "session" }}
                    onOpenChange={() => {}}
                    onOpen={() => {}}
                  />
                </TransportProvider>
              </LocalMachine>
            </DispatchDraftProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });

    const form = document.body.querySelector<HTMLFormElement>('[data-dispatch-sheet="keeper"]');
    expect(form).not.toBeNull();
    // Target pill must point to a real project (not the synthetic unregistered folder).
    expect(form!.textContent).not.toContain("unregistered-folder");
    // Typing into the Keeper textarea enables Send (does not stall with empty projectId).
    const textarea = form!.querySelector<HTMLTextAreaElement>("textarea")!;
    act(() => {
      const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
      setter.call(textarea, "请帮忙查一下日志");
      textarea.dispatchEvent(new Event("input", { bubbles: true }));
    });
    const sendBtn = form!.querySelector<HTMLButtonElement>('button[type="submit"]');
    expect(sendBtn?.disabled).toBe(false);
  });

  it("normalises Windows edit paths case-insensitively and strips leading .\\ in sessionChangeFiles (rev2 #5)", () => {
    const snap = SCENARIOS.default.snapshot();
    const leader = snap.sessions.find((s) => s.id === "claude:l-login")!;
    const winSession = { ...leader, cwd: "C:\\proj" };
    snap.details[winSession.id] = {
      queued: [],
      background: [],
      turns: [
        {
          id: "t-win",
          cause: "you",
          state: "done",
          startedAt: snap.now - 5_000,
          prompt: "fix windows paths",
          blocks: [
            {
              kind: "tools",
              id: "b-win",
              calls: [
                { id: "w-1", kind: "edit", summary: "C:\\proj\\SRC\\a.ts", added: 4, removed: 1, diff: "@@ -1 +1 @@\n+one" },
                { id: "w-2", kind: "edit", summary: ".\\src\\a.ts", added: 2, removed: 0, diff: "@@ -5 +5 @@\n+two" },
                { id: "w-3", kind: "edit", summary: "src\\a.ts", added: 1, removed: 2, diff: "@@ -9 +9 @@\n+three\n" },
              ],
            },
          ],
        },
      ],
    };

    const files = sessionChangeFiles(snap, winSession, []);
    expect(files).toHaveLength(1);
    expect(files[0]?.added).toBe(7);
    expect(files[0]?.removed).toBe(3);
    expect(files[0]?.diff).toBe("@@ -1 +1 @@\n+one\n@@\n@@ -5 +5 @@\n+two\n@@\n@@ -9 +9 @@\n+three");
  });
});
