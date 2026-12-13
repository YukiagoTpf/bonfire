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

function makeTransport() {
  return new FakeTransport(SCENARIOS.default);
}

describe("Layout I shell & desktop title bar", () => {
  it("renders RepoSidebar as a 248 px card project tree with pinned local machine, TeamTree compact, 其他会话, 其他电脑 and settings", () => {
    const transport = makeTransport();
    const html = renderToStaticMarkup(
      <LocalMachine value={{ spaceId: "test", machineId: "m-1" }}>
        <TransportProvider transport={transport}>
          <RepoSidebar
            view={{ kind: "local" }}
            expanded={{ "acme-api": true }}
            onToggleProject={() => {}}
            onView={() => {}}
            onNewSession={() => {}}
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
    expect(html).toContain("待处理");
    expect(html).toContain("本机 · my-mac");
    expect(html).toContain("其他电脑");
    expect(html).toContain('data-team-tree="compact"');
    expect(html).toContain("acme-api");
    expect(html).toContain("修登录超时");
    expect(html).toContain("其他会话");
    expect(html).toContain("重写限流中间件");
    expect(html).toContain("设置");

    const withEndedLeader = new FakeTransport({
      title: "with-ended",
      snapshot: () => {
        const snap = SCENARIOS.default.snapshot();
        snap.sessions = snap.sessions.map((s) => (s.id === "claude:l-login" ? { ...s, ended: true, attention: "quiet" } : s));
        return snap;
      },
    });
    const endedHtml = renderToStaticMarkup(
      <LocalMachine value={{ spaceId: "test", machineId: "m-1" }}>
        <TransportProvider transport={withEndedLeader}>
          <RepoSidebar
            view={{ kind: "local" }}
            expanded={{ "acme-api": true }}
            onToggleProject={() => {}}
            onView={() => {}}
            onNewSession={() => {}}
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

  it("renders IInspector on a 340 px card panel: session gets 任务、团队、改动 tabs; Keeper gets project tabs", () => {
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
    expect(leaderHtml).toContain("团队");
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

  it("renders the DesktopFrame title bar with tray and text colors and keeps its controls", () => {
    const personal: SpaceSwitcherEntry = { id: "personal", name: "个人空间", icon: "laptop", color: "blue", hasWaiting: false };
    const work: SpaceSwitcherEntry = { id: "work", name: "团队空间", icon: "work", color: "teal", hasWaiting: true };
    const html = renderToStaticMarkup(
      <DesktopFrame
        platform="mac"
        onLocal={() => {}}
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
    expect(html).toContain('<header data-desktop-toolbar="" class="bg-tray text-text">');
    expect(html).toContain("h-ctl-sm");
    expect(html).toContain("bg-selected");
    expect(html).toContain("个人空间");
    expect(html).toContain("团队空间");
    expect(html).toContain('data-space-dot="work"');
    expect(html).toContain("本机");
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
    // The open solo session unfolds its computer's 「其他会话」 row (docs/layout.md 12.1).
    const html = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <RepoSidebar
          view={{ kind: "session", id: "claude:s-plan" }}
          expanded={{ "acme-api": true }}
          onToggleProject={() => {}}
          onView={() => {}}
          onNewSession={() => {}}
        />
      </TransportProvider>,
    );
    const treeLogin = html.match(/data-tree-session="claude:l-login"[\s\S]*?<\/button>/u)?.[0];
    const treeSolo = html.match(/data-tree-session="claude:s-plan"[\s\S]*?<\/button>/u)?.[0];
    expect(treeLogin).toBeDefined();
    expect(treeLogin).toContain("data-draft-mark=");
    expect(treeSolo).toBeDefined();
    expect(treeSolo).not.toContain("data-draft-mark=");
    expect(html).toContain("草稿");
  });

  it("folds each computer's solo sessions into one project-like 「其他会话」 row, rolled up while closed (layout.md 12.1)", () => {
    const html = renderToStaticMarkup(
      <TransportProvider transport={makeTransport()}>
        <RepoSidebar view={{ kind: "fire-keeper" }} onView={() => {}} />
      </TransportProvider>,
    );
    const branches = [...html.matchAll(/data-solo-toggle="[^"]*"[\s\S]*?<\/button>/gu)].map((m) => m[0]);
    expect(branches.length).toBeGreaterThan(0);
    const first = branches[0]!;
    expect(first).toContain('aria-expanded="false"');
    expect(first).toContain("data-solo-avatar");
    expect(first).not.toContain("data-project-avatar");
    expect(first).toContain('aria-label="其他会话，5 个会话，有 2 项待处理"');
    expect(first).toContain(">2</span>");
    expect(first).toContain('data-status-mark="needs"');
    // Closed: its sessions are not listed in the tree (the asking one is still in 待处理).
    expect(html).not.toContain('data-tree-session="claude:s-plan"');
    expect(html).toContain('data-need-you="claude:s-plan"');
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
    expect(html).not.toContain("data-solo-branch");
  });

  it("puts project toggles at the trailing edge without an empty gutter, and indents TeamTree compact with a tree guide", () => {
    const withEmptyProject = new FakeTransport({
      title: "tree-hierarchy",
      snapshot: () => {
        const snap = SCENARIOS.default.snapshot();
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
            expanded={{ "acme-api": true }}
            onToggleProject={() => {}}
            onView={() => {}}
            onNewSession={() => {}}
          />
        </TransportProvider>
      </LocalMachine>,
    );

    // Expandable row puts [data-repo] before [data-project-toggle] (trailing chevron, no left gutter).
    const acmeIdx = html.indexOf('data-repo="acme-api"');
    const toggleIdx = html.indexOf('data-project-toggle="acme-api"');
    expect(acmeIdx).toBeGreaterThan(-1);
    expect(toggleIdx).toBeGreaterThan(acmeIdx);

    // Non-expandable project has no toggle button and no reserved empty w-6 gutter.
    const emptyRow = html.match(/<div class="mx-2 flex min-h-ctl-row items-center rounded-md[^"]*">(?:(?!<\/div>)[\s\S])*data-repo="empty-repo"[\s\S]*?<\/div>/u)?.[0];
    expect(emptyRow).toBeDefined();
    expect(emptyRow).not.toContain("data-project-toggle");
    expect(emptyRow).not.toContain("w-6");

    // Expanded project renders TeamTree compact inside a vertical guide rail.
    const childTree = html.match(/<div aria-label="acme-api 的任务"[^>]*>[\s\S]*?data-team-tree="compact"/u)?.[0];
    expect(childTree).toBeDefined();
    expect(childTree).toContain("ml-6 border-l border-border");
  });
});
