// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { TooltipProvider } from "@/ui/Tooltip";

import { loadStartPrefs, rememberLastKeeper, saveStartPrefs } from "../start/startPrefs";
import { DispatchSheet } from "./DispatchSheet";
import { PhoneH } from "./PhoneH";

function setTextareaValue(textarea: HTMLTextAreaElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(textarea), "value")?.set;
  setter?.call(textarea, value);
  textarea.dispatchEvent(new Event("input", { bubbles: true }));
}

async function flush() {
  await act(async () => {
    await Promise.resolve();
    await Promise.resolve();
  });
}

describe("DispatchSheet", () => {
  let host: HTMLDivElement;
  let root: Root;
  let transport: FakeTransport;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    window.localStorage.clear();
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    transport?.dispose();
    host.remove();
    document.body.innerHTML = "";
    window.localStorage.clear();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it("does not bypass the missing-runtime guard when Enter submits the textarea", () => {
    const scenario = SCENARIOS["no-smith"];
    const snapshot = scenario.snapshot();
    snapshot.envs = snapshot.envs.filter((env) => env.hostKind !== "runtime");
    transport = new FakeTransport({ title: "no runtime", snapshot: () => snapshot });

    const ask = vi.spyOn(transport, "askKeeper");
    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <TooltipProvider>
            <DispatchSheet open onOpenChange={() => {}} onOpen={() => {}} project="notes" />
          </TooltipProvider>
        </TransportProvider>,
      );
    });

    const textarea = document.body.querySelector("textarea")!;
    expect(textarea).not.toBeNull();
    act(() => {
      setTextareaValue(textarea, "整理测试笔记");
    });
    act(() => {
      textarea.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
    });

    expect(ask).not.toHaveBeenCalled();
    expect(textarea.value).toBe("整理测试笔记");
    expect(document.body.textContent).toContain("不会改用 herdr");
  });

  it("defaults target pill to the most recently active Keeper and remembers the last Keeper dispatched to", async () => {
    transport = new FakeTransport(SCENARIOS.default);
    const ask = vi.spyOn(transport, "askKeeper");

    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <TooltipProvider>
            <DispatchSheet open onOpenChange={() => {}} onOpen={() => {}} />
          </TooltipProvider>
        </TransportProvider>,
      );
    });
    await flush();

    // In default scenario, web-shop Keeper (codex:k-shop, 5m ago) is more recent than acme-api Keeper (10m ago).
    const pill = document.body.querySelector<HTMLButtonElement>("[data-start-project-trigger]");
    expect(pill?.textContent).toContain("web-shop");
    expect(document.body.textContent).toContain("给 Keeper");
    expect(document.body.textContent).toContain("自己开");

    const textarea = document.body.querySelector("textarea")!;
    act(() => setTextareaValue(textarea, "检查结账页回归"));
    const sendBtn = Array.from(document.body.querySelectorAll<HTMLButtonElement>("button")).find(
      (b) => b.textContent === "发送",
    )!;
    await act(async () => {
      sendBtn.click();
      await Promise.resolve();
    });
    expect(ask).toHaveBeenCalledWith("web-shop", "检查结账页回归", expect.any(String));
  });

  it("switches to 「自己开」 revealing role/agent/worktree and starts via shared StartPage logic", async () => {
    const snap = SCENARIOS.default.snapshot();
    snap.hub.caps.userLeaders = true;
    snap.envs = snap.envs.map((env) =>
      env.hostKind === "runtime" ? { ...env, caps: [...new Set([...(env.caps ?? []), "worktrees"])] } : env,
    );
    transport = new FakeTransport({
      title: "dispatch-manual",
      snapshot: () => snap,
      fake: { instantLaunchers: true },
    });
    const startSession = vi.spyOn(transport, "startSession");
    const onOpen = vi.fn();

    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <TooltipProvider>
            <DispatchSheet open onOpenChange={() => {}} onOpen={onOpen} project="acme-api" />
          </TooltipProvider>
        </TransportProvider>,
      );
    });
    await flush();

    // Role/worktree controls stay hidden in 「给 Keeper」 mode.
    expect(document.body.querySelector("[data-start-pill-row]")).toBeNull();

    const manualTab = Array.from(document.body.querySelectorAll<HTMLElement>('[role="tab"]')).find(
      (el) => el.textContent === "自己开",
    )!;
    act(() => manualTab.click());
    await flush();

    expect(document.body.querySelector('[data-dispatch-sheet="manual"]')).not.toBeNull();
    expect(document.body.querySelector("[data-start-pill-row]")).not.toBeNull();
    const sessionTab = Array.from(document.body.querySelectorAll<HTMLElement>('[role="tab"]')).find(
      (el) => el.textContent === "会话",
    )!;
    act(() => sessionTab.click());
    await flush();

    const textarea = document.body.querySelector("textarea")!;
    act(() => setTextareaValue(textarea, "Run smoke check"));
    const sendBtn = Array.from(document.body.querySelectorAll<HTMLButtonElement>("button")).find(
      (b) => b.textContent === "发送",
    )!;
    await act(async () => {
      sendBtn.click();
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(startSession).toHaveBeenCalledWith(
      expect.objectContaining({
        projectId: "acme-api",
        prompt: "Run smoke check",
      }),
    );
    await vi.waitFor(() => expect(onOpen).toHaveBeenCalledTimes(1));
  });

  it("re-uploads Keeper attachments on target switch, clears with a note when the new target has no live Keeper, and never sends A's upload to B (item 1)", async () => {
    const snap = SCENARIOS.default.snapshot();
    transport = new FakeTransport({ title: "dispatch-attach", snapshot: () => snap, fake: { instantLaunchers: true } });
    const uploadSpy = vi.spyOn(transport, "upload");
    const sendSpy = vi.spyOn(transport, "send");
    const askSpy = vi.spyOn(transport, "askKeeper");

    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <TooltipProvider>
            <DispatchSheet open onOpenChange={() => {}} onOpen={() => {}} project="acme-api" />
          </TooltipProvider>
        </TransportProvider>,
      );
    });
    await flush();

    // Attach a file to acme-api's live Keeper on my-mac (claude:k-acme).
    const fileInput = document.body.querySelector<HTMLInputElement>('input[type="file"]')!;
    expect(fileInput).not.toBeNull();
    const file = new File(["hello"], "notes.txt", { type: "text/plain" });
    Object.defineProperty(fileInput, "files", { value: [file], configurable: true });
    await act(async () => {
      fileInput.dispatchEvent(new Event("change", { bubbles: true }));
      await Promise.resolve();
      await Promise.resolve();
    });
    await vi.waitFor(() => expect(uploadSpy).toHaveBeenCalledWith("claude:k-acme", expect.anything(), "notes.txt", expect.anything()));

    // Switch to web-shop (which has live Keeper codex:k-shop): must re-upload to codex:k-shop.
    const trigger = document.body.querySelector<HTMLButtonElement>("[data-start-project-trigger]")!;
    act(() => trigger.click());
    await flush();
    const shopOption = document.body.querySelector<HTMLButtonElement>('[data-start-project-option="web-shop"]')!;
    await act(async () => {
      shopOption.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    await vi.waitFor(() => expect(uploadSpy).toHaveBeenCalledWith("codex:k-shop", expect.anything(), "notes.txt", expect.anything()));

    // Switch to acme-api on dev-box (m-2/native has no live Keeper): must clear with visible note, never send via askKeeper.
    act(() => document.body.querySelector<HTMLButtonElement>("[data-start-project-trigger]")!.click());
    await flush();
    const devBoxOption = document.body.querySelector<HTMLButtonElement>('[data-start-project-option="acme-api@m-2/native"]')!;
    act(() => devBoxOption.click());
    await flush();
    expect(document.body.textContent).toContain("已清空原附件");

    // Empty message cannot be sent after clearing.
    const sendBtn = Array.from(document.body.querySelectorAll<HTMLButtonElement>("button")).find((b) => b.textContent === "发送")!;
    expect(sendBtn.disabled).toBe(true);
    expect(sendSpy).not.toHaveBeenCalled();
    expect(askSpy).not.toHaveBeenCalled();
  });

  it("preserves full proj@machine/env for last Keeper and falls back visibly when that location is offline (item 2) and checks picked runtime (item 8)", async () => {
    const snap = SCENARIOS.default.snapshot();
    saveStartPrefs("default", rememberLastKeeper(loadStartPrefs("default"), "acme-api@m-2/native"));
    transport = new FakeTransport({ title: "last-keeper-loc", snapshot: () => snap, fake: { instantLaunchers: true } });

    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <TooltipProvider>
            <DispatchSheet open onOpenChange={() => {}} onOpen={() => {}} />
          </TooltipProvider>
        </TransportProvider>,
      );
    });
    await flush();

    // Must keep dev-box (m-2/native), not silently reduce to acme-api on my-mac.
    const trigger = document.body.querySelector<HTMLButtonElement>("[data-start-project-trigger]")!;
    expect(trigger.textContent).toContain("dev-box");
    expect(trigger.textContent).toContain("acme-api");
    expect(document.body.querySelector("[data-keeper-fallback]")).toBeNull();

    // Now make m-2 offline: must fall back visibly to an online location and show the fallback note.
    act(() => root.unmount());
    root = createRoot(host);
    const offlineSnap = SCENARIOS.default.snapshot();
    offlineSnap.machines = offlineSnap.machines.map((m) => (m.id === "m-2" ? { ...m, online: false } : m));
    offlineSnap.envs = offlineSnap.envs.map((e) => (e.machineId === "m-2" ? { ...e, online: false } : e));
    transport.dispose();
    transport = new FakeTransport({ title: "last-keeper-offline", snapshot: () => offlineSnap, fake: { instantLaunchers: true } });

    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <TooltipProvider>
            <DispatchSheet open onOpenChange={() => {}} onOpen={() => {}} />
          </TooltipProvider>
        </TransportProvider>,
      );
    });
    await flush();

    const fallbackTrigger = document.body.querySelector<HTMLButtonElement>("[data-start-project-trigger]")!;
    expect(fallbackTrigger.textContent).toContain("my-mac");
    expect(document.body.querySelector("[data-keeper-fallback]")?.textContent).toContain("dev-box");

    // Picking an offline/missing-runtime location blocks sending for that location (item 8).
    act(() => fallbackTrigger.click());
    await flush();
    const offlineOpt = document.body.querySelector<HTMLButtonElement>('[data-start-project-option="acme-api@m-2/native"]')!;
    act(() => offlineOpt.click());
    await flush();
    const textarea = document.body.querySelector("textarea")!;
    act(() => setTextareaValue(textarea, "在离线机器上跑"));
    const sendBtn = Array.from(document.body.querySelectorAll<HTMLButtonElement>("button")).find((b) => b.textContent === "发送")!;
    expect(sendBtn.disabled).toBe(true);
  });

  it("keeps typed text across 「给 Keeper」 / 「自己开」 switches (item 9), does not mutate manual recents on Keeper pick (item 10), and shows role/worktree without clamped pills (item 17)", async () => {
    transport = new FakeTransport({ title: "shared-draft", snapshot: SCENARIOS.default.snapshot, fake: { instantLaunchers: true } });

    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <TooltipProvider>
            <DispatchSheet open onOpenChange={() => {}} onOpen={() => {}} />
          </TooltipProvider>
        </TransportProvider>,
      );
    });
    await flush();

    // Pick a Keeper target: recentProjects for 「自己开」 must remain empty.
    act(() => document.body.querySelector<HTMLButtonElement>("[data-start-project-trigger]")!.click());
    await flush();
    act(() => document.body.querySelector<HTMLButtonElement>('[data-start-project-option="acme-api"]')!.click());
    await flush();
    expect(loadStartPrefs("default").recentProjects).toEqual([]);

    // Type text in 「给 Keeper」, switch to 「自己开」, switch back: text survives both ways.
    const field = document.body.querySelector("textarea")!;
    act(() => setTextareaValue(field, "排查连接池泄漏"));

    const manualTab = Array.from(document.body.querySelectorAll<HTMLElement>('[role="tab"]')).find((el) => el.textContent === "自己开")!;
    act(() => manualTab.click());
    await flush();

    expect(document.body.querySelector("textarea")?.value).toBe("排查连接池泄漏");
    // Item 17: role (Leader / 会话) and worktree pill appear on default scenario, and pills are unclamped (max-w-full).
    expect(document.body.textContent).toContain("Leader");
    expect(document.body.textContent).toContain("会话");
    expect(document.body.querySelector("[data-start-worktree-pill]")).not.toBeNull();
    const pillButtons = Array.from(document.body.querySelectorAll<HTMLElement>("[data-start-pill-row] button"));
    expect(pillButtons.some((b) => b.className.includes("max-w-full"))).toBe(true);

    const keeperTab = Array.from(document.body.querySelectorAll<HTMLElement>('[role="tab"]')).find((el) => el.textContent === "给 Keeper")!;
    act(() => keeperTab.click());
    await flush();
    expect(document.body.querySelector("textarea")?.value).toBe("排查连接池泄漏");
  });

  it("selects a project added from inside DispatchSheet without replacing PhoneH's stack behind it (item 3)", async () => {
    transport = new FakeTransport({
      title: "add-in-dispatch",
      snapshot: SCENARIOS.default.snapshot,
      fake: { instantLaunchers: true, instantFolders: true },
    });

    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <TooltipProvider>
            <LiveRegionProvider>
              <PhoneH initial={{ page: "fire-keeper" }} />
            </LiveRegionProvider>
          </TooltipProvider>
        </TransportProvider>,
      );
    });
    await flush();

    // Open NewTaskSheet from RootList's 「新建任务」 button (layout 14.1, 14.3).
    const dispatchBtn = Array.from(document.body.querySelectorAll<HTMLButtonElement>("button")).find(
      (b) => b.textContent?.trim() === "新建任务",
    )!;
    act(() => dispatchBtn.click());
    await flush();
    expect(document.body.querySelector('[data-new-task-sheet="task"]')).not.toBeNull();

    // Open target picker -> click 「添加项目」 -> pick ui-kit -> submit AddProjectSheet.
    act(() => document.body.querySelector<HTMLButtonElement>("[data-start-project-trigger]")!.click());
    await flush();
    const addFolderBtn = Array.from(document.body.querySelectorAll<HTMLButtonElement>("button")).find(
      (b) => b.textContent?.includes("添加项目"),
    )!;
    act(() => addFolderBtn.click());
    await flush();

    const folderEntry = await vi.waitFor(() => {
      const el = document.body.querySelector<HTMLButtonElement>('button[data-folder-entry="/home/me/work/ui-kit"]');
      expect(el).not.toBeNull();
      return el!;
    });
    act(() => folderEntry.click());
    await flush();

    const confirmAdd = Array.from(document.body.querySelectorAll<HTMLButtonElement>("button")).find(
      (b) => b.textContent?.trim() === "添加项目",
    )!;
    await act(async () => {
      confirmAdd.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    await flush();

    // DispatchSheet stays open with ui-kit selected, and RootList remains the top nav frame behind it (no stack push).
    await vi.waitFor(() => {
      expect(document.body.querySelector<HTMLButtonElement>("[data-start-project-trigger]")?.textContent).toContain("ui-kit");
    });
    expect(document.body.querySelector('[data-nav-layer="top"] [data-root-list]')).not.toBeNull();
  });

  it("does not fall back across envs (wsl -> native) for keeperForTarget (rev2 item 6) and reports Keeper restart when session id changes (rev2 item 7)", async () => {
    const snap = SCENARIOS.default.snapshot();
    // Add a live Keeper on dev-box native (m-2/native), while acme-api also has a WSL location (m-2/wsl:Ubuntu).
    const baseKeeper = snap.sessions.find((s) => s.id === "claude:k-acme")!;
    snap.sessions = [
      ...snap.sessions,
      {
        ...baseKeeper,
        id: "m-2/native/claude:k-acme-dev",
        machineId: "m-2",
        envId: "native",
        machine: "dev-box",
        cwd: "/home/me/acme-api",
        updatedAt: snap.now,
      },
    ];
    transport = new FakeTransport({ title: "exact-env-and-restart", snapshot: () => snap, fake: { instantLaunchers: true } });
    const uploadSpy = vi.spyOn(transport, "upload");

    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <TooltipProvider>
            <DispatchSheet open onOpenChange={() => {}} onOpen={() => {}} project="acme-api" />
          </TooltipProvider>
        </TransportProvider>,
      );
    });
    await flush();

    // Switch to dev-box WSL location (m-2/wsl:Ubuntu): must NOT match dev-box's native Keeper.
    act(() => document.body.querySelector<HTMLButtonElement>("[data-start-project-trigger]")!.click());
    await flush();
    const wslOption = document.body.querySelector<HTMLButtonElement>('[data-start-project-option="acme-api@m-2/wsl:Ubuntu"]')!;
    expect(wslOption).not.toBeNull();
    act(() => wslOption.click());
    await flush();
    expect(document.body.textContent).toContain("还没有 acme-api Keeper");

    // Switch back to my-mac (claude:k-acme), attach a file, then simulate Keeper restart (new session id).
    act(() => document.body.querySelector<HTMLButtonElement>("[data-start-project-trigger]")!.click());
    await flush();
    act(() => document.body.querySelector<HTMLButtonElement>('[data-start-project-option="acme-api"]')!.click());
    await flush();

    const fileInput = document.body.querySelector<HTMLInputElement>('input[type="file"]')!;
    const file = new File(["log"], "trace.txt", { type: "text/plain" });
    Object.defineProperty(fileInput, "files", { value: [file], configurable: true });
    await act(async () => {
      fileInput.dispatchEvent(new Event("change", { bubbles: true }));
      await Promise.resolve();
      await Promise.resolve();
    });
    await vi.waitFor(() => expect(uploadSpy).toHaveBeenCalledWith("claude:k-acme", expect.anything(), "trace.txt", expect.anything()));

    // Keeper restarts with a new session id on the same machine/env.
    const restartedSnap = {
      ...snap,
      sessions: snap.sessions.map((s) => (s.id === "claude:k-acme" ? { ...s, id: "claude:k-acme-restarted" } : s)),
    };
    const restartedTransport = new FakeTransport({ title: "keeper-restarted", snapshot: () => restartedSnap, fake: { instantLaunchers: true } });
    act(() => {
      root.render(
        <TransportProvider transport={restartedTransport}>
          <TooltipProvider>
            <DispatchSheet open onOpenChange={() => {}} onOpen={() => {}} project="acme-api" />
          </TooltipProvider>
        </TransportProvider>,
      );
    });
    await flush();

    expect(document.body.textContent).toContain("Keeper 已重启");
    expect(document.body.textContent).toContain("重新添加附件");
    const sendBtn = Array.from(document.body.querySelectorAll<HTMLButtonElement>("button")).find((b) => b.textContent === "发送")!;
    expect(sendBtn.disabled).toBe(true);
    restartedTransport.dispose();
  });
});
