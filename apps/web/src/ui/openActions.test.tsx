// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { Markdown } from "./Markdown";
import { OpenActionsContext, type OpenActions } from "./openActions";

describe("links in Markdown", () => {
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

  function render(source: string, actions: OpenActions | null) {
    act(() => root.render(<OpenActionsContext value={actions}><Markdown>{source}</Markdown></OpenActionsContext>));
  }

  function click(text: string) {
    const link = [...host.querySelectorAll("a")].find((a) => a.textContent === text)!;
    const event = new MouseEvent("click", { bubbles: true, cancelable: true });
    act(() => { link.dispatchEvent(event); });
    return event.defaultPrevented;
  }

  it("hands web links to the platform instead of navigating", () => {
    const external = vi.fn();
    render("[docs](https://example.com/a?b=1) [preview](http://127.0.0.1:5173/) [rel](//example.com/x)", { external });
    expect(click("docs")).toBe(true);
    expect(click("preview")).toBe(true);
    expect(click("rel")).toBe(true);
    expect(external.mock.calls).toEqual([["https://example.com/a?b=1"], ["http://127.0.0.1:5173/"], ["https://example.com/x"]]);
  });

  it("leaves links to the browser where there is no platform handler", () => {
    render("[docs](https://example.com/)", null);
    const link = host.querySelector("a")!;
    expect(link.getAttribute("target")).toBe("_blank");
    expect(link.getAttribute("rel")).toContain("noopener");
  });

  it("does not hand over unsafe or non-web links", () => {
    const external = vi.fn();
    render("[js](javascript:alert(1)) [file](file:///etc/passwd) [mail](mailto:me@example.com)", { external });
    expect(host.querySelectorAll("a[href^='javascript:'], a[href^='file:']")).toHaveLength(0);
    click("mail");
    expect(external).not.toHaveBeenCalled();
  });
});
