import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { baseSnapshot } from "@/dev/fixtures/base";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { Demo } from "@/dev/gallery/Demo";
import { TransportProvider } from "@/model/hub";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { TooltipProvider } from "@/ui/Tooltip";

import { RepoSidebar } from "../layoutI/Sidebar";
import { FireKeeperPage } from "./FireKeeperPage";
import { RootList } from "./RootList";
import type { AskControls } from "./rows";

const noop = () => {};
const EMPTY_ASKS: AskControls = {
  askOf: () => undefined,
  held: () => false,
  answered: () => false,
  expanded: null,
  toggle: noop,
  collapse: noop,
};

function hiddenFireKeeperSnapshot() {
  const snap = baseSnapshot();
  snap.sessions = snap.sessions.map((s) =>
    s.role === "super"
      ? { ...s, ended: false, attention: "working" as const, working: true, paneUnverified: true }
      : s,
  );
  return snap;
}

describe("FireKeeperPage herdr swap errors", () => {
  it.each([
    ["fire-keeper-swap-herdr-missing", "这台电脑没装 herdr。装好 herdr 后再试"],
    ["fire-keeper-swap-herdr-too-old", "这台电脑的 herdr 太旧。在电脑上运行 herdr update 后再试"],
    ["fire-keeper-swap-herdr-down", "herdr 没在运行，在电脑上打开 herdr 后再试"],
  ] as const)("renders %s as plain swap error", (scenarioName, expected) => {
    const html = renderToStaticMarkup(
      <Demo scenario={SCENARIOS[scenarioName]}>
        <LiveRegionProvider>
          <TooltipProvider>
            <FireKeeperPage />
          </TooltipProvider>
        </LiveRegionProvider>
      </Demo>,
    );
    expect(html).toContain(expected);
  });

  it("treats a pane-unverified Fire Keeper as running-but-hidden instead of ended, with no start button and quiet copy (W3)", () => {
    const transport = new FakeTransport({ title: "hidden-fk", snapshot: hiddenFireKeeperSnapshot });

    const pageHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <LiveRegionProvider>
          <TooltipProvider>
            <FireKeeperPage elsewhere={{ detail: "fallback", label: "去项目", go: noop }} />
          </TooltipProvider>
        </LiveRegionProvider>
      </TransportProvider>,
    );
    expect(pageHtml).toContain("data-fire-keeper-hidden=");
    expect(pageHtml).toContain("在电脑上运行，认不出窗格");
    expect(pageHtml).not.toContain("开一个 Fire Keeper");
    expect(pageHtml).not.toContain("看上次的对话");
    expect(pageHtml).not.toContain("去项目");

    const rootHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <LiveRegionProvider>
          <TooltipProvider>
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
          </TooltipProvider>
        </LiveRegionProvider>
      </TransportProvider>,
    );
    expect(rootHtml).toContain("在电脑上运行，认不出窗格");
    expect(rootHtml).not.toContain("还没有开启，点这里开启");

    const sidebarHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <LiveRegionProvider>
          <TooltipProvider>
            <RepoSidebar view={{ kind: "local" }} onView={noop} />
          </TooltipProvider>
        </LiveRegionProvider>
      </TransportProvider>,
    );
    expect(sidebarHtml).toContain("在电脑上运行，认不出窗格");
    transport.dispose();
  });
});
