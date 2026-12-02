// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ComposerSendSlot, STOP_RETRY_MS, useComposerInterrupt } from "./ComposerSendSlot";
import { TooltipProvider } from "./Tooltip";

describe("ComposerSendSlot & useComposerInterrupt", () => {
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

  it("renders Send when idle or lacking interrupt cap, neutral Stop when running+empty, and Send + ghost Stop when non-empty", () => {
    const idleHtml = renderToStaticMarkup(
      <ComposerSendSlot empty sendLabel="发送消息" onSend={() => {}} />,
    );
    expect(idleHtml).toContain('aria-label="发送消息"');
    expect(idleHtml).not.toContain('aria-label="中断这一轮"');

    const noCapHtml = renderToStaticMarkup(
      <ComposerSendSlot working canInterrupt={false} empty sendLabel="等这轮结束再发" onSend={() => {}} onInterrupt={() => {}} />,
    );
    expect(noCapHtml).toContain('aria-label="等这轮结束再发"');
    expect(noCapHtml).not.toContain('aria-label="中断这一轮"');

    const runningEmptyHtml = renderToStaticMarkup(
      <ComposerSendSlot working canInterrupt empty sendLabel="等这轮结束再发" onSend={() => {}} onInterrupt={() => {}} />,
    );
    expect(runningEmptyHtml).toContain('aria-label="中断这一轮"');
    expect(runningEmptyHtml).toContain('aria-keyshortcuts="Escape"');
    expect(runningEmptyHtml).toContain("bg-ink");
    expect(runningEmptyHtml).not.toContain("bg-danger-solid");

    const runningWithTextHtml = renderToStaticMarkup(
      <ComposerSendSlot working canInterrupt empty={false} sendLabel="等这轮结束再发" onSend={() => {}} onInterrupt={() => {}} />,
    );
    expect(runningWithTextHtml).toContain('aria-label="等这轮结束再发"');
    expect(runningWithTextHtml).toContain('aria-label="中断这一轮"');
    expect(runningWithTextHtml).toContain("size-ctl-sm");
    expect(runningWithTextHtml).toContain("gap-2");
    expect(runningWithTextHtml).not.toContain("bg-danger-solid");
  });

  it("keeps stop busy after RPC resolves until working turns false or session changes, and clears on error", async () => {
    let resolveRpc!: () => void;
    let rejectRpc!: (err: Error) => void;
    const onInterrupt = vi
      .fn<() => Promise<void>>()
      .mockImplementationOnce(() => new Promise<void>((res) => { resolveRpc = res; }))
      .mockImplementationOnce(() => new Promise<void>((_res, rej) => { rejectRpc = rej; }));

    const renderSlot = async (working: boolean, sessionKey = "s-1", empty = true) => {
      await act(async () => {
        root.render(
          <TooltipProvider>
            <ComposerSendSlot
              working={working}
              canInterrupt
              empty={empty}
              sessionKey={sessionKey}
              sendLabel="等这轮结束再发"
              onSend={() => {}}
              onInterrupt={onInterrupt}
            />
          </TooltipProvider>,
        );
      });
    };

    await renderSlot(true, "s-1", true);
    const stopBtn = host.querySelector<HTMLButtonElement>('button[aria-label="中断这一轮"]')!;
    await act(async () => {
      stopBtn.click();
      stopBtn.click();
    });
    expect(onInterrupt).toHaveBeenCalledTimes(1);
    expect(stopBtn.getAttribute("aria-busy")).toBe("true");

    await act(async () => {
      resolveRpc();
      await Promise.resolve();
    });
    expect(stopBtn.getAttribute("aria-busy")).toBe("true");

    // Switching sessions immediately resets stopping state.
    await renderSlot(true, "s-2", true);
    const nextStopBtn = host.querySelector<HTMLButtonElement>('button[aria-label="中断这一轮"]')!;
    expect(nextStopBtn.getAttribute("aria-busy")).toBeNull();

    // Rejection resets busy state immediately so user can retry.
    await act(async () => {
      nextStopBtn.click();
    });
    expect(onInterrupt).toHaveBeenCalledTimes(2);
    expect(nextStopBtn.getAttribute("aria-busy")).toBe("true");
    await act(async () => {
      rejectRpc(new Error("boom"));
      await Promise.resolve();
    });
    expect(nextStopBtn.getAttribute("aria-busy")).toBeNull();
  });

  it("lets the user press stop again when an accepted interrupt does not end the turn", async () => {
    vi.useFakeTimers();
    try {
      const onInterrupt = vi.fn(() => Promise.resolve());
      await act(async () => {
        root.render(
          <TooltipProvider>
            <ComposerSendSlot working canInterrupt empty sessionKey="s-1" sendLabel="等这轮结束再发" onSend={() => {}} onInterrupt={onInterrupt} />
          </TooltipProvider>,
        );
      });
      const stop = () => host.querySelector<HTMLButtonElement>('button[aria-label="中断这一轮"]')!;
      await act(async () => {
        stop().click();
        await Promise.resolve();
      });
      expect(stop().getAttribute("aria-busy")).toBe("true");
      await act(async () => {
        vi.advanceTimersByTime(STOP_RETRY_MS - 1);
      });
      expect(stop().getAttribute("aria-busy")).toBe("true");
      await act(async () => {
        vi.advanceTimersByTime(1);
      });
      expect(stop().getAttribute("aria-busy")).toBeNull();
      await act(async () => {
        stop().click();
      });
      expect(onInterrupt).toHaveBeenCalledTimes(2);
    } finally {
      vi.useRealTimers();
    }
  });

  it("useComposerInterrupt allows Esc only when empty, unblocked, capable, and not already stopping", async () => {
    const onInterrupt = vi.fn();
    let latest!: ReturnType<typeof useComposerInterrupt>;

    function Probe(props: Parameters<typeof useComposerInterrupt>[0]) {
      latest = useComposerInterrupt(props);
      return null;
    }

    await act(async () => {
      root.render(<Probe working canInterrupt empty onInterrupt={onInterrupt} sessionKey="s-1" />);
    });
    expect(latest.canEscInterrupt).toBe(true);

    await act(async () => {
      root.render(<Probe working canInterrupt empty={false} onInterrupt={onInterrupt} sessionKey="s-1" />);
    });
    expect(latest.canEscInterrupt).toBe(false);

    await act(async () => {
      root.render(<Probe working canInterrupt empty blocked onInterrupt={onInterrupt} sessionKey="s-1" />);
    });
    expect(latest.canEscInterrupt).toBe(false);

    await act(async () => {
      root.render(<Probe working canInterrupt empty onInterrupt={onInterrupt} sessionKey="s-1" />);
    });
    await act(async () => {
      latest.trigger();
      latest.trigger();
    });
    expect(onInterrupt).toHaveBeenCalledTimes(1);
    expect(latest.stopping).toBe(true);
    expect(latest.canEscInterrupt).toBe(false);

    await act(async () => {
      root.render(<Probe working={false} canInterrupt empty onInterrupt={onInterrupt} sessionKey="s-1" />);
    });
    expect(latest.stopping).toBe(false);
  });
});
