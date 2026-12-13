// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { baseSnapshot, minutesAgo } from "@/dev/fixtures/base";
import { TransportProvider } from "@/model/hub";
import { APPROVAL_HOLD_MS } from "@/ui/agent";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { TooltipProvider } from "@/ui/Tooltip";

import { PinnedAsk } from "./PinnedAsk";

let transport: FakeTransport | undefined;

beforeEach(() => {
  const observer = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  vi.stubGlobal("ResizeObserver", observer);
  vi.stubGlobal("IntersectionObserver", observer);
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener() {},
    removeEventListener() {},
  }));
  Element.prototype.getAnimations ??= () => [];
});

afterEach(() => {
  cleanup();
  transport?.dispose();
  transport = undefined;
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

function makeOwnErrorTransport(opts?: { failActions?: boolean; role?: "owner" | "readonly" }) {
  const fake = new FakeTransport({
    title: "own-error",
    fake: { failActions: opts?.failActions },
    snapshot() {
      const snap = baseSnapshot();
      if (opts?.role) snap.hub.role = opts.role;
      const leader = snap.sessions.find((s) => s.id === "claude:l-coupon")!;
      leader.attention = "new";
      leader.working = false;
      snap.details[leader.id] = {
        turns: [
          {
            id: "t-err",
            cause: "you",
            prompt: "跑并发单测",
            startedAt: minutesAgo(3),
            endedAt: minutesAgo(1),
            state: "done",
            blocks: [
              {
                kind: "tools",
                id: "b-tools",
                calls: [
                  {
                    id: "call-race",
                    kind: "run",
                    summary: "go test -race ./internal/auth",
                    failed: true,
                    output: "line 1\nline 2\nline 3\nline 4\nline 5",
                  },
                ],
              },
            ],
          },
        ],
        queued: [],
        background: [],
      };
      return snap;
    },
  });
  transport = fake;
  return fake;
}

function makeWorkerErrorTransport() {
  const fake = new FakeTransport({
    title: "worker-error",
    snapshot() {
      const snap = baseSnapshot();
      const worker = snap.sessions.find((s) => s.id === "claude:w-login-2")!;
      worker.attention = "quiet";
      worker.working = false;
      worker.updatedAt = snap.now - 10_000;
      snap.details[worker.id] = {
        turns: [
          {
            id: "t-w-err",
            cause: "team",
            prompt: "跑回归测试",
            startedAt: minutesAgo(4),
            endedAt: minutesAgo(1),
            state: "done",
            blocks: [
              {
                kind: "tools",
                id: "b-w-tools",
                calls: [
                  {
                    id: "call-w-fail",
                    kind: "run",
                    summary: "npm test -- login-timeout",
                    failed: true,
                    output: "FAIL test/login-timeout.test.ts\nExpected 503, got 500",
                  },
                ],
              },
            ],
          },
        ],
        queued: [],
        background: [],
      };
      return snap;
    },
  });
  transport = fake;
  return fake;
}

describe("PinnedAsk command error card (design-system 4.3, 6)", () => {
  it("renders own command error card, scrolls to the failing call on inspect, and sends retry with 900 ms receipt", async () => {
    const fake = makeOwnErrorTransport();
    const sendSpy = vi.spyOn(fake, "send").mockResolvedValue(undefined);
    const leader = fake.getSnapshot().sessions.find((s) => s.id === "claude:l-coupon")!;
    const scrollIntoView = vi.fn();

    const { container } = render(
      <TooltipProvider>
        <LiveRegionProvider>
          <TransportProvider transport={fake}>
            <div>
              <div data-session-scroller="">
                <div data-trail-row="error" data-tool-call-id="call-race">
                  failed output
                </div>
              </div>
              <div>
                <PinnedAsk session={leader} onOpenWorker={() => {}} />
              </div>
            </div>
          </TransportProvider>
        </LiveRegionProvider>
      </TooltipProvider>,
    );

    const rowEl = container.querySelector<HTMLElement>('[data-tool-call-id="call-race"]')!;
    rowEl.scrollIntoView = scrollIntoView;

    expect(container.querySelector('[data-approval-card="error"]')).toBeTruthy();
    expect(container.querySelector('[data-status-mark="error"]')).toBeTruthy();
    expect(screen.getByText("运行出错")).toBeTruthy();
    expect(screen.getByText("go test -race ./internal/auth")).toBeTruthy();
    expect(screen.getByText(/line 4/u)).toBeTruthy();
    expect(screen.queryByText(/line 5/u)).toBeNull();
    expect(screen.queryByText(/范围/u)).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "看报错" }));
    expect(scrollIntoView).toHaveBeenCalledTimes(1);

    vi.useFakeTimers();
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "让 Leader 重试" }));
    });
    expect(sendSpy).toHaveBeenCalledWith(
      leader.id,
      "重新运行 `go test -race ./internal/auth` 并看下报错。",
    );
    expect(container.querySelector('[data-approval-receipt]')?.textContent).toContain(
      "已让 Leader 重试：go test -race ./internal/auth",
    );
    expect(container.querySelector('[data-approval-card="error"]')).toBeNull();

    await act(async () => {
      vi.advanceTimersByTime(APPROVAL_HOLD_MS);
    });
    expect(container.querySelector('[data-pinned-ask="receipt"]')).toBeNull();
  });

  it("keeps the error card open and shows an error notice when retry fails", async () => {
    const fake = makeOwnErrorTransport({ failActions: true });
    vi.spyOn(fake, "send").mockRejectedValue(new Error("连不上 Firelink，再点一次"));
    const leader = fake.getSnapshot().sessions.find((s) => s.id === "claude:l-coupon")!;

    const { container } = render(
      <TooltipProvider>
        <LiveRegionProvider>
          <TransportProvider transport={fake}>
            <PinnedAsk session={leader} onOpenWorker={() => {}} />
          </TransportProvider>
        </LiveRegionProvider>
      </TooltipProvider>,
    );

    fireEvent.click(screen.getByRole("button", { name: "让 Leader 重试" }));
    await waitFor(() => {
      expect(screen.getByText("没重试成：连不上 Firelink，再点一次")).toBeTruthy();
    });
    expect(container.querySelector('[data-approval-card="error"]')).toBeTruthy();
  });

  it("surfaces Worker command errors ahead of pending asks, opens Worker on inspect, and collapses to pointer when openWorkerId matches", () => {
    const fake = makeWorkerErrorTransport();
    const leader = fake.getSnapshot().sessions.find((s) => s.id === "claude:l-login")!;
    const onOpenWorker = vi.fn();
    const onFocusWorker = vi.fn();

    const { container, rerender } = render(
      <TooltipProvider>
        <LiveRegionProvider>
          <TransportProvider transport={fake}>
            <PinnedAsk session={leader} onOpenWorker={onOpenWorker} onFocusWorker={onFocusWorker} />
          </TransportProvider>
        </LiveRegionProvider>
      </TooltipProvider>,
    );

    // Command error surfaces first ahead of codex:w-login-1's pending permission card (1 / 2).
    expect(screen.getByText("「补登录超时的回归测试」运行出错")).toBeTruthy();
    expect(container.querySelector("[data-card-pager-count]")?.textContent).toBe("1 / 2");

    fireEvent.click(screen.getByRole("button", { name: "看报错" }));
    expect(onOpenWorker).toHaveBeenCalledWith("claude:w-login-2");

    // When that Worker is already open in the right panel, Leader collapses its error card to a 1-line pointer.
    rerender(
      <TooltipProvider>
        <LiveRegionProvider>
          <TransportProvider transport={fake}>
            <PinnedAsk
              session={leader}
              openWorkerId="claude:w-login-2"
              onOpenWorker={onOpenWorker}
              onFocusWorker={onFocusWorker}
            />
          </TransportProvider>
        </LiveRegionProvider>
      </TooltipProvider>,
    );

    const pointer = container.querySelector<HTMLElement>('[data-worker-error-pointer="claude:w-login-2"]');
    expect(pointer).toBeTruthy();
    expect(pointer?.textContent).toContain("补登录超时的回归测试 · 出错");
    expect(container.querySelector("[data-card-pager-count]")?.textContent).toBe("1 / 2");
    fireEvent.click(pointer!);
    expect(onFocusWorker).toHaveBeenCalledTimes(1);
  });

  it("hides the retry button on read-only devices while keeping 「看报错」", () => {
    const fake = makeOwnErrorTransport({ role: "readonly" });
    const leader = fake.getSnapshot().sessions.find((s) => s.id === "claude:l-coupon")!;

    render(
      <TooltipProvider>
        <LiveRegionProvider>
          <TransportProvider transport={fake}>
            <PinnedAsk session={leader} onOpenWorker={() => {}} />
          </TransportProvider>
        </LiveRegionProvider>
      </TooltipProvider>,
    );

    expect(screen.getByRole("button", { name: "看报错" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: /重试/u })).toBeNull();
  });
});
