// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { useSessionScroll } from "./EarlierTurns";

describe("useSessionScroll", () => {
  let root: Root;
  let host: HTMLDivElement;
  let height: number;
  let scroll: ReturnType<typeof useSessionScroll>;
  let callbacks: Map<Element, ResizeObserverCallback>;

  function Harness({ sessionId }: { sessionId: string }) {
    scroll = useSessionScroll(sessionId);
    return (
      <div ref={scroll.scroller} onScroll={scroll.onScroll} data-at-bottom={scroll.atBottom}>
        <div><p>Reading position</p></div>
      </div>
    );
  }

  function mount(sessionId = "session") {
    act(() => root.render(<Harness sessionId={sessionId} />));
  }

  function moveTo(top: number) {
    const el = scroll.scroller.current!;
    act(() => {
      el.scrollTop = top;
      el.dispatchEvent(new Event("scroll"));
    });
  }

  function grow(pixels: number) {
    height += pixels;
    const content = scroll.scroller.current!.firstElementChild!;
    const notify = callbacks.get(content);
    expect(notify).toBeTypeOf("function");
    act(() => notify?.([], {} as ResizeObserver));
  }

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    callbacks = new Map();
    vi.stubGlobal("ResizeObserver", class {
      private target?: Element;

      constructor(private notify: ResizeObserverCallback) {}

      observe(target: Element) {
        this.target = target;
        callbacks.set(target, this.notify);
      }

      disconnect() {
        if (this.target) callbacks.delete(this.target);
      }
    });
    height = 1_000;
    vi.spyOn(Element.prototype, "scrollHeight", "get").mockImplementation(() => height);
    vi.spyOn(Element.prototype, "clientHeight", "get").mockReturnValue(300);
    const tops = new WeakMap<Element, number>();
    vi.spyOn(Element.prototype, "scrollTop", "get").mockImplementation(function (this: Element) {
      return tops.get(this) ?? 0;
    });
    vi.spyOn(Element.prototype, "scrollTop", "set").mockImplementation(function (this: Element, top: number) {
      tops.set(this, Math.max(0, Math.min(top, height - this.clientHeight)));
    });
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it("follows content-only growth after scrolling within 80 pixels of the bottom", () => {
    mount();
    moveTo(621);
    grow(200);
    expect(scroll.scroller.current?.scrollTop).toBe(900);
    expect(scroll.atBottom).toBe(true);
  });

  it("keeps the reading position at 80 pixels and resumes following after scrolling down", () => {
    mount();
    moveTo(620);
    expect(scroll.atBottom).toBe(false);
    grow(200);
    expect(scroll.scroller.current?.scrollTop).toBe(620);
    moveTo(900);
    grow(150);
    expect(scroll.scroller.current?.scrollTop).toBe(1_050);
  });

  it("anchors an earlier page once across observer and parent updates", () => {
    mount();
    moveTo(100);
    scroll.beginHold();
    grow(240);
    expect(scroll.scroller.current?.scrollTop).toBe(340);
    mount();
    expect(scroll.scroller.current?.scrollTop).toBe(340);
    scroll.endHold();
    mount();
    grow(110);
    expect(scroll.scroller.current?.scrollTop).toBe(340);
  });

  it("tracks the visible text as content grows above it without native anchoring", () => {
    mount();
    const el = scroll.scroller.current!;
    const visible = el.querySelector("p")!;
    let naturalTop = 220;
    vi.stubGlobal("CSS", { supports: () => false });
    Object.defineProperty(document, "elementFromPoint", { configurable: true, value: () => visible });
    vi.spyOn(visible, "getBoundingClientRect").mockImplementation(() => new DOMRect(0, naturalTop - el.scrollTop, 250, 40));
    try {
      moveTo(210);
      naturalTop += 120;
      grow(120);
      expect(el.scrollTop).toBe(330);
      expect(visible.getBoundingClientRect().top).toBe(10);
      grow(150);
      expect(el.scrollTop).toBe(330);
    } finally {
      Reflect.deleteProperty(document, "elementFromPoint");
    }
  });

  it("ignores a stale earlier-page callback after switching sessions", () => {
    mount();
    const { endHold } = scroll;
    mount("another-session");
    moveTo(120);
    scroll.beginHold();
    endHold();
    grow(180);
    grow(140);
    expect(scroll.scroller.current?.scrollTop).toBe(440);
  });

  it("releases the earlier-page anchor even when only the load button re-renders", () => {
    let frame: FrameRequestCallback | undefined;
    vi.stubGlobal("requestAnimationFrame", (callback: FrameRequestCallback) => {
      frame = callback;
      return 1;
    });
    mount();
    moveTo(100);
    scroll.beginHold();
    grow(200);
    scroll.endHold();
    frame?.(0);
    grow(150);
    expect(scroll.scroller.current?.scrollTop).toBe(300);
  });
});
