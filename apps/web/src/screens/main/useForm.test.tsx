// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { useForm, type Form } from "./useForm";

function stubMedia(matchesFor: (query: string) => boolean) {
  vi.stubGlobal(
    "matchMedia",
    vi.fn((query: string) => ({
      matches: matchesFor(query),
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

describe("useForm (layout 14.6)", () => {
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
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  function probe(): Form {
    let seen: Form = "phone";
    function Probe() {
      seen = useForm();
      return null;
    }
    act(() => {
      root.render(<Probe />);
    });
    return seen;
  }

  it("returns phone under 600 px, fold for 600–1099 px, fold for >= 1100 px touch-only (iPad landscape), and pc for >= 1100 px desktop", () => {
    stubMedia(() => false);
    expect(probe()).toBe("phone");

    stubMedia((q) => q === "(min-width: 600px)");
    expect(probe()).toBe("fold");

    stubMedia(
      (q) =>
        q === "(min-width: 600px)" ||
        q === "(min-width: 1100px)" ||
        q === "(pointer: coarse) and (hover: none)",
    );
    expect(probe()).toBe("fold");

    stubMedia((q) => q === "(min-width: 600px)" || q === "(min-width: 1100px)");
    expect(probe()).toBe("pc");
  });
});
