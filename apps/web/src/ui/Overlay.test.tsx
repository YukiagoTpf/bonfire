// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ConfirmDialog } from "./ConfirmDialog";
import { Lightbox } from "./Lightbox";
import { OverlayDialog } from "./Overlay";
import { Sheet } from "./Sheet";
import { TooltipProvider } from "./Tooltip";

describe("Unified Overlay system (Sheet, ConfirmDialog, Lightbox, Palette)", () => {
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

  it("renders Sheet via Base UI Drawer with touch drag grabber on auto side and left drawer on start side", () => {
    act(() =>
      root.render(
        <TooltipProvider>
          <Sheet open onOpenChange={() => {}} title="会话设置">
            <p>内容</p>
          </Sheet>
        </TooltipProvider>,
      ),
    );
    const popup = document.querySelector<HTMLElement>('[data-overlay="sheet"]');
    expect(popup).not.toBeNull();
    expect(popup?.dataset.sheetSide).toBe("bottom");
    expect(popup?.className).toContain("sheet-drag-y");
    expect(document.querySelector("[data-sheet-grabber]")).not.toBeNull();
    expect(document.body.textContent).toContain("会话设置");

    act(() =>
      root.render(
        <TooltipProvider>
          <Sheet open onOpenChange={() => {}} side="start" title="导航">
            <p>侧栏</p>
          </Sheet>
        </TooltipProvider>,
      ),
    );
    const startPopup = document.querySelector<HTMLElement>('[data-overlay="sheet"]');
    expect(startPopup?.dataset.sheetSide).toBe("start");
    expect(startPopup?.className).toContain("sheet-drag-start");
    expect(document.querySelector("[data-sheet-grabber]")).toBeNull();
  });

  it("renders ConfirmDialog as alertdialog and Lightbox / Palette via OverlayDialog", () => {
    act(() =>
      root.render(
        <TooltipProvider>
          <ConfirmDialog open onOpenChange={() => {}} title="删除项目？" confirmLabel="删除" onConfirm={() => {}} />
        </TooltipProvider>,
      ),
    );
    const alert = document.querySelector<HTMLElement>('[data-overlay="alert"]');
    expect(alert?.getAttribute("role")).toBe("alertdialog");
    expect(alert?.textContent).toContain("删除项目？");

    act(() =>
      root.render(
        <TooltipProvider>
          <Lightbox open onOpenChange={() => {}} src="data:image/png;base64,iVBORw0KGgo=" title="截图.png" />
        </TooltipProvider>,
      ),
    );
    expect(document.querySelector('[data-overlay="lightbox"]')).not.toBeNull();

    act(() =>
      root.render(
        <TooltipProvider>
          <OverlayDialog open onOpenChange={() => {}} variant="palette" ariaLabel="跳到">
            <div>命令面板</div>
          </OverlayDialog>
        </TooltipProvider>,
      ),
    );
    const palette = document.querySelector<HTMLElement>('[data-overlay="palette"]');
    expect(palette?.getAttribute("role")).toBe("dialog");
    expect(palette?.textContent).toContain("命令面板");
  });
});
