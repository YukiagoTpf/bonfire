// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { LocalMachine } from "@/model/localMachine";
import type { HubSnapshot } from "@/model/types";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { ToastProvider } from "@/ui/Toast";
import { TooltipProvider } from "@/ui/Tooltip";

import { NewTaskSheet } from "./NewTaskSheet";
import { buildPhoneHomeModel } from "./phoneModel";

function setTextareaValue(textarea: HTMLTextAreaElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(textarea), "value")?.set;
  setter?.call(textarea, value);
  textarea.dispatchEvent(new Event("input", { bubbles: true }));
}

async function flush() {
  await act(async () => {
    await Promise.resolve();
    await Promise.resolve();
    await Promise.resolve();
  });
}

function makeTaskSheetSnapshot(): HubSnapshot {
  const snap: HubSnapshot = structuredClone(SCENARIOS.default.snapshot());
  snap.hub.caps.taskGroups = true;
  snap.hub.caps.userLeaders = true;
  snap.hub.caps.userWorkers = true;
  snap.envs = snap.envs.map((env) =>
    env.hostKind === "runtime" ? { ...env, caps: [...new Set([...(env.caps ?? []), "worktrees"])] } : env,
  );
  // Add an offline computer with a project location to test offline disabled row in target picker.
  const baseMachine = snap.machines[0]!;
  snap.machines.push({ ...baseMachine, id: "m-off", name: "old-box", online: false });
  snap.projects.push({
    id: "infra",
    name: "infra",
    keys: [],
    rev: 1,
    dirs: ["/home/me/infra"],
    machines: ["old-box"],
    locations: [{ machineId: "m-off", machineName: "old-box", envId: "native", dir: "/home/me/infra" }],
    git: true,
    branch: "main",
    createdAt: snap.now - 3_600_000,
    pinned: false,
  });

  // Ensure two Leaders on task t-login for New Worker parent Leader selector.
  const leader1 = snap.sessions.find((s) => s.id === "claude:l-login")!;
  leader1.taskId = "t-login";
  leader1.title = "方案和实现";
  leader1.titleByUser = true;
  leader1.machineId = "m-1";
  leader1.machine = "my-mac";
  const leader2 = structuredClone(leader1);
  leader2.id = "codex:l-review";
  leader2.agent = "codex";
  leader2.title = "审每个 diff";
  leader2.titleByUser = true;
  snap.sessions.push(leader2);
  const task = snap.tasks.find((t) => t.id === "t-login");
  if (task) {
    task.leaderSessionId = leader1.id;
    task.leaderSessionIds = [leader1.id, leader2.id];
  }
  return snap;
}

describe("NewTaskSheet (layout 14.3, 13.4, 13.7)", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    window.localStorage.clear();
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    document.body.innerHTML = "";
    window.localStorage.clear();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  function renderSheet(transport: FakeTransport, ui: React.ReactNode) {
    act(() => {
      root.render(
        <TooltipProvider>
          <LiveRegionProvider>
            <ToastProvider>
              <LocalMachine value={{ spaceId: "default", machineId: "m-1" }}>
                <TransportProvider transport={transport}>{ui}</TransportProvider>
              </LocalMachine>
            </ToastProvider>
          </LiveRegionProvider>
        </TooltipProvider>,
      );
    });
  }

  it("shows grouped target picker with offline computer disabled, recent strip, Antigravity/未安装, and Keeper as last agent item collapsing extra pills", async () => {
    const snap = makeTaskSheetSnapshot();
    const transport = new FakeTransport({
      title: "new-task-sheet",
      snapshot: () => snap,
      fake: { instantLaunchers: true },
    });
    const askKeeperSpy = vi.spyOn(transport, "askKeeper");
    const onOpen = vi.fn();

    renderSheet(
      transport,
      <NewTaskSheet
        open
        mode={{ kind: "task", projectId: "acme-api", machineId: "m-1" }}
        onOpenChange={() => {}}
        onOpen={onOpen}
        onOpenAddProject={() => {}}
      />,
    );
    await flush();

    // Target row & recent strip & placeholder.
    expect(document.body.querySelector("[data-start-project-trigger]")?.textContent).toContain("acme-api");
    expect(document.body.querySelector("[data-recent-targets]")).toBeTruthy();
    const textarea = document.body.querySelector<HTMLTextAreaElement>("textarea")!;
    expect(textarea.placeholder).toBe("描述任务，@ 引用文件");

    // Target picker groups by computer and disables offline targets.
    act(() => document.body.querySelector<HTMLButtonElement>("[data-start-project-trigger]")!.click());
    await flush();
    const offlineBtn = document.body.querySelector<HTMLButtonElement>("[data-offline-target]");
    expect(offlineBtn).toBeTruthy();
    expect(offlineBtn?.disabled).toBe(true);
    expect(document.body.querySelector("[data-target-picker]")?.textContent).toContain("添加项目");
    // Close picker sheet.
    const closePicker = document.body.querySelector<HTMLButtonElement>('button[aria-label="关闭电脑与项目"]')!;
    act(() => closePicker.click());
    await flush();

    // Worktree & model pills visible before picking Keeper.
    expect(document.body.querySelector("[data-new-task-model]")).toBeTruthy();
    expect(document.body.querySelector("[data-new-task-worktree]")).toBeTruthy();

    // Open Agent menu: lists Antigravity and puts 「acme-api Keeper」 as the LAST item.
    act(() => document.body.querySelector<HTMLButtonElement>("[data-new-task-agent]")!.click());
    await flush();
    const menuItems = Array.from(document.body.querySelectorAll<HTMLElement>('[role="menuitem"]'));
    const labels = menuItems.map((el) => el.textContent ?? "");
    expect(labels.some((t) => t.includes("Antigravity"))).toBe(true);
    expect(labels.at(-1)).toContain("acme-api Keeper");

    // Selecting Keeper collapses model & worktree pills and sends via askKeeper.
    act(() => menuItems.at(-1)!.click());
    await flush();
    expect(document.body.querySelector("[data-new-task-model]")).toBeNull();
    expect(document.body.querySelector("[data-new-task-worktree]")).toBeNull();

    act(() => setTextareaValue(textarea, "把审计日志加到账本"));
    await flush();
    const submit = document.body.querySelector<HTMLButtonElement>('button[type="submit"]')!;
    await act(async () => {
      submit.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(askKeeperSpy).toHaveBeenCalledWith("acme-api", "把审计日志加到账本", expect.any(String));

    transport.dispose();
  });

  it("reuses the same sheet for 「新建 Leader」 passing taskId and 「同一个 worktree」", async () => {
    const snap = makeTaskSheetSnapshot();
    const transport = new FakeTransport({
      title: "new-leader-sheet",
      snapshot: () => snap,
      fake: { instantLaunchers: true },
    });
    const startLeaderSpy = vi.spyOn(transport, "startLeader");
    const onOpen = vi.fn();
    const task = buildPhoneHomeModel(transport.getSnapshot()).tasks.find((t) => t.id === "t-login")!;

    renderSheet(
      transport,
      <NewTaskSheet
        open
        mode={{ kind: "leader", task }}
        onOpenChange={() => {}}
        onOpen={onOpen}
      />,
    );
    await flush();

    // No target picker in Leader mode; worktree defaults to 「同一个 worktree」.
    expect(document.body.querySelector("[data-start-project-trigger]")).toBeNull();
    expect(document.body.querySelector("[data-new-task-worktree]")?.textContent).toContain("同一个 worktree");

    const textarea = document.body.querySelector<HTMLTextAreaElement>("textarea")!;
    expect(textarea.placeholder).toBe("描述任务…");
    act(() => setTextareaValue(textarea, "专门审每个 PR diff"));
    await flush();

    const submit = document.body.querySelector<HTMLButtonElement>('button[type="submit"]')!;
    await act(async () => {
      submit.click();
      await new Promise((r) => setTimeout(r, 160));
    });

    expect(startLeaderSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        taskId: "t-login",
        prompt: "专门审每个 PR diff",
      }),
    );
    expect(onOpen).toHaveBeenCalledTimes(1);

    transport.dispose();
  });

  it("reuses the same sheet for 「新建 Worker」 with parent Leader selector and 「Leader 的 worktree」", async () => {
    const snap = makeTaskSheetSnapshot();
    const transport = new FakeTransport({
      title: "new-worker-sheet",
      snapshot: () => snap,
      fake: { instantLaunchers: true },
    });
    const startWorkerSpy = vi.spyOn(transport, "startWorker");
    const onOpen = vi.fn();
    const task = buildPhoneHomeModel(transport.getSnapshot()).tasks.find((t) => t.id === "t-login")!;

    renderSheet(
      transport,
      <NewTaskSheet
        open
        mode={{ kind: "worker", task, defaultParentLeaderId: "codex:l-review" }}
        onOpenChange={() => {}}
        onOpen={onOpen}
      />,
    );
    await flush();

    // Parent Leader pill shows selected Leader; worktree defaults to 「Leader 的 worktree」.
    expect(document.body.querySelector("[data-parent-leader-pill]")?.textContent).toContain("审每个 diff");
    expect(document.body.querySelector("[data-new-task-worktree]")?.textContent).toContain("Leader 的 worktree");

    const textarea = document.body.querySelector<HTMLTextAreaElement>("textarea")!;
    act(() => setTextareaValue(textarea, "跑完整个 auth 单测"));
    await flush();

    const submit = document.body.querySelector<HTMLButtonElement>('button[type="submit"]')!;
    await act(async () => {
      submit.click();
      await new Promise((r) => setTimeout(r, 160));
    });

    expect(startWorkerSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        parentId: "codex:l-review",
        prompt: "跑完整个 auth 单测",
      }),
    );
    expect(onOpen).toHaveBeenCalledTimes(1);

    transport.dispose();
  });
});
