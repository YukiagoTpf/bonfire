// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { UpdatePrompt } from "./UpdatePrompt";

describe("UpdatePrompt", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.unstubAllGlobals();
  });

  const button = () => host.querySelector("button")!;

  it("names the build and restarts only on click", async () => {
    let resolve!: (started: boolean) => void;
    const apply = vi.fn(() => new Promise<boolean>((r) => { resolve = r; }));
    const failed = vi.fn();
    act(() => root.render(<UpdatePrompt update={{ build: 1301, applying: false }} apply={apply} failed={failed} />));
    expect(button().getAttribute("aria-label")).toBe("新版本 build 1301 已就绪 · 重启更新");
    expect(button().textContent).toContain("重启更新");
    expect(apply).not.toHaveBeenCalled();

    act(() => button().click());
    expect(apply).toHaveBeenCalledTimes(1);
    expect(button().getAttribute("aria-busy")).toBe("true");
    act(() => button().click());
    expect(apply).toHaveBeenCalledTimes(1);

    await act(async () => resolve(true));
    expect(failed).not.toHaveBeenCalled();
  });

  it("reports a restart that did not start", async () => {
    const failed = vi.fn();
    act(() => root.render(<UpdatePrompt update={{ build: 7, applying: false }} apply={() => Promise.reject(new Error("x"))} failed={failed} />));
    await act(async () => button().click());
    expect(failed).toHaveBeenCalledTimes(1);
    expect(button().getAttribute("aria-busy")).toBeNull();
  });

  it("stays busy while the shell applies", () => {
    act(() => root.render(<UpdatePrompt update={{ build: 7, applying: true }} apply={async () => true} failed={() => {}} />));
    expect(button().getAttribute("aria-busy")).toBe("true");
  });
});
