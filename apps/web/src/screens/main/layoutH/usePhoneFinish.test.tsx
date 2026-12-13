// @vitest-environment jsdom
import { act, renderHook } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { buildTaskModel } from "@/model/tasks";
import type { FinishInput } from "@/model/transport";
import type { HubSnapshot } from "@/model/types";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { ToastProvider } from "@/ui/Toast";

import { FINISH_UNDO_MS, unfinishedMembersOf, usePhoneFinish } from "./usePhoneFinish";

function wrapper({ children }: { children: ReactNode }) {
  return (
    <LiveRegionProvider>
      <ToastProvider>{children}</ToastProvider>
    </LiveRegionProvider>
  );
}

function makeTaskHub(opts?: { busy?: boolean }): HubSnapshot {
  const base = SCENARIOS.default.snapshot();
  base.hub.caps = { ...base.hub.caps, taskGroups: true, userLeaders: true, userWorkers: true };
  base.tasks = [
    {
      id: "t-1",
      projectId: "acme-api",
      dir: "/home/me/acme-api",
      rev: 1,
      goal: "修登录超时",
      state: "working",
      leaderSessionId: "claude:l-login",
      leaderSessionIds: ["claude:l-login"],
      acceptance: { criteria: [], tools: [], evidence: [] },
      createdAt: base.now - 10_000,
      updatedAt: base.now - 1000,
    },
  ];
  base.sessions = base.sessions.map((s) => {
    if (s.id === "claude:l-login") {
      return {
        ...s,
        taskId: "t-1",
        attention: opts?.busy ? "working" : "quiet",
        working: Boolean(opts?.busy),
        ended: false,
      };
    }
    if (s.parentId === "claude:l-login") {
      return {
        ...s,
        taskId: "t-1",
        attention: opts?.busy ? "working" : "archived",
        working: Boolean(opts?.busy),
        ended: !opts?.busy,
        finishedAt: opts?.busy ? undefined : base.now - 2000,
      };
    }
    return s;
  });
  // Clear pending cards on idle variant so preflight sees zero unfinished members.
  if (!opts?.busy) {
    base.details = {};
  }
  return base;
}

describe("usePhoneFinish", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("holds Finish for 5 s and cancels before sending anything on Undo", () => {
    const hub = makeTaskHub({ busy: false });
    const transport = new FakeTransport(SCENARIOS.default);
    const finishSpy = vi.fn(async (_input: FinishInput): Promise<string[]> => []);
    transport.finish = finishSpy;
    const restored = vi.fn();
    const taskModel = buildTaskModel(hub);

    const { result } = renderHook(
      () =>
        usePhoneFinish(hub, transport, {
          findTask: (id) => taskModel.tasks.find((t) => t.id === id),
          onOptimisticHide: () => restored,
        }),
      { wrapper },
    );

    act(() => {
      result.current.requestFinish({ kind: "task", taskId: "t-1", title: "修登录超时" });
    });

    expect(result.current.confirmState).toBeNull();
    expect(result.current.finishingTaskIds.has("t-1")).toBe(true);
    expect(result.current.activeUndo?.title).toBe("修登录超时");
    expect(finishSpy).not.toHaveBeenCalled();

    // Undo inside 5 s window cancels without sending Finish RPC.
    act(() => {
      vi.advanceTimersByTime(FINISH_UNDO_MS - 500);
      result.current.activeUndo?.undo();
    });
    expect(result.current.finishingTaskIds.has("t-1")).toBe(false);
    expect(result.current.activeUndo).toBeNull();
    expect(restored).toHaveBeenCalledTimes(1);

    act(() => {
      vi.advanceTimersByTime(FINISH_UNDO_MS * 2);
    });
    expect(finishSpy).not.toHaveBeenCalled();
  });

  it("prompts confirm when members are unfinished, then holds confirm=true for 5 s before sending", () => {
    const hub = makeTaskHub({ busy: true });
    const transport = new FakeTransport(SCENARIOS.default);
    const finishSpy = vi.fn(async (_input: FinishInput): Promise<string[]> => []);
    transport.finish = finishSpy;
    const taskModel = buildTaskModel(hub);
    const task = taskModel.tasks.find((t) => t.id === "t-1");
    expect(unfinishedMembersOf(hub, { kind: "task", taskId: "t-1", title: "修登录超时" }, task).length).toBeGreaterThan(0);

    const { result } = renderHook(
      () =>
        usePhoneFinish(hub, transport, {
          findTask: (id) => taskModel.tasks.find((t) => t.id === id),
        }),
      { wrapper },
    );

    act(() => {
      result.current.requestFinish({ kind: "task", taskId: "t-1", title: "修登录超时" });
    });
    expect(result.current.confirmState?.members.length).toBeGreaterThan(0);
    expect(finishSpy).not.toHaveBeenCalled();

    act(() => {
      result.current.confirmFinish();
    });
    expect(result.current.confirmState).toBeNull();
    expect(result.current.activeUndo?.title).toBe("修登录超时");
    expect(finishSpy).not.toHaveBeenCalled();

    act(() => {
      vi.advanceTimersByTime(FINISH_UNDO_MS);
    });
    expect(finishSpy).toHaveBeenCalledTimes(1);
    expect(finishSpy.mock.calls[0]?.[0]).toMatchObject({ taskId: "t-1", confirm: true });
  });

  it("flushes immediately when document hides or page unloads during the 5 s window", () => {
    const hub = makeTaskHub({ busy: false });
    const transport = new FakeTransport(SCENARIOS.default);
    const finishSpy = vi.fn(async (_input: FinishInput): Promise<string[]> => []);
    transport.finish = finishSpy;
    const taskModel = buildTaskModel(hub);

    const { result } = renderHook(
      () =>
        usePhoneFinish(hub, transport, {
          findTask: (id) => taskModel.tasks.find((t) => t.id === id),
        }),
      { wrapper },
    );

    act(() => {
      result.current.requestFinish({ kind: "task", taskId: "t-1", title: "修登录超时" });
    });
    expect(finishSpy).not.toHaveBeenCalled();

    Object.defineProperty(document, "visibilityState", { value: "hidden", configurable: true });
    act(() => {
      document.dispatchEvent(new Event("visibilitychange"));
    });
    expect(finishSpy).toHaveBeenCalledTimes(1);
    expect(finishSpy.mock.calls[0]?.[0]).toMatchObject({ taskId: "t-1", confirm: false });
    Object.defineProperty(document, "visibilityState", { value: "visible", configurable: true });
  });
});
