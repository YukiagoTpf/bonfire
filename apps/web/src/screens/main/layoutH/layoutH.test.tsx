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
import { NoSessionsH, RootList } from "./RootList";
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
  it("renders RootList from buildHomeModel with toolbar, 需要你 cap + overflow, Fire Keeper filament, machines, task ring, and single solid 派活", () => {
    const emptyHtml = renderToStaticMarkup(<NoSessionsH onDispatch={noop} />);
    expect(emptyHtml).toContain("还没有会话");
    expect(emptyHtml).toContain("派活");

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
    expect(rootHtml).toContain("需要你");
    expect(rootHtml).toContain("还有 ");
    expect(rootHtml).toContain("回答");
    expect(rootHtml).toContain("acme-api");
    expect(rootHtml).toContain("data-task-ring=");
    expect(rootHtml).toContain("独行");
    expect(rootHtml).toContain("data-card=");
    expect(rootHtml).toContain('aria-label="管理"');
    expect(rootHtml).toContain('aria-label="my-mac 详情"');
    // Old 3 top-right icons (派活给一个 Keeper / 新建会话) are gone; single solid 「派活」 lives bottom-right.
    expect(rootHtml).not.toContain('aria-label="派活给一个 Keeper"');
    expect(rootHtml).not.toContain('aria-label="新建会话"');
    expect(rootHtml).toContain("派活");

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

  it("renders ConversationScreen (Leader workers bar + inspector trigger) and read-only WorkerScreen", () => {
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
    expect(leaderHtml).toContain("acme-api");
    expect(leaderHtml).toContain("Worker");
    expect(leaderHtml).toContain("清单与改动");

    const workerHtml = renderWithDemo(
      <WorkerScreen
        workerId="codex:w-login-1"
        backLabel="修登录超时"
        safeTop
        safeBottom
        onBack={noop}
      />,
    );
    expect(workerHtml).toContain("Worker · 只读");
    expect(workerHtml).toContain("修登录超时");
  });

  it("renders PhoneH on Root by default and FoldH split pane with RootList + right conversation", () => {
    const phoneHtml = renderWithDemo(<PhoneH initial={{ page: "fire-keeper" }} />);
    expect(phoneHtml).toContain("data-root-list=");
    expect(phoneHtml).toContain("需要你");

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
});
