// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { baseSnapshot } from "@/dev/fixtures/base";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { LocalMachine } from "@/model/localMachine";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { TooltipProvider } from "@/ui/Tooltip";

import { ProjectPage } from "../project/ProjectPage";
import { AddProjectSheet } from "./AddProjectSheet";
import { RootList } from "./layoutH/RootList";
import { RepoSidebar } from "./layoutI/Sidebar";
import { NoSmith } from "./StartSmithComposer";

function setInputValue(input: HTMLInputElement, value: string) {
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set?.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
}

function activeDialog() {
  return document.body.querySelector('[role="dialog"]')!;
}

function searchInput(container: Element = activeDialog()) {
  return container.querySelector<HTMLInputElement>('input[placeholder*="搜索，或输入路径"]')!;
}

function stubPointer(fine: boolean) {
  vi.stubGlobal(
    "matchMedia",
    vi.fn((query: string) => ({
      matches: query.includes("pointer: fine") ? fine : query.includes("pointer: coarse") ? !fine : false,
      media: query,
      onchange: null,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => false,
    })),
  );
}

function findPickerButton() {
  return Array.from(activeDialog().querySelectorAll("button")).find((b) => b.textContent?.includes("选择文件夹"));
}

function flushMicrotasks() {
  return act(async () => {
    await Promise.resolve();
    await Promise.resolve();
    await Promise.resolve();
  });
}

function flushFrame() {
  return act(async () => {
    await Promise.resolve();
    await new Promise<void>((resolve) => requestAnimationFrame(() => resolve()));
    await Promise.resolve();
  });
}

describe("AddProjectSheet & entry points", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
    window.localStorage?.clear();
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    document.body.innerHTML = "";
    delete (window as Partial<Window>).bonfireDesktop;
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it("renders grouped suggestions, branch chips, shared-remote hint, existing tag, and adds a folder intosmith flow", async () => {
    const transport = new FakeTransport(SCENARIOS["add-project"]);
    const onAdded = vi.fn();
    const onOpenProject = vi.fn();
    const onOpenChange = vi.fn();

    try {
      act(() => {
        root.render(
          <TransportProvider transport={transport}>
            <LocalMachine value={{ spaceId: "default", machineId: "m-1" }}>
              <TooltipProvider>
                <AddProjectSheet open onOpenChange={onOpenChange} onAdded={onAdded} onOpenProject={onOpenProject} />
              </TooltipProvider>
            </LocalMachine>
          </TransportProvider>,
        );
      });
      await flushMicrotasks();

      const dialog = document.body.querySelector('[role="dialog"]')!;
      expect(dialog.textContent).toContain("文件夹");
      expect(searchInput(dialog).getAttribute("placeholder")).toBe("搜索，或输入路径（如 ~/code/app）");
      expect(dialog.textContent).not.toContain("搜索或输入路径");
      expect(dialog.textContent).toContain("工作中的 agent");
      expect(dialog.textContent).toContain("最近");
      expect(dialog.textContent).toContain("其他检出");
      expect(dialog.textContent).toContain("Codex 工作中");
      expect(dialog.textContent).toContain("同一仓库的另一个检出");
      expect(dialog.textContent).toContain("已添加");
      expect(dialog.textContent).toContain("~/auth-service");
      expect(dialog.textContent).toContain("feat/oauth");

      // Clicking an already-added entry opens the existing project instead of creating a duplicate.
      const addedRow = dialog.querySelector<HTMLButtonElement>('button[data-folder-entry="/home/me/acme-api"]')!;
      act(() => addedRow.click());
      expect(onOpenProject).toHaveBeenCalledExactlyOnceWith("acme-api");

      // Selecting an unadded checkout shows summary and submits AddProject.
      const uiKitRow = dialog.querySelector<HTMLButtonElement>('button[data-folder-entry="/home/me/work/ui-kit"]')!;
      act(() => uiKitRow.click());
      const summary = dialog.querySelector("[data-selected-folder]")!;
      expect(summary.textContent).toContain("~/work/ui-kit");
      expect(summary.textContent).toContain("git 检出 · main · github.com/acme/ui-kit");

      const submitBtn = Array.from(dialog.querySelectorAll("button")).find((b) => b.textContent?.includes("添加项目") && b.getAttribute("type") === "submit")!;
      await act(async () => {
        submitBtn.click();
        await Promise.resolve();
        await Promise.resolve();
      });

      expect(onAdded).toHaveBeenCalledTimes(1);
      expect(onAdded.mock.calls[0]?.[0]?.id).toBe("dir:m-1:native:/home/me/work/ui-kit");
      expect(transport.getSnapshot().projects.some((p) => p.id === "dir:m-1:native:/home/me/work/ui-kit")).toBe(true);
    } finally {
      transport.dispose();
    }
  });

  it("shows native folder picker ONLY for desktop local native env (hiding it for WSL, herdr, and remote machines)", async () => {
    const pickFolder = vi.fn(async () => "/home/me/work/billing");
    (window as Partial<Window>).bonfireDesktop = { pickFolder } as unknown as Window["bonfireDesktop"];
    const transport = new FakeTransport(SCENARIOS["add-project"]);

    try {
      act(() => {
        root.render(
          <TransportProvider transport={transport}>
            <LocalMachine value={{ spaceId: "default", machineId: "m-1" }}>
              <TooltipProvider>
                <AddProjectSheet open onOpenChange={() => {}} onAdded={() => {}} onOpenProject={() => {}} />
              </TooltipProvider>
            </LocalMachine>
          </TransportProvider>,
        );
      });
      await flushMicrotasks();

      // Local native env (`m-1/native`) shows the native folder picker button.
      const pickerBtn = findPickerButton();
      expect(pickerBtn).toBeDefined();
      await act(async () => {
        pickerBtn!.click();
        await Promise.resolve();
        await Promise.resolve();
      });
      expect(pickFolder).toHaveBeenCalledTimes(1);
      expect(searchInput().value).toBe("/home/me/work/billing");

      // Switching localMachineId to another computer (`m-2`) hides native picker even when `m-1/native` is selected.
      act(() => {
        root.render(
          <TransportProvider transport={transport}>
            <LocalMachine value={{ spaceId: "default", machineId: "m-99" }}>
              <TooltipProvider>
                <AddProjectSheet open onOpenChange={() => {}} onAdded={() => {}} onOpenProject={() => {}} />
              </TooltipProvider>
            </LocalMachine>
          </TransportProvider>,
        );
      });
      await flushMicrotasks();
      expect(findPickerButton()).toBeUndefined();

      // Switching env to WSL (`m-1/wsl:Ubuntu`) hides native picker even when `m-1` is the local machine!
      act(() => {
        root.render(
          <TransportProvider transport={transport}>
            <LocalMachine value={{ spaceId: "default", machineId: "m-1" }}>
              <TooltipProvider>
                <AddProjectSheet open onOpenChange={() => {}} onAdded={() => {}} onOpenProject={() => {}} />
              </TooltipProvider>
            </LocalMachine>
          </TransportProvider>,
        );
      });
      await flushMicrotasks();

      const envTrigger = activeDialog().querySelector<HTMLElement>('[role="combobox"]')!;
      act(() => envTrigger.click());
      await flushMicrotasks();
      const wslOption = Array.from(document.body.querySelectorAll('[role="option"]')).find((el) => el.textContent?.includes("WSL") && el.textContent?.includes("Ubuntu")) as HTMLElement | undefined;
      expect(wslOption).toBeDefined();
      act(() => wslOption!.click());
      await flushMicrotasks();
      expect(findPickerButton()).toBeUndefined();
    } finally {
      transport.dispose();
    }
  });

  it("supports typed path listing, enclosing checkout hint, Tab completion on desktop, and exact error notices", async () => {
    const transport = new FakeTransport(SCENARIOS["add-project"]);
    const browseSpy = vi.spyOn(transport, "browseFolders");

    try {
      act(() => {
        root.render(
          <TransportProvider transport={transport}>
            <LocalMachine value={{ spaceId: "default", machineId: "m-1" }}>
              <TooltipProvider>
                <AddProjectSheet open onOpenChange={() => {}} onAdded={() => {}} onOpenProject={() => {}} />
              </TooltipProvider>
            </LocalMachine>
          </TransportProvider>,
        );
      });
      await flushMicrotasks();

      const dialog = document.body.querySelector('[role="dialog"]')!;
      // Clicking subfolder suggestion from recent (`~/monorepo/apps/docs`) after suggestions loaded `~/monorepo`
      const docsRow = dialog.querySelector<HTMLButtonElement>('button[data-folder-entry="/home/me/monorepo/apps/docs"]')!;
      act(() => docsRow.click());
      const summary = dialog.querySelector("[data-selected-folder]")!;
      expect(summary.textContent).toContain("在 monorepo 检出里");

      // Typing a path lists subfolders after debounce and supports Tab completion
      vi.useFakeTimers();
      const input = searchInput(dialog);
      act(() => {
        setInputValue(input, "~/wo");
      });
      await act(async () => {
        await vi.advanceTimersByTimeAsync(160);
      });
      expect(browseSpy).toHaveBeenCalledWith(expect.objectContaining({ path: "~/wo", query: "" }));
      vi.useRealTimers();

      // Test Tab completion into highlighted child folder (`/home/me/work` -> `/home/me/work/`)
      act(() => {
        input.dispatchEvent(new KeyboardEvent("keydown", { key: "Tab", bubbles: true, cancelable: true }));
      });
      await flushMicrotasks();
      expect(input.value).toBe("/home/me/work/");

      // Simulated add error displays exact in-sheet one-line notice
      const errTransport = new FakeTransport({ ...SCENARIOS["add-project"], fake: { instantFolders: true, addProjectError: "forbidden" } });
      try {
        act(() => {
          root.render(
            <TransportProvider transport={errTransport}>
              <LocalMachine value={{ spaceId: "default", machineId: "m-1" }}>
                <TooltipProvider>
                  <AddProjectSheet open onOpenChange={() => {}} onAdded={() => {}} onOpenProject={() => {}} />
                </TooltipProvider>
              </LocalMachine>
            </TransportProvider>,
          );
        });
        await flushMicrotasks();
        const errDialog = document.body.querySelector('[role="dialog"]')!;
        act(() => errDialog.querySelector<HTMLButtonElement>('button[data-folder-entry="/home/me/work/billing"]')!.click());
        const submitBtn = Array.from(errDialog.querySelectorAll("button")).find((b) => b.textContent?.includes("添加项目") && b.getAttribute("type") === "submit")!;
        await act(async () => {
          submitBtn.click();
          await Promise.resolve();
          await Promise.resolve();
        });
        expect(errDialog.querySelector('[role="alert"]')?.textContent).toContain("这台电脑的设置不允许用这个文件夹");
      } finally {
        errTransport.dispose();
      }
    } finally {
      vi.useRealTimers();
      transport.dispose();
    }
  });

  it("gates entry buttons in Sidebar/RootList and supports NoSmith 新建会话 and ProjectPage 在这个项目里新建会话 without Merge", async () => {
    const emptyTransport = new FakeTransport({
      title: "zero-projects",
      snapshot: () => {
        const snap = SCENARIOS.empty.snapshot();
        snap.projects = [];
        return snap;
      },
    });
    const legacyTransport = new FakeTransport(SCENARIOS["legacy-hub"]);
    try {
      const emptySidebarHtml = renderToStaticMarkup(
        <TransportProvider transport={emptyTransport}>
          <RepoSidebar view={{ kind: "fire-keeper" }} onView={() => {}} onAddProject={() => {}} />
        </TransportProvider>,
      );
      expect(emptySidebarHtml).toContain("还没有项目");
      expect(emptySidebarHtml).toContain("添加项目");

      const gatedSidebarHtml = renderToStaticMarkup(
        <TransportProvider transport={legacyTransport}>
          <RepoSidebar view={{ kind: "fire-keeper" }} onView={() => {}} />
        </TransportProvider>,
      );
      expect(gatedSidebarHtml).not.toContain("添加项目");

      // RootList renders both header + icon and empty state light button when enabled
      const emptyRootHtml = renderToStaticMarkup(
        <TransportProvider transport={emptyTransport}>
          <RootList
            asks={{ askOf: () => undefined, held: () => false, answered: () => false, expanded: null, toggle: () => {}, collapse: () => {} }}
            onOpenFireKeeper={() => {}}
            onJumpAsk={() => {}}
            onOpenProject={() => {}}
            onOpenSession={() => {}}
            onOpenSolo={() => {}}
            onDispatch={() => {}}
            onAddProject={() => {}}
            onManage={() => {}}
            onOpenPlugins={() => {}}
          />
        </TransportProvider>,
      );
      expect(emptyRootHtml).toContain('aria-label="添加项目"');
      expect(emptyRootHtml).toContain("添加项目");
    } finally {
      emptyTransport.dispose();
      legacyTransport.dispose();
    }

    // NoSmith light 「新建会话」 button opens prefilled NewSessionForm for the project
    const multiLocTransport = new FakeTransport({
      title: "no-smith-added",
      snapshot: () => {
        const snap = baseSnapshot();
        snap.projects.push({
          id: "dir:m-2:native:/home/me/multi-app",
          name: "multi-app",
          keys: ["dir:m-2:native:/home/me/multi-app"],
          locations: [
            { machineId: "m-2", machineName: "dev-box", envId: "native", dir: "/home/me/multi-app" },
            { machineId: "m-1", machineName: "my-mac", envId: "native", dir: "/home/me/local-multi-app" },
          ],
          machines: ["dev-box", "my-mac"],
          dirs: ["/home/me/multi-app", "/home/me/local-multi-app"],
          createdAt: snap.now,
          rev: 1,
        });
        return snap;
      },
      fake: { instantLaunchers: true },
    });
    const createdSpy = vi.fn();
    try {
      act(() => {
        root.render(
          <TransportProvider transport={multiLocTransport}>
            <LocalMachine value={{ spaceId: "default", machineId: "m-1" }}>
              <TooltipProvider>
                <LiveRegionProvider>
                  <NoSmith project="multi-app" projectId="dir:m-2:native:/home/me/multi-app" onSessionCreated={createdSpy} />
                </LiveRegionProvider>
              </TooltipProvider>
            </LocalMachine>
          </TransportProvider>,
        );
      });
      const newSessionBtn = Array.from(host.querySelectorAll("button")).find((b) => b.textContent === "新建会话")!;
      expect(newSessionBtn).toBeDefined();
      act(() => newSessionBtn.click());
      await flushMicrotasks();

      const sheet = document.body.querySelector('[role="dialog"]')!;
      expect(sheet.textContent).toContain("新建会话");
      // First location (`m-2` dev-box) takes priority over unrelated local machine (`m-1`)!
      expect(sheet.querySelector('[role="combobox"]')?.textContent).toContain("dev-box");
      expect(sheet.querySelector<HTMLInputElement>('input[placeholder*="绝对路径"]')?.value).toBe("/home/me/multi-app");

      // ProjectPage menu shows 「在这个项目里新建会话」 even for a 0-session project, and omits 「合并到别的项目…」
      act(() => {
        root.render(
          <TransportProvider transport={multiLocTransport}>
            <LocalMachine value={{ spaceId: "default", machineId: "m-1" }}>
              <TooltipProvider>
                <LiveRegionProvider>
                  <ProjectPage projectId="dir:m-2:native:/home/me/multi-app" mode="page" onOpenSession={createdSpy} />
                </LiveRegionProvider>
              </TooltipProvider>
            </LocalMachine>
          </TransportProvider>,
        );
      });
      await flushMicrotasks();
      const moreBtn = host.querySelector<HTMLButtonElement>('button[aria-label="multi-app 的更多操作"]')!;
      act(() => moreBtn.click());
      await flushMicrotasks();
      const menuText = document.body.querySelector('[role="menu"]')?.textContent ?? "";
      expect(menuText).toContain("在这个项目里新建会话");
      expect(menuText).not.toContain("合并到别的项目");

      const menuLaunch = Array.from(document.body.querySelectorAll('[role="menuitem"]')).find((el) => el.textContent?.includes("在这个项目里新建会话")) as HTMLElement;
      act(() => menuLaunch.click());
      await flushMicrotasks();
      const launchDialog = document.body.querySelector('[role="dialog"]')!;
      expect(launchDialog.querySelector<HTMLInputElement>('input[placeholder*="绝对路径"]')?.value).toBe("/home/me/multi-app");
    } finally {
      multiLocTransport.dispose();
    }
  });

  it("focuses search field on fine pointers and panel (not input or close button) on touch", async () => {
    const transport = new FakeTransport(SCENARIOS["add-project"]);
    try {
      stubPointer(true);
      act(() => {
        root.render(
          <TransportProvider transport={transport}>
            <LocalMachine value={{ spaceId: "default", machineId: "m-1" }}>
              <TooltipProvider>
                <AddProjectSheet open onOpenChange={() => {}} onAdded={() => {}} onOpenProject={() => {}} />
              </TooltipProvider>
            </LocalMachine>
          </TransportProvider>,
        );
      });
      await flushFrame();

      expect(document.activeElement).toBe(searchInput());
      expect(document.activeElement).not.toBe(activeDialog().querySelector('button[aria-label="关闭添加项目"]'));

      act(() => root.unmount());
      root = createRoot(host);
      stubPointer(false);
      act(() => {
        root.render(
          <TransportProvider transport={transport}>
            <LocalMachine value={{ spaceId: "default", machineId: "m-1" }}>
              <TooltipProvider>
                <AddProjectSheet open onOpenChange={() => {}} onAdded={() => {}} onOpenProject={() => {}} />
              </TooltipProvider>
            </LocalMachine>
          </TransportProvider>,
        );
      });
      await flushFrame();

      expect(document.activeElement).toBe(activeDialog());
      expect(document.activeElement).not.toBe(searchInput());
      expect(document.activeElement).not.toBe(activeDialog().querySelector('button[aria-label="关闭添加项目"]'));
    } finally {
      transport.dispose();
    }
  });
});
