// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { WORKTREE_ASK_SCENARIO, WORKTREE_ASK_SESSION_ID } from "@/dev/fixtures/start";
import { TransportProvider } from "@/model/hub";
import { sessionActions } from "@/model/sessionActions";
import type { Transport, WorktreeResultView } from "@/model/transport";
import type { HubSnapshot } from "@/model/types";
import { WORKTREE_ASK_QUESTION, worktreeDeletedNotice, worktreeLossDescription } from "@/model/worktree";
import { needYouItems } from "@/screens/main/layoutH/useAsks";
import { asks, askTarget } from "@/screens/main/layoutI/model";

import { WorktreeAskCard } from "./WorktreeCard";

function mockTransport(snapshot: HubSnapshot, resolveWorktree: NonNullable<Transport["resolveWorktree"]>): Transport {
  return {
    getSnapshot: () => snapshot,
    subscribe: () => () => undefined,
    resolveWorktree,
  } as unknown as Transport;
}

function buttonByText(root: ParentNode, label: string): HTMLButtonElement {
  const buttons = [...root.querySelectorAll("button")];
  const hit = buttons.find((b) => b.textContent?.trim() === label);
  if (!hit) throw new Error(`Button "${label}" not found`);
  return hit;
}

describe("WorktreeAskCard and post-session worktree model", () => {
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
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it("renders ASK card with branch, short path, and light 留着 / 删掉 buttons", () => {
    const snap = WORKTREE_ASK_SCENARIO.snapshot();
    const session = snap.sessions.find((s) => s.id === WORKTREE_ASK_SESSION_ID)!;
    const resolveWorktree = vi.fn(async (): Promise<WorktreeResultView> => ({
      done: true,
      uncommittedFiles: 0,
      unmergedCommits: 0,
      branchKept: false,
    }));

    act(() => {
      root.render(
        <TransportProvider transport={mockTransport(snap, resolveWorktree)}>
          <WorktreeAskCard session={session} />
        </TransportProvider>,
      );
    });

    expect(host.textContent).toContain("worktree 留着还是删掉？");
    expect(host.textContent).toContain("fix-checkout-coupon");
    expect(host.textContent).toContain(".bonfire/worktrees/fix-checkout-coupon");
    expect(buttonByText(host, "留着")).toBeTruthy();
    expect(buttonByText(host, "删掉")).toBeTruthy();
  });

  it("opens exact-loss confirm dialog on DELETE done=false and only sends force=true after clicking 仍然删掉", async () => {
    const snap = WORKTREE_ASK_SCENARIO.snapshot();
    const session = snap.sessions.find((s) => s.id === WORKTREE_ASK_SESSION_ID)!;
    const resolveWorktree = vi
      .fn<NonNullable<Transport["resolveWorktree"]>>()
      .mockResolvedValueOnce({ done: false, uncommittedFiles: 3, unmergedCommits: 2, branchKept: false })
      .mockResolvedValueOnce({ done: true, uncommittedFiles: 0, unmergedCommits: 0, branchKept: true });

    act(() => {
      root.render(
        <TransportProvider transport={mockTransport(snap, resolveWorktree)}>
          <WorktreeAskCard session={session} />
        </TransportProvider>,
      );
    });

    await act(async () => {
      buttonByText(host, "删掉").click();
      await Promise.resolve();
    });

    expect(document.body.textContent).toContain("有 3 个文件没提交、2 个提交没合进 main，删掉就没了");
    // Must never send force=true before explicit confirmation.
    expect(resolveWorktree).toHaveBeenCalledTimes(1);
    expect(resolveWorktree).toHaveBeenLastCalledWith(WORKTREE_ASK_SESSION_ID, "delete", false);

    await act(async () => {
      buttonByText(document.body, "仍然删掉").click();
      await Promise.resolve();
    });

    expect(resolveWorktree).toHaveBeenCalledTimes(2);
    expect(resolveWorktree).toHaveBeenLastCalledWith(WORKTREE_ASK_SESSION_ID, "delete", true);
  });

  it("formats exact loss descriptions and quiet branch_kept notice", () => {
    expect(worktreeLossDescription({ uncommittedFiles: 3, unmergedCommits: 2 }, "main")).toBe(
      "有 3 个文件没提交、2 个提交没合进 main，删掉就没了",
    );
    expect(worktreeLossDescription({ uncommittedFiles: 1, unmergedCommits: 0 }, "main")).toBe(
      "有 1 个文件没提交，删掉就没了",
    );
    expect(worktreeLossDescription({ uncommittedFiles: 0, unmergedCommits: 4 }, "release/2.4")).toBe(
      "有 4 个提交没合进 release/2.4，删掉就没了",
    );
    expect(worktreeDeletedNotice({ branchKept: true })).toBe("已删掉 worktree，分支留着");
    expect(worktreeDeletedNotice({ branchKept: false })).toBe("已删掉 worktree");
  });

  it("surfaces ASK ended sessions in 需要你 with 「worktree 留着还是删？」 and gates ⋯ menu deleteWorktree to KEPT only", () => {
    const snap = WORKTREE_ASK_SCENARIO.snapshot();
    const session = snap.sessions.find((s) => s.id === WORKTREE_ASK_SESSION_ID)!;

    expect(asks(snap, session)).toBe(true);
    expect(askTarget(snap, session)?.session.id).toBe(session.id);
    const items = needYouItems(snap);
    const hit = items.find((item) => item.session.id === session.id);
    expect(hit?.question).toBe(WORKTREE_ASK_QUESTION);
    expect(sessionActions(snap.hub, session).deleteWorktree).toBe(false);

    const keptSession = { ...session, worktree: { ...session.worktree!, state: "kept" as const } };
    expect(sessionActions(snap.hub, keptSession).deleteWorktree).toBe(true);
    expect(asks(snap, keptSession)).toBe(false);

    const removedSession = { ...session, worktree: { ...session.worktree!, state: "removed" as const } };
    expect(sessionActions(snap.hub, removedSession).deleteWorktree).toBe(false);
    expect(asks(snap, removedSession)).toBe(false);
  });
});
