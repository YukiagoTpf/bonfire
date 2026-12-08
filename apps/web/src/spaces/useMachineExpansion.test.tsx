// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { useMachineExpansion } from "./useMachineExpansion";

function Probe({ fallback }: { fallback: boolean }) {
  const { isExpanded, toggle } = useMachineExpansion("test-space");
  const expanded = isExpanded("m-1/native", fallback);
  return (
    <button
      type="button"
      aria-expanded={expanded}
      onClick={() => toggle("m-1/native", fallback)}
    >
      machine
    </button>
  );
}

describe("useMachineExpansion", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    window.localStorage.clear();
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    window.localStorage.clear();
    vi.unstubAllGlobals();
  });

  it("collapses a default-expanded group on the first click and expands it on the next", () => {
    act(() => root.render(<Probe fallback />));
    const button = host.querySelector("button")!;
    expect(button.getAttribute("aria-expanded")).toBe("true");

    act(() => button.click());
    expect(button.getAttribute("aria-expanded")).toBe("false");

    act(() => button.click());
    expect(button.getAttribute("aria-expanded")).toBe("true");
  });
});
