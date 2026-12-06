// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

import { copyText } from "@/lib/clipboard";
import { LiveRegionProvider } from "./LiveRegion";
import { useCopy } from "./useCopy";

vi.mock("@/lib/clipboard", () => ({ copyText: vi.fn() }));

function CopyControl() {
  const { state, copy } = useCopy();
  return <button type="button" onClick={() => void copy("sample")}>{state}</button>;
}

let root: Root;
let host: HTMLDivElement;
let button: HTMLButtonElement;

beforeEach(() => {
  vi.useFakeTimers();
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.mocked(copyText).mockReset();
  host = document.body.appendChild(document.createElement("div"));
  root = createRoot(host);
  act(() => root.render(<LiveRegionProvider><CopyControl /></LiveRegionProvider>));
  button = host.querySelector("button")!;
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

it("announces failure and restarts the 1500 ms feedback interval on another click", async () => {
  vi.mocked(copyText).mockResolvedValue(false);
  await act(async () => button.click());
  expect(button.textContent).toBe("failed");
  expect(host.textContent).toContain("没复制成，可手动选中复制");
  act(() => { vi.advanceTimersByTime(1000); });
  await act(async () => button.click());
  act(() => { vi.advanceTimersByTime(1499); });
  expect(button.textContent).toBe("failed");
  act(() => { vi.advanceTimersByTime(1); });
  expect(button.textContent).toBe("idle");
});

it("shows only the latest completed attempt and clears the timer on unmount", async () => {
  let finishFirst!: (result: boolean) => void;
  vi.mocked(copyText)
    .mockReturnValueOnce(new Promise((resolve) => { finishFirst = resolve; }))
    .mockResolvedValueOnce(true);
  await act(async () => button.click());
  expect(button.textContent).toBe("idle");
  await act(async () => button.click());
  expect(button.textContent).toBe("copied");
  await act(async () => finishFirst(false));
  expect(button.textContent).toBe("copied");
  expect(host.textContent).toContain("已复制");
  expect(host.textContent).not.toContain("没复制成");
  act(() => root.render(null));
  expect(vi.getTimerCount()).toBe(0);
});

it("ignores a pending write that finishes after unmount", async () => {
  let finish!: (result: boolean) => void;
  vi.mocked(copyText).mockReturnValue(new Promise((resolve) => { finish = resolve; }));
  await act(async () => button.click());
  act(() => root.render(null));
  await act(async () => finish(true));
  expect(vi.getTimerCount()).toBe(0);
});
