// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { TooltipProvider } from "@/ui/Tooltip";

import { DECISION_RECEIPT_MS, DecisionSheet } from "./DecisionSheet";

function setInputValue(input: HTMLInputElement | HTMLTextAreaElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(input), "value")?.set;
  setter?.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
}

const counterText = () => document.body.querySelector("[data-decision-counter]")?.textContent;
const nextBtn = () => document.body.querySelector<HTMLButtonElement>('button[aria-label="下一张"]')!;
const prevBtn = () => document.body.querySelector<HTMLButtonElement>('button[aria-label="上一张"]')!;

describe("DecisionSheet", () => {
  let host: HTMLDivElement;
  let root: Root;
  let transport: FakeTransport;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    vi.useRealTimers();
    act(() => root.unmount());
    transport?.dispose();
    host.remove();
    document.body.innerHTML = "";
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it("shows 1/N cards, preserves per-card drafts across paging, and advances after a receipt", async () => {
    vi.useFakeTimers();
    transport = new FakeTransport(SCENARIOS.default);
    const respondSpy = vi.spyOn(transport, "respond").mockResolvedValue(undefined);

    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <TooltipProvider>
            <LiveRegionProvider>
              <DecisionSheet open onOpenChange={() => {}} onOpenSession={() => {}} />
            </LiveRegionProvider>
          </TooltipProvider>
        </TransportProvider>,
      );
    });

    expect(counterText()).toMatch(/^1\/\d+$/u);

    // Move to the question card (grok:l-ci, card 3/N) and type a custom draft in 「自己写…」.
    act(() => nextBtn().click());
    expect(counterText()).toMatch(/^2\/\d+$/u);
    act(() => nextBtn().click());
    expect(counterText()).toMatch(/^3\/\d+$/u);

    // Type into the free-text field on card 3, page back to card 2, then return to card 3: draft survives.
    const ownBtn = Array.from(document.body.querySelectorAll<HTMLButtonElement>("button")).find(
      (b) => b.textContent?.includes("自己写"),
    );
    if (ownBtn) {
      act(() => ownBtn.click());
    }
    const ownInput = document.body.querySelector<HTMLInputElement>("input[type='text']");
    expect(ownInput).not.toBeNull();
    act(() => setInputValue(ownInput!, "先用 Actions cache 试试"));

    act(() => prevBtn().click());
    expect(counterText()).toMatch(/^2\/\d+$/u);
    act(() => nextBtn().click());
    expect(counterText()).toMatch(/^3\/\d+$/u);

    const restored = document.body.querySelector<HTMLInputElement>("input[type='text']");
    expect(restored?.value).toBe("先用 Actions cache 试试");

    // Submit the answer -> receipt appears -> after DECISION_RECEIPT_MS advances to the next card.
    const submitBtn = Array.from(document.body.querySelectorAll<HTMLButtonElement>("button")).find(
      (b) => b.textContent === "提交回答",
    )!;
    await act(async () => {
      submitBtn.click();
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(respondSpy).toHaveBeenCalledWith(
      "grok:l-ci",
      "ix-grok-cache",
      expect.objectContaining({ kind: "answer", text: "先用 Actions cache 试试" }),
    );
    expect(document.body.querySelector("[data-decision-receipt]")?.textContent).toContain("已回答");

    act(() => {
      vi.advanceTimersByTime(DECISION_RECEIPT_MS + 50);
    });
    expect(document.body.querySelector("[data-decision-receipt]")).toBeNull();
  });

  it("shows empty completion state when there are no pending decisions", () => {
    transport = new FakeTransport(SCENARIOS.empty);
    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <TooltipProvider>
            <LiveRegionProvider>
              <DecisionSheet open onOpenChange={() => {}} onOpenSession={() => {}} />
            </LiveRegionProvider>
          </TooltipProvider>
        </TransportProvider>,
      );
    });
    expect(document.body.querySelector("[data-decision-empty]")?.textContent).toContain("全部处理完毕");
  });
});
