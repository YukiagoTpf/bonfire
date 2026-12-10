// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ContextRing } from "./ContextRing";
import { TooltipProvider } from "./Tooltip";

describe("ContextRing", () => {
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

  it("renders circular progress with normal, warning, and danger tones and accessible name", () => {
    const normal = renderToStaticMarkup(<ContextRing used={124_000} window={200_000} />);
    expect(normal).toContain('aria-label="上下文 62%"');
    expect(normal).toContain('data-context-ring="normal"');
    expect(normal).toContain("text-secondary");
    expect(normal).toContain("size-3.5");
    expect(normal).toContain(">62%<");
    expect(normal).not.toContain("data-essential-motion");

    const warning = renderToStaticMarkup(<ContextRing used={168_000} window={200_000} />);
    expect(warning).toContain('aria-label="上下文 84%"');
    expect(warning).toContain('data-context-ring="warning"');
    expect(warning).toContain("text-warning");

    const danger = renderToStaticMarkup(<ContextRing used={194_000} window={200_000} />);
    expect(danger).toContain('aria-label="上下文 97%"');
    expect(danger).toContain('data-context-ring="danger"');
    expect(danger).toContain("text-danger");

    const zero = renderToStaticMarkup(<ContextRing used={0} window={200_000} />);
    expect(zero).toContain('aria-label="上下文 0%"');
    expect(zero).not.toContain("stroke-dashoffset");
  });

  it("opens popover with exact counts and shows 压缩上下文 only when canCompact is true", async () => {
    const onCompact = vi.fn();
    await act(async () => {
      root.render(
        <TooltipProvider>
          <ContextRing used={124_000} window={200_000} canCompact onCompact={onCompact} />
        </TooltipProvider>,
      );
    });

    const trigger = host.querySelector<HTMLButtonElement>('button[aria-label="上下文 62%"]')!;
    await act(async () => {
      trigger.click();
    });
    const dialog = document.querySelector('[role="dialog"]')!;
    expect(dialog.textContent).toContain("上下文");
    expect(dialog.textContent).toContain("62%");
    expect(dialog.textContent).toContain("124.00K / 200.00K");
    const btn = [...dialog.querySelectorAll("button")].find((b) => b.textContent?.includes("压缩上下文"))!;
    expect(btn).toBeTruthy();
    // Opening must not land focus on the compact button, where Enter would compact at once.
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 50));
    });
    expect(document.activeElement).not.toBe(btn);

    await act(async () => {
      btn.click();
    });
    expect(onCompact).toHaveBeenCalledTimes(1);
    expect(document.querySelector('[role="dialog"]')).toBeNull();

    // Without canCompact: popover has counts, no button.
    await act(async () => {
      root.render(
        <TooltipProvider>
          <ContextRing used={124_000} window={200_000} canCompact={false} />
        </TooltipProvider>,
      );
    });
    await act(async () => {
      host.querySelector<HTMLButtonElement>('button[aria-label="上下文 62%"]')!.click();
    });
    const readonlyDialog = document.querySelector('[role="dialog"]')!;
    expect(readonlyDialog.textContent).toContain("124.00K / 200.00K");
    expect(readonlyDialog.textContent).not.toContain("压缩上下文");
  });
});
