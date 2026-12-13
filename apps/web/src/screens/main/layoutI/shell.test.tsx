import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { DesktopFrame } from "@/desktop/DesktopFrame";
import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { LocalMachine } from "@/model/localMachine";
import { SpaceSwitcher, type SpaceSwitcherEntry } from "@/spaces/SpaceSwitcher";

import { LiveRegionProvider } from "@/ui/LiveRegion";

import { IInspector } from "./Inspector";
import { treeReposOf } from "./model";
import { SessionPane, SmithPane } from "./Panes";
import { RepoSidebar } from "./Sidebar";
import { TitlebarNeeds } from "./TitlebarNeeds";

function makeTransport() {
  return new FakeTransport(SCENARIOS.default);
}

describe("Layout I shell & desktop title bar", () => {
  it("renders RepoSidebar as a 248 px task sidebar with 新建任务, Fire Keeper, 本机 projects/tasks, 已完成, 其他会话, 其他电脑 and 设置 (layout 13.2)", () => {
    const transport = makeTransport();
    const html = renderToStaticMarkup(
      <LocalMachine value={{ spaceId: "test", machineId: "m-1" }}>
        <TransportProvider transport={transport}>
          <RepoSidebar
            view={{ kind: "local" }}
            onView={() => {}}
            onNewTask={() => {}}
          />
        </TransportProvider>
      </LocalMachine>,
    );
    expect(html).toContain("bg-surface");
    expect(html).toContain("w-62");
    expect(html).toContain("min-h-ctl-row");
    expect(html).toContain("mx-2");
    expect(html).toContain("text-base");
    expect(html).toContain("新建任务");
    expect(html).toContain("Fire Keeper");
    expect(html).not.toContain("data-need-you=");
    expect(html).toContain("本机");
    expect(html).toContain("其他电脑");
    expect(html).toContain("acme-api");
    expect(html).toContain("修登录超时");
    expect(html).toContain("其他会话");
    expect(html).toContain("设置");

    const withEndedLeader = new FakeTransport({
      title: "with-ended",
      snapshot: () => {
        const snap = SCENARIOS.default.snapshot();
        snap.sessions = snap.sessions.map((s) =>
          s.id === "claude:l-login" ? { ...s, ended: true, finishedAt: snap.now - 1000, attention: "archived" } : s,
        );
        return snap;
      },
    });
    const endedHtml = renderToStaticMarkup(
      <LocalMachine value={{ spaceId: "test", machineId: "m-1" }}>
        <TransportProvider transport={withEndedLeader}>
          <RepoSidebar
            view={{ kind: "local" }}
            onView={() => {}}
            onNewTask={() => {}}
          />
        </TransportProvider>
      </LocalMachine>,
    );
    expect(endedHtml).toContain("已完成 1");
  });

  it("renders SmithPane and SessionPane with a 44 px breadcrumb bar, folded Worker disclosure, and no tab strip or LeaderBoard", () => {
    const transport = makeTransport();
    const snap = SCENARIOS.default.snapshot();
    const repo = treeReposOf(snap).find((r) => r.project === "acme-api");
    if (!repo) throw new Error("missing acme-api repo");
    const leader = repo.leaders[0];
    if (!leader) throw new Error("missing leader");

    const smithHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <LiveRegionProvider>
          <SmithPane repo={repo} inspector={false} onInspector={() => {}} onOpen={() => {}} />
        </LiveRegionProvider>
      </TransportProvider>,
    );
    expect(smithHtml).toContain("h-11");
    expect(smithHtml).toContain("acme-api");
    expect(smithHtml).toContain("Keeper · Claude Code · my-mac");
    expect(smithHtml).not.toContain("新任务");
    expect(smithHtml).not.toContain('role="tablist"');
    expect(smithHtml).not.toContain("Leader 面板");

    const leaderHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <LiveRegionProvider>
          <SessionPane session={leader} onWorker={() => {}} onOpen={() => {}} onOpenSmith={() => {}} />
        </LiveRegionProvider>
      </TransportProvider>,
    );
    expect(leaderHtml).toContain("min-h-11");
    expect(leaderHtml).toContain("border-transparent");
    expect(leaderHtml).toContain("acme-api");
    expect(leaderHtml).toContain("修登录超时");
    expect(leaderHtml).toContain("Leader · Claude Code");
    expect(leaderHtml).not.toContain(">回 Keeper<");
    expect(leaderHtml).not.toContain(">中断<");
    expect(leaderHtml).toContain("展开");
    expect(leaderHtml).toContain("2 个 Worker · 1 个待处理 · 1 个工作中");
    expect(leaderHtml).not.toContain('role="tablist"');
  });

  it("renders IInspector on a 340 px card panel: session gets 任务 and 改动 tabs (no 团队 tab); Keeper gets project tabs", () => {
    const transport = makeTransport();
    const snap = SCENARIOS.default.snapshot();
    const leader = snap.sessions.find((s) => s.role === "leader");
    const repo = treeReposOf(snap).find((r) => r.project === "acme-api");
    if (!leader || !repo) throw new Error("missing leader/repo fixture");

    const leaderHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <IInspector session={leader} onOpen={() => {}} onClose={() => {}} />
      </TransportProvider>,
    );
    expect(leaderHtml).toContain("w-85");
    expect(leaderHtml).toContain("bg-surface");
    expect(leaderHtml).toContain("h-11");
    expect(leaderHtml).toContain("motion-fade");
    expect(leaderHtml).toContain("border-transparent");
    expect(leaderHtml).toContain("任务");
    expect(leaderHtml).not.toContain(">团队<");
    expect(leaderHtml).toContain("改动");
    expect(leaderHtml).toContain("data-task-list=");
    expect(leaderHtml).not.toContain("队伍与任务");

    const projectHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <IInspector project={repo} onOpen={() => {}} onClose={() => {}} />
      </TransportProvider>,
    );
    expect(projectHtml).toContain('aria-label="检视：acme-api"');
    expect(projectHtml).toContain("w-85");
    expect(projectHtml).toContain("项目");
  });

  it("shows a start composer below the ended Keeper's resume action", () => {
    const transport = new FakeTransport(SCENARIOS["no-smith"]);
    const repo = treeReposOf(transport.getSnapshot()).find((r) => r.project === "web-shop")!;
    const html = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <LiveRegionProvider>
          <SmithPane repo={repo} inspector={false} onInspector={() => {}} onOpen={() => {}} />
        </LiveRegionProvider>
      </TransportProvider>,
    );
    expect(html).toMatch(/恢复会话[\s\S]*<textarea[^>]+placeholder="跟 Keeper 说要做什么（会在 .+ 上开一个）"/u);
    // The composer's send is the one primary (1.6); 恢复会话 steps back to secondary.
    expect(html).toMatch(/<button[^>]*class="[^"]*bg-control [^"]*"[^>]*>(?:(?!<\/button>)[\s\S])*恢复会话/u);
  });

  it("renders DesktopFrame titlebar controls, shows TitlebarNeeds when pending, and hides 本机 when online (layout 13.3)", () => {
    const personal: SpaceSwitcherEntry = { id: "personal", name: "个人空间", icon: "laptop", color: "blue", hasWaiting: false };
    const work: SpaceSwitcherEntry = { id: "work", name: "团队空间", icon: "work", color: "teal", hasWaiting: true };
    const healthyHtml = renderToStaticMarkup(
      <DesktopFrame
        platform="mac"
        localStatus="online"
        onLocal={() => {}}
        trailing={
          <TitlebarNeeds
            needs={[
              {
                key: "w1:perm",
                kind: "approval",
                label: "待批准",
                title: "写迁移脚本",
                taskId: "t1",
                taskTitle: "重构 auth",
                sessionId: "w1",
                isWorker: true,
                since: 100,
              },
            ]}
            onSelect={() => {}}
          />
        }
        switcher={
          <SpaceSwitcher
            variant="toolbar"
            snapshot={{ active: personal, visible: [personal, work] }}
            onSelect={() => {}}
            onAdd={() => {}}
          />
        }
      >
        <div>body</div>
      </DesktopFrame>,
    );
    expect(healthyHtml).toContain('<header data-desktop-toolbar="" class="bg-tray text-text">');
    expect(healthyHtml).toContain("h-ctl-sm");
    expect(healthyHtml).toContain("bg-selected");
    expect(healthyHtml).toContain("个人空间");
    expect(healthyHtml).toContain("团队空间");
    expect(healthyHtml).toContain('data-space-dot="work"');
    expect(healthyHtml).toContain("待处理");
    expect(healthyHtml).not.toContain("data-desktop-local-btn=");

    const offlineHtml = renderToStaticMarkup(
      <DesktopFrame platform="mac" localStatus="offline" onLocal={() => {}}>
        <div>body</div>
      </DesktopFrame>,
    );
    expect(offlineHtml).toContain("data-desktop-local-btn=");
    expect(offlineHtml).toContain("本机");
  });

  it("restores --tw-outline-style in tokens.css @utility outline-2 so focus-visible rings stay visible after outline-none", () => {
    const css = readFileSync(fileURLToPath(new URL("../../../styles/tokens.css", import.meta.url)), "utf8");
    expect(css).toMatch(/@utility outline-2\s*\{[^}]*--tw-outline-style:\s*solid;/);
  });

  it("renders 草稿 mark on RepoSidebar rows for non-empty drafts and skips cleared empty tombstones", () => {
    const transport = new FakeTransport({
      title: "sidebar-draft",
      snapshot: () => {
        const snap = SCENARIOS.default.snapshot();
        snap.sessions = snap.sessions.map((s) => {
          if (s.id === "claude:l-login") return { ...s, draft: { text: "补充日志", deviceName: "my-phone", at: snap.now } };
          if (s.id === "claude:s-plan") return { ...s, draft: { text: "", deviceName: "my-phone", at: snap.now } };
          return s;
        });
        return snap;
      },
    });
    // The open solo session unfolds its computer's 「其他会话」 row (layout.md 13.2).
    const html = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <RepoSidebar
          view={{ kind: "session", id: "claude:s-plan" }}
          onView={() => {}}
          onNewTask={() => {}}
        />
      </TransportProvider>,
    );
    const taskLogin = html.match(/data-task-row="t-login"[\s\S]*?<\/button>/u)?.[0];
    const soloPlan = html.match(/data-solo-session="claude:s-plan"[\s\S]*?<\/button>/u)?.[0];
    expect(taskLogin).toBeDefined();
    expect(taskLogin).toContain("data-draft-mark=");
    expect(soloPlan).toBeDefined();
    expect(soloPlan).not.toContain("data-draft-mark=");
    expect(html).toContain("草稿");
  });

  it("folds local solo sessions into one 「其他会话」 row, collapsed by default and without sidebar pending list (layout.md 13.2)", () => {
    const html = renderToStaticMarkup(
      <TransportProvider transport={makeTransport()}>
        <RepoSidebar view={{ kind: "fire-keeper" }} onView={() => {}} />
      </TransportProvider>,
    );
    const branches = [...html.matchAll(/data-solo-toggle="[^"]*"[\s\S]*?<\/button>/gu)].map((m) => m[0]);
    expect(branches.length).toBeGreaterThan(0);
    const first = branches[0]!;
    expect(first).toContain('aria-expanded="false"');
    expect(first).toContain("其他会话");
    expect(first).toContain(">5<");
    expect(first).not.toContain("data-project-avatar");
    // Closed: solo sessions are folded, and sidebar never shows pending-needs rows.
    expect(html).not.toContain('data-solo-session="claude:s-plan"');
    expect(html).not.toContain("data-need-you=");
  });

  it("leaves out the 「其他会话」 row on a computer without solo sessions", () => {
    const transport = new FakeTransport({
      title: "no-solo",
      snapshot: () => {
        const snap = SCENARIOS.default.snapshot();
        snap.sessions = snap.sessions.filter((s) => s.role !== "solo");
        return snap;
      },
    });
    const html = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <RepoSidebar view={{ kind: "fire-keeper" }} onView={() => {}} />
      </TransportProvider>,
    );
    expect(html).not.toContain("data-solo-toggle");
  });

  it("indents project tasks by +12 px (pl-3) under project rows and gates hover finish button on canFinish (layout.md 13.2)", () => {
    const withEmptyProject = new FakeTransport({
      title: "tree-hierarchy",
      snapshot: () => {
        const snap = SCENARIOS.default.snapshot();
        snap.hub.caps.taskGroups = true;
        snap.projects.push({
          id: "empty-repo",
          name: "empty-repo",
          keys: ["path:m-1/native/home/me/empty-repo"],
          locations: [{ machineId: "m-1", machineName: "my-mac", envId: "native", dir: "/home/me/empty-repo" }],
          machines: ["my-mac"],
          dirs: ["/home/me/empty-repo"],
          createdAt: snap.now - 10_000,
          rev: 1,
        });
        return snap;
      },
    });
    const html = renderToStaticMarkup(
      <LocalMachine value={{ spaceId: "test", machineId: "m-1" }}>
        <TransportProvider transport={withEmptyProject}>
          <RepoSidebar
            view={{ kind: "local" }}
            onView={() => {}}
            onFinishTask={() => {}}
            onNewTask={() => {}}
          />
        </TransportProvider>
      </LocalMachine>,
    );

    expect(html).toContain('data-project-row="acme-api"');
    expect(html).not.toContain('data-project-row="empty-repo"');
    expect(html).toContain('data-quiet-projects-toggle="m-1/native" aria-expanded="false"');
    expect(html).toMatch(/data-task-row="t-login".*其他项目 1.*其他会话/su);
    expect(html).toContain('class="flex flex-col gap-0.5 pl-3"');
    expect(html).toContain('data-task-row="t-login"');
    expect(html).toContain('data-finish-task="t-login"');

    // Legacy hub without taskGroups hides the hover finish action.
    const legacyHtml = renderToStaticMarkup(
      <LocalMachine value={{ spaceId: "test", machineId: "m-1" }}>
        <TransportProvider transport={new FakeTransport(SCENARIOS["legacy-tasks"])}>
          <RepoSidebar
            view={{ kind: "local" }}
            onView={() => {}}
            onFinishTask={() => {}}
            onNewTask={() => {}}
          />
        </TransportProvider>
      </LocalMachine>,
    );
    expect(legacyHtml).not.toContain("data-finish-task=");
  });
});
