// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS, type Scenario } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import type { HubSnapshot, SessionView as Session } from "@/model/types";
import { Composer } from "@/ui/Composer";
import { IconButton } from "@/ui/IconButton";
import { MoreIcon } from "@/ui/icons";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { Menu } from "@/ui/Menu";
import { TooltipProvider } from "@/ui/Tooltip";

import { TerminalDockProvider } from "../terminal/TerminalOverlay";
import { SessionPane, SmithPane } from "../main/layoutI/Panes";
import { SendBox } from "../main/layoutI/SendBox";
import { treeReposOf } from "../main/layoutI/model";
import { useSessionMenuActions } from "./SessionActions";
import { SessionView } from "./SessionView";
import { WorkerPane } from "./WorkerPane";

function makeSnapshot(patch?: (snap: HubSnapshot) => void): HubSnapshot {
  const snap = SCENARIOS.default.snapshot();
  patch?.(snap);
  return snap;
}

/** The aria-labels of the buttons in a pane's first <header>, in order. */
function headerButtons(html: string): string[] {
  const header = html.match(/<header[\s\S]*?<\/header>/u)?.[0] ?? "";
  return [...header.matchAll(/<button[^>]*aria-label="([^"]*)"/gu)].map((m) => m[1]!);
}

function makeTransport(patch?: (snap: HubSnapshot) => void, fake?: Scenario["fake"]) {
  return new FakeTransport({ title: "desk-head-test", snapshot: () => makeSnapshot(patch), fake });
}

describe("desk-head requirements (header, send/stop slot, context ring & compact popover)", () => {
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
    if (!HTMLElement.prototype.scrollIntoView) {
      HTMLElement.prototype.scrollIntoView = () => {};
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

  it("removes 中断 and redundant controls from Layout I SessionPane and SmithPane headers and menus", async () => {
    const transport = makeTransport((snap) => {
      const solo = snap.sessions.find((s) => s.id === "claude:s-slog");
      if (solo) {
        solo.attention = "quiet";
        solo.ended = false;
      }
    });
    const snap = transport.getSnapshot();
    const repo = treeReposOf(snap).find((r) => r.project === "acme-api")!;
    const leader = snap.sessions.find((s) => s.id === "claude:l-login")!;
    const solo = snap.sessions.find((s) => s.id === "claude:s-slog")!;

    const leaderHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <LiveRegionProvider>
          <SessionPane session={leader} onWorker={() => {}} onOpen={() => {}} onOpenSmith={() => {}} />
        </LiveRegionProvider>
      </TransportProvider>,
    );
    expect(leaderHtml).not.toContain(">中断<");
    expect(leaderHtml).not.toContain(">回 Keeper<");

    const smithHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <LiveRegionProvider>
          <SmithPane repo={repo} inspector={false} onInspector={() => {}} onOpen={() => {}} />
        </LiveRegionProvider>
      </TransportProvider>,
    );
    expect(smithHtml).not.toContain(">中断<");

    const idleSoloHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <LiveRegionProvider>
          <SessionPane session={solo} onWorker={() => {}} onOpen={() => {}} />
        </LiveRegionProvider>
      </TransportProvider>,
    );
    expect(idleSoloHtml).not.toContain(">空闲<");

    // WorkerPane must retain its 中断 button because Workers are read-only with no composer.
    const worker = snap.sessions.find((s) => s.role === "worker" && !s.ended && s.caps.interrupt)!;
    const workerHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <LiveRegionProvider>
          <WorkerPane worker={worker} />
        </LiveRegionProvider>
      </TransportProvider>,
    );
    expect(workerHtml).toContain("中断");

    // Open Leader's more menu and confirm neither 「插话」 nor 「压缩上下文」 is in the menu.
    const onOpenSmith = vi.fn();
    await act(async () => {
      root.render(
        <TooltipProvider>
          <TransportProvider transport={transport}>
            <LiveRegionProvider>
              <SessionPane session={leader} onWorker={() => {}} onOpen={() => {}} onOpenSmith={onOpenSmith} onOpenProject={() => {}} />
            </LiveRegionProvider>
          </TransportProvider>
        </TooltipProvider>,
      );
    });
    const projectBtn = [...host.querySelectorAll("button")].find((b) => b.textContent === "acme-api");
    expect(projectBtn).toBeTruthy();
    await act(async () => {
      projectBtn!.click();
    });
    expect(onOpenSmith).toHaveBeenCalledWith("acme-api");

    const moreBtn = host.querySelector<HTMLButtonElement>('button[aria-label*="更多操作"]');
    expect(moreBtn).toBeTruthy();
    await act(async () => {
      moreBtn!.click();
      await Promise.resolve();
    });
    const menuItems = [...document.querySelectorAll('[role="menuitem"]')].map((el) => el.textContent ?? "");
    expect(menuItems.join(" ")).not.toContain("压缩上下文");
    expect(menuItems.join(" ")).not.toContain("插话");
    expect(menuItems.join(" ")).toContain("回到 Keeper");
  });

  it("puts 打开终端 in the Layout I pane headers right before the inspector toggle, never on a row of its own", () => {
    const transport = makeTransport(undefined, { terminalSessionIds: ["claude:k-acme"] });
    const snap = transport.getSnapshot();
    const repo = treeReposOf(snap).find((r) => r.project === "acme-api")!;
    const leader = snap.sessions.find((s) => s.id === "claude:l-login")!;
    for (const pane of [
      <SmithPane key="smith" repo={repo} inspector={false} onInspector={() => {}} onOpen={() => {}} />,
      <SessionPane key="leader" session={leader} onWorker={() => {}} onOpen={() => {}} onInspector={() => {}} />,
    ]) {
      const html = renderToStaticMarkup(
        <TransportProvider transport={transport}>
          <LiveRegionProvider>
            <TerminalDockProvider>{pane}</TerminalDockProvider>
          </LiveRegionProvider>
        </TransportProvider>,
      );
      const labels = headerButtons(html);
      const at = labels.indexOf("打开终端");
      expect(at).toBeGreaterThan(-1);
      expect(labels[at + 1]).toMatch(/检视/u);
      expect(html.match(/aria-label="打开终端"/gu)).toHaveLength(1);
    }
  });

  it("removes 压缩上下文 from useSessionMenuActions, omits disabled 已结束, and hides empty menu", async () => {
    const activeTransport = makeTransport((snap) => {
      snap.hub.caps = { ...snap.hub.caps, titles: true, briefs: true };
      const leader = snap.sessions.find((s) => s.id === "claude:l-login")!;
      leader.attention = "quiet";
    });
    const activeLeader = activeTransport.getSnapshot().sessions.find((s) => s.id === "claude:l-login")!;

    function MenuHarness({ session }: { session: Session }) {
      const menu = useSessionMenuActions(activeTransport.getSnapshot().hub, session, () => {});
      return (
        <Menu trigger={<IconButton icon={MoreIcon} size="sm" variant="ghost" label="触发菜单" noTooltip />}>
          {menu.items}
        </Menu>
      );
    }

    await act(async () => {
      root.render(
        <TransportProvider transport={activeTransport}>
          <MenuHarness session={activeLeader} />
        </TransportProvider>,
      );
    });
    await act(async () => {
      host.querySelector<HTMLButtonElement>('button[aria-label="触发菜单"]')!.click();
      await Promise.resolve();
    });
    const actionsText = [...document.querySelectorAll('[role="menuitem"]')].map((el) => el.textContent ?? "").join(" ");
    expect(actionsText).toContain("改名字");
    expect(actionsText).toContain("静音");
    expect(actionsText).toContain("归档");
    expect(actionsText).not.toContain("压缩上下文");

    // Ended session menu omits disabled 「已结束」 item.
    const endedTransport = makeTransport((snap) => {
      snap.hub.caps = { ...snap.hub.caps, titles: true, briefs: true };
      const leader = snap.sessions.find((s) => s.id === "claude:l-login")!;
      leader.ended = true;
      leader.attention = "quiet";
      const smith = snap.sessions.find((s) => s.id === "claude:k-acme")!;
      smith.ended = true;
      smith.attention = "quiet";
    });
    const endedLeader = endedTransport.getSnapshot().sessions.find((s) => s.id === "claude:l-login")!;

    await act(async () => {
      root.render(
        <TooltipProvider>
          <TransportProvider transport={endedTransport}>
            <LiveRegionProvider>
              <SessionPane session={endedLeader} onWorker={() => {}} onOpen={() => {}} onOpenSmith={() => {}} />
            </LiveRegionProvider>
          </TransportProvider>
        </TooltipProvider>,
      );
    });
    const moreBtn = host.querySelector<HTMLButtonElement>('button[aria-label*="更多操作"]')!;
    await act(async () => {
      moreBtn.click();
      await Promise.resolve();
    });
    const endedItems = [...document.querySelectorAll('[role="menuitem"]')].map((el) => el.textContent ?? "");
    expect(endedItems).toContain("改名字");
    expect(endedItems).not.toContain("已结束");

    // Readonly + ended SmithPane has 0 menu items, so the 「⋯」 button itself is hidden.
    const roTransport = makeTransport((snap) => {
      snap.hub.role = "readonly";
      const smith = snap.sessions.find((s) => s.id === "claude:k-acme")!;
      smith.ended = true;
      smith.attention = "quiet";
    });
    const roRepo = treeReposOf(roTransport.getSnapshot()).find((r) => r.project === "acme-api")!;
    const roSmithHtml = renderToStaticMarkup(
      <TransportProvider transport={roTransport}>
        <LiveRegionProvider>
          <SmithPane repo={roRepo} inspector={false} onInspector={() => {}} onOpen={() => {}} />
        </LiveRegionProvider>
      </TransportProvider>,
    );
    expect(roSmithHtml).not.toContain("更多操作");
  });

  it("uses neutral primary stop when running+empty, and send + ghost stop when running+text, never red danger", async () => {
    const idleHtml = renderToStaticMarkup(
      <Composer value="" onChange={() => {}} onSend={() => {}} placeholder="发消息" />,
    );
    expect(idleHtml).toContain('aria-label="发送消息"');
    expect(idleHtml).not.toContain("中断");

    const runningEmptyHtml = renderToStaticMarkup(
      <Composer value="" onChange={() => {}} onSend={() => {}} placeholder="等这轮结束再发" working onInterrupt={() => {}} sendLabel="等这轮结束再发" />,
    );
    expect(runningEmptyHtml).toContain('aria-label="中断这一轮"');
    expect(runningEmptyHtml).toContain("bg-ink");
    expect(runningEmptyHtml).not.toContain("bg-danger-solid");

    const runningWithTextHtml = renderToStaticMarkup(
      <Composer value="补测试" onChange={() => {}} onSend={() => {}} placeholder="等这轮结束再发" working onInterrupt={() => {}} sendLabel="等这轮结束再发" otherLabel="立即发送" />,
    );
    expect(runningWithTextHtml).toContain('aria-label="等这轮结束再发"');
    expect(runningWithTextHtml).toContain('aria-label="中断这一轮"');
    expect(runningWithTextHtml).toContain("size-ctl-sm");
    expect(runningWithTextHtml).not.toContain("bg-danger-solid");

    const noInterruptHtml = renderToStaticMarkup(
      <Composer value="" onChange={() => {}} onSend={() => {}} placeholder="等这轮结束再发" working sendLabel="等这轮结束再发" />,
    );
    expect(noInterruptHtml).toContain('aria-label="等这轮结束再发"');
    expect(noInterruptHtml).not.toContain("中断");

    // Attachment without text while running treats composer as non-empty: primary Send + secondary ghost Stop.
    const attachmentHtml = renderToStaticMarkup(
      <Composer
        value=""
        onChange={() => {}}
        onSend={() => {}}
        placeholder="等这轮结束再发"
        working
        onInterrupt={() => {}}
        sendLabel="等这轮结束再发"
        attachments={[{ id: "att-1", name: "log.txt", size: 120, state: "done" }]}
      />,
    );
    expect(attachmentHtml).toContain('aria-label="等这轮结束再发"');
    expect(attachmentHtml).toContain('aria-label="中断这一轮"');
    expect(attachmentHtml).toContain("size-ctl-sm");
    expect(attachmentHtml).not.toContain("bg-danger-solid");
  });

  it("keeps stop busy until turn stops or fails, prevents double interrupt, and enforces Esc only when empty", async () => {
    let resolveInterrupt!: () => void;
    let rejectInterrupt!: (err: Error) => void;
    const onInterrupt = vi
      .fn<() => Promise<void>>()
      .mockImplementationOnce(() => new Promise<void>((res) => { resolveInterrupt = res; }))
      .mockImplementationOnce(() => new Promise<void>((_res, rej) => { rejectInterrupt = rej; }));

    function Harness({ working, initial = "" }: { working: boolean; initial?: string }) {
      const [val, setVal] = [initial, () => {}];
      return (
        <TooltipProvider>
          <Composer
            value={val}
            onChange={setVal}
            onSend={() => {}}
            placeholder="等这轮结束再发"
            working={working}
            onInterrupt={onInterrupt}
            sendLabel="等这轮结束再发"
          />
        </TooltipProvider>
      );
    }

    await act(async () => {
      root.render(<Harness working initial="" />);
    });
    const stopBtn = host.querySelector<HTMLButtonElement>('button[aria-label="中断这一轮"]')!;
    expect(stopBtn).toBeTruthy();

    // First click triggers interrupt and sets busy; rapid second click does not double-send.
    await act(async () => {
      stopBtn.click();
      stopBtn.click();
    });
    expect(onInterrupt).toHaveBeenCalledTimes(1);
    expect(stopBtn.getAttribute("aria-busy")).toBe("true");
    expect(stopBtn.getAttribute("aria-disabled")).toBe("true");

    // Even after RPC resolves, button stays busy until turn state changes (working -> false).
    await act(async () => {
      resolveInterrupt();
      await Promise.resolve();
    });
    expect(stopBtn.getAttribute("aria-busy")).toBe("true");

    // Esc while still stopping must not double-send.
    const textarea = host.querySelector("textarea")!;
    await act(async () => {
      textarea.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    });
    expect(onInterrupt).toHaveBeenCalledTimes(1);

    // Turn ends -> resets busy state and shows idle Send.
    await act(async () => {
      root.render(<Harness working={false} initial="" />);
    });
    expect(host.querySelector('button[aria-label="发送消息"], button[aria-label="等这轮结束再发"]')).toBeTruthy();

    // New running turn -> Esc in empty field interrupts, and failure clears busy.
    await act(async () => {
      root.render(<Harness working initial="" />);
    });
    await act(async () => {
      host.querySelector("textarea")!.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    });
    expect(onInterrupt).toHaveBeenCalledTimes(2);
    expect(host.querySelector('button[aria-label="中断这一轮"]')?.getAttribute("aria-busy")).toBe("true");

    await act(async () => {
      rejectInterrupt(new Error("没中断成：连不上 Firelink"));
      await Promise.resolve();
    });
    expect(host.querySelector('button[aria-label="中断这一轮"]')?.getAttribute("aria-busy")).toBeNull();
  });

  it("SendBox shares ComposerSendSlot behaviour: Esc interrupts only when empty, and shows error notice on interrupt failure", async () => {
    const transport = makeTransport((snap) => {
      const l = snap.sessions.find((s) => s.id === "claude:l-login")!;
      l.attention = "working";
    });
    const interruptSpy = vi.spyOn(transport, "interrupt").mockRejectedValueOnce(new Error("连不上 Firelink"));
    const leader = transport.getSnapshot().sessions.find((s) => s.id === "claude:l-login")!;

    await act(async () => {
      root.render(
        <TooltipProvider>
          <TransportProvider transport={transport}>
            <SendBox session={leader} name="修登录超时" />
          </TransportProvider>
        </TooltipProvider>,
      );
    });

    const field = host.querySelector("textarea")!;
    // Type text: Esc must NOT interrupt; small ghost Stop button must appear left of Send.
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
      setter.call(field, "先别改这里");
      field.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(host.querySelector('button[aria-label="等这轮结束再发"]')).toBeTruthy();
    expect(host.querySelector('button[aria-label="中断「修登录超时」这一轮"]')).toBeTruthy();

    await act(async () => {
      field.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    });
    expect(interruptSpy).not.toHaveBeenCalled();

    // Clear text: Esc interrupts and failure shows 「没中断成：连不上 Firelink」.
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
      setter.call(field, "");
      field.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => {
      field.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(interruptSpy).toHaveBeenCalledTimes(1);
    expect(host.textContent).toContain("没中断成：连不上 Firelink");
  });

  it("renders ContextRing in SessionView and SendBox with meterLevel, popover details, and capability-gated compact action", async () => {
    const transport = makeTransport((snap) => {
      const smith = snap.sessions.find((s) => s.id === "claude:k-acme")!;
      smith.context = { used: 124_000, window: 200_000 };
      const leader = snap.sessions.find((s) => s.id === "claude:l-login")!;
      leader.context = { used: 168_000, window: 200_000 };
      const agy = snap.sessions.find((s) => s.id === "agy:l-checkout")!;
      agy.caps = { ...agy.caps, contextWindow: true, compact: false };
      agy.context = { used: 194_000, window: 200_000 };
    });
    let delivered!: () => void;
    const delivery = new Promise<void>((resolve) => { delivered = resolve; });
    const compactSpy = vi.spyOn(transport, "compactSession").mockImplementationOnce(() => delivery);

    await act(async () => {
      root.render(
        <TooltipProvider>
          <TransportProvider transport={transport}>
            <LiveRegionProvider>
              <SessionView sessionId="claude:k-acme" compactControls />
            </LiveRegionProvider>
          </TransportProvider>
        </TooltipProvider>,
      );
    });

    // Ring replaces old pill even in compact mode.
    const ring = host.querySelector<HTMLButtonElement>('button[aria-label="上下文 62%"]');
    expect(ring).toBeTruthy();
    expect(ring?.getAttribute("data-context-ring")).toBe("normal");
    expect(host.textContent).not.toContain("124.00K");

    await act(async () => {
      ring!.click();
    });
    const dialog = document.querySelector('[role="dialog"]');
    expect(dialog?.textContent).toContain("上下文");
    expect(dialog?.textContent).toContain("62%");
    expect(dialog?.textContent).toContain("124.00K / 200.00K");
    const compactBtn = [...document.querySelectorAll("button")].find((b) => b.textContent?.includes("压缩上下文"));
    expect(compactBtn).toBeTruthy();

    await act(async () => {
      compactBtn!.click();
      compactBtn!.click();
    });
    expect(compactSpy).toHaveBeenCalledWith("claude:k-acme");
    expect(compactSpy).toHaveBeenCalledTimes(1);
    expect(ring?.getAttribute("aria-expanded")).toBe("false");
    expect(document.querySelector('[role="dialog"]:not([data-closed])')).toBeNull();
    expect(ring?.getAttribute("aria-busy")).toBe("true");
    expect(host.querySelector("[data-session-scroller]")?.textContent).toContain("正在压缩上下文…");
    await act(async () => { delivered(); });
    expect(host.querySelector("[data-compaction-status]")?.textContent).toBe("正在压缩上下文…");

    // Layout I presents the same ring and timeline feedback.
    // While working, 压缩上下文 is disabled; once idle, clicking 压缩上下文 invokes compactSession.
    const workingLeader = transport.getSnapshot().sessions.find((s) => s.id === "claude:l-login")!;
    await act(async () => {
      root.render(
        <TooltipProvider>
          <TransportProvider transport={transport}>
            <LiveRegionProvider>
              <SessionPane session={workingLeader} onWorker={() => {}} onOpen={() => {}} />
            </LiveRegionProvider>
          </TransportProvider>
        </TooltipProvider>,
      );
    });
    const sendBoxRing = host.querySelector<HTMLButtonElement>('button[aria-label="上下文 84%"]');
    expect(sendBoxRing).toBeTruthy();
    expect(sendBoxRing?.getAttribute("data-context-ring")).toBe("warning");
    await act(async () => {
      sendBoxRing!.click();
    });
    const disabledCompactBtn = [...document.querySelectorAll<HTMLButtonElement>('[role="dialog"]:not([data-closed]) button')]
      .find((b) => b.textContent?.includes("压缩上下文"));
    expect(disabledCompactBtn?.disabled).toBe(true);
    expect(disabledCompactBtn?.hasAttribute("aria-busy")).toBe(false);
    expect(sendBoxRing?.hasAttribute("aria-busy")).toBe(false);
    expect(document.getElementById(disabledCompactBtn!.getAttribute("aria-describedby")!)?.textContent).toBe("这轮做完才能压缩");

    const idleLeader = { ...workingLeader, attention: "quiet" as const, working: false };
    await act(async () => {
      root.render(
        <TooltipProvider>
          <TransportProvider transport={transport}>
            <LiveRegionProvider>
              <SessionPane key="idle-leader" session={idleLeader} onWorker={() => {}} onOpen={() => {}} />
            </LiveRegionProvider>
          </TransportProvider>
        </TooltipProvider>,
      );
    });
    const idleRing = host.querySelector<HTMLButtonElement>('button[aria-label="上下文 84%"]');
    await act(async () => {
      idleRing!.click();
    });
    const sendBoxCompactBtn = [...document.querySelectorAll<HTMLButtonElement>('[role="dialog"]:not([data-closed]) button')]
      .find((b) => b.textContent?.includes("压缩上下文"));
    expect(sendBoxCompactBtn?.disabled).toBe(false);
    await act(async () => {
      sendBoxCompactBtn!.click();
      await Promise.resolve();
    });
    expect(compactSpy).toHaveBeenCalledWith("claude:l-login");
    expect(host.querySelector("[data-session-scroller] [data-compaction-status]")?.textContent).toBe("正在压缩上下文…");
    expect(host.textContent?.match(/正在压缩上下文…/gu)).toHaveLength(1);

    // Line-mode SendBox omits ContextRing.
    const lineHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <SendBox session={idleLeader} name="修登录超时" line />
      </TransportProvider>,
    );
    expect(lineHtml).not.toContain("data-context-ring");

    // Without compact capability: popover shows numbers but omits 压缩上下文 button, and uses danger tone at 97%.
    await act(async () => {
      root.render(
        <TooltipProvider>
          <TransportProvider transport={transport}>
            <LiveRegionProvider>
              <SessionView sessionId="agy:l-checkout" />
            </LiveRegionProvider>
          </TransportProvider>
        </TooltipProvider>,
      );
    });
    const dangerRing = host.querySelector<HTMLButtonElement>('button[aria-label="上下文 97%"]');
    expect(dangerRing).toBeTruthy();
    expect(dangerRing?.getAttribute("data-context-ring")).toBe("danger");
    await act(async () => {
      dangerRing!.click();
    });
    const dangerDialog = document.querySelector('[role="dialog"]');
    expect(dangerDialog?.textContent).toContain("194.00K / 200.00K");
    const noCompactBtn = [...document.querySelectorAll("button")].find((b) => b.textContent?.includes("压缩上下文"));
    expect(noCompactBtn).toBeUndefined();
  });
});
