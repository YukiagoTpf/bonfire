// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { Button } from "./Button";
import { Popover } from "./Popover";
import { TooltipProvider } from "./Tooltip";

describe("Popover", () => {
  let host: HTMLDivElement;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    host = document.createElement("div");
    document.body.append(host);
  });

  afterEach(() => {
    host.remove();
    vi.unstubAllGlobals();
  });

  it("renders trigger via Base UI render prop with dialog popup aria attributes", () => {
    const html = renderToStaticMarkup(
      <Popover title="快捷操作" description="常用按键" trigger={<Button>打开浮层</Button>}>
        <p>说明正文</p>
      </Popover>,
    );
    expect(html).toContain("<button");
    expect(html).toContain("打开浮层");
    expect(html).toContain('aria-haspopup="dialog"');
    expect(html).toContain('aria-expanded="false"');
  });

  it("forwards custom trigger props and keeps the trigger a native button", () => {
    const html = renderToStaticMarkup(
      <Popover title="说明" side="top" align="end" trigger={<Button variant="ghost" size="sm">查看详情</Button>}>
        <p>浮层内容</p>
      </Popover>,
    );
    expect(html).toContain('type="button"');
    expect(html).toContain('aria-haspopup="dialog"');
    expect(html).toContain("查看详情");
  });

  it("composes optional tooltip on closed trigger and opens cleanly on click", async () => {
    const root = createRoot(host);
    await act(async () => {
      root.render(
        <TooltipProvider>
          <Popover tooltip="上下文 62%" trigger={<button type="button">触发</button>}>
            <p>详情内容</p>
          </Popover>
        </TooltipProvider>,
      );
    });
    const trigger = host.querySelector<HTMLButtonElement>("button")!;
    expect(trigger.getAttribute("aria-haspopup")).toBe("dialog");
    expect(trigger.getAttribute("aria-expanded")).toBe("false");

    await act(async () => {
      trigger.click();
    });
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    expect(document.querySelector('[role="dialog"]')?.textContent).toContain("详情内容");
    act(() => root.unmount());
  });
});
