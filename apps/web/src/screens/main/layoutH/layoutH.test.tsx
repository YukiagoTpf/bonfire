import type { ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { Demo } from "@/dev/gallery/Demo";
import { LiveRegionProvider } from "@/ui/LiveRegion";

import { ProjectPage } from "../../project/ProjectPage";
import { ManagePage, SubPage } from "../ManagePage";
import { treeReposOf } from "../layoutI/model";
import { ConversationScreen, WorkerScreen } from "./ConversationScreen";
import { FoldH } from "./FoldH";
import { NavStack } from "./NavStack";
import { PhoneH } from "./PhoneH";
import { ProjectScreen } from "./ProjectScreen";
import { NoSessionsH, RootList, needRowTitle } from "./RootList";
import { LeaderRow, type AskControls } from "./rows";
import { useScrollEdgeKey } from "./useScrollEdge";

const noop = () => {};

const EMPTY_ASKS: AskControls = {
  askOf: () => undefined,
  held: () => false,
  answered: () => false,
  expanded: null,
  toggle: noop,
  collapse: noop,
};

function ScrollEdgeKeyProbe() {
  const { edge } = useScrollEdgeKey("k");
  return <span data-edge={String(edge)} />;
}

function renderWithDemo(node: ReactNode): string {
  return renderToStaticMarkup(
    <Demo scenario={SCENARIOS.default}>
      <LiveRegionProvider>{node}</LiveRegionProvider>
    </Demo>,
  );
}

describe("layoutH components", () => {
  it("renders RootList from buildHomeModel with toolbar, 待处理 cap + overflow, Fire Keeper filament, machines, task ring, and single solid 新建任务", () => {
    const emptyHtml = renderToStaticMarkup(<NoSessionsH onDispatch={noop} />);
    expect(emptyHtml).toContain("还没有会话");
    expect(emptyHtml).toContain("新建任务");

    const rootHtml = renderWithDemo(
      <RootList
        asks={EMPTY_ASKS}
        onOpenFireKeeper={noop}
        onJumpAsk={noop}
        onOpenDecision={noop}
        onOpenProject={noop}
        onOpenSession={noop}
        onOpenSolo={noop}
        onOpenMachine={noop}
        onDispatch={noop}
        onManage={noop}
        onOpenPlugins={noop}
      />,
    );
    expect(rootHtml).toContain("data-root-list=");
    expect(rootHtml).toContain("bg-tray");
    expect(rootHtml).toContain("Bonfire");
    expect(rootHtml).toContain("Fire Keeper");
    expect(rootHtml).toContain("data-hearth-filament=");
    expect(rootHtml).toContain("待处理");
    expect(rootHtml).toContain("还有 ");
    expect(rootHtml).toContain("回答");
    expect(rootHtml).toContain("acme-api");
    expect(rootHtml).toContain("data-task-ring=");
    expect(rootHtml).toContain("其他会话");
    expect(rootHtml).toContain("data-card=");
    expect(rootHtml).toContain('aria-label="管理"');
    expect(rootHtml).toContain('aria-label="my-mac 详情"');
    // Old 3 top-right icons (派活给一个 Keeper / 新建会话) are gone; single solid 「新建任务」 lives bottom-right.
    expect(rootHtml).not.toContain('aria-label="交给一个 Keeper"');
    expect(rootHtml).not.toContain('aria-label="新建会话"');
    expect(rootHtml).toContain("新建任务");

    // When a safe once-scoped command permission sits in the top 3, quick allow renders as a light button.
    const quickAllowSnap = SCENARIOS.default.snapshot();
    quickAllowSnap.sessions = quickAllowSnap.sessions.map((s) =>
      s.id === "codex:w-login-1" ? { ...s, updatedAt: quickAllowSnap.now - 30 * 60_000 } : s,
    );
    const quickAllowHtml = renderToStaticMarkup(
      <Demo scenario={{ title: "quick-allow", snapshot: () => quickAllowSnap }}>
        <LiveRegionProvider>
          <RootList
            asks={EMPTY_ASKS}
            onOpenFireKeeper={noop}
            onJumpAsk={noop}
            onOpenDecision={noop}
            onOpenProject={noop}
            onOpenSession={noop}
            onOpenSolo={noop}
            onOpenMachine={noop}
            onDispatch={noop}
            onManage={noop}
            onOpenPlugins={noop}
          />
        </LiveRegionProvider>
      </Demo>,
    );
    expect(quickAllowHtml).toContain("允许这一次");
  });

  it("renders ProjectScreen with Keeper first, live Leaders, folded completed Leaders, and ledger/task links", () => {
    const snap = SCENARIOS.default.snapshot();
    snap.sessions = snap.sessions.map((s) => (s.id === "grok:l-ci" ? { ...s, ended: true, attention: "quiet" } : s));
    const repo = treeReposOf(snap).find((r) => r.project === "acme-api" && r.leaders.some((l) => l.id === "grok:l-ci"));
    expect(repo).toBeDefined();
    if (!repo) return;

    const projectHtml = renderWithDemo(
      <Demo scenario={{ title: "with-ended", snapshot: () => snap }}>
        <ProjectScreen
          repo={repo}
          asks={EMPTY_ASKS}
          onBack={noop}
          onOpenSession={noop}
          onOpenNoSmith={noop}
          onOpenProjectTab={noop}
        />
      </Demo>,
    );
    expect(projectHtml).toContain("acme-api");
    expect(projectHtml).toContain("Keeper");
    expect(projectHtml).not.toContain("新任务");
    expect(projectHtml).toContain("已完成 1");
    expect(projectHtml).toContain("账本");
    expect(projectHtml).toContain("任务");
    expect(projectHtml).not.toMatch(/["\s]divide-y["\s]/);
  });

  it("renders NavStack with covered layer mounted as inert and hidden underneath top frame", () => {
    const stackHtml = renderToStaticMarkup(
      <NavStack
        frames={[
          { key: "root", node: <div>root-content</div> },
          { key: "child", node: <div>child-content</div> },
        ]}
        onPop={noop}
      />,
    );
    expect(stackHtml).toContain("root-content");
    expect(stackHtml).toContain("child-content");
    expect(stackHtml).toContain('aria-hidden="true"');
    expect(stackHtml).toContain("invisible");
    expect(stackHtml).toContain("shadow-dialog");
  });

  it("shows a start composer below the ended Keeper's resume action on phone", () => {
    const html = renderToStaticMarkup(
      <Demo scenario={SCENARIOS["no-smith"]}>
        <LiveRegionProvider>
          <PhoneH initial={{ page: "agents", project: "web-shop", openSmith: true }} />
        </LiveRegionProvider>
      </Demo>,
    );
    expect(html).toMatch(/恢复会话[\s\S]*<textarea[^>]+placeholder="跟 Keeper 说要做什么（会在 .+ 上开一个）"/u);
    // The composer's send is the one primary (1.6); 恢复会话 steps back to secondary.
    expect(html).toMatch(/<button[^>]*class="[^"]*bg-control [^"]*"[^>]*>(?:(?!<\/button>)[\s\S])*恢复会话/u);
  });

  it("renders ConversationScreen (phone 44 px header, single ⋯, Leader workers sub-bar) and read-only WorkerScreen with 接管", () => {
    const leaderHtml = renderWithDemo(
      <ConversationScreen
        sessionId="claude:l-login"
        backLabel="acme-api"
        asks={EMPTY_ASKS}
        safeTop
        safeBottom
        onBack={noop}
        onOpenSession={noop}
        onOpenWorker={noop}
        onOpenProject={noop}
      />,
    );
    expect(leaderHtml).toContain("data-phone-session-header=");
    expect(leaderHtml).toContain("acme-api · Leader");
    expect(leaderHtml).toContain("data-workers-subbar=");
    expect(leaderHtml).toContain("Worker");
    expect(leaderHtml).toContain('aria-label="修登录超时的更多操作"');
    expect(leaderHtml).not.toContain('aria-label="清单与改动"');

    const workerHtml = renderWithDemo(
      <WorkerScreen
        workerId="codex:w-login-1"
        backLabel="修登录超时"
        safeTop
        safeBottom
        onBack={noop}
      />,
    );
    expect(workerHtml).toContain("修登录超时 的 Worker · 只读");
    expect(workerHtml).toContain(">接管<");
  });

  it("renders PhoneH on Root by default and FoldH split pane with RootList + right conversation", () => {
    const phoneHtml = renderWithDemo(<PhoneH initial={{ page: "fire-keeper" }} />);
    expect(phoneHtml).toContain("data-root-list=");
    expect(phoneHtml).toContain("待处理");

    const leader = SCENARIOS.default.snapshot().sessions.find((s) => s.role === "leader" && !s.ended);
    expect(leader).toBeDefined();
    if (leader) {
      const rowHtml = renderWithDemo(<LeaderRow leader={leader} asks={EMPTY_ASKS} look="inset" onOpen={noop} />);
      expect(rowHtml).toContain(`data-row="${leader.id}"`);
    }

    const foldHtml = renderWithDemo(<FoldH initial={{ page: "agents", session: "claude:l-login" }} />);
    expect(foldHtml).toContain("data-root-list=");
    expect(foldHtml).toContain("bg-surface-sunken");
    expect(foldHtml).toContain("bg-bg");
    expect(foldHtml).toContain("修登录超时");
  });

  it("keeps SubPage header hairline off at scroll top and includes 电脑 list inside ManagePage when requested", () => {
    const probeHtml = renderToStaticMarkup(<ScrollEdgeKeyProbe />);
    expect(probeHtml).toContain('data-edge="false"');

    const subHtml = renderToStaticMarkup(
      <SubPage title="设置" onBack={noop} short>
        <div>内容</div>
      </SubPage>,
    );
    expect(subHtml).toMatch(/<header[^>]*border-transparent/);
    expect(subHtml).toContain("focus-visible:ring-inset");
    expect(subHtml).toContain("data-safe-top");

    const manageHtml = renderWithDemo(<ManagePage onBack={noop} short={false} onOpenMachine={noop} />);
    expect(manageHtml).toContain("motion-fade");
    expect(manageHtml).toContain("电脑");
  });

  it("does not offer the placeholder new-session action in ManagePage", () => {
    const html = renderWithDemo(<ManagePage onBack={noop} short={false} />);
    expect(html).not.toContain('aria-label="自己开一个会话"');
  });

  it("applies layout H touch target, fold split, non-overlapping header gaps, and single-scroll ProjectPage sheet ergonomics", () => {
    const scenario = SCENARIOS.default.snapshot();
    const firstRepo = treeReposOf(scenario)[0]!;
    const rootHtml = renderWithDemo(
      <RootList asks={EMPTY_ASKS} onOpenFireKeeper={noop} onOpenProject={noop} onOpenSolo={noop} onJumpAsk={noop} onOpenSession={noop} onDispatch={noop} onManage={noop} onOpenPlugins={noop} />,
    );
    expect(rootHtml).toContain("gap-2");

    const foldHtml = renderWithDemo(<FoldH />);
    expect(foldHtml).toContain("w-72 shrink-0 flex-col border-r border-border bg-surface-sunken lg:w-80");

    const projHtml = renderWithDemo(
      <ProjectScreen repo={firstRepo} asks={EMPTY_ASKS} onBack={noop} onOpenSession={noop} onOpenNoSmith={noop} onOpenProjectTab={noop} />,
    );
    expect(projHtml).toContain("pointer-coarse:after:-inset-y-1");

    const projectId = scenario.projects[0]!.id;
    const sheetProjHtml = renderWithDemo(<ProjectPage projectId={projectId} mode="tab" inSheet onOpenSession={noop} />);
    expect(sheetProjHtml).toContain(scenario.projects[0]!.name);
    expect(sheetProjHtml).not.toContain("overflow-y-auto");

    const pageProjHtml = renderWithDemo(<ProjectPage projectId={projectId} mode="page" onBack={noop} onOpenSession={noop} />);
    expect(pageProjHtml).toContain("overflow-y-auto");
  });

  it("shows 草稿 mark only for non-empty trimmed session drafts", () => {
    const htmlWithDraft = renderWithDemo(
      <Demo
        scenario={{
          title: "draft-mark",
          snapshot: () => {
            const snap = SCENARIOS.default.snapshot();
            snap.sessions = snap.sessions.map((s) => {
              if (s.id === "grok:l-ci") return { ...s, draft: { text: "加一个重试开关", deviceName: "my-phone", at: snap.now } };
              if (s.id === "claude:s-plan") return { ...s, draft: { text: "   ", deviceName: "my-phone", at: snap.now } };
              return s;
            });
            return snap;
          },
        }}
      >
        <RootList
          asks={EMPTY_ASKS}
          onOpenFireKeeper={noop}
          onJumpAsk={noop}
          onOpenProject={noop}
          onOpenSession={noop}
          onOpenSolo={noop}
          onDispatch={noop}
          onManage={noop}
          onOpenPlugins={noop}
        />
      </Demo>,
    );
    expect(htmlWithDraft.match(/data-need-you="grok:l-ci"[\s\S]*?<\/li>/u)?.[0]).toContain("data-draft-mark=");
    expect(htmlWithDraft.match(/data-need-you="claude:s-plan"[\s\S]*?<\/li>/u)?.[0] ?? "").not.toContain("data-draft-mark=");
    expect(htmlWithDraft).toContain("草稿");
  });

  it("shows 其他会话 row for a machine whose only solo session is troubled-but-ended and on non-ledger hubs (item 6)", () => {
    const snap = SCENARIOS.default.snapshot();
    snap.projects = [];
    snap.machines = [{ ...snap.machines[0]!, id: "m-solo", name: "solo-box", online: true }];
    snap.envs = [{ ...snap.envs[0]!, machineId: "m-solo", machineName: "solo-box", envId: "native" }];
    snap.sessions = [
      {
        ...snap.sessions.find((s) => s.role === "solo")!,
        id: "m-solo/native/s-interrupted",
        machineId: "m-solo",
        envId: "native",
        machine: "solo-box",
        title: "其他会话中的中断任务",
        ended: true,
        attention: "waiting",
        trouble: { kind: "interrupted", sinceMs: snap.now - 10_000, parentTold: false, step: 1 },
      },
    ];
    snap.details = {};

    const html = renderToStaticMarkup(
      <Demo scenario={{ title: "troubled-solo", snapshot: () => snap }}>
        <LiveRegionProvider>
          <RootList
            asks={EMPTY_ASKS}
            onOpenFireKeeper={noop}
            onJumpAsk={noop}
            onOpenProject={noop}
            onOpenSession={noop}
            onOpenSolo={noop}
            onDispatch={noop}
            onManage={noop}
            onOpenPlugins={noop}
          />
        </LiveRegionProvider>
      </Demo>,
    );
    expect(html).toContain('data-solo-branch="m-solo/native"');
    expect(html).toContain("其他会话 1");

    // Non-ledger hub with an ungrouped leader session also counts consistently in 独行.
    const legacySnap = {
      ...snap,
      hub: { ...snap.hub, caps: { ...snap.hub.caps, ledger: false } },
      sessions: [
        {
          ...snap.sessions[0]!,
          id: "m-solo/native/s-legacy",
          role: "leader" as const,
          project: "",
          projectId: undefined,
          ended: false,
          trouble: undefined,
          attention: "quiet" as const,
        },
      ],
    };
    const legacyHtml = renderToStaticMarkup(
      <Demo scenario={{ title: "legacy-solo", snapshot: () => legacySnap }}>
        <LiveRegionProvider>
          <RootList
            asks={EMPTY_ASKS}
            onOpenFireKeeper={noop}
            onJumpAsk={noop}
            onOpenProject={noop}
            onOpenSession={noop}
            onOpenSolo={noop}
            onDispatch={noop}
            onManage={noop}
            onOpenPlugins={noop}
          />
        </LiveRegionProvider>
      </Demo>,
    );
    expect(legacyHtml).toContain("其他会话 1");
  });

  it("matches project error rollup copy (「出错」 / 「出错 · N 项待处理」), keeps TaskRing ember while working, never falls back to raw keys, and hides quick-allow on destructive commands (items 7, 12, 13, 16)", () => {
    const snap = SCENARIOS.default.snapshot();
    // Make acme-api have an error rollup (failed worker) AND waiting sessions AND a working session with todos.
    snap.sessions = snap.sessions.map((s) => {
      if (s.id === "claude:l-login") {
        return {
          ...s,
          attention: "working",
          workers: { total: 2, working: 1, waiting: 0, failed: 1 },
          todos: [
            { text: "步 1", status: "done" },
            { text: "步 2", status: "in_progress" },
          ],
        };
      }
      return s;
    });
    // Mark grok:l-ci's interaction as destructive to verify no quick-allow button on home.
    snap.details = {
      ...snap.details,
      "grok:l-ci": {
        queued: [],
        background: [],
        turns: [
          {
            id: "t-destr",
            cause: "you",
            prompt: "删库",
            startedAt: snap.now - 60_000,
            state: "running",
            blocks: [
              {
                kind: "interaction",
                id: "b-destr-home",
                interaction: {
                  id: "ix-destr-home",
                  kind: "permission",
                  state: "pending",
                  tool: "shell",
                  summary: "drop database prod",
                  scopes: ["once"],
                  destructive: true,
                },
              },
            ],
          },
        ],
      },
    };

    const html = renderToStaticMarkup(
      <Demo scenario={{ title: "error-rollup-and-ember", snapshot: () => snap }}>
        <LiveRegionProvider>
          <RootList
            asks={EMPTY_ASKS}
            onOpenFireKeeper={noop}
            onJumpAsk={noop}
            onOpenProject={noop}
            onOpenSession={noop}
            onOpenSolo={noop}
            onDispatch={noop}
            onManage={noop}
            onOpenPlugins={noop}
          />
        </LiveRegionProvider>
      </Demo>,
    );
    // Item 12: error rollup + waiting shows 「出错 · N 项待处理」 (not just 「N 项待处理」).
    expect(html).toContain("出错 · ");
    // Item 13: TaskRing is ember (data-active="true") while project has a working session even when rollup mark is error.
    expect(html).toContain('data-task-ring="" data-active="true"');
    // Item 16: destructive command never gets one-tap 「允许这一次」 on home.
    expect(html).not.toContain('aria-label="允许这一次，CI 提速到 5 分钟内"');

    // Error-only project (no waiting items) shows plain 「出错」.
    const errorOnlySnap = SCENARIOS.default.snapshot();
    errorOnlySnap.sessions = errorOnlySnap.sessions.map((s) =>
      s.id === "claude:l-login"
        ? { ...s, attention: "quiet", escalation: undefined, workers: { total: 1, working: 0, waiting: 0, failed: 1 } }
        : { ...s, attention: "quiet", escalation: undefined, trouble: undefined },
    );
    errorOnlySnap.details = {};
    const errorOnlyHtml = renderToStaticMarkup(
      <Demo scenario={{ title: "error-only", snapshot: () => errorOnlySnap }}>
        <LiveRegionProvider>
          <RootList
            asks={EMPTY_ASKS}
            onOpenFireKeeper={noop}
            onJumpAsk={noop}
            onOpenProject={noop}
            onOpenSession={noop}
            onOpenSolo={noop}
            onDispatch={noop}
            onManage={noop}
            onOpenPlugins={noop}
          />
        </LiveRegionProvider>
      </Demo>,
    );
    expect(errorOnlyHtml).toContain(">出错<");
    expect(errorOnlyHtml).not.toContain("出错 ·");

    // Item 7: needRowTitle never falls back to raw machine/env/id keys.
    expect(
      needRowTitle(
        snap,
        { targetSessionId: "m-9/native/raw-session-id", kind: "question", since: 1, canAllowOnce: false },
        undefined,
      ),
    ).toBe("会话");
  });
});
