// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { LocalMachine } from "@/model/localMachine";
import { REMOVE_PROJECT_CONFIRM_BODY, REMOVE_PROJECT_MAYBE } from "@/model/removeProject";
import { MaybeDoneError } from "@/model/transport";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { ToastProvider } from "@/ui/Toast";
import { TooltipProvider } from "@/ui/Tooltip";

import { FoldH } from "../main/layoutH/FoldH";
import { PhoneH } from "../main/layoutH/PhoneH";
import { ProjectScreen } from "../main/layoutH/ProjectScreen";
import { RootList } from "../main/layoutH/RootList";
import type { Repo } from "../main/layoutI/model";
import { PcI } from "../main/layoutI/PcI";
import { RepoSidebar } from "../main/layoutI/Sidebar";
import { ProjectPage } from "./ProjectPage";

function stubEnvironment() {
  vi.stubGlobal(
    "matchMedia",
    vi.fn((query: string) => ({
      matches: query.includes("pointer: fine"),
      media: query,
      onchange: null,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => false,
    })),
  );
  if (typeof window.ResizeObserver === "undefined") {
    vi.stubGlobal(
      "ResizeObserver",
      class {
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    );
  }
  if (!Element.prototype.scrollIntoView) {
    Element.prototype.scrollIntoView = () => {};
  }
  if (!Element.prototype.getAnimations) {
    Element.prototype.getAnimations = () => [];
  }
}

async function flushMicrotasks() {
  await act(async () => {
    await Promise.resolve();
    await Promise.resolve();
    await Promise.resolve();
    await Promise.resolve();
  });
}

function menuItem(text: string): HTMLElement | undefined {
  return Array.from(document.body.querySelectorAll<HTMLElement>('[role="menuitem"]')).find((el) =>
    el.textContent?.includes(text),
  );
}

function buttonWithText(rootEl: ParentNode, text: string): HTMLButtonElement | undefined {
  return Array.from(rootEl.querySelectorAll("button")).find((b) => b.textContent?.trim() === text);
}

function openMoreMenu(container: Element) {
  const trigger = container.querySelector<HTMLButtonElement>('button[aria-label*="更多操作"]');
  if (!trigger) throw new Error("expected more menu button");
  act(() => {
    trigger.click();
  });
  return trigger;
}

const noopAsks = {
  askOf: () => undefined,
  held: () => false,
  answered: () => false,
  expanded: null,
  toggle: () => {},
  collapse: () => {},
};

function makeScenario(opts?: {
  role?: "owner" | "limited" | "readonly";
  removeProject?: boolean;
  ledger?: boolean;
  removeProjectError?: "not_found" | "forbidden" | "disconnected" | "timeout" | "internal";
}) {
  return {
    title: "remove-test",
    snapshot: () => {
      const snap = SCENARIOS.default.snapshot();
      snap.hub.role = opts?.role ?? "owner";
      snap.hub.caps.removeProject = opts?.removeProject ?? true;
      if (opts?.ledger !== undefined) snap.hub.caps.ledger = opts.ledger;
      return snap;
    },
    fake: {
      instantFolders: true,
      ...(opts?.removeProjectError ? { removeProjectError: opts.removeProjectError } : {}),
    },
  };
}

describe("RemoveProject UI & navigation", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    stubEnvironment();
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
    window.localStorage?.clear();
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    document.body.innerHTML = "";
    vi.useRealTimers();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  function renderTree(transport: FakeTransport, node: React.ReactNode) {
    act(() => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <ToastProvider>
              <LocalMachine value={{ spaceId: "default", machineId: "m-1" }}>
                <TransportProvider transport={transport}>{node}</TransportProvider>
              </LocalMachine>
            </ToastProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });
  }

  it("hides 「移除项目」 when removeProject cap is missing or role is non-owner across ProjectPage, ProjectScreen, RootList, and Sidebar", async () => {
    const acmeRepo: Repo = {
      key: "acme-api",
      base: "acme-api",
      projectId: "acme-api",
      project: "acme-api",
      machine: "my-mac · dev-box",
      smiths: [],
      leaders: [],
      solo: [],
    };

    for (const variant of [
      { label: "non-owner", opts: { role: "limited" as const } },
      { label: "no removeProject cap", opts: { removeProject: false } },
      { label: "legacy hub", opts: { ledger: false, removeProject: false } },
    ]) {
      const transport = new FakeTransport(makeScenario(variant.opts));

      // ProjectPage menu
      renderTree(transport, <ProjectPage projectId="acme-api" mode="page" onOpenSession={() => {}} />);
      await flushMicrotasks();
      if (variant.opts.ledger !== false) {
        openMoreMenu(host);
        await flushMicrotasks();
        expect(menuItem("移除项目"), `${variant.label} ProjectPage`).toBeUndefined();
      }

      // ProjectScreen menu (legacy shows no ⋯ at all; others hide 移除项目)
      renderTree(
        transport,
        <ProjectScreen
          repo={acmeRepo}
          asks={noopAsks}
          onBack={() => {}}
          onOpenSession={() => {}}
          onOpenNoSmith={() => {}}
          onOpenProjectTab={() => {}}
        />,
      );
      await flushMicrotasks();
      const moreBtn = host.querySelector('button[aria-label*="更多操作"]');
      if (variant.opts.ledger === false) {
        expect(moreBtn, `${variant.label} ProjectScreen`).toBeNull();
      } else {
        openMoreMenu(host);
        await flushMicrotasks();
        expect(menuItem("移除项目"), `${variant.label} ProjectScreen`).toBeUndefined();
      }

      // RootList context menu
      renderTree(
        transport,
        <RootList
          asks={noopAsks}
          onOpenFireKeeper={() => {}}
          onJumpAsk={() => {}}
          onOpenProject={() => {}}
          onOpenSession={() => {}}
          onOpenSolo={() => {}}
          onDispatch={() => {}}
          onManage={() => {}}
          onOpenPlugins={() => {}}
        />,
      );
      await flushMicrotasks();
      const rootRow = host.querySelector<HTMLElement>('[data-repo="acme-api"], [data-repo^="acme-api@"]');
      expect(rootRow).toBeTruthy();
      act(() => {
        rootRow!.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, clientX: 40, clientY: 80 }));
      });
      await flushMicrotasks();
      expect(menuItem("移除项目"), `${variant.label} RootList`).toBeUndefined();

      // Sidebar context menu (must never render extra trailing buttons either)
      renderTree(transport, <RepoSidebar view={{ kind: "fire-keeper" }} onView={() => {}} />);
      await flushMicrotasks();
      const sidebarRow = host.querySelector<HTMLElement>('button[data-repo="acme-api"], button[data-repo^="acme-api@"]');
      expect(sidebarRow).toBeTruthy();
      act(() => {
        sidebarRow!.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, clientX: 40, clientY: 80 }));
      });
      await flushMicrotasks();
      expect(menuItem("移除项目"), `${variant.label} RepoSidebar`).toBeUndefined();

      transport.dispose();
    }
  });

  it("opens confirm dialog from ProjectPage menu, cancels safely, and removes on confirmation", async () => {
    const transport = new FakeTransport(makeScenario());
    const removeSpy = vi.spyOn(transport, "removeProject");
    const onRemoved = vi.fn();

    renderTree(transport, <ProjectPage projectId="acme-api" mode="page" onOpenSession={() => {}} onRemoved={onRemoved} />);
    await flushMicrotasks();

    openMoreMenu(host);
    await flushMicrotasks();
    const removeChoice = menuItem("移除项目");
    expect(removeChoice).toBeTruthy();

    act(() => {
      removeChoice!.click();
    });
    await flushMicrotasks();

    const alertDialog = document.body.querySelector<HTMLElement>('[role="alertdialog"]');
    expect(alertDialog).toBeTruthy();
    expect(alertDialog!.textContent).toContain("移除项目「acme-api」？");
    expect(alertDialog!.textContent).toContain(REMOVE_PROJECT_CONFIRM_BODY);

    // Cancel closes dialog without calling removeProject
    act(() => {
      buttonWithText(alertDialog!, "取消")!.click();
    });
    await flushMicrotasks();
    expect(document.body.querySelector('[role="alertdialog"]:not([data-closed])')).toBeNull();
    expect(removeSpy).not.toHaveBeenCalled();

    // Open again and confirm
    openMoreMenu(host);
    await flushMicrotasks();
    act(() => {
      menuItem("移除项目")!.click();
    });
    await flushMicrotasks();

    const confirmBtn = buttonWithText(document.body.querySelector('[role="alertdialog"]')!, "移除");
    expect(confirmBtn).toBeTruthy();
    await act(async () => {
      confirmBtn!.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    await flushMicrotasks();

    expect(removeSpy).toHaveBeenCalledWith("acme-api");
    expect(onRemoved).toHaveBeenCalledWith("acme-api");
    expect(transport.getSnapshot().projects.some((p) => p.id === "acme-api")).toBe(false);
    transport.dispose();
  });

  it("navigates back to list/root after removal across PhoneH, FoldH, and PcI (including long-press / right-click menus)", async () => {
    // 1. PhoneH: pushed ProjectScreen -> ProjectPage -> confirm removes & returns to RootList (with orphaned sessions in 独行)
    const phoneTransport = new FakeTransport(makeScenario());
    renderTree(phoneTransport, <PhoneH initial={{ page: "agents", project: "acme-api", projectTab: "log" }} />);
    await flushMicrotasks();

    openMoreMenu(host);
    await flushMicrotasks();
    act(() => {
      menuItem("移除项目")!.click();
    });
    await flushMicrotasks();
    await act(async () => {
      buttonWithText(document.body.querySelector('[role="alertdialog"]')!, "移除")!.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    await flushMicrotasks();

    expect(host.querySelector('[data-root-list] [data-repo="acme-api"]')).toBeNull();
    // Orphaned sessions join the open preview. The full list remains reachable beyond its five rows.
    const otherRow = host.querySelector<HTMLButtonElement>('[data-root-list] [data-other-sessions-row="m-1"]');
    expect(otherRow?.getAttribute("aria-expanded")).toBe("true");
    const group = otherRow!.closest('[data-machine-group="m-1"]')!;
    expect(group.querySelectorAll("[data-other-session]")).toHaveLength(5);
    const all = buttonWithText(group, "全部 8 个其他会话");
    expect(all).toBeTruthy();
    act(() => {
      all!.click();
    });
    await flushMicrotasks();
    const rows = Array.from(host.querySelectorAll('ul[aria-label="其他会话"] > li'), (row) => row.textContent);
    expect(rows).toHaveLength(8);
    expect(rows.some((text) => text?.includes("Keeper"))).toBe(true);
    expect(rows.some((text) => text?.includes("修登录超时"))).toBe(true);
    phoneTransport.dispose();
    window.localStorage.clear();

    // 2. FoldH: viewing ProjectPage on right -> confirm switches back cleanly (off acme-api ProjectPage)
    const foldTransport = new FakeTransport(makeScenario());
    renderTree(foldTransport, <FoldH initial={{ page: "agents", project: "acme-api", projectTab: "log" }} />);
    await flushMicrotasks();
    openMoreMenu(host);
    await flushMicrotasks();
    act(() => {
      menuItem("移除项目")!.click();
    });
    await flushMicrotasks();
    await act(async () => {
      buttonWithText(document.body.querySelector('[role="alertdialog"]')!, "移除")!.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    await flushMicrotasks();
    expect(foldTransport.getSnapshot().projects.some((p) => p.id === "acme-api")).toBe(false);
    expect(host.querySelector('h1')?.textContent).not.toBe("acme-api");
    foldTransport.dispose();

    // 3. PcI: viewing acme-api project -> right-click sidebar row -> 移除项目 -> switches to Fire Keeper & closes inspector
    const pcTransport = new FakeTransport(makeScenario());
    renderTree(pcTransport, <PcI initial={{ page: "agents", project: "acme-api", projectTab: "log" }} />);
    await flushMicrotasks();
    expect(host.querySelector("[data-inspector-open]")).toBeTruthy();

    const sidebarProjectRow = host.querySelector<HTMLElement>('nav button[data-repo="acme-api"]');
    expect(sidebarProjectRow).toBeTruthy();
    act(() => {
      sidebarProjectRow!.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, clientX: 60, clientY: 140 }));
    });
    await flushMicrotasks();
    act(() => {
      menuItem("移除项目")!.click();
    });
    await flushMicrotasks();
    await act(async () => {
      buttonWithText(document.body.querySelector('[role="alertdialog"]')!, "移除")!.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    await flushMicrotasks();

    expect(pcTransport.getSnapshot().projects.some((p) => p.id === "acme-api")).toBe(false);
    expect(host.querySelector("[data-inspector-open]")).toBeNull();
    expect(host.querySelector('nav button[data-repo="acme-api"]')).toBeNull();
    pcTransport.dispose();

    // 4. Touch long-press on RootList opens ContextMenu
    vi.useFakeTimers();
    const touchTransport = new FakeTransport(makeScenario());
    renderTree(
      touchTransport,
      <RootList
        asks={noopAsks}
        onOpenFireKeeper={() => {}}
        onJumpAsk={() => {}}
        onOpenProject={() => {}}
        onOpenSession={() => {}}
        onOpenSolo={() => {}}
        onDispatch={() => {}}
        onManage={() => {}}
        onOpenPlugins={() => {}}
      />,
    );
    await flushMicrotasks();
    const rowEl = host.querySelector<HTMLElement>('[data-repo="acme-api"]');
    expect(rowEl).toBeTruthy();
    act(() => {
      const touch = { clientX: 50, clientY: 120 } as Touch;
      const ev = new Event("touchstart", { bubbles: true }) as unknown as TouchEvent;
      Object.defineProperty(ev, "touches", { value: [touch] });
      rowEl!.dispatchEvent(ev);
    });
    act(() => {
      vi.advanceTimersByTime(600);
    });
    await flushMicrotasks();
    expect(menuItem("移除项目")).toBeTruthy();
    touchTransport.dispose();
  });

  it("shows error toast on failure", async () => {
    const errTransport = new FakeTransport(makeScenario({ removeProjectError: "not_found" }));
    const onRemoved = vi.fn();
    renderTree(errTransport, <ProjectPage projectId="acme-api" mode="page" onOpenSession={() => {}} onRemoved={onRemoved} />);
    await flushMicrotasks();

    openMoreMenu(host);
    await flushMicrotasks();
    act(() => {
      menuItem("移除项目")!.click();
    });
    await flushMicrotasks();
    await act(async () => {
      buttonWithText(document.body.querySelector('[role="alertdialog"]')!, "移除")!.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    await flushMicrotasks();

    expect(onRemoved).not.toHaveBeenCalled();
    expect(document.body.textContent).toContain("没移除成：找不到这个项目，可能已经移除了");
    errTransport.dispose();
  });

  it("shows MaybeDoneError toast without prefix or retry prompt", async () => {
    const maybeTransport = new FakeTransport(makeScenario());
    const onRemoved = vi.fn();
    vi.spyOn(maybeTransport, "removeProject").mockRejectedValueOnce(new MaybeDoneError(REMOVE_PROJECT_MAYBE));
    renderTree(maybeTransport, <ProjectPage projectId="acme-api" mode="page" onOpenSession={() => {}} onRemoved={onRemoved} />);
    await flushMicrotasks();

    openMoreMenu(host);
    await flushMicrotasks();
    act(() => {
      menuItem("移除项目")!.click();
    });
    await flushMicrotasks();
    await act(async () => {
      buttonWithText(document.body.querySelector('[role="alertdialog"]')!, "移除")!.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    await flushMicrotasks();

    const toastText = document.body.textContent ?? "";
    expect(onRemoved).not.toHaveBeenCalled();
    expect(toastText).toContain(REMOVE_PROJECT_MAYBE);
    expect(toastText).not.toContain("没移除成：可能已经移除");
    expect(toastText).not.toContain("再点一次");
    maybeTransport.dispose();
  });
});
