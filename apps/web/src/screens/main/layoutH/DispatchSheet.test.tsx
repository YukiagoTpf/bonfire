// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { TooltipProvider } from "@/ui/Tooltip";

import { DispatchSheet } from "./DispatchSheet";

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
});
