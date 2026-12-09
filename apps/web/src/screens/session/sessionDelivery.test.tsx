// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS, type Scenario } from "@/dev/fixtures/scenarios";
import { TransportProvider, useHub } from "@/model/hub";
import { outgoingMessagesFor } from "@/model/outgoingMessages";
import type { HubSnapshot } from "@/model/types";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { TooltipProvider } from "@/ui/Tooltip";

import { SessionPane } from "../main/layoutI/Panes";
import { TerminalOverlay } from "../terminal/TerminalOverlay";
import { SessionView } from "./SessionView";

function idleSnapshot(): HubSnapshot {
  const snap = SCENARIOS.default.snapshot();
  const s = snap.sessions.find((x) => x.id === "claude:l-login")!;
  s.attention = "quiet";
  delete s.activity;
  const d = snap.details["claude:l-login"]!;
  d.queued = [];
  for (const t of d.turns) {
    if (t.state === "running") {
      t.state = "done";
      t.endedAt = snap.now;
    }
  }
  return snap;
}

function PaneHarness() {
  const hub = useHub();
  const session = hub.sessions.find((s) => s.id === "claude:l-login")!;
  return <SessionPane session={session} onOpen={() => {}} onWorker={() => {}} />;
}

describe("session delivery status integration", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    vi.stubGlobal(
      "ResizeObserver",
      class {
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    );
    vi.stubGlobal(
      "IntersectionObserver",
      class {
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    );
    vi.stubGlobal("matchMedia", () => ({
      matches: false,
      addEventListener() {},
      removeEventListener() {},
      addListener() {},
      removeListener() {},
    }));
    if (!HTMLElement.prototype.scrollIntoView) {
      HTMLElement.prototype.scrollIntoView = () => {};
    }
    if (!HTMLElement.prototype.scrollTo) {
      HTMLElement.prototype.scrollTo = () => {};
    }
    if (!Element.prototype.getAnimations) {
      Element.prototype.getAnimations = () => [];
    }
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

  function typeText(text: string) {
    const field = host.querySelector("textarea")!;
    const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
    setter.call(field, text);
    field.dispatchEvent(new Event("input", { bubbles: true }));
    return field;
  }

  it("SessionView renders immediate solid bubble, 0.6s 发送中, NOT_SUBMITTED -> 重发 -> YES swap with zero duplicates", async () => {
    vi.useFakeTimers();
    const transport = new FakeTransport({
      title: "delivery flow",
      snapshot: idleSnapshot,
      fake: { sendOutcome: "not_submitted", retryOutcome: "yes", sendDelayMs: 900 },
    });
    const sendSpy = vi.spyOn(transport, "send");
    try {
      await act(async () => {
        root.render(
          <TooltipProvider>
            <TransportProvider transport={transport}>
              <LiveRegionProvider>
                <TerminalOverlay>
                  <SessionView sessionId="claude:l-login" />
                </TerminalOverlay>
              </LiveRegionProvider>
            </TransportProvider>
          </TooltipProvider>,
        );
      });

      await act(async () => {
        typeText("验证登录重发逻辑");
      });
      const sendBtn = host.querySelector<HTMLButtonElement>('button[aria-label="发送消息"]')!;
      await act(async () => {
        sendBtn.click();
      });

      // Immediately visible solid bubble, blank status line for first 0.6s.
      const bubblesImmediately = host.querySelectorAll('[data-outgoing-status="sending"]');
      expect(bubblesImmediately).toHaveLength(1);
      expect(host.textContent).toContain("验证登录重发逻辑");
      expect(host.textContent).not.toContain("发送中");

      // After 0.6s, `发送中` appears.
      await act(async () => {
        await vi.advanceTimersByTimeAsync(600);
      });
      expect(host.textContent).toContain("发送中");

      // At 900ms, NOT_SUBMITTED fails -> unsure with 重发 + 看终端, no duplicate composer Notice.
      await act(async () => {
        await vi.advanceTimersByTimeAsync(350);
      });
      expect(host.querySelector('[data-outgoing-status="unsure"]')).toBeTruthy();
      expect(host.textContent).toContain("可能没发出去");
      expect(host.textContent).not.toContain("再决定要不要重发");
      const retryBtn = [...host.querySelectorAll("button")].find((b) => b.textContent === "重发");
      const termBtn = [...host.querySelectorAll("button")].find((b) => b.textContent === "看终端");
      expect(retryBtn).toBeTruthy();
      expect(termBtn).toBeTruthy();

      // Tapping 重发 switches to retrying (`发送中` + busy spinner) with new client_msg_id and retryOf.
      await act(async () => {
        retryBtn!.click();
      });
      expect(host.querySelector('[data-outgoing-status="retrying"]')).toBeTruthy();
      expect(host.querySelector("button[data-busy]")?.textContent).toContain("重发");
      expect(sendSpy).toHaveBeenCalledTimes(2);
      const firstId = sendSpy.mock.calls[0]?.[3];
      const secondId = sendSpy.mock.calls[1]?.[3];
      expect(firstId).toBeDefined();
      expect(secondId).toBeDefined();
      expect(secondId).not.toBe(firstId);
      expect(sendSpy.mock.calls[1]?.[5]).toEqual({ retryOf: firstId });

      // When retry succeeds, transcript replaces the local bubble in place (zero duplicates).
      await act(async () => {
        await vi.advanceTimersByTimeAsync(950);
      });
      expect(host.querySelector("[data-outgoing-status]")).toBeNull();
      const occurrences = host.textContent?.split("验证登录重发逻辑").length ?? 0;
      // Only appears inside the single transcript TurnStart bubble (never twice).
      expect(occurrences).toBe(2);
    } finally {
      transport.dispose();
      vi.useRealTimers();
    }
  });

  it("SessionView removes bubble and restores composer on delivery NONE refusal", async () => {
    vi.useFakeTimers();
    const scenario: Scenario = {
      title: "none refusal",
      snapshot: idleSnapshot,
      fake: { sendOutcome: "none", sendDelayMs: 50 },
    };
    const transport = new FakeTransport(scenario);
    try {
      await act(async () => {
        root.render(
          <TooltipProvider>
            <TransportProvider transport={transport}>
              <LiveRegionProvider>
                <TerminalOverlay>
                  <SessionView sessionId="claude:l-login" />
                </TerminalOverlay>
              </LiveRegionProvider>
            </TransportProvider>
          </TooltipProvider>,
        );
      });

      await act(async () => {
        typeText("草稿没发出去");
      });
      await act(async () => {
        host.querySelector<HTMLButtonElement>('button[aria-label="发送消息"]')!.click();
      });
      expect(host.querySelector('[data-outgoing-status="sending"]')).toBeTruthy();

      await act(async () => {
        await vi.advanceTimersByTimeAsync(100);
      });
      expect(host.querySelector("[data-outgoing-status]")).toBeNull();
      expect(host.querySelector("textarea")?.value).toBe("草稿没发出去");
      expect(host.textContent).toContain("没发出去：终端里有对话框挡着");
      expect([...host.querySelectorAll("button")].some((b) => b.textContent === "仍然发送")).toBe(false);
      expect([...host.querySelectorAll("button")].some((b) => b.textContent === "看终端")).toBe(false);
      expect(outgoingMessagesFor(transport, "claude:l-login").getSnapshot()).toEqual([]);
    } finally {
      transport.dispose();
      vi.useRealTimers();
    }
  });

  it("SessionPane (Layout I) renders outgoing delivery bubble and omits 看终端 on sessions without terminal access", async () => {
    vi.useFakeTimers();
    const transport = new FakeTransport({
      title: "pane delivery",
      snapshot: idleSnapshot,
      fake: { sendOutcome: "unknown", sendDelayMs: 50 },
    });
    try {
      await act(async () => {
        root.render(
          <TooltipProvider>
            <TransportProvider transport={transport}>
              <LiveRegionProvider>
                <TerminalOverlay>
                  <PaneHarness />
                </TerminalOverlay>
              </LiveRegionProvider>
            </TransportProvider>
          </TooltipProvider>,
        );
      });

      await act(async () => {
        typeText("桌面分栏发送测试");
      });
      const sendBtn = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) =>
        b.getAttribute("aria-label")?.startsWith("发给「"),
      );
      await act(async () => {
        sendBtn!.click();
        await Promise.resolve();
      });
      expect(host.querySelector('[data-outgoing-status="sending"]')).toBeTruthy();

      await act(async () => {
        await vi.advanceTimersByTimeAsync(100);
        await Promise.resolve();
        await Promise.resolve();
      });
      expect(host.querySelector('[data-outgoing-status="maybe"]')).toBeTruthy();
      expect(host.textContent).toContain("可能已经发出去了，先看看对话里有没有");
      expect(host.textContent).toContain("看终端");
    } finally {
      transport.dispose();
      vi.useRealTimers();
    }
  });

  it("SessionView chat (ChatTimeline) omits 看终端 when terminalAccess is unavailable and clears on unsure -> transcript arrival", async () => {
    vi.useFakeTimers();
    const transport = new FakeTransport({
      title: "chat delivery",
      snapshot: () => {
        const snap = SCENARIOS.default.snapshot();
        const s = snap.sessions.find((x) => x.id === "claude:super")!;
        s.attention = "quiet";
        delete s.activity;
        return snap;
      },
      fake: { sendOutcome: "not_submitted", sendDelayMs: 50 },
    });
    try {
      await act(async () => {
        root.render(
          <TooltipProvider>
            <TransportProvider transport={transport}>
              <LiveRegionProvider>
                <TerminalOverlay>
                  <SessionView sessionId="claude:super" chat />
                </TerminalOverlay>
              </LiveRegionProvider>
            </TransportProvider>
          </TooltipProvider>,
        );
      });

      await act(async () => {
        typeText("和 Fire Keeper 对话");
      });
      await act(async () => {
        host.querySelector<HTMLButtonElement>('button[aria-label="发送消息"]')!.click();
      });
      await act(async () => {
        await vi.advanceTimersByTimeAsync(100);
        await Promise.resolve();
      });
      expect(host.querySelector('[data-outgoing-status="unsure"]')).toBeTruthy();
      expect(host.textContent).toContain("可能没发出去");
      expect(host.textContent).toContain("重发");
      expect(host.textContent).not.toContain("看终端");
    } finally {
      transport.dispose();
      vi.useRealTimers();
    }
  });

  it("SessionView shows 看终端 and 仍然发送 on screen_unrecognized refusal and resends restored text with sendAnyway", async () => {
    vi.useFakeTimers();
    const transport = new FakeTransport({
      title: "screen unrecognized",
      snapshot: idleSnapshot,
      fake: { sendOutcome: "screen_unrecognized", sendDelayMs: 50 },
    });
    const sendSpy = vi.spyOn(transport, "send");
    try {
      await act(async () => {
        root.render(
          <TooltipProvider>
            <TransportProvider transport={transport}>
              <LiveRegionProvider>
                <TerminalOverlay>
                  <SessionView sessionId="claude:l-login" />
                </TerminalOverlay>
              </LiveRegionProvider>
            </TransportProvider>
          </TooltipProvider>,
        );
      });

      await act(async () => {
        typeText("继续跑登录回归测试");
      });
      await act(async () => {
        host.querySelector<HTMLButtonElement>('button[aria-label="发送消息"]')!.click();
      });
      await act(async () => {
        await vi.advanceTimersByTimeAsync(100);
      });

      expect(host.querySelector("[data-outgoing-status]")).toBeNull();
      expect(host.querySelector("textarea")?.value).toBe("继续跑登录回归测试");
      expect(host.textContent).toContain("没发出去：认不出终端现在的画面，可能有菜单或对话框开着");
      const termBtn = [...host.querySelectorAll("button")].find((b) => b.textContent === "看终端");
      const anywayBtn = [...host.querySelectorAll("button")].find((b) => b.textContent === "仍然发送");
      expect(termBtn).toBeTruthy();
      expect(anywayBtn).toBeTruthy();

      await act(async () => {
        anywayBtn!.click();
      });
      expect(sendSpy).toHaveBeenCalledTimes(2);
      expect(sendSpy.mock.calls[1]?.[1]).toBe("继续跑登录回归测试");
      expect(sendSpy.mock.calls[1]?.[5]).toEqual({ sendAnyway: true });
      expect(sendSpy.mock.calls[1]?.[3]).not.toBe(sendSpy.mock.calls[0]?.[3]);

      await act(async () => {
        await vi.advanceTimersByTimeAsync(100);
      });
      expect(host.textContent).not.toContain("认不出终端现在的画面");
      expect(host.textContent).toContain("继续跑登录回归测试");
    } finally {
      transport.dispose();
      vi.useRealTimers();
    }
  });

  it("SessionView omits 看终端 without terminal access and does not loop 仍然发送 when sendAnyway is refused again", async () => {
    vi.useFakeTimers();
    const transport = new FakeTransport({
      title: "screen unrecognized no terminal or loop",
      snapshot: () => {
        const snap = SCENARIOS.default.snapshot();
        const s = snap.sessions.find((x) => x.id === "claude:super")!;
        s.attention = "quiet";
        delete s.activity;
        return snap;
      },
      fake: { sendOutcome: "screen_unrecognized", sendAnywayOutcome: "none", sendDelayMs: 50 },
    });
    try {
      await act(async () => {
        root.render(
          <TooltipProvider>
            <TransportProvider transport={transport}>
              <LiveRegionProvider>
                <TerminalOverlay>
                  <SessionView sessionId="claude:super" chat />
                </TerminalOverlay>
              </LiveRegionProvider>
            </TransportProvider>
          </TooltipProvider>,
        );
      });

      await act(async () => {
        typeText("老版本测试");
      });
      await act(async () => {
        host.querySelector<HTMLButtonElement>('button[aria-label="发送消息"]')!.click();
      });
      await act(async () => {
        await vi.advanceTimersByTimeAsync(100);
      });
      expect([...host.querySelectorAll("button")].some((b) => b.textContent === "看终端")).toBe(false);
      const anywayBtn = [...host.querySelectorAll("button")].find((b) => b.textContent === "仍然发送");
      expect(anywayBtn).toBeTruthy();

      // Old daemon ignores send_anyway and refuses with plain dialog_open -> plain error, no 仍然发送 button.
      await act(async () => {
        anywayBtn!.click();
      });
      await act(async () => {
        await vi.advanceTimersByTimeAsync(100);
      });
      expect(host.textContent).toContain("没发出去：终端里有对话框挡着，先处理它");
      expect([...host.querySelectorAll("button")].some((b) => b.textContent === "仍然发送")).toBe(false);
    } finally {
      transport.dispose();
      vi.useRealTimers();
    }
  });

  it("SessionPane (Layout I SendBox) shows 看终端 and 仍然发送 on screen_unrecognized and resends with sendAnyway", async () => {
    vi.useFakeTimers();
    const transport = new FakeTransport({
      title: "pane screen unrecognized",
      snapshot: idleSnapshot,
      fake: { sendOutcome: "screen_unrecognized", sendDelayMs: 50 },
    });
    const sendSpy = vi.spyOn(transport, "send");
    try {
      await act(async () => {
        root.render(
          <TooltipProvider>
            <TransportProvider transport={transport}>
              <LiveRegionProvider>
                <TerminalOverlay>
                  <PaneHarness />
                </TerminalOverlay>
              </LiveRegionProvider>
            </TransportProvider>
          </TooltipProvider>,
        );
      });

      await act(async () => {
        typeText("分栏仍然发送测试");
      });
      const sendBtn = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) =>
        b.getAttribute("aria-label")?.startsWith("发给「"),
      );
      await act(async () => {
        sendBtn!.click();
      });
      await act(async () => {
        await vi.advanceTimersByTimeAsync(100);
      });

      expect(host.querySelector("textarea")?.value).toBe("分栏仍然发送测试");
      expect(host.textContent).toContain("没发出去：认不出终端现在的画面，可能有菜单或对话框开着");
      expect([...host.querySelectorAll("button")].some((b) => b.textContent === "看终端")).toBe(true);
      const anywayBtn = [...host.querySelectorAll("button")].find((b) => b.textContent === "仍然发送");
      expect(anywayBtn).toBeTruthy();

      await act(async () => {
        anywayBtn!.click();
      });
      expect(sendSpy).toHaveBeenCalledTimes(2);
      expect(sendSpy.mock.calls[1]?.[1]).toBe("分栏仍然发送测试");
      expect(sendSpy.mock.calls[1]?.[5]).toEqual({ sendAnyway: true });
      await act(async () => {
        await vi.advanceTimersByTimeAsync(100);
      });
      expect(host.textContent).not.toContain("认不出终端现在的画面");
    } finally {
      transport.dispose();
      vi.useRealTimers();
    }
  });

  it("SessionView does not loop 仍然发送 if sendAnyway returns screen_unrecognized again and keeps attachments on resend", async () => {
    vi.useFakeTimers();
    const transport = new FakeTransport({
      title: "screen unrecognized repeat + attachment",
      snapshot: idleSnapshot,
      fake: { sendOutcome: "screen_unrecognized", sendAnywayOutcome: "screen_unrecognized", sendDelayMs: 50 },
    });
    const sendSpy = vi.spyOn(transport, "send");
    try {
      await act(async () => {
        root.render(
          <TooltipProvider>
            <TransportProvider transport={transport}>
              <LiveRegionProvider>
                <TerminalOverlay>
                  <SessionView sessionId="claude:l-login" />
                </TerminalOverlay>
              </LiveRegionProvider>
            </TransportProvider>
          </TooltipProvider>,
        );
      });

      const input = host.querySelector<HTMLInputElement>('input[type="file"]');
      expect(input).toBeTruthy();
      const file = new File(["hello"], "notes.txt", { type: "text/plain" });
      Object.defineProperty(input!, "files", { value: [file], configurable: true });
      await act(async () => {
        input!.dispatchEvent(new Event("change", { bubbles: true }));
      });
      // Wait for FakeTransport.upload (300ms).
      await act(async () => {
        await vi.advanceTimersByTimeAsync(350);
      });

      await act(async () => {
        typeText("带附件重发");
      });
      await act(async () => {
        host.querySelector<HTMLButtonElement>('button[aria-label="发送消息"]')!.click();
      });
      await act(async () => {
        await vi.advanceTimersByTimeAsync(100);
      });

      expect(host.querySelector("textarea")?.value).toBe("带附件重发");
      expect(host.textContent).toContain("notes.txt");
      const anywayBtn = [...host.querySelectorAll("button")].find((b) => b.textContent === "仍然发送");
      expect(anywayBtn).toBeTruthy();

      await act(async () => {
        anywayBtn!.click();
      });
      expect(sendSpy).toHaveBeenCalledTimes(2);
      expect(sendSpy.mock.calls[1]?.[1]).toBe("带附件重发");
      expect(sendSpy.mock.calls[1]?.[4]?.[0]?.name).toBe("notes.txt");
      expect(sendSpy.mock.calls[1]?.[5]).toEqual({ sendAnyway: true });

      await act(async () => {
        await vi.advanceTimersByTimeAsync(100);
      });
      // Refused again on sendAnyway: message is shown, draft restored, no second 仍然发送 button.
      expect(host.textContent).toContain("没发出去：认不出终端现在的画面，可能有菜单或对话框开着");
      expect([...host.querySelectorAll("button")].some((b) => b.textContent === "仍然发送")).toBe(false);
    } finally {
      transport.dispose();
      vi.useRealTimers();
    }
  });
});
