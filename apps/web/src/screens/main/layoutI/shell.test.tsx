import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { DesktopFrame } from "@/desktop/DesktopFrame";
import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { SpaceSwitcher, type SpaceSwitcherEntry } from "@/spaces/SpaceSwitcher";

import { IInspector } from "./Inspector";
import { initialLayout, splitWith } from "./layout";
import { reposOf } from "./model";
import { RepoSidebar } from "./Sidebar";
import { Workspace } from "./Workspace";

function makeTransport() {
  return new FakeTransport(SCENARIOS.default);
}

describe("Layout I shell & desktop title bar", () => {
  it("renders RepoSidebar with sunken surface, inset ctl-row items, and settings pinned at bottom", () => {
    const transport = makeTransport();
    const html = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <RepoSidebar view={{ kind: "fire-keeper" }} onView={() => {}} onNewSession={() => {}} />
      </TransportProvider>,
    );
    expect(html).toContain("bg-surface-sunken");
    expect(html).toContain("w-56");
    expect(html).toContain("min-h-ctl-row");
    expect(html).toContain("mx-2");
    expect(html).toContain("text-base");
    expect(html).toContain("px-3 pt-4 pb-1");
    expect(html).toContain("新建会话");
    expect(html).toContain("设置");
  });

  it("merges Workspace header + tabs into a single 44 px bar with quiet tabs and inset split ring", () => {
    const transport = makeTransport();
    const snap = SCENARIOS.default.snapshot();
    const repo = reposOf(snap).find((r) => r.project === "acme-api");
    if (!repo) throw new Error("missing acme-api repo");
    const leaderId = repo.leaders[0]?.id;
    if (!leaderId) throw new Error("missing leader");

    const singleHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <Workspace
          repo={repo}
          layout={initialLayout(leaderId)}
          onLayout={() => {}}
          asks={{ expanded: null, askOf: () => undefined, held: () => false, answered: () => false, toggle: () => {}, collapse: () => {} }}
          inspector={false}
          onInspector={() => {}}
          onDispatch={() => {}}
        />
      </TransportProvider>,
    );
    expect(singleHtml).toContain("h-11");
    expect(singleHtml).toContain("h-ctl-sm");
    expect(singleHtml).toContain("bg-selected");
    expect(singleHtml).toContain("motion-fade");
    expect(singleHtml).toMatch(/<header[^>]*border-transparent/);
    expect(singleHtml).toContain("max-w-48");
    expect(singleHtml).toContain("px-2 pointer-coarse:pr-8");
    expect(singleHtml).toContain("focus-visible:-outline-offset-2");
    expect(singleHtml).not.toContain("ring-focus/40");

    const splitLayout = splitWith(initialLayout(leaderId), "smith", "right");
    if (!splitLayout) throw new Error("expected split layout");
    const splitHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <Workspace
          repo={repo}
          layout={splitLayout}
          onLayout={() => {}}
          asks={{ expanded: null, askOf: () => undefined, held: () => false, answered: () => false, toggle: () => {}, collapse: () => {} }}
          inspector
          onInspector={() => {}}
          onDispatch={() => {}}
        />
      </TransportProvider>,
    );
    expect(splitHtml).toContain("ring-1");
    expect(splitHtml).toContain("ring-focus/40");
  });

  it("renders IInspector on a sunken 332 px panel with 44 px segmented header", () => {
    const transport = makeTransport();
    const snap = SCENARIOS.default.snapshot();
    const leader = snap.sessions.find((s) => s.role === "leader");
    if (!leader) throw new Error("missing leader session");

    const html = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <IInspector session={leader} onOpen={() => {}} onClose={() => {}} />
      </TransportProvider>,
    );
    expect(html).toContain("w-83");
    expect(html).toContain("bg-surface-sunken");
    expect(html).toContain("h-11");
    expect(html).toContain("motion-fade");
    expect(html).toContain("border-transparent");
    expect(html).toContain("队伍与任务");
    expect(html).toContain("改动");
    expect(html).toContain("账本");
  });

  it("renders DesktopFrame sunken title bar with toolbar space pills and sm ghost 本机 button", () => {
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
    expect(html).toContain("bg-surface-sunken");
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
});
