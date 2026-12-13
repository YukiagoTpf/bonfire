// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { LocalMachine } from "@/model/localMachine";
import type { HubSnapshot } from "@/model/types";
import { TooltipProvider } from "@/ui/Tooltip";

import { WelcomePage } from "./WelcomePage";

async function flushMicrotasks() {
  await act(async () => {
    await Promise.resolve();
    await Promise.resolve();
    await Promise.resolve();
  });
}

function setTextareaValue(el: HTMLTextAreaElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
  setter.call(el, value);
  el.dispatchEvent(new Event("input", { bubbles: true }));
}

describe("WelcomePage (layout 13.4)", () => {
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

  it("renders project picker title (no greeting), 5 agents + Keeper last item, 3-col model/perm picker with warning auto pill, and sorted tasks", async () => {
    const transport = new FakeTransport({
      title: "welcome-test",
      snapshot: () => {
        const snap = SCENARIOS.default.snapshot();
        snap.hub.caps.userLeaders = true;
        snap.hub.caps.taskGroups = true;
        return snap;
      },
      fake: { instantLaunchers: true },
    });
    const askKeeperSpy = vi.spyOn(transport, "askKeeper").mockResolvedValue("claude:k-acme");
    const openedKeeper: Array<[string, string | undefined]> = [];

    act(() => {
      root.render(
        <TooltipProvider>
          <LocalMachine value={{ spaceId: "welcome-1", machineId: "m-1", inDesktop: true }}>
            <TransportProvider transport={transport}>
              <WelcomePage
                onStarted={() => {}}
                onOpenProjectKeeper={(projectKey, smithId) => openedKeeper.push([projectKey, smithId])}
                onOpenTask={() => {}}
                onSelectNeed={() => {}}
                onOpenAddProject={() => {}}
              />
            </TransportProvider>
          </LocalMachine>
        </TooltipProvider>,
      );
    });
    await flushMicrotasks();

    // Project selector heading, no greeting or local status line.
    const picker = host.querySelector<HTMLButtonElement>("[data-welcome-project-picker]");
    expect(picker).not.toBeNull();
    expect(host.textContent).not.toContain("晚上好");
    expect(host.textContent).not.toContain("本机状态");

    // Composer placeholder and disabled send while empty.
    const input = host.querySelector<HTMLTextAreaElement>("[data-welcome-input]")!;
    expect(input.placeholder).toBe("描述任务，@ 引用文件");
    const sendBtn = host.querySelector<HTMLButtonElement>("[data-welcome-send]")!;
    expect(sendBtn.disabled).toBe(true);

    // Switch agent to Claude Code first so permission options include "auto".
    const agentPill = host.querySelector<HTMLButtonElement>("[data-start-agent-pill]")!;
    act(() => {
      agentPill.click();
    });
    const agentList = document.body.querySelector("[data-agent-picker-list]")!;
    expect(agentList.textContent).toContain("Claude Code");
    expect(agentList.textContent).toContain("Codex");
    expect(agentList.textContent).toContain("Pi");
    expect(agentList.textContent).toContain("Antigravity");
    expect(agentList.textContent).toContain("Grok");
    expect(agentList.textContent).toContain("未安装");
    const claudeOpt = agentList.querySelector<HTMLButtonElement>('[data-agent-option="claude"]')!;
    act(() => {
      claudeOpt.click();
    });
    await flushMicrotasks();

    // 3-column Model / Effort / Permission picker stays open across picks and surfaces auto warning pill.
    const modelPill = host.querySelector<HTMLButtonElement>("[data-start-model-pill]")!;
    act(() => {
      modelPill.click();
    });
    const threeCol = document.body.querySelector("[data-three-col-picker]");
    expect(threeCol).not.toBeNull();
    const autoBtn = document.body.querySelector<HTMLButtonElement>('[data-permission-option="auto"]');
    expect(autoBtn).not.toBeNull();
    act(() => {
      autoBtn!.click();
    });
    // Still open after picking permission so user can change model/effort in one pass.
    expect(document.body.querySelector("[data-three-col-picker]")).not.toBeNull();
    // Standalone warning permission pill appears outside the picker.
    const permPill = host.querySelector<HTMLButtonElement>('[data-start-permission-pill="auto"]');
    expect(permPill).not.toBeNull();
    expect(permPill?.getAttribute("data-permission-warning")).toBe("true");

    // Re-open agent picker and select project Keeper (last item).
    act(() => {
      host.querySelector<HTMLButtonElement>("[data-start-agent-pill]")!.click();
    });
    const keeperOpt = document.body.querySelector<HTMLButtonElement>('[data-agent-option="keeper"]')!;
    expect(keeperOpt).not.toBeNull();

    // Selecting Keeper collapses model, permission, and worktree pills.
    act(() => {
      keeperOpt.click();
    });
    expect(host.querySelector("[data-start-model-pill]")).toBeNull();
    expect(host.querySelector("[data-start-permission-pill]")).toBeNull();
    expect(host.querySelector("[data-start-worktree-pill]")).toBeNull();

    // Typing and pressing ⌘↵ submits via transport.askKeeper and opens project Keeper.
    act(() => {
      setTextareaValue(input, "帮我拆一下鉴权任务");
    });
    expect(sendBtn.disabled).toBe(false);
    act(() => {
      input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", metaKey: true, bubbles: true }));
    });
    await flushMicrotasks();
    expect(askKeeperSpy).toHaveBeenCalledTimes(1);
    expect(openedKeeper).toHaveLength(1);
    expect(openedKeeper[0]?.[1]).toBe("claude:k-acme");

    // 待处理 rows and 任务 cards render below composer.
    expect(host.querySelector("[data-welcome-needs]")).not.toBeNull();
    expect(host.querySelectorAll("[data-task-card]").length).toBeGreaterThan(0);
    transport.dispose();
  });

  it("hides worktree pill when hub lacks userLeaders capability (layout 13.4)", async () => {
    const transport = new FakeTransport({
      title: "welcome-no-leaders",
      snapshot: () => {
        const snap: HubSnapshot = SCENARIOS.default.snapshot();
        snap.hub.caps.userLeaders = false;
        return snap;
      },
      fake: { instantLaunchers: true },
    });

    act(() => {
      root.render(
        <TooltipProvider>
          <LocalMachine value={{ spaceId: "welcome-legacy", machineId: "m-1", inDesktop: true }}>
            <TransportProvider transport={transport}>
              <WelcomePage
                onStarted={() => {}}
                onOpenProjectKeeper={() => {}}
                onOpenTask={() => {}}
                onSelectNeed={() => {}}
              />
            </TransportProvider>
          </LocalMachine>
        </TooltipProvider>,
      );
    });
    await flushMicrotasks();

    expect(host.querySelector("[data-start-worktree-pill]")).toBeNull();
    transport.dispose();
  });
});
