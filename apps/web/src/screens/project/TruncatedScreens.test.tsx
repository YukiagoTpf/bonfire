// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { ToastProvider } from "@/ui/Toast";
import { TooltipProvider } from "@/ui/Tooltip";

import { IInspector } from "../main/layoutI/Inspector";
import { ProjectPage } from "./ProjectPage";
import { ProjectTasksTab } from "./ProjectTasksTab";

function stubEnvironment(touchOnly = false) {
  vi.stubGlobal(
    "matchMedia",
    vi.fn((query: string) => ({
      matches: touchOnly ? query === "(hover: none)" : query.includes("any-hover: hover") || query.includes("pointer: fine"),
      media: query,
      onchange: null,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => false,
    })),
  );
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
  if (!Element.prototype.scrollIntoView) Element.prototype.scrollIntoView = () => {};
  if (!Element.prototype.getAnimations) Element.prototype.getAnimations = () => [];
}

function openTooltipPopup(): HTMLElement | null {
  return document.body.querySelector<HTMLElement>("[data-tooltip-popup][data-open]");
}

describe("TruncatedText integration in ProjectPage, Inspector, and ProjectTasksTab", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    vi.useFakeTimers();
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    stubEnvironment(false);
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.useRealTimers();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it("renders middle-truncated LocationRow with full path in DOM and tooltip when overflowing", async () => {
    const deepDir = "/home/me/code/github.com/acme/bonfire/apps/web/src";
    const expectedLine = `my-mac · ${deepDir}`;
    const transport = new FakeTransport({
      title: "deep-path",
      snapshot: () => {
        const snap = SCENARIOS.default.snapshot();
        const proj = snap.projects[0]!;
        proj.locations = [{ machineId: "m-1", machineName: "my-mac", envId: "native", dir: deepDir }];
        proj.dirs = [deepDir];
        return snap;
      },
    });

    vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockImplementation(function (this: HTMLElement) {
      return this.textContent === "my-mac · /home/me/code/github.com/acme/bonfire/apps" ? 420 : 100;
    });
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(180);

    const projectId = transport.getSnapshot().projects[0]!.id;
    await act(async () => {
      root.render(
        <TransportProvider transport={transport}>
          <LiveRegionProvider>
            <ToastProvider>
              <TooltipProvider>
                <ProjectPage projectId={projectId} mode="page" onOpenSession={() => {}} />
              </TooltipProvider>
            </ToastProvider>
          </LiveRegionProvider>
        </TransportProvider>,
      );
    });

    const locItem = host.querySelector('ul[aria-label="项目位置"] li [data-truncated-text]') as HTMLElement;
    expect(locItem).toBeTruthy();
    expect(locItem.textContent).toBe(expectedLine);
    expect(locItem.lastElementChild?.textContent).toBe("/web/src");
    expect(locItem.getAttribute("tabindex")).toBe("0");

    await act(async () => {
      locItem.dispatchEvent(new MouseEvent("pointerenter", { bubbles: true }));
      locItem.dispatchEvent(new MouseEvent("mouseenter", { bubbles: true }));
      locItem.dispatchEvent(new MouseEvent("mousemove", { bubbles: true, movementX: 4, movementY: 4 }));
      await vi.advanceTimersByTimeAsync(500);
    });
    expect(openTooltipPopup()?.textContent).toBe(expectedLine);
  });

  it("attaches tooltip to outer Leader button without nested tab stops in ProjectTasksTab", async () => {
    const transport = new FakeTransport(SCENARIOS.default);
    const snap = transport.getSnapshot();
    const project = snap.projects[0]!;
    const task = snap.tasks.find((t) => t.projectId === project.id)!;
    const leader = snap.sessions.find((s) => s.id === task.leaderSessionId)!;
    const expectedLeaderLabel = `Leader：${leader.title}`;

    vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockImplementation(function (this: HTMLElement) {
      return this.textContent === expectedLeaderLabel ? 320 : 80;
    });
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(120);

    await act(async () => {
      root.render(
        <TransportProvider transport={transport}>
          <TooltipProvider>
            <ProjectTasksTab project={project} highlightTaskId={task.id} onOpenSession={() => {}} />
          </TooltipProvider>
        </TransportProvider>,
      );
    });

    const leaderBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes(expectedLeaderLabel))!;
    expect(leaderBtn).toBeTruthy();
    // Inner TruncatedText inside button must not introduce a nested tab stop.
    expect(leaderBtn.querySelector("[tabindex]")).toBeNull();

    await act(async () => {
      leaderBtn.dispatchEvent(new MouseEvent("pointerenter", { bubbles: true }));
      leaderBtn.dispatchEvent(new MouseEvent("mouseenter", { bubbles: true }));
      leaderBtn.dispatchEvent(new MouseEvent("mousemove", { bubbles: true, movementX: 4, movementY: 4 }));
      await vi.advanceTimersByTimeAsync(500);
    });
    expect(openTooltipPopup()?.textContent).toBe(expectedLeaderLabel);
  });

  it("truncates edited file paths with middle ellipsis in Layout I Inspector", async () => {
    const editedPath = "apps/web/src/screens/main/layoutI/Inspector.tsx";
    const transport = new FakeTransport({
      title: "inspector-edits",
      snapshot: () => {
        const snap = SCENARIOS.default.snapshot();
        const solo = snap.sessions.find((s) => s.role === "solo")!;
        const task = snap.tasks[0]!;
        task.leaderSessionId = solo.id;
        task.edits = [{ path: editedPath, added: 12, removed: 3 }];
        return snap;
      },
    });
    const solo = transport.getSnapshot().sessions.find((s) => s.role === "solo")!;

    vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockImplementation(function (this: HTMLElement) {
      return this.textContent === "apps/web/src/screens/main" ? 280 : 100;
    });
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(140);

    await act(async () => {
      root.render(
        <TransportProvider transport={transport}>
          <TooltipProvider>
            <IInspector session={solo} onOpen={() => {}} onClose={() => {}} />
          </TooltipProvider>
        </TransportProvider>,
      );
    });

    const pathEl = [...host.querySelectorAll<HTMLElement>("[data-truncated-text]")].find((el) => el.textContent === editedPath)!;
    expect(pathEl).toBeTruthy();
    expect(pathEl.lastElementChild?.textContent).toBe("/layoutI/Inspector.tsx");
    expect(pathEl.getAttribute("tabindex")).toBe("0");

    await act(async () => {
      pathEl.dispatchEvent(new MouseEvent("pointerenter", { bubbles: true }));
      pathEl.dispatchEvent(new MouseEvent("mouseenter", { bubbles: true }));
      pathEl.dispatchEvent(new MouseEvent("mousemove", { bubbles: true, movementX: 4, movementY: 4 }));
      await vi.advanceTimersByTimeAsync(500);
    });
    expect(openTooltipPopup()?.textContent).toBe(editedPath);
  });
});
