import type { ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { Demo } from "@/dev/gallery/Demo";
import { LiveRegionProvider } from "@/ui/LiveRegion";

import { ManagePage, SubPage } from "../ManagePage";
import { FoldH } from "./FoldH";
import { NoSessionsH, PhoneHome } from "./Home";
import { Rise } from "./Rise";
import { NavSidebar } from "./Sidebar";
import { FIRE_KEEPER_PAGE, HOME_PAGE, TopBar } from "./TopBar";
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
  it("renders TopBar with 44 px bar height, capsule motion tokens, and edge border transitions", () => {
    const restHtml = renderWithDemo(
      <TopBar page={FIRE_KEEPER_PAGE} onPage={noop} onSidebar={noop} onNewChat={noop} onDispatch={noop} homeDot={false} />,
    );
    expect(restHtml).toContain("data-top-bar=");
    expect(restHtml).toContain("border-transparent");
    expect(restHtml).toContain("h-11");
    expect(restHtml).toContain("size-ctl-md");
    expect(restHtml).toContain("p-0.5");
    expect(restHtml).toContain("shadow-thumb");
    expect(restHtml).toContain("duration-slow ease-spring");
    expect(restHtml).toContain("size-ctl-sm");
    expect(restHtml).toContain("h-ctl-sm");
    expect(restHtml).not.toContain("pointer-coarse:");
    expect(restHtml).not.toContain("data-agents-dot");
    expect(restHtml).toContain("focus-visible:-outline-offset-2");

    const edgeHtml = renderWithDemo(
      <TopBar page={HOME_PAGE} onPage={noop} onNewChat={noop} onDispatch={noop} homeDot edge />,
    );
    expect(edgeHtml).toContain("border-border");
    expect(edgeHtml).toContain("data-agents-dot");
    expect(edgeHtml).toContain("bg-waiting");
  });

  it("applies 4 px rise and 50 ms stagger capped at 250 ms in Rise", () => {
    const beforeHtml = renderToStaticMarkup(
      <Rise arrived={false} index={2}>
        <span>block</span>
      </Rise>,
    );
    expect(beforeHtml).toContain("translate-y-1 opacity-0");
    expect(beforeHtml).not.toContain("transition-delay");

    const thirdHtml = renderToStaticMarkup(
      <Rise arrived index={3}>
        <span>block</span>
      </Rise>,
    );
    expect(thirdHtml).toContain("transition duration-base ease-out");
    expect(thirdHtml).toContain("transition-delay:150ms");

    const cappedHtml = renderToStaticMarkup(
      <Rise arrived index={9}>
        <span>block</span>
      </Rise>,
    );
    expect(cappedHtml).toContain("transition-delay:250ms");
  });

  it("renders NavSidebar with sunken surface, SectionHeaders, and pinned footer separator", () => {
    const html = renderWithDemo(<NavSidebar onRoute={noop} />);
    expect(html).toContain("bg-surface-sunken");
    expect(html).toContain("项目");
    expect(html).toContain("电脑");
    expect(html).toContain("管理");
    expect(html).toContain('role="separator"');
  });

  it("renders PhoneHome and NoSessionsH without Card/divide-y wrappers", () => {
    const emptyHtml = renderToStaticMarkup(<NoSessionsH onDispatch={noop} />);
    expect(emptyHtml).toContain("还没有会话");
    expect(emptyHtml).toContain("派活");

    const homeHtml = renderWithDemo(
      <PhoneHome asks={EMPTY_ASKS} onOpen={noop} onOpenProjectChat={noop} onSolo={noop} onDispatch={noop} />,
    );
    expect(homeHtml).toContain("acme-api");
    expect(homeHtml).toContain("修登录超时");
    expect(homeHtml).toContain("独行");
    expect(homeHtml).not.toMatch(/\sdata-card(?:=|[\s>])/);
    expect(homeHtml).not.toMatch(/["\s]divide-y["\s]/);

    const withEndedHtml = renderWithDemo(
      <Demo
        scenario={{
          title: "with-ended",
          snapshot: () => {
            const snap = SCENARIOS.default.snapshot();
            snap.sessions = snap.sessions.map((s) => (s.id === "grok:l-ci" ? { ...s, ended: true, attention: "quiet" } : s));
            return snap;
          },
        }}
      >
        <PhoneHome asks={EMPTY_ASKS} onOpen={noop} onOpenProjectChat={noop} onSolo={noop} onDispatch={noop} />
      </Demo>,
    );
    expect(withEndedHtml).toContain("已完成 1");
  });

  it("renders LeaderRow cleanly and renders FoldH split pane with sunken drawer and tree", () => {
    const leader = SCENARIOS.default.snapshot().sessions.find((s) => s.role === "leader" && !s.ended);
    expect(leader).toBeDefined();
    if (leader) {
      const rowHtml = renderWithDemo(<LeaderRow leader={leader} asks={EMPTY_ASKS} onOpen={noop} />);
      expect(rowHtml).toContain(`data-row="${leader.id}"`);
      expect(rowHtml).toContain("rounded-md");
    }

    const foldHtml = renderWithDemo(<FoldH initial={{ page: "agents" }} />);
    expect(foldHtml).toContain("bg-surface-sunken");
    expect(foldHtml).toContain("bg-scrim");
    expect(foldHtml).toContain("bg-bg");
    expect(foldHtml).toContain("aria-orientation=\"vertical\"");
    expect(foldHtml).toContain("text-waiting-text");
  });

  it("keeps SubPage header hairline off at scroll top, insets back ring, and wraps ManagePage with motion-fade", () => {
    const probeHtml = renderToStaticMarkup(<ScrollEdgeKeyProbe />);
    expect(probeHtml).toContain('data-edge="false"');

    const subHtml = renderToStaticMarkup(
      <SubPage title="设置" onBack={noop} short>
        <div>内容</div>
      </SubPage>,
    );
    expect(subHtml).toMatch(/<header[^>]*border-transparent/);
    expect(subHtml).toContain("focus-visible:-outline-offset-2");

    const manageHtml = renderWithDemo(<ManagePage onBack={noop} short={false} />);
    expect(manageHtml).toContain("motion-fade");
  });
});
