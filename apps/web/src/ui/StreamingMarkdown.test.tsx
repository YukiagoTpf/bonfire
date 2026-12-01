// @vitest-environment jsdom
import { act, use } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { MarkdownContent, OpenMarkdownFence, StreamingMarkdown } from "./StreamingMarkdown";

const renderBlock = vi.fn<(source: string, open: boolean) => void>();

vi.mock("./Markdown", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./Markdown")>();
  return {
    ...actual,
    Markdown(props: Parameters<typeof actual.Markdown>[0]) {
      renderBlock(props.children, use(OpenMarkdownFence));
      return <actual.Markdown {...props} />;
    },
  };
});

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
    const tail = host.querySelector("pre");
    expect(tail).not.toBeNull();
    expect(renderBlock.mock.lastCall).toEqual(["```sh\nprintf hello", true]);
    renderBlock.mockClear();

    render("First.\n\n```sh\nprintf hello\n```");
    expect(renderBlock.mock.calls).toEqual([["```sh\nprintf hello\n```", false]]);
    expect(host.querySelector("pre")).toBe(tail);
  });

  it("gives streamed and finished Markdown the same root, block styles and flow edges", () => {
    const source = "First.\n\n## Heading\n\n- One\n- Two\n\n```sh\nprintf hello\n```\n\nLast.";
    function layout(streaming: boolean) {
      act(() => root.render(<MarkdownContent streaming={streaming}>{source}</MarkdownContent>));
      const wrapper = host.firstElementChild!;
      const blocks = Array.from(wrapper.children).flatMap((child) =>
        child.classList.contains("contents")
          ? Array.from(child.children).filter((element) => !element.hasAttribute("hidden"))
          : [child],
      );
      return {
        root: [wrapper.tagName, wrapper.className],
        blocks: blocks.map((element) => ({
          tag: element.tagName,
          style: element.className,
          first: element.matches(":first-child"),
          last: element.matches(":last-child"),
        })),
      };
    }

    expect(layout(true)).toEqual(layout(false));
  });
});
