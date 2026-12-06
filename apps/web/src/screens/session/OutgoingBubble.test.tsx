// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { OutgoingMessage } from "@/model/outgoingMessages";

import { OutgoingBubble } from "./OutgoingBubble";

function msg(overrides: Partial<OutgoingMessage> = {}): OutgoingMessage {
  return {
    localId: "l1",
    clientMsgIds: ["c1"],
    originalClientMsgId: "c1",
    text: "Run all tests",
    status: "sending",
    showSendingLabel: false,
    retrying: false,
    ...overrides,
  };
}

let host: HTMLDivElement | undefined;
let root: Root | undefined;

afterEach(() => {
  act(() => {
    root?.unmount();
  });
  host?.remove();
  root = undefined;
  host = undefined;
  vi.unstubAllGlobals();
});

describe("OutgoingBubble", () => {
  it("renders solid user bubble with reserved-height line across sending, delayed sending, and delivered", () => {
    const initial = renderToStaticMarkup(<OutgoingBubble message={msg()} />);
    expect(initial).toContain("Run all tests");
    expect(initial).toContain("bg-bubble-out");
    expect(initial).toContain("min-h-ctl-sm");
    expect(initial).not.toContain("发送中");
    expect(initial).not.toContain("opacity-");

    const delayed = renderToStaticMarkup(<OutgoingBubble message={msg({ showSendingLabel: true })} />);
    expect(delayed).toContain("发送中");

    const delivered = renderToStaticMarkup(<OutgoingBubble message={msg({ status: "delivered" })} />);
    expect(delivered).toContain("min-h-ctl-sm");
    expect(delivered).not.toContain("发送中");
    expect(delivered).not.toContain("重发");
  });

  it("renders unsure actions, retrying spinner without double tap, and maybe without resend", () => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    const maybe = renderToStaticMarkup(
      <OutgoingBubble message={msg({ status: "maybe" })} onOpenTerminal={() => {}} />,
    );
    expect(maybe).toContain("可能已经发出去了，先看看对话里有没有");
    expect(maybe).toContain("看终端");
    expect(maybe).not.toContain("重发");

    const unsureNoTerminal = renderToStaticMarkup(
      <OutgoingBubble message={msg({ status: "unsure" })} onRetry={() => {}} />,
    );
    expect(unsureNoTerminal).toContain("可能没发出去");
    expect(unsureNoTerminal).toContain("重发");
    expect(unsureNoTerminal).not.toContain("看终端");

    const onRetry = vi.fn();
    const onOpenTerminal = vi.fn();
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);

    act(() => {
      root!.render(
        <OutgoingBubble
          message={msg({ status: "unsure" })}
          onRetry={onRetry}
          onOpenTerminal={onOpenTerminal}
        />,
      );
    });
    const buttons = [...host.querySelectorAll("button")];
    expect(buttons.map((b) => b.textContent)).toEqual(["重发", "看终端"]);
    act(() => {
      buttons[0]?.click();
      buttons[1]?.click();
    });
    expect(onRetry).toHaveBeenCalledWith("l1");
    expect(onOpenTerminal).toHaveBeenCalledTimes(1);

    // Retrying marks 重发 busy so a double tap does not fire onRetry again.
    onRetry.mockClear();
    act(() => {
      root!.render(
        <OutgoingBubble
          message={msg({ status: "sending", showSendingLabel: true, retrying: true })}
          onRetry={onRetry}
          onOpenTerminal={onOpenTerminal}
        />,
      );
    });
    expect(host.textContent).toContain("发送中");
    const retryBtn = host.querySelector<HTMLButtonElement>("button[data-busy]");
    expect(retryBtn).toBeTruthy();
    expect(retryBtn?.getAttribute("aria-disabled")).toBe("true");
    act(() => {
      retryBtn?.click();
    });
    expect(onRetry).not.toHaveBeenCalled();
  });
});
