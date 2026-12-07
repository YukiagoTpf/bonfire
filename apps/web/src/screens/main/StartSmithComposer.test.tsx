// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { MaybeDoneError } from "@/model/transport";
import { TooltipProvider } from "@/ui/Tooltip";

import { StartSmithComposer } from "./StartSmithComposer";

const placeholder = "跟 Keeper 说要做什么（会在 my-mac 上开一个）";
const sendLabel = "发给 Keeper，开一个新的";

function pendingRequest() {
  let resolve!: (id: string) => void;
  let reject!: (error: Error) => void;
  const promise = new Promise<string>((done, fail) => {
    resolve = done;
    reject = fail;
  });
  return { promise, resolve, reject };
}

describe("StartSmithComposer", () => {
  let host: HTMLDivElement;
  let root: Root;
  let transport: FakeTransport;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    transport = new FakeTransport(SCENARIOS["no-smith"]);
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    transport.dispose();
    host.remove();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  const composer = (projectId: string, onStarted?: (id: string) => void) => (
    <TransportProvider transport={transport}>
      <TooltipProvider>
        <StartSmithComposer projectId={projectId} onStarted={onStarted} />
      </TooltipProvider>
    </TransportProvider>
  );
  const field = () => host.querySelector("textarea")!;
  const send = () => host.querySelector<HTMLButtonElement>(`button[aria-label="${sendLabel}"]`)!;
  const typeDraft = (text: string) => {
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")?.set?.call(field(), text);
      field().dispatchEvent(new Event("input", { bubbles: true }));
    });
  };

  it("names the target computer, falling back to the project's computer when unknown", () => {
    expect(renderToStaticMarkup(composer("notes"))).toContain(`placeholder="${placeholder}"`);
    expect(renderToStaticMarkup(composer("unknown"))).toContain('placeholder="跟 Keeper 说要做什么（会在这个项目的电脑上开一个）"');
  });

  it("sends the draft once, keeps the field enabled, and carries new words into the new conversation", async () => {
    const request = pendingRequest();
    const ask = vi.spyOn(transport, "askKeeper").mockReturnValue(request.promise);
    const onStarted = vi.fn();
    act(() => root.render(composer("notes", onStarted)));
    typeDraft("整理测试笔记");
    act(() => {
      send().click();
      send().click();
    });
    expect(ask).toHaveBeenCalledExactlyOnceWith("notes", "整理测试笔记");
    expect(host.textContent).toContain("正在开 Keeper，可能要一分钟");
    expect(field().disabled).toBe(false);
    expect(field().value).toBe("");
    typeDraft("补充一条");
    await act(async () => request.resolve("new-smith"));
    expect(onStarted).toHaveBeenCalledExactlyOnceWith("new-smith");
    expect(transport.drafts.get("new-smith")).toBe("补充一条");
  });

  it("does not ask herdr to start when the project machine has no runtime, and restores the draft", async () => {
    const scenario = SCENARIOS["no-smith"];
    const snapshot = scenario.snapshot();
    snapshot.envs = snapshot.envs.filter((env) => env.hostKind !== "runtime");
    transport.dispose();
    transport = new FakeTransport({ title: "no runtime", snapshot: () => snapshot });
    const ask = vi.spyOn(transport, "askKeeper");
    act(() => root.render(composer("notes")));
    expect(host.textContent).toContain("enabled = true");
    typeDraft("整理测试笔记");
    await act(async () => send().click());
    expect(ask).not.toHaveBeenCalled();
    expect(field().value).toContain("整理测试笔记");
    expect(host.textContent).toContain("不会改用 herdr");
  });

  it("puts back the unsent words without replacing anything typed while starting", async () => {
    const request = pendingRequest();
    vi.spyOn(transport, "askKeeper").mockReturnValue(request.promise);
    act(() => root.render(composer("notes")));
    typeDraft("整理测试笔记");
    act(() => send().click());
    typeDraft("补充一条");
    await act(async () => request.reject(new Error("电脑离线")));
    expect(field().value).toBe("补充一条\n整理测试笔记");
    expect(host.textContent).toContain("没开成：电脑离线");
  });

  it("keeps the uncertainty notice without restoring words that may already have arrived", async () => {
    vi.spyOn(transport, "askKeeper").mockRejectedValue(new MaybeDoneError("可能已经发出去了，先看看对话"));
    act(() => root.render(composer("notes")));
    typeDraft("整理测试笔记");
    await act(async () => send().click());
    expect(field().value).toBe("");
    expect(host.textContent).toContain("可能已经发出去了，先看看对话");
  });
});
