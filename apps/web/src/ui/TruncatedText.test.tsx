// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { TooltipProvider } from "./Tooltip";
import { splitMiddlePath, TruncatedPath, TruncatedText } from "./TruncatedText";

type ResizeCallback = (entries: ResizeObserverEntry[], observer: ResizeObserver) => void;

class MockResizeObserver {
  static instances: MockResizeObserver[] = [];
  private cb: ResizeCallback;
  observed = new Set<Element>();

  constructor(cb: ResizeCallback) {
    this.cb = cb;
    MockResizeObserver.instances.push(this);
  }

  observe(el: Element) {
    this.observed.add(el);
  }

  unobserve(el: Element) {
    this.observed.delete(el);
  }

  disconnect() {
    this.observed.clear();
  }

  trigger() {
    this.cb([], this as unknown as ResizeObserver);
  }
}

function setSizes(el: HTMLElement, scrollWidth: number, clientWidth: number) {
  Object.defineProperty(el, "scrollWidth", { configurable: true, get: () => scrollWidth });
  Object.defineProperty(el, "clientWidth", { configurable: true, get: () => clientWidth });
}

function stubMatchMedia(touchOnly: boolean) {
  vi.stubGlobal(
    "matchMedia",
    vi.fn((query: string) => ({
      matches: touchOnly ? query === "(hover: none)" : query.includes("any-hover: hover") || query.includes("pointer: fine"),
      media: query,
      onchange: null,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => false,
    })),
  );
}

describe("splitMiddlePath", () => {
  it("splits deep paths to keep the last two folders/segments visible in the tail", () => {
    const full = "/home/me/code/github.com/acme/bonfire/apps/web";
    const [head, tail] = splitMiddlePath(full);
    expect(head).toBe("/home/me/code/github.com/acme/bonfire");
    expect(tail).toBe("/apps/web");
    expect(head + tail).toBe(full);
  });

  it("handles machine-prefixed LocationRow lines, Windows paths, trailing slashes, and single segments", () => {
    const loc = "my-mac · /home/me/code/bonfire/apps/web";
    expect(splitMiddlePath(loc)).toEqual(["my-mac · /home/me/code/bonfire", "/apps/web"]);

    const win = "C:\\Users\\dev\\code\\bonfire\\apps\\web";
    expect(splitMiddlePath(win)).toEqual(["C:\\Users\\dev\\code\\bonfire", "\\apps\\web"]);

    const trailing = "/home/me/code/bonfire/";
    expect(splitMiddlePath(trailing)).toEqual(["/home/me", "/code/bonfire/"]);

    expect(splitMiddlePath("README.md")).toEqual(["README.md", ""]);
  });

  it("falls back to keeping only the final segment when the last two segments are very long", () => {
    const path = "/home/me/code/very-long-intermediate-directory-name/target-file.tsx";
    const [head, tail] = splitMiddlePath(path);
    expect(tail).toBe("/target-file.tsx");
    expect(head + tail).toBe(path);
  });
});

function openTooltipPopup(): HTMLElement | null {
  return document.body.querySelector<HTMLElement>("[data-tooltip-popup][data-open]");
}

describe("TruncatedText & TruncatedPath", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    vi.useFakeTimers();
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    MockResizeObserver.instances = [];
    vi.stubGlobal("ResizeObserver", MockResizeObserver);
    stubMatchMedia(false);
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.useRealTimers();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it("shows full text tooltip on hover and keyboard focus and sets tabIndex=0 only when truncated", async () => {
    let scrollWidth = 240;
    let clientWidth = 100;
    vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockImplementation(() => scrollWidth);
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockImplementation(() => clientWidth);

    const longName = "acme-api · 修复多集群长连接超时会话";
    await act(async () => {
      root.render(
        <TooltipProvider>
          <TruncatedText className="min-w-0 flex-1">{longName}</TruncatedText>
        </TooltipProvider>,
      );
    });

    const el = host.querySelector<HTMLElement>("[data-truncated-text]")!;
    expect(el.getAttribute("tabindex")).toBe("0");
    expect(el.getAttribute("aria-label")).toBe(longName);

    // Hover shows tooltip with full text (Base UI starts restMs timer on mousemove).
    await act(async () => {
      el.dispatchEvent(new MouseEvent("pointerenter", { bubbles: true }));
      el.dispatchEvent(new MouseEvent("mouseenter", { bubbles: true }));
      el.dispatchEvent(new MouseEvent("mousemove", { bubbles: true, movementX: 4, movementY: 4 }));
      await vi.advanceTimersByTimeAsync(500);
    });
    expect(openTooltipPopup()?.textContent).toBe(longName);

    await act(async () => {
      el.dispatchEvent(new MouseEvent("mouseleave", { bubbles: true }));
      el.dispatchEvent(new MouseEvent("mouseout", { bubbles: true }));
      await vi.advanceTimersByTimeAsync(100);
    });
    expect(openTooltipPopup()).toBeNull();

    // Keyboard focus also opens tooltip with full text.
    await act(async () => {
      document.dispatchEvent(new KeyboardEvent("keydown", { key: "Tab", bubbles: true }));
      el.focus();
      await vi.advanceTimersByTimeAsync(500);
    });
    expect(openTooltipPopup()?.textContent).toBe(longName);

    // When container widens so it fits, ResizeObserver re-check drops tabIndex and disables tooltip.
    scrollWidth = 80;
    clientWidth = 100;
    await act(async () => {
      el.blur();
      for (const ro of MockResizeObserver.instances) ro.trigger();
      await vi.advanceTimersByTimeAsync(100);
    });
    expect(el.hasAttribute("tabindex")).toBe(false);
    expect(el.hasAttribute("aria-label")).toBe(false);

    await act(async () => {
      el.dispatchEvent(new MouseEvent("mouseenter", { bubbles: true }));
      el.dispatchEvent(new MouseEvent("mousemove", { bubbles: true, movementX: 4, movementY: 4 }));
      await vi.advanceTimersByTimeAsync(500);
    });
    expect(openTooltipPopup()).toBeNull();
  });

  it("re-checks truncation when text prop changes", async () => {
    const widths = new Map<string, { scroll: number; client: number }>();
    vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockImplementation(function (this: HTMLElement) {
      return widths.get(this.textContent ?? "")?.scroll ?? 40;
    });
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockImplementation(function (this: HTMLElement) {
      return widths.get(this.textContent ?? "")?.client ?? 120;
    });

    const shortText = "short";
    const longText = "very-long-session-identifier-that-overflows";
    widths.set(shortText, { scroll: 40, client: 120 });
    widths.set(longText, { scroll: 260, client: 120 });

    await act(async () => {
      root.render(
        <TooltipProvider>
          <TruncatedText>{shortText}</TruncatedText>
        </TooltipProvider>,
      );
    });
    const el = host.querySelector<HTMLElement>("[data-truncated-text]")!;
    expect(el.hasAttribute("tabindex")).toBe(false);

    await act(async () => {
      root.render(
        <TooltipProvider>
          <TruncatedText>{longText}</TruncatedText>
        </TooltipProvider>,
      );
    });
    expect(el.getAttribute("tabindex")).toBe("0");

    await act(async () => {
      root.render(
        <TooltipProvider>
          <TruncatedText>{shortText}</TruncatedText>
        </TooltipProvider>,
      );
    });
    expect(el.hasAttribute("tabindex")).toBe(false);
  });

  it("renders path variant with middle truncation tail, preserves full textContent, and opens wide mono tooltip", async () => {
    const fullPath = "/home/me/code/github.com/acme/bonfire/apps/web";

    await act(async () => {
      root.render(
        <TooltipProvider>
          <TruncatedPath className="min-w-0 flex-1">{fullPath}</TruncatedPath>
        </TooltipProvider>,
      );
    });

    const rootEl = host.querySelector<HTMLElement>("[data-truncated-text]")!;
    const spans = rootEl.querySelectorAll("span");
    expect(spans).toHaveLength(2);
    const [headSpan, tailSpan] = [spans[0]!, spans[1]!];

    // Full path remains intact in DOM textContent for selection and copy.
    expect(rootEl.textContent).toBe(fullPath);
    expect(headSpan.className).toContain("truncate");
    expect(tailSpan.className).toContain("shrink-0");
    expect(tailSpan.textContent).toBe("/apps/web");
    expect(rootEl.className).toContain("select-text");
    expect(rootEl.className).toContain("font-mono");

    // Stub head overflow (only head truncates while tail stays visible).
    setSizes(rootEl, 180, 180);
    setSizes(headSpan, 240, 100);
    setSizes(tailSpan, 80, 80);

    await act(async () => {
      for (const ro of MockResizeObserver.instances) ro.trigger();
    });

    expect(rootEl.getAttribute("tabindex")).toBe("0");
    await act(async () => {
      rootEl.dispatchEvent(new MouseEvent("pointerenter", { bubbles: true }));
      rootEl.dispatchEvent(new MouseEvent("mouseenter", { bubbles: true }));
      rootEl.dispatchEvent(new MouseEvent("mousemove", { bubbles: true, movementX: 4, movementY: 4 }));
      await vi.advanceTimersByTimeAsync(500);
    });

    const tip = openTooltipPopup();
    expect(tip).not.toBeNull();
    expect(tip?.textContent).toBe(fullPath);
    expect(tip?.className).toContain("max-w-[min(32rem,90vw)]");
    expect(tip?.className).toContain("break-all");
    expect(tip?.className).toContain("font-mono");
  });

  it("omits tabIndex on touch-only layouts and when focusable=false while staying selectable", async () => {
    stubMatchMedia(true);
    vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockReturnValue(240);
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(100);

    const onTruncated = vi.fn();
    await act(async () => {
      root.render(
        <TooltipProvider>
          <TruncatedPath onTruncatedChange={onTruncated}>/home/me/code/bonfire/apps/web</TruncatedPath>
        </TooltipProvider>,
      );
    });

    const touchEl = host.querySelector<HTMLElement>("[data-truncated-text]")!;
    expect(touchEl.hasAttribute("tabindex")).toBe(false);
    expect(touchEl.className).toContain("select-text");
    expect(onTruncated).toHaveBeenLastCalledWith(true);

    // Hover-capable desktop with focusable={false} (used inside interactive buttons) also omits tabIndex.
    stubMatchMedia(false);
    await act(async () => {
      root.render(
        <TooltipProvider>
          <TruncatedText focusable={false} noTooltip>
            Leader：很长的会话名称
          </TruncatedText>
        </TooltipProvider>,
      );
    });
    const innerEl = host.querySelector<HTMLElement>("[data-truncated-text]")!;
    expect(innerEl.hasAttribute("tabindex")).toBe(false);
  });

  it("does not open tooltip on pointer-triggered focus", async () => {
    vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockReturnValue(240);
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(100);

    await act(async () => {
      root.render(
        <TooltipProvider>
          <TruncatedText>acme-api · 指针点击聚焦测试</TruncatedText>
        </TooltipProvider>,
      );
    });

    const el = host.querySelector<HTMLElement>("[data-truncated-text]")!;
    await act(async () => {
      document.dispatchEvent(new Event("pointerdown", { bubbles: true }));
      el.focus();
      await vi.advanceTimersByTimeAsync(500);
    });
    expect(openTooltipPopup()).toBeNull();
  });
});
