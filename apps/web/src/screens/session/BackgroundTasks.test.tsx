// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { Demo } from "@/dev/gallery/Demo";
import { TransportProvider } from "@/model/hub";
import type { BackgroundTaskView, HubSnapshot, SessionView } from "@/model/types";
import { LiveRegionProvider } from "@/ui/LiveRegion";

import { ConversationScreen } from "../main/layoutH/ConversationScreen";
import type { AskControls } from "../main/layoutH/rows";
import { IInspector } from "../main/layoutI/Inspector";
import { treeReposOf } from "../main/layoutI/model";
import { BackgroundTaskHistory } from "./BackgroundHistory";
import { BackgroundTasks } from "./SessionParts";

const noop = () => {};
const EMPTY_ASKS: AskControls = {
  askOf: () => undefined,
  held: () => false,
  answered: () => false,
  expanded: null,
  toggle: noop,
  collapse: noop,
};

function makeTask(id: string, overrides: Partial<BackgroundTaskView> = {}): BackgroundTaskView {
  return {
    id,
    kind: "shell",
    description: `task ${id}`,
    state: "running",
    startedAt: 1_000,
    ...overrides,
  };
}

function makeSnapshot(customize: (snap: HubSnapshot) => void): HubSnapshot {
  const snap = structuredClone(SCENARIOS.default.snapshot());
  customize(snap);
  return snap;
}

describe("BackgroundTasks timeline bar & inspector history", () => {
  let host: HTMLElement;
  let root: Root;
  let transport: FakeTransport;
  let session: SessionView;
  let savedGetAnimations: typeof Element.prototype.getAnimations;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    savedGetAnimations = Element.prototype.getAnimations;
    Element.prototype.getAnimations = () => [];
    vi.stubGlobal(
      "ResizeObserver",
      class {
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    );
    vi.useFakeTimers();
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
    transport = new FakeTransport(SCENARIOS.default);
    const base = transport.getSnapshot().sessions.find((s) => s.id === "claude:l-login")!;
    session = { ...base, ended: undefined, caps: { ...base.caps, backgroundTasks: true, stopSingleTask: true } };
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    Element.prototype.getAnimations = savedGetAnimations;
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  const renderBar = (tasks: BackgroundTaskView[], currentSession: SessionView = session) =>
    act(() => {
      root.render(
        <TransportProvider transport={transport}>
          <BackgroundTasks session={currentSession} tasks={tasks} onError={() => {}} />
        </TransportProvider>,
      );
    });

  it("hides completely when there are 0 running tasks or when the session has ended", () => {
    renderBar([
      makeTask("done-1", { description: "old build", state: "completed", startedAt: 1_000, endedAt: 5_000 }),
      makeTask("err-1", { description: "old test", state: "failed", startedAt: 2_000, endedAt: 4_000 }),
    ]);
    expect(host.textContent).toBe("");

    renderBar([makeTask("stale-1", { description: "orphaned job", state: "running" })], { ...session, ended: true });
    expect(host.textContent).toBe("");
  });

  it("shows only running tasks and hides already-finished history tasks", () => {
    renderBar([
      makeTask("run-1", { description: "k6 stress test", state: "running" }),
      makeTask("done-1", { description: "old completed task", state: "completed", endedAt: 9_000 }),
    ]);
    expect(host.textContent).toContain("后台任务 · 1 个工作中");
    expect(host.textContent).not.toContain("个结束");
    expect(host.textContent).toContain("k6 stress test");
    expect(host.textContent).not.toContain("old completed task");
  });

  it("lingers a just-finished task for 5s with 「后台任务 · 刚结束」, then disappears", async () => {
    renderBar([makeTask("t1", { description: "npm test", state: "running" })]);
    expect(host.textContent).toContain("后台任务 · 1 个工作中");

    renderBar([makeTask("t1", { description: "npm test", state: "completed", endedAt: 4_000 })]);
    expect(host.textContent).toContain("后台任务 · 刚结束");
    expect(host.textContent).toContain("npm test");

    await act(async () => {
      await vi.advanceTimersByTimeAsync(4_900);
    });
    expect(host.textContent).toContain("后台任务 · 刚结束");

    await act(async () => {
      await vi.advanceTimersByTimeAsync(400);
    });
    expect(host.textContent).toBe("");
  });

  it("shows mixed summary 「N 个工作中，M 个刚结束」 while lingering alongside a running task", async () => {
    renderBar([
      makeTask("r1", { description: "worker watch", state: "running" }),
      makeTask("r2", { description: "typecheck", state: "running" }),
    ]);
    renderBar([
      makeTask("r1", { description: "worker watch", state: "running" }),
      makeTask("r2", { description: "typecheck", state: "completed", endedAt: 5_000 }),
    ]);
    expect(host.textContent).toContain("后台任务 · 1 个工作中，1 个刚结束");
    expect(host.textContent).toContain("typecheck");

    await act(async () => {
      await vi.advanceTimersByTimeAsync(5_100);
    });
    expect(host.textContent).toContain("后台任务 · 1 个工作中");
    expect(host.textContent).not.toContain("typecheck");
  });

  it("holds lingering rows while pointer or focus is inside, releases on leave, and enforces the 30s hard cap", async () => {
    renderBar([makeTask("h1", { description: "hold target", state: "running" })]);
    const bar = host.firstElementChild as HTMLElement;
    expect(bar).toBeTruthy();

    await act(async () => {
      bar.dispatchEvent(new MouseEvent("pointerenter", { bubbles: true }));
      bar.dispatchEvent(new MouseEvent("mouseenter", { bubbles: true }));
    });

    renderBar([makeTask("h1", { description: "hold target", state: "completed", endedAt: 3_000 })]);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10_000);
    });
    expect(host.textContent).toContain("hold target");
    expect(host.textContent).toContain("后台任务 · 刚结束");

    await act(async () => {
      bar.dispatchEvent(new MouseEvent("pointerleave", { bubbles: true }));
      bar.dispatchEvent(new MouseEvent("mouseleave", { bubbles: true }));
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(300);
    });
    expect(host.textContent).toBe("");

    // Hard cap: focus stays inside -> forced release at 30s.
    renderBar([makeTask("h2", { description: "capped target", state: "running" })]);
    const bar2 = host.firstElementChild as HTMLElement;
    await act(async () => {
      bar2.dispatchEvent(new FocusEvent("focusin", { bubbles: true }));
    });
    renderBar([makeTask("h2", { description: "capped target", state: "completed", endedAt: 4_000 })]);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(29_000);
    });
    expect(host.textContent).toContain("capped target");
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1_500);
    });
    expect(host.textContent).toBe("");
  });

  it("renders docked collapsed-by-default 「后台任务 · N」 in Layout I Inspector across Keeper, solo, and Leader panels", async () => {
    const tasks: BackgroundTaskView[] = [
      makeTask("live-1", { kind: "monitor", description: "tail error logs", state: "running", startedAt: 100_000 }),
      ...Array.from({ length: 22 }, (_, i) => {
        const tag = String(i).padStart(2, "0");
        return makeTask(`fin-${tag}`, {
          kind: i % 2 === 0 ? "shell" : "workflow",
          description: `finished job-${tag}`,
          summary: i === 21 ? "Exit code 0 (all tests green)" : undefined,
          state: i === 20 ? "failed" : "completed",
          startedAt: 1_000,
          endedAt: 20_000 + i * 1_000,
        });
      }),
    ];

    const customSnap = makeSnapshot((snap) => {
      for (const id of ["claude:k-acme", "claude:l-login", "grok:s-research"]) {
        const s = snap.sessions.find((item) => item.id === id);
        if (s) s.caps = { ...s.caps, backgroundTasks: true, stopSingleTask: true };
        snap.details[id] = { ...(snap.details[id] ?? { turns: [], queued: [], background: [] }), background: tasks };
      }
      const solo = snap.sessions.find((item) => item.id === "grok:s-research");
      if (solo) {
        solo.editedFiles = 0;
        if (snap.details["grok:s-research"]) {
          snap.details["grok:s-research"] = {
            ...snap.details["grok:s-research"],
            turns: [],
          };
        }
      }
    });
    const customTransport = new FakeTransport({ title: "bg-test", snapshot: () => customSnap });
    const repo = treeReposOf(customSnap).find((r) => r.project === "acme-api")!;
    const smith = customSnap.sessions.find((s) => s.id === "claude:k-acme")!;
    const solo = customSnap.sessions.find((s) => s.id === "grok:s-research")!;
    const leader = customSnap.sessions.find((s) => s.id === "claude:l-login")!;

    for (const [label, node] of [
      ["smith", <IInspector key="smith" project={repo} session={smith} onOpen={() => {}} onClose={() => {}} />],
      ["solo", <IInspector key="solo" session={solo} onOpen={() => {}} onClose={() => {}} />],
      ["leader", <IInspector key="leader" session={leader} onOpen={() => {}} onClose={() => {}} />],
    ] as const) {
      await act(async () => {
        root.render(<TransportProvider transport={customTransport}>{node}</TransportProvider>);
        await vi.advanceTimersByTimeAsync(20);
      });
      const toggle = Array.from(host.querySelectorAll("button")).find((b) => b.textContent?.includes("后台任务 · 23"));
      expect(toggle, `${label} missing docked toggle`).toBeTruthy();
      expect(toggle?.getAttribute("aria-expanded")).toBe("false");

      await act(async () => {
        toggle?.click();
        await vi.advanceTimersByTimeAsync(20);
      });
      expect(toggle?.getAttribute("aria-expanded")).toBe("true");
      expect(host.textContent).toContain("tail error logs");
      expect(host.textContent).toContain("finished job-21");
      expect(host.textContent).toContain("finished job-02");
      expect(host.textContent).not.toContain("finished job-00");
      expect(host.textContent).not.toContain("finished job-01");
      expect(host.textContent).toContain("Exit code 0 (all tests green)");
      expect(host.textContent).toContain("还有 2 个更早的没列出");
    }
  });

  it("enables inspect Sheet and appends 「后台任务」 on Layout H ConversationScreen (even for solo with only background tasks)", async () => {
    const customSnap = makeSnapshot((snap) => {
      const solo = snap.sessions.find((s) => s.id === "grok:s-research")!;
      solo.caps = { ...solo.caps, backgroundTasks: true };
      solo.editedFiles = 0;
      snap.details["grok:s-research"] = {
        turns: [],
        queued: [],
        background: [makeTask("solo-bg", { description: "solo bg job", state: "completed", startedAt: 1_000, endedAt: 121_000 })],
      };
    });
    await act(async () => {
      root.render(
        <Demo scenario={{ title: "solo-bg", snapshot: () => customSnap }}>
          <LiveRegionProvider>
            <ConversationScreen
              sessionId="grok:s-research"
              backLabel="其他会话"
              asks={EMPTY_ASKS}
              onBack={() => {}}
              onOpenSession={() => {}}
              onOpenWorker={() => {}}
              onOpenProject={() => {}}
            />
          </LiveRegionProvider>
        </Demo>,
      );
      await vi.advanceTimersByTimeAsync(20);
    });
    const moreBtn = host.querySelector('button[aria-label*="更多操作"]') as HTMLButtonElement | null;
    expect(moreBtn).toBeTruthy();
    await act(async () => {
      moreBtn?.click();
      await vi.advanceTimersByTimeAsync(20);
    });
    const inspectItem = Array.from(document.body.querySelectorAll<HTMLElement>('[role="menuitem"]')).find(
      (el) => el.textContent?.trim() === "检视",
    );
    expect(inspectItem).toBeTruthy();
    await act(async () => {
      inspectItem?.click();
      await vi.advanceTimersByTimeAsync(20);
    });
    const dialog = document.body.querySelector('[role="dialog"]');
    expect(dialog?.textContent).toContain("检视");
    expect(dialog?.textContent).toContain("后台任务");
    expect(dialog?.textContent).toContain("solo bg job");
    expect(dialog?.textContent).toContain("完成 · 2 分钟");
  });

  it("renders BackgroundTaskHistory null when empty or lacking capability, and shows duration, danger error state, and Leader Sheet placement below tabs", async () => {
    await act(async () => {
      root.render(
        <TransportProvider transport={transport}>
          <BackgroundTaskHistory session={session} tasks={[]} />
        </TransportProvider>,
      );
      await vi.advanceTimersByTimeAsync(20);
    });
    expect(host.textContent).toBe("");

    await act(async () => {
      root.render(
        <TransportProvider transport={transport}>
          <BackgroundTaskHistory session={{ ...session, caps: { ...session.caps, backgroundTasks: false } }} tasks={[makeTask("a")]} />
        </TransportProvider>,
      );
      await vi.advanceTimersByTimeAsync(20);
    });
    expect(host.textContent).toBe("");

    await act(async () => {
      root.render(
        <TransportProvider transport={transport}>
          <BackgroundTaskHistory
            session={session}
            tasks={[
              makeTask("f1", {
                kind: "shell",
                description: "fail job",
                summary: "non-zero exit 1",
                state: "failed",
                startedAt: 10_000,
                endedAt: 130_000,
              }),
            ]}
          />
        </TransportProvider>,
      );
      await vi.advanceTimersByTimeAsync(20);
    });
    expect(host.textContent).toContain("出错 · 2 分钟");
    expect(host.textContent).toContain("non-zero exit 1");
    expect(host.querySelector(".text-danger")?.textContent).toContain("出错 · 2 分钟");

    // Leader ConversationScreen Sheet puts 后台任务 below tabs, not inside tablist.
    await act(async () => {
      root.render(
        <Demo scenario={SCENARIOS.default}>
          <LiveRegionProvider>
            <ConversationScreen
              sessionId="claude:l-login"
              backLabel="acme-api"
              asks={EMPTY_ASKS}
              onBack={() => {}}
              onOpenSession={() => {}}
              onOpenWorker={() => {}}
              onOpenProject={() => {}}
            />
          </LiveRegionProvider>
        </Demo>,
      );
      await vi.advanceTimersByTimeAsync(20);
    });
    const leaderMoreBtn = host.querySelector('button[aria-label*="更多操作"]') as HTMLButtonElement | null;
    expect(leaderMoreBtn).toBeTruthy();
    await act(async () => {
      leaderMoreBtn?.click();
      await vi.advanceTimersByTimeAsync(20);
    });
    const leaderInspectItem = Array.from(document.body.querySelectorAll<HTMLElement>('[role="menuitem"]')).find(
      (el) => el.textContent?.trim() === "检视",
    );
    expect(leaderInspectItem).toBeTruthy();
    await act(async () => {
      leaderInspectItem?.click();
      await vi.advanceTimersByTimeAsync(20);
    });
    const leaderDialog = document.body.querySelector('[role="dialog"]');
    const tablist = leaderDialog?.querySelector('[role="tablist"]');
    expect(tablist?.textContent).not.toContain("后台任务");
    expect(leaderDialog?.textContent).toContain("后台任务");
    expect(leaderDialog?.textContent).toContain("还有 2 个更早的没列出");
  });
});
