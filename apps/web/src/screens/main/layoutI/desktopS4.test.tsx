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
import { TeamTree } from "@/ui/agent";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { TooltipProvider } from "@/ui/Tooltip";

import { DispatchDraftProvider } from "../place";
import { buildFolderTarget, pickInitialTarget, startProjectTargets } from "../start/startModel";
import { IInspector, sessionChangeFiles } from "./Inspector";
import { keyAction } from "./keys";
import { pickOverviewMachine, recentFoldersOnMachine } from "./localOverview";
import { SessionPane } from "./Panes";
import { PcI } from "./PcI";
import { RepoSidebar } from "./Sidebar";
import { TitlebarNeeds } from "./TitlebarNeeds";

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

  it("opens PcI on WelcomePage by default with project selector heading and collapsed other computers (layout 13.4)", () => {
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

    expect(host.querySelector("[data-welcome-page]")).not.toBeNull();
    expect(host.querySelector("[data-welcome-project-picker]")).not.toBeNull();
    expect(host.textContent).not.toContain("晚上好");
    // Sidebar has 「本机」 expanded and 「其他电脑」 collapsed by default.
    const otherToggle = host.querySelector<HTMLButtonElement>("[data-other-machines-toggle]");
    expect(otherToggle).not.toBeNull();
    expect(otherToggle?.getAttribute("aria-expanded")).toBe("false");
    // Empty composer has zero active solid primary buttons on WelcomePage.
    expect(host.querySelector("[data-welcome-page] button.bg-ink")).toBeNull();
  });

  it("routes Fire Keeper notification / deep link to Fire Keeper instead of WelcomePage (rev1 #1)", () => {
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

    expect(host.querySelector("[data-welcome-page]")).toBeNull();
    expect(host.querySelector("h1")?.textContent).toBe("Fire Keeper");
  });

  it("distinguishes Electron other-space from real browser in pickOverviewMachine (rev1 #7)", () => {
    const snap = SCENARIOS.default.snapshot();
    const electronOther = pickOverviewMachine(snap, undefined, { inDesktop: true });
    expect(electronOther.isLocal).toBe(false);
    expect(electronOther.isBrowser).toBe(false);
    expect(electronOther.machine).toBeDefined();

    const browserPicked = pickOverviewMachine(snap, undefined);
    expect(browserPicked.isLocal).toBe(false);
    expect(browserPicked.isBrowser).toBe(true);
    expect(browserPicked.machine).toBeDefined();
  });

  it("TitlebarNeeds hides when empty, renders 待处理 N button, opens popover list, and jumps on click (layout 13.3)", () => {
    const selected: string[] = [];
    act(() => {
      root.render(
        <TooltipProvider>
          <TitlebarNeeds needs={[]} onSelect={(item) => selected.push(item.sessionId)} />
        </TooltipProvider>,
      );
    });
    expect(host.querySelector("[data-titlebar-needs]")).toBeNull();

    act(() => {
      root.render(
        <TooltipProvider>
          <TitlebarNeeds
            needs={[
              {
                key: "w-1:perm",
                kind: "approval",
                label: "待批准",
                title: "写迁移脚本",
                taskId: "t-auth",
                taskTitle: "重构 auth",
                sessionId: "codex:w-1",
                leaderId: "claude:l-1",
                isWorker: true,
                since: 100,
              },
              {
                key: "l-2:plan",
                kind: "plan",
                label: "计划待批",
                title: "补审计日志",
                taskId: "t-audit",
                taskTitle: "补审计日志",
                sessionId: "codex:l-2",
                isWorker: false,
                since: 200,
              },
            ]}
            onSelect={(item) => selected.push(item.sessionId)}
          />
        </TooltipProvider>,
      );
    });

    const trigger = host.querySelector<HTMLButtonElement>("[data-titlebar-needs]");
    expect(trigger).not.toBeNull();
    expect(trigger?.textContent).toContain("待处理");
    expect(trigger?.textContent).toContain("2");
    act(() => {
      trigger!.click();
    });
    const list = document.body.querySelector("[data-titlebar-needs-list]");
    expect(list).not.toBeNull();
    expect(list?.textContent).toContain("写迁移脚本");
    expect(list?.textContent).toContain("待批准");
    expect(list?.textContent).toContain("重构 auth");
    expect(list?.textContent).toContain("计划待批");
    const firstRow = list!.querySelector<HTMLButtonElement>('[data-need-row="w-1:perm"]');
    expect(firstRow).not.toBeNull();
    act(() => {
      firstRow!.click();
    });
    expect(selected).toEqual(["codex:w-1"]);
  });

  it("opens detached visible Worker directly from TitlebarNeeds in PcI when its parent Leader is hidden (W4)", () => {
    const hiddenLeaderSnap = SCENARIOS.default.snapshot();
    hiddenLeaderSnap.sessions = hiddenLeaderSnap.sessions.map((s) =>
      s.id === "claude:l-login" ? { ...s, paneUnverified: true } : s,
    );
    const loginWorker = hiddenLeaderSnap.sessions.find((s) => s.id === "codex:w-login-1")!;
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
    const trigger = host.querySelector<HTMLButtonElement>("[data-titlebar-needs]");
    expect(trigger).not.toBeNull();
    act(() => {
      trigger!.click();
    });
    const workerRow = Array.from(document.body.querySelectorAll<HTMLButtonElement>("[data-need-row]")).find((b) =>
      b.textContent?.includes(loginWorker.title),
    );
    expect(workerRow).toBeDefined();
    act(() => {
      workerRow!.click();
    });
    expect(host.querySelector("[data-pane][data-focused]")).not.toBeNull();
    expect(host.textContent).toContain(loginWorker.title);
    tDetached.dispose();
  });

  it("carries folder dir and WSL env from 「在这里新建任务」 into StartPageSeed and startModel (rev1 #3)", () => {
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

    const synthetic = buildFolderTarget(
      snap,
      { machineId: "m-1", envId: wslFolder!.envId, dir: wslFolder!.dir },
      "m-1",
    );
    expect(synthetic).toBeDefined();
    expect(synthetic?.dir).toBe("/home/me/wsl-tools");
    expect(synthetic?.envId).toBe("wsl:Ubuntu");
    const picked = pickInitialTarget([synthetic!, ...startProjectTargets(snap, "m-1")], {
      machineId: "m-1",
      envId: wslFolder!.envId,
      dir: wslFolder!.dir,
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
    const tabs = Array.from(host.querySelectorAll<HTMLButtonElement>('[role="tab"]'));
    expect(tabs.map((t) => t.textContent)).not.toContain("团队");
    const leaderChangesTab = tabs.find((b) => b.textContent?.startsWith("改动"))!;
    act(() => {
      leaderChangesTab.click();
    });
    expect(leaderChangesTab.getAttribute("aria-selected")).toBe("true");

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

  it("keeps other-session overrides across remounts and opens a session beyond the preview", () => {
    const snap = SCENARIOS.default.snapshot();
    const solo = snap.sessions.find((s) => s.role === "solo")!;
    snap.sessions = Array.from({ length: 7 }, (_, i) => ({
      ...solo, machineId: "m-1", machine: "my-mac", id: `other-${i}`, title: `Session ${i}`,
      project: "acme-api", projectId: "acme-api", attention: i === 1 ? "working" : "quiet",
      updatedAt: snap.now - 1000 + i, turnStartedAt: undefined, pendingCards: 0, ended: false,
    }));
    snap.tasks = [];
    snap.details = {
      "other-0": {
        queued: [], background: [],
        turns: [{
          id: "turn", cause: "you", prompt: "Build", state: "done", startedAt: snap.now - 1000,
          blocks: [{ kind: "notice", id: "notice", tone: "error", text: "Build failed" }],
        }],
      },
    };
    const transport = new FakeTransport({ title: "other sessions", snapshot: () => snap });
    const onView = vi.fn();
    const sidebar = (
      <TooltipProvider>
        <LocalMachine value={{ spaceId: "other", machineId: "m-1", inDesktop: true }}>
          <TransportProvider transport={transport}>
            <RepoSidebar view={{ kind: "session", id: "other-0" }} onView={onView} />
          </TransportProvider>
        </LocalMachine>
      </TooltipProvider>
    );
    act(() => root.render(sidebar));
    const toggle = () => host.querySelector<HTMLButtonElement>("[data-solo-toggle]")!;
    expect(toggle().getAttribute("aria-expanded")).toBe("true");
    expect(toggle().querySelector('[aria-label="1 个出错"]')).not.toBeNull();
    expect(toggle().querySelector('[aria-label="1 个工作中"]')).not.toBeNull();
    expect(Array.from(host.querySelectorAll("[data-solo-session]"), (row) => row.getAttribute("data-solo-session")))
      .toEqual(["other-0", "other-1", "other-6", "other-5", "other-4"]);
    act(() => toggle().click());
    act(() => root.render(null));
    act(() => root.render(sidebar));
    expect(toggle().getAttribute("aria-expanded")).toBe("false");
    expect(host.querySelector("[data-solo-session]")).toBeNull();
    act(() => toggle().click());
    const all = host.querySelector<HTMLButtonElement>("[data-all-sessions]")!;
    expect(all.textContent).toBe("全部 7 个其他会话");
    act(() => all.click());
    const popup = document.querySelector("[data-popover-popup]")!;
    expect(popup.querySelectorAll("[data-solo-session]")).toHaveLength(7);
    act(() => popup.querySelector<HTMLButtonElement>('[data-solo-session="other-3"] button')!.click());
    expect(onView).toHaveBeenCalledWith({ kind: "session", id: "other-3" });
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
    snap.projects.push({
      id: "proj-remote",
      name: "remote-docs",
      dirs: ["/home/me/remote-docs"],
      machines: ["dev-box"],
      locations: [{ machineId: "m-2", machineName: "dev-box", envId: "native", dir: "/home/me/remote-docs" }],
      keys: [],
      rev: 1,
      createdAt: snap.now - 2000,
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
    const localToggle = localSection!.querySelector<HTMLButtonElement>("[data-quiet-projects-toggle]")!;
    expect(localToggle.getAttribute("aria-expanded")).toBe("false");
    expect(localSection?.textContent).not.toContain("wsl-app");
    act(() => localToggle.click());
    expect(localSection?.textContent).toContain("wsl-app");
    expect(localSection?.textContent).not.toContain("remote-docs");
    act(() => host.querySelector<HTMLButtonElement>("[data-other-machines-toggle]")!.click());
    act(() => host.querySelector<HTMLButtonElement>('[data-machine-toggle="m-2/native"]')!.click());
    const remoteToggle = otherSection!.querySelector<HTMLButtonElement>('[data-quiet-projects-toggle="m-2/native"]')!;
    expect(remoteToggle.getAttribute("aria-expanded")).toBe("false");
    expect(otherSection?.textContent).not.toContain("remote-docs");
    act(() => remoteToggle.click());
    expect(otherSection?.textContent).toContain("remote-docs");
    expect(otherSection?.textContent).not.toContain("wsl-app");
    act(() => localToggle.click());
    expect(localSection?.textContent).not.toContain("wsl-app");
    expect(otherSection?.textContent).toContain("remote-docs");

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

  it("renders DesktopFrame title bar search (⌘K) wired to PcI Palette", () => {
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

    const localSection = host.querySelector('[data-machine-group="local"]');
    expect(localSection?.hasAttribute("data-machine-offline")).toBe(true);
    expect(localSection?.textContent).toContain("本机服务离线");

    // Both fleet machines stay under 其他电脑 (expand 其他电脑 to inspect them).
    const otherToggle = host.querySelector<HTMLButtonElement>("[data-other-machines-toggle]");
    expect(otherToggle).not.toBeNull();
    act(() => {
      otherToggle!.click();
    });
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
