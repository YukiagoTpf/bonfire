// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { TooltipProvider } from "@/ui/Tooltip";

import { DispatchSheet } from "./DispatchSheet";

describe("DispatchSheet runtime guard", () => {
  let host: HTMLDivElement;
  let root: Root;
  let transport: FakeTransport;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    const scenario = SCENARIOS["no-smith"];
    const snapshot = scenario.snapshot();
    snapshot.envs = snapshot.envs.filter((env) => env.hostKind !== "runtime");
    transport = new FakeTransport({ title: "no runtime", snapshot: () => snapshot });
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    transport.dispose();
    host.remove();
    document.body.innerHTML = "";
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it("does not bypass the missing-runtime guard when Enter submits the textarea", () => {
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
      const setter = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(textarea), "value")?.set;
      setter?.call(textarea, "整理测试笔记");
      textarea.dispatchEvent(new Event("input", { bubbles: true }));
    });
    act(() => {
      textarea.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
    });

    expect(ask).not.toHaveBeenCalled();
    expect(textarea.value).toBe("整理测试笔记");
    expect(document.body.textContent).toContain("不会改用 herdr");
  });
});
