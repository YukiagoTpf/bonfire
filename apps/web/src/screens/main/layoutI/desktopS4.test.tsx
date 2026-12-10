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
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { TooltipProvider } from "@/ui/Tooltip";

import { DispatchDraftProvider } from "../place";
import { DesktopDispatchSheet } from "./DesktopDispatchSheet";
import { keyAction } from "./keys";
import { pickOverviewMachine } from "./localOverview";
import { LocalOverviewPage } from "./LocalOverviewPage";
import { SessionPane } from "./Panes";
import { PcI } from "./PcI";
import { SidebarNeedYou } from "./SidebarNeedYou";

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
              <LocalMachine value={{ spaceId: "s4-test", machineId: "m-1" }}>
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

  it("renders 本机 overview cards with Rhythm, TaskRing, Activity, recent folders, and no solid buttons", () => {
    const transport = new FakeTransport(SCENARIOS.default);
    const html = renderToStaticMarkup(
      <LocalMachine value={{ spaceId: "s4-test", machineId: "m-1" }}>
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
    expect(html).toContain("data-task-ring=");
    expect(html).toContain("data-activity-timeline=");
    expect(html).toContain("最近文件夹");
    expect(html).toContain("在这里开会话");
    expect(html).not.toContain("bg-ink text-on-ink");
  });

  it("renders explicit empty states for nothing running, daemon offline, and browser web without local daemon", () => {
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
      <LocalMachine value={{ spaceId: "s4-idle", machineId: "m-1" }}>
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
      <LocalMachine value={{ spaceId: "s4-off", machineId: "m-1" }}>
        <TransportProvider transport={offlineTransport}>
          <LocalOverviewPage onOpenSession={() => {}} onOpenFireKeeper={() => {}} onOpenLocalDrawer={() => {}} />
        </TransportProvider>
      </LocalMachine>,
    );
    expect(offlineHtml).toContain("本机服务离线");
    expect(offlineHtml).toContain("查看本机状态");

    // 3. Browser web without local machine -> shows most recently active computer with note
    const snap = SCENARIOS.default.snapshot();
    const picked = pickOverviewMachine(snap, undefined);
    expect(picked.isLocal).toBe(false);
    expect(picked.machine).toBeDefined();

    const webHtml = renderToStaticMarkup(
      <TransportProvider transport={new FakeTransport(SCENARIOS.default)}>
        <LocalOverviewPage onOpenSession={() => {}} onOpenFireKeeper={() => {}} />
      </TransportProvider>,
    );
    expect(webHtml).toContain("当前在浏览器中查看，没有连接本机服务");
    expect(webHtml).toContain(picked.machine!.name);
  });

  it("caps SidebarNeedYou at 3 rows with overflow and freezes row order while hovered (design-system 5.2, 7.4)", () => {
    const transport = new FakeTransport(SCENARIOS.default);
    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <SidebarNeedYou onSelect={() => {}} />
        </TransportProvider>,
      );
    });

    const section = host.querySelector<HTMLElement>("[data-sidebar-needs]");
    expect(section).not.toBeNull();
    const rows = section!.querySelectorAll("ul > li");
    expect(rows.length).toBeLessThanOrEqual(3);
    expect(section!.querySelector("[data-needs-overflow]")?.textContent).toContain("还有");

    // Hover freezes the section.
    act(() => {
      section!.dispatchEvent(new MouseEvent("mouseenter", { bubbles: false }));
    });
    expect(section!.getAttribute("data-frozen")).toBe("true");
    expect(section!.textContent).toContain("已冻结");

    // Leaving unfreezes.
    act(() => {
      section!.dispatchEvent(new MouseEvent("mouseleave", { bubbles: false }));
    });
    expect(section!.getAttribute("data-frozen")).toBeNull();
  });

  it("shows MachineChip in SessionPane header only when session is NOT local and keeps max-w-chat (736 px)", () => {
    const transport = new FakeTransport(SCENARIOS.default);
    const snap = transport.getSnapshot();
    const localLeader = snap.sessions.find((s) => s.id === "claude:l-login")!;
    const remoteLeader = snap.sessions.find((s) => s.id === "grok:l-ci")!;

    const localHtml = renderToStaticMarkup(
      <LocalMachine value={{ spaceId: "s4-hdr", machineId: "m-1" }}>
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
      <LocalMachine value={{ spaceId: "s4-hdr", machineId: "m-1" }}>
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

  it("renders DesktopFrame title bar search (⌘K) wired to PcI Palette and DesktopDispatchSheet 给 Keeper / 自己开", () => {
    const transport = new FakeTransport(SCENARIOS.default);
    act(() => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <DispatchDraftProvider>
              <DesktopFrame platform="mac" localStatus="online" onLocal={() => {}}>
                <LocalMachine value={{ spaceId: "s4-frame", machineId: "m-1" }}>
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

    // Render DesktopDispatchSheet directly to verify 给 Keeper / 自己开 modes.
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
    const dialog = document.body.querySelector('[data-desktop-dispatch]');
    expect(dialog?.textContent).toContain("给 Keeper");
    expect(dialog?.textContent).toContain("自己开");
  });

  it("never binds global Enter or Escape to approve or reject (ui-guidelines 8.11)", () => {
    const base = { metaKey: false, ctrlKey: false, altKey: false, shiftKey: false };
    expect(keyAction({ ...base, key: "Enter", code: "Enter" }, true)).toBeNull();
    expect(keyAction({ ...base, key: "Escape", code: "Escape" }, true)).toBeNull();
    expect(keyAction({ ...base, key: "Enter", code: "Enter", metaKey: true }, true)).toBeNull();
  });
});
