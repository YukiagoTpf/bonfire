// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS, type Scenario } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { HostUnavailableError, hostProblemMessage } from "@/model/transport";
import type { HubSnapshot } from "@/model/types";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { TooltipProvider } from "@/ui/Tooltip";

import { SessionPane } from "../main/layoutI/Panes";
import { SessionView } from "./SessionView";

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function makeEndedHerdrTransport(hostState: "down" | "starting", fake?: Scenario["fake"], launchable = true) {
  return new FakeTransport({
    title: "ended-herdr",
    snapshot(): HubSnapshot {
      const snap = SCENARIOS.default.snapshot();
      const herdr = snap.envs.find((e) => e.machineId === "m-1" && e.hostKind === "herdr")!;
      herdr.online = false;
      herdr.hostState = hostState;
      herdr.launchable = launchable;
      const base = snap.sessions.find((s) => s.id === "codex:s-old")!;
      const id = "m-1/herdr/codex:s-old";
      snap.sessions = [{ ...base, id, ended: true, caps: { ...base.caps, resume: true } }];
      snap.details = { [id]: snap.details["codex:s-old"]! };
      return snap;
    },
    fake,
  });
}

describe("resume paths on HOST_DOWN / HOST_STARTING herdr env", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
    vi.stubGlobal("IntersectionObserver", class { observe() {} unobserve() {} disconnect() {} });
    if (!HTMLElement.prototype.scrollIntoView) HTMLElement.prototype.scrollIntoView = () => {};
    if (!Element.prototype.getAnimations) Element.prototype.getAnimations = () => [];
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

  it("SessionView shows 「正在启动 herdr…」 while resuming HOST_DOWN and surfaces HostUnavailableError without prefix", async () => {
    const transport = makeEndedHerdrTransport("down");
    const pending = deferred<void>();
    vi.spyOn(transport, "resumeSession").mockReturnValueOnce(pending.promise);

    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <LiveRegionProvider>
            <TooltipProvider>
              <SessionView sessionId="m-1/herdr/codex:s-old" showConnection={false} />
            </TooltipProvider>
          </LiveRegionProvider>
        </TransportProvider>,
      );
    });

    const resumeBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes("恢复会话"))!;
    expect(host.textContent).not.toContain("正在启动 herdr…");

    act(() => resumeBtn.click());
    expect(host.querySelector('[role="status"]')?.textContent).toContain("正在启动 herdr…");

    await act(async () => {
      pending.reject(new HostUnavailableError(hostProblemMessage({ kind: "autostart_off" })));
      await Promise.resolve();
    });
    const alert = host.querySelector('[role="alert"]');
    expect(alert?.textContent).toBe("herdr 没在运行，这台电脑关了自动启动。在电脑上打开 herdr 后再试");
    expect(alert?.textContent).not.toContain("没恢复成");
  });

  it("EndedBar in SessionPane shows 「正在启动 herdr…」 when env is HOST_STARTING and omits doubled failure prefix", async () => {
    const transport = makeEndedHerdrTransport("starting");
    const session = transport.getSnapshot().sessions[0]!;
    vi.spyOn(transport, "resumeSession").mockRejectedValueOnce(new HostUnavailableError(hostProblemMessage()));

    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <LiveRegionProvider>
            <TooltipProvider>
              <SessionPane session={session} onWorker={() => {}} onOpen={() => {}} />
            </TooltipProvider>
          </LiveRegionProvider>
        </TransportProvider>,
      );
    });

    expect(host.querySelector('[role="status"]')?.textContent).toContain("正在启动 herdr…");
    const resumeBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === "恢复")!;
    await act(async () => {
      resumeBtn.click();
      await Promise.resolve();
    });
    const alert = host.querySelector('[role="alert"]');
    expect(alert?.textContent).toBe("herdr 没在运行，在电脑上打开 herdr 后再试");
    expect(alert?.textContent).not.toContain("没恢复成");
    expect(alert?.textContent).not.toContain("再点一次");
  });
  it("SessionView does not claim herdr is starting when the computer is offline", () => {
    const transport = makeEndedHerdrTransport("down", undefined, false);
    vi.spyOn(transport, "resumeSession").mockReturnValueOnce(new Promise<void>(() => {}));

    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <LiveRegionProvider>
            <TooltipProvider>
              <SessionView sessionId="m-1/herdr/codex:s-old" showConnection={false} />
            </TooltipProvider>
          </LiveRegionProvider>
        </TransportProvider>,
      );
    });

    const resumeBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes("恢复会话"))!;
    act(() => resumeBtn.click());
    expect(host.textContent).not.toContain("正在启动 herdr…");
  });
});
