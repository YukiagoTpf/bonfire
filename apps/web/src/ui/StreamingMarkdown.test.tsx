// @vitest-environment jsdom
import { act, use } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { OpenMarkdownFence, StreamingMarkdown } from "./StreamingMarkdown";

const renderBlock = vi.fn<(source: string, open: boolean) => void>();

vi.mock("./Markdown", () => ({
  Markdown({ children }: { children: string }) {
    const open = use(OpenMarkdownFence);
    renderBlock(children, open);
    return <p>{children}</p>;
  },
}));

describe("StreamingMarkdown", () => {
  let host: HTMLDivElement;
  let root: Root;

  function render(source: string) {
    act(() => root.render(<StreamingMarkdown>{source}</StreamingMarkdown>));
  }

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    renderBlock.mockClear();
    host = document.createElement("div");
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    vi.unstubAllGlobals();
  });

  it("renders only changing blocks and fades a block on arrival", () => {
    render("First.\n\nSecond");
    const first = host.querySelector("p");
    expect(host.querySelector(".motion-stream-in")).toBeNull();
    renderBlock.mockClear();

    render("First.\n\nSecond grows");
    expect(renderBlock.mock.calls).toEqual([["Second grows", false]]);
    expect(host.querySelector("p")).toBe(first);
    renderBlock.mockClear();

    render("First.\n\nSecond grows\n\nThird");
    expect(renderBlock.mock.calls).toEqual([["Third", false]]);
    expect(host.querySelector(".motion-stream-in")?.textContent).toBe("Third");
  });

  it("flags an open tail fence and retains the same block when it closes", () => {
    render("First.\n\n```sh\nprintf hello");
    const tail = host.querySelectorAll("p").item(1);
    expect(tail).not.toBeNull();
    expect(renderBlock.mock.lastCall).toEqual(["```sh\nprintf hello", true]);
    renderBlock.mockClear();

    render("First.\n\n```sh\nprintf hello\n```");
    expect(renderBlock.mock.calls).toEqual([["```sh\nprintf hello\n```", false]]);
    expect(host.querySelectorAll("p").item(1)).toBe(tail);
  });
});
