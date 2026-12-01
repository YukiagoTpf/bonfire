// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { PortOpenerContext, type PortOpener } from "@/model/ports";
import { sessionById } from "@/model/selectors";
import { ChatTimeline } from "./ChatTimeline";
import { PortChips } from "./PortChips";
import { Timeline } from "./Timeline";

function previewFixture() {
  const transport = new FakeTransport(SCENARIOS["android-parity"]);
  const snap = transport.getSnapshot();
  const session = sessionById(snap, "m-1/plugin:plaza/codex:preview")!;
  const detail = snap.details[session.id]!;
  return { transport, snap, session, detail };
}

describe("PortChips", () => {
  let root: Root;
  let host: HTMLDivElement;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.unstubAllGlobals();
  });

  it("renders nothing when PortOpenerContext is missing, transport disallows forwarding, or text is streaming", () => {
    const { transport, snap, session, detail } = previewFixture();
    const text = "打开 http://localhost:5173/checkout";

    expect(
      renderToStaticMarkup(
        <TransportProvider transport={transport}>
          <PortChips session={session} text={text} />
        </TransportProvider>,
      ),
    ).toBe("");

    const opener: PortOpener = { title: vi.fn(async () => "结账预览"), open: vi.fn(async () => {}) };
    const nativeSession = snap.sessions.find((s) => s.id === "claude:l-login")!;
    expect(
      renderToStaticMarkup(
        <TransportProvider transport={transport}>
          <PortOpenerContext value={opener}>
            <PortChips session={nativeSession} text={text} />
          </PortOpenerContext>
        </TransportProvider>,
      ),
    ).toBe("");

    expect(
      renderToStaticMarkup(
        <TransportProvider transport={transport}>
          <PortOpenerContext value={opener}>
            <PortChips session={session} text={text} streaming />
          </PortOpenerContext>
        </TransportProvider>,
      ),
    ).toBe("");

    const withoutOpener = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <Timeline turns={detail.turns} session={session} live={false} now={snap.now} onRespond={async () => {}} />
      </TransportProvider>,
    );
    expect(withoutOpener).not.toContain("data-port-chips=");
  });

  it("probes port titles inside Timeline TurnBody, shows 「没在运行」 on null, and opens + refreshes", async () => {
    const { transport, snap, session, detail } = previewFixture();
    let titleCall = 0;
    const titleSpy = vi.fn(async (_machineId: string, _envId: string, port: number) => {
      titleCall++;
      if (port === 5173 && titleCall === 1) return "结账预览";
      if (port === 5173 && titleCall >= 2) return null;
      return "";
    });
    const openSpy = vi.fn(async () => {});
    const opener: PortOpener = { title: titleSpy, open: openSpy };

    await act(async () => {
      root.render(
        <TransportProvider transport={transport}>
          <PortOpenerContext value={opener}>
            <Timeline turns={detail.turns} session={session} live={false} now={snap.now} onRespond={async () => {}} />
          </PortOpenerContext>
        </TransportProvider>,
      );
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(titleSpy).toHaveBeenCalledWith("m-1", "plugin:plaza", 5173);
    const chip = host.querySelector('button[data-port-chip="5173"]') as HTMLButtonElement | null;
    expect(chip).not.toBeNull();
    expect(chip?.textContent).toContain(":5173 · 结账预览");

    await act(async () => {
      chip!.click();
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(openSpy).toHaveBeenCalledWith("m-1", "plugin:plaza", 5173, "/checkout");
    expect(titleSpy).toHaveBeenCalledTimes(2);
    expect(host.querySelector('button[data-port-chip="5173"]')?.textContent).toContain(":5173 · 没在运行");
  });

  it("also renders port chips under ChatTimeline replies and omits empty title suffix", async () => {
    const { transport, snap, session, detail } = previewFixture();
    const opener: PortOpener = {
      title: vi.fn(async () => ""),
      open: vi.fn(async () => {}),
    };

    await act(async () => {
      root.render(
        <TransportProvider transport={transport}>
          <PortOpenerContext value={opener}>
            <ChatTimeline turns={detail.turns} session={session} live={false} now={snap.now} onRespond={async () => {}} />
          </PortOpenerContext>
        </TransportProvider>,
      );
      await Promise.resolve();
    });

    const chip = host.querySelector('button[data-port-chip="5173"]');
    expect(chip?.textContent).toBe(":5173");
  });
});
