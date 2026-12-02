// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { Composer } from "./Composer";
import { TooltipProvider } from "./Tooltip";

describe("Composer keyboard input", () => {
  let host: HTMLDivElement;
  let root: Root;
  const send = vi.fn();
  const compositionChange = vi.fn();
  const field = () => host.querySelector("textarea")!;

  function render(value = "draft", onChange = (_text: string) => {}) {
    act(() => root.render(
      <TooltipProvider>
        <Composer
          value={value}
          onChange={onChange}
          onCompositionChange={compositionChange}
          onSend={send}
          placeholder="Message"
        />
      </TooltipProvider>,
    ));
  }

  function composition(type: "compositionstart" | "compositionend") {
    act(() => {
      field().dispatchEvent(new CompositionEvent(type, { bubbles: true }));
    });
  }

  function enter(options: KeyboardEventInit & { keyCode?: number } = {}, type = "keydown", timeStamp = 10) {
    const event = new KeyboardEvent(type, {
      bubbles: true, cancelable: true, key: "Enter", code: "Enter", keyCode: 13, ...options,
    });
    Object.defineProperty(event, "timeStamp", { value: timeStamp });
    act(() => { field().dispatchEvent(event); });
    return event;
  }

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    vi.spyOn(performance, "now").mockReturnValue(10);
    send.mockClear();
    compositionChange.mockClear();
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
    render();
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it("lets Shift+Enter insert a newline and sends on Enter", () => {
    expect(enter({ shiftKey: true }).defaultPrevented).toBe(false);
    expect(send).not.toHaveBeenCalled();
    expect(enter().defaultPrevented).toBe(true);
    expect(send).toHaveBeenCalledExactlyOnceWith("draft", false);
  });

  it("leaves active IME Enter to the browser and sends on the next physical Enter after commit", () => {
    composition("compositionstart");
    expect(enter({ isComposing: true, keyCode: 229 }).defaultPrevented).toBe(false);
    expect(send).not.toHaveBeenCalled();
    composition("compositionend");
    enter({}, "keyup", 11);
    expect(enter({}, "keydown", 12).defaultPrevented).toBe(true);
    expect(send).toHaveBeenCalledExactlyOnceWith("draft", false);
  });

  it("sends on Enter after the release of the Space key that picked a candidate", () => {
    composition("compositionstart");
    enter({ key: " ", code: "Space", keyCode: 229, isComposing: true });
    composition("compositionend");
    enter({ key: " ", code: "Space", keyCode: 32 }, "keyup", 11);
    enter({}, "keydown", 12);
    expect(send).toHaveBeenCalledExactlyOnceWith("draft", false);
  });

  it("consumes one immediate Enter when compositionend arrives first", () => {
    composition("compositionstart");
    composition("compositionend");
    expect(enter().defaultPrevented).toBe(true);
    expect(send).not.toHaveBeenCalled();
    enter({}, "keyup", 11);
    enter({}, "keydown", 12);
    expect(send).toHaveBeenCalledExactlyOnceWith("draft", false);
  });

  it("consumes the duplicate Enter after Chromium's synthetic keyup", () => {
    composition("compositionstart");
    enter({ key: "Process", isComposing: true, keyCode: 229 });
    composition("compositionend");
    enter({}, "keyup");
    expect(enter().defaultPrevented).toBe(true);
    expect(send).not.toHaveBeenCalled();
    enter({}, "keyup", 11);
    enter({}, "keydown", 12);
    expect(send).toHaveBeenCalledExactlyOnceWith("draft", false);
  });

  it("leaves a lone 229 Enter to the IME without blocking the next normal Enter", () => {
    expect(enter({ keyCode: 229 }).defaultPrevented).toBe(false);
    expect(send).not.toHaveBeenCalled();
    enter();
    expect(send).toHaveBeenCalledExactlyOnceWith("draft", false);
  });

  it("recovers from a missed compositionend on a native non-composing keydown", () => {
    composition("compositionstart");
    enter();
    expect(compositionChange.mock.calls).toEqual([[true], [false]]);
    expect(send).toHaveBeenCalledExactlyOnceWith("draft", false);
  });

  it("resets a missed compositionend on blur", () => {
    act(() => field().focus());
    composition("compositionstart");
    act(() => field().blur());
    expect(compositionChange.mock.calls).toEqual([[true], [false]]);
    act(() => field().focus());
    enter();
    expect(send).toHaveBeenCalledExactlyOnceWith("draft", false);
  });

  it("resets a missed compositionend when the parent replaces the draft", () => {
    composition("compositionstart");
    render("synced draft");
    expect(compositionChange.mock.calls).toEqual([[true], [false]]);
    enter();
    expect(send).toHaveBeenCalledExactlyOnceWith("synced draft", false);
  });

  it("keeps composing when the parent echoes the field's own edit", () => {
    const update = (text: string) => render(text, update);
    render("draft", update);
    composition("compositionstart");
    const setValue = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
    act(() => {
      setValue.call(field(), "你好");
      field().dispatchEvent(new InputEvent("input", { bubbles: true, isComposing: true }));
    });
    expect(compositionChange.mock.calls).toEqual([[true]]);
    composition("compositionend");
    enter();
    expect(send).not.toHaveBeenCalled();
    enter({}, "keydown", 12);
    expect(send).toHaveBeenCalledExactlyOnceWith("你好", false);
  });

  it("expires the commit guard if no commit keydown follows", () => {
    composition("compositionstart");
    composition("compositionend");
    vi.mocked(performance.now).mockReturnValue(111);
    enter();
    expect(send).toHaveBeenCalledExactlyOnceWith("draft", false);
  });
});
