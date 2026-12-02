// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { MaybeDoneError } from "@/model/transport";
import type { CompactionView, SessionView, TurnView } from "@/model/types";

import { COMPACTION_CAP_MS, CompactionStatus, useSessionCompact } from "./SessionCompaction";

describe("manual session compaction", () => {
  let host: HTMLElement;
  let root: Root;
  let transport: FakeTransport;
  let session: SessionView;
  const previous: TurnView = {
    id: "previous", seqTo: 3, cause: "you", prompt: "继续", startedAt: 1, state: "done",
    blocks: [{ kind: "notice", id: "auto", tone: "info", text: "自动压缩", compaction: { seq: 3, manual: false } }],
  };
  const compactTurn: TurnView = { id: "compact", seqTo: 5, cause: "you", prompt: "/compact", startedAt: 2, state: "done", blocks: [] };

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    vi.useFakeTimers();
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
    transport = new FakeTransport(SCENARIOS.default);
    session = {
      ...transport.getSnapshot().sessions.find(({ id }) => id === "claude:k-acme")!,
      attention: "quiet", working: false, compacting: false, context: { used: 180_000, window: 200_000 },
    };
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  function Harness({ current, turns }: { current: SessionView; turns: TurnView[] }) {
    const action = useSessionCompact(transport.getSnapshot().hub, current, turns);
    return (
      <>
        <button type="button" data-compact="" onClick={action.ring?.onCompact} disabled={action.ring?.compactDisabled}>
          压缩上下文
        </button>
        <output data-context-used="">{action.ring?.used}</output>
        <div data-notices="">{action.turns.flatMap((turn) => turn.blocks.map((block) => block.kind === "notice" ? block.text : ""))}</div>
        <CompactionStatus status={action.status} onRetry={action.retry} retryDisabled={action.retryDisabled} />
      </>
    );
  }

  const render = (current = session, turns = [previous]) => act(() => root.render(
    <TransportProvider transport={transport}><Harness current={current} turns={turns} /></TransportProvider>,
  ));
  const status = () => host.querySelector("[data-compaction-status]");
  const start = () => act(async () => host.querySelector<HTMLButtonElement>("[data-compact]")!.click());
  const receipt = (compaction: CompactionView): TurnView => ({
    ...compactTurn,
    blocks: [{ kind: "notice", id: "receipt", tone: compaction.error ? "error" : "info", text: compaction.error ?? "压缩回执", compaction }],
  });

  it("uses the new count immediately on a context drop before the reply", async () => {
    let delivered!: () => void;
    const delivery = new Promise<void>((resolve) => { delivered = resolve; });
    vi.spyOn(transport, "compactSession").mockReturnValue(delivery);
    render();
    await start();
    expect(status()?.textContent).toBe("正在压缩上下文…");
    render({ ...session, context: { used: 42_000, window: 200_000 } });
    expect(status()?.textContent).toBe("已压缩上下文 · 180K → 42K");
    expect(host.querySelector("[data-context-used]")?.textContent).toBe("42000");
    await act(async () => { delivered(); });
  });

  it.each(["flag", "turn"])("finishes without token counts on the %s signal", async (signal) => {
    vi.spyOn(transport, "compactSession").mockResolvedValue(undefined);
    render();
    await start();
    expect(status()?.getAttribute("data-compaction-status")).toBe("progress");
    if (signal === "flag") {
      render({ ...session, compacting: true });
      render();
    } else {
      render(session, [previous, compactTurn]);
    }
    expect(status()?.textContent).toBe("已压缩上下文");
  });

  it("reports a definite error with a retry that starts one fresh request", async () => {
    const compact = vi.spyOn(transport, "compactSession")
      .mockRejectedValueOnce(new Error("电脑离线"))
      .mockResolvedValueOnce(undefined);
    render();
    await start();
    expect(status()?.textContent).toContain("上下文没压缩：电脑离线");
    await act(async () => host.querySelector<HTMLButtonElement>('button[aria-label="重试压缩上下文"]')!.click());
    expect(compact).toHaveBeenCalledTimes(2);
    expect(status()?.textContent).toBe("正在压缩上下文…");
    render(session, [previous, receipt({ seq: 5, manual: true, error: "上下文太短" })]);
    expect(status()?.textContent).toContain("上下文太短");
    expect(host.querySelector("[data-notices]")?.textContent).toBe("自动压缩");
  });

  it("caps uncertain delivery without an automatic retry, re-enables the action, and accepts a later transcript result", async () => {
    vi.spyOn(transport, "compactSession").mockRejectedValue(new MaybeDoneError("请求可能已送达"));
    render();
    await start();
    act(() => vi.advanceTimersByTime(COMPACTION_CAP_MS - 1));
    expect(status()?.getAttribute("data-compaction-status")).toBe("progress");
    act(() => vi.advanceTimersByTime(1));
    expect(status()?.textContent).toBe("压缩可能还在进行，稍后看上下文用量");
    expect(host.querySelector('button[aria-label="重试压缩上下文"]')).toBeNull();
    // No automatic retry, but the user can press 压缩上下文 again (a second compact is harmless).
    expect(host.querySelector<HTMLButtonElement>("[data-compact]")?.disabled).toBe(false);

    render(session, [previous, receipt({ seq: 5, manual: true, before: 180_000, after: 42_000 })]);
    expect(status()?.textContent).toBe("已压缩上下文 · 180K → 42K");
    expect(host.querySelector("[data-context-used]")?.textContent).toBe("42000");
    expect(host.querySelector("[data-notices]")?.textContent).toBe("自动压缩");
  });
});
