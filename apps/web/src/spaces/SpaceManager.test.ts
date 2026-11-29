import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { Transport } from "@/model/transport";
import type { HubSnapshot } from "@/model/types";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { FakeTransport } from "@/dev/FakeTransport";

import { REACHABILITY_CHECK_MS, SpaceManager } from "./SpaceManager";
import { SERVING_SPACE_ID, type ExtraSpaceRecord } from "./types";

function memoryStorage() {
  const map = new Map<string, string>();
  return {
    getItem: (k: string) => map.get(k) ?? null,
    setItem: (k: string, v: string) => {
      map.set(k, v);
    },
    removeItem: (k: string) => {
      map.delete(k);
    },
    raw: map,
  };
}

class ControllableTransport extends FakeTransport {
  private liveConnected: boolean;
  private cachedAt?: number;
  reconnectCalls = 0;
  stopped = false;
  onRejected?: (code: number) => void;
  onReconnect?: () => void;
  private readonly extraListeners = new Set<() => void>();

  constructor(connected: boolean, scenario = SCENARIOS.calm) {
    super(scenario);
    this.liveConnected = connected;
    this.cachedAt = connected ? undefined : Date.now() - 60_000;
    const baseGet = this.getSnapshot;
    this.getSnapshot = (): HubSnapshot => {
      const base = baseGet();
      return {
        ...base,
        hub: {
          ...base.hub,
          connected: this.liveConnected,
          cachedAt: this.liveConnected ? undefined : (this.cachedAt ?? base.now - 60_000),
        },
      };
    };
    const baseSubscribe = this.subscribe;
    this.subscribe = (listener: () => void): (() => void) => {
      const off = baseSubscribe(listener);
      this.extraListeners.add(listener);
      return () => {
        off();
        this.extraListeners.delete(listener);
      };
    };
  }

  setConnected(connected: boolean): void {
    if (this.liveConnected === connected) return;
    this.liveConnected = connected;
    if (!connected) this.cachedAt = Date.now();
    for (const l of this.extraListeners) l();
  }

  override reconnect(): void {
    this.reconnectCalls++;
    this.onReconnect?.();
  }

  stop(): void {
    this.stopped = true;
  }

  reject(code: number): void {
    this.liveConnected = false;
    this.onRejected?.(code);
    for (const l of this.extraListeners) l();
  }
}

const WORK_RECORD: ExtraSpaceRecord = {
  id: "space-work",
  url: "https://work.example.com:8443",
  hubId: "hub-work",
  hubName: "公司",
  deviceId: "dev-work-1",
  role: "owner",
  token: "work-token-placeholder",
  icon: "work",
  color: "blue",
};

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

describe("SpaceManager", () => {
  it("always puts serving hub first and hides switcher when only one space is visible", () => {
    const storage = memoryStorage();
    const serving = new ControllableTransport(true, SCENARIOS.calm);
    const manager = new SpaceManager({
      servingName: "个人",
      servingTransport: serving,
      storage,
      createTransport: () => ({ transport: new ControllableTransport(false), stop: () => undefined }),
    });
    manager.start();

    const snap = manager.getSnapshot();
    expect(snap.all).toHaveLength(1);
    expect(snap.visible).toHaveLength(1);
    expect(snap.activeId).toBe(SERVING_SPACE_ID);
    expect(snap.active.name).toBe("个人");
    expect(snap.activeTransport).toBe(serving);
    manager.stop();
  });

  it("hides unreachable extra spaces from visible switcher, shows them in all, and reveals them on reachability check or online", async () => {
    const storage = memoryStorage();
    const serving = new ControllableTransport(true, SCENARIOS.calm);
    const workTransport = new ControllableTransport(false, SCENARIOS.default);

    const manager = new SpaceManager({
      servingName: "个人",
      servingTransport: serving,
      storage,
      initialExtra: [WORK_RECORD],
      createTransport: () => ({ transport: workTransport, stop: () => workTransport.stop() }),
    });
    manager.start();

    // While unreachable/checking, hidden from visible switcher.
    expect(manager.getSnapshot().visible.map((s) => s.id)).toEqual([SERVING_SPACE_ID]);
    expect(manager.getSnapshot().all.find((s) => s.id === WORK_RECORD.id)?.reachability).toBe("checking");

    // After probe window expires without connecting -> marked unreachable and still hidden.
    await vi.advanceTimersByTimeAsync(11_000);
    expect(manager.getSnapshot().all.find((s) => s.id === WORK_RECORD.id)?.reachability).toBe("unreachable");
    expect(manager.getSnapshot().visible.map((s) => s.id)).toEqual([SERVING_SPACE_ID]);

    // On periodic check or online event, company hub becomes reachable -> appears with red dot (SCENARIOS.default has waiting items).
    workTransport.onReconnect = () => workTransport.setConnected(true);
    manager.checkReachability();
    expect(workTransport.reconnectCalls).toBeGreaterThan(0);

    const snap = manager.getSnapshot();
    expect(snap.visible.map((s) => s.id)).toEqual([SERVING_SPACE_ID, WORK_RECORD.id]);
    const work = snap.visible.find((s) => s.id === WORK_RECORD.id);
    expect(work?.reachability).toBe("reachable");
    expect(work?.hasWaiting).toBe(true);
    manager.stop();
  });

  it("keeps active extra space cache when it drops and falls back to serving hub if still down on next reachability check", async () => {
    const storage = memoryStorage();
    const serving = new ControllableTransport(true, SCENARIOS.calm);
    const workTransport = new ControllableTransport(true, SCENARIOS.default);

    const manager = new SpaceManager({
      servingName: "个人",
      servingTransport: serving,
      storage,
      initialExtra: [WORK_RECORD],
      createTransport: () => ({ transport: workTransport, stop: () => workTransport.stop() }),
    });
    manager.start();

    manager.selectSpace(WORK_RECORD.id);
    expect(manager.getSnapshot().activeId).toBe(WORK_RECORD.id);
    expect(manager.getSnapshot().activeTransport).toBe(workTransport);

    // Active extra space drops: keep showing its cache until the next reachability check.
    workTransport.setConnected(false);
    expect(manager.getSnapshot().activeId).toBe(WORK_RECORD.id);
    expect(manager.getSnapshot().activeTransport).toBe(workTransport);
    expect(manager.getSnapshot().visible.some((s) => s.id === WORK_RECORD.id)).toBe(true);

    // Next periodic reachability check fires and it is still down -> falls back to serving hub and hides work from switcher.
    await vi.advanceTimersByTimeAsync(REACHABILITY_CHECK_MS + 11_000);
    expect(manager.getSnapshot().activeId).toBe(SERVING_SPACE_ID);
    expect(manager.getSnapshot().activeTransport).toBe(serving);
    expect(manager.getSnapshot().visible.map((s) => s.id)).toEqual([SERVING_SPACE_ID]);
    expect(manager.getSnapshot().all.find((s) => s.id === WORK_RECORD.id)?.reachability).toBe("unreachable");
    manager.stop();
  });

  it("isolates drafts, scroll positions and places per space and clears only local data on remove", () => {
    const storage = memoryStorage();
    const serving = new ControllableTransport(true, SCENARIOS.calm);
    const workTransport = new ControllableTransport(true, SCENARIOS.default);
    const manager = new SpaceManager({
      servingName: "个人",
      servingTransport: serving,
      storage,
      createTransport: () => ({ transport: workTransport, stop: () => workTransport.stop() }),
    });
    manager.start();

    manager.addSpace(WORK_RECORD);
    manager.setDraft(SERVING_SPACE_ID, "shared-session", "personal draft");
    manager.setDraft(WORK_RECORD.id, "shared-session", "company draft");
    manager.setScroll(SERVING_SPACE_ID, "shared-session", 120);
    manager.setScroll(WORK_RECORD.id, "shared-session", 480);

    expect(manager.getDraft(SERVING_SPACE_ID, "shared-session")).toBe("personal draft");
    expect(manager.getDraft(WORK_RECORD.id, "shared-session")).toBe("company draft");
    expect(manager.getScroll(SERVING_SPACE_ID, "shared-session")).toBe(120);
    expect(manager.getScroll(WORK_RECORD.id, "shared-session")).toBe(480);

    manager.selectSpace(WORK_RECORD.id);
    manager.removeSpace(WORK_RECORD.id);

    expect(workTransport.stopped).toBe(true);
    expect(manager.getSnapshot().activeId).toBe(SERVING_SPACE_ID);
    expect(manager.getSnapshot().all).toHaveLength(1);
    expect(manager.getDraft(WORK_RECORD.id, "shared-session")).toBe("");
    expect(manager.getDraft(SERVING_SPACE_ID, "shared-session")).toBe("personal draft");
    expect(serving.stopped).toBe(false);
    manager.stop();
  });

  it("handles auth rejection on an extra space without affecting the serving hub", () => {
    const storage = memoryStorage();
    const serving = new ControllableTransport(true, SCENARIOS.calm);
    let work!: ControllableTransport;
    const manager = new SpaceManager({
      servingName: "个人",
      servingTransport: serving,
      storage,
      initialExtra: [WORK_RECORD],
      createTransport: (_record, opts) => {
        work = new ControllableTransport(true, SCENARIOS.default);
        work.onRejected = opts.onRejected;
        return { transport: work as Transport, stop: () => work.stop() };
      },
    });
    manager.start();
    manager.selectSpace(WORK_RECORD.id);
    work.reject(4410);

    const snap = manager.getSnapshot();
    expect(snap.activeId).toBe(SERVING_SPACE_ID);
    expect(snap.visible.map((s) => s.id)).toEqual([SERVING_SPACE_ID]);
    const entry = snap.all.find((s) => s.id === WORK_RECORD.id);
    expect(entry?.reachability).toBe("unreachable");
    expect(entry?.authError).toBeTruthy();
    expect(serving.stopped).toBe(false);
    manager.stop();
  });
});
