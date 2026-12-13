import { readFileSync } from "node:fs";
import { fromJson, type JsonValue } from "@bufbuild/protobuf";
import { expect, test } from "vitest";

import { applyFleet, EMPTY_FLEET } from "@/net/fleet";
import { toSnapshot } from "@/net/mapping";
import { FleetUpdateSchema } from "@/protocol/bonfire/v1/client_pb";
import { buildTaskModel, isSessionBusy, isSessionFinished, leaderWaitingForWorkers } from "./tasks";

interface Vector {
  name: string;
  now: number;
  finishingTaskIds?: string[];
  finishingSessionIds?: string[];
  fleet: JsonValue;
  expected: unknown;
}

const vectors: Vector[] = JSON.parse(
  readFileSync(new URL("../../../../testdata/task-model/vectors.json", import.meta.url), "utf8"),
);

function makeSnapshot(fleet: JsonValue, now: number) {
  return toSnapshot({
    fleet: applyFleet(EMPTY_FLEET, fromJson(FleetUpdateSchema, fleet)),
    sessions: new Map(),
    open: new Set(),
    placed: new Map(),
    hubName: "Firelink",
    connected: true,
    role: "owner",
    now,
    caps: {
      ledger: true,
      teams: true,
      runtime: true,
      userLeaders: true,
      userWorkers: true,
      taskGroups: true,
      trouble: true,
    },
  });
}

test.each(vectors)("$name", (vector) => {
  const snapshot = makeSnapshot(vector.fleet, vector.now);
  const model = buildTaskModel(snapshot, {
    finishingTaskIds: vector.finishingTaskIds ? new Set(vector.finishingTaskIds) : undefined,
    finishingSessionIds: vector.finishingSessionIds ? new Set(vector.finishingSessionIds) : undefined,
  });
  expect(model).toEqual(vector.expected);
});

test("a doneAt-only Leader stops contributing asks and activity to a multi-Leader task", () => {
  const snapshot = makeSnapshot({
    full: true,
    tasks: [{ id: "pair", leaderSessionIds: ["m1/native/first", "m1/native/second"] }],
    sessions: ["first", "second"].map((sessionId) => ({
      ref: { machineId: "m1", envId: "native", sessionId },
      role: "SESSION_ROLE_LEADER",
      taskId: "pair",
      attention: "ATTENTION_WAITING_ON_YOU",
    })),
  }, 10000);
  const first = snapshot.sessions.find((s) => s.id === "m1/native/first")!;
  const second = snapshot.sessions.find((s) => s.id === "m1/native/second")!;
  const closed = { ...first, doneAt: 9000, working: true, waitingForWorkers: true };
  expect(isSessionFinished(closed)).toBe(true);
  expect(isSessionBusy(closed)).toBe(false);
  expect(leaderWaitingForWorkers(snapshot, closed)).toBe(false);

  const model = buildTaskModel({ ...snapshot, sessions: [closed, second] });
  expect(model.tasks[0]?.leaderIds).toEqual([second.id]);
  expect(model.tasks[0]?.allLeaderIds).toEqual([closed.id, second.id]);
  expect(model.needs.map((need) => need.sessionId)).toEqual([second.id]);
});

test("a post-completion worktree decision stays actionable without reopening the task", () => {
  const ref = { machineId: "m1", envId: "native", sessionId: "closed" };
  const snapshot = makeSnapshot({
    full: true,
    sessions: [{
      ref,
      role: "SESSION_ROLE_LEADER",
      attention: "ATTENTION_QUIET",
      doneAtMs: 9000,
      worktree: { state: "WORKTREE_STATE_ASK", branch: "wt/cleanup" },
    }],
    interactions: [{
      id: "old-plan",
      session: ref,
      state: "INTERACTION_STATE_PENDING",
      plan: { planMarkdown: "1. Check migration" },
    }],
  }, 10000);
  const model = buildTaskModel(snapshot);
  expect(model.tasks).toHaveLength(0);
  expect(model.doneTasks.map((task) => task.id)).toEqual(["session:m1/native/closed"]);
  expect(model.needs.map((need) => need.key)).toEqual(["m1/native/closed:worktree"]);
});

test("an actionable error precedes older questions and equal timestamps break ties by key", () => {
  const snapshot = makeSnapshot({
    full: true,
    sessions: ["b", "a", "failed"].map((sessionId) => ({
      ref: { machineId: "m1", envId: "native", sessionId },
      attention: "ATTENTION_WAITING_ON_YOU",
      updatedAtMs: sessionId === "failed" ? 9000 : 1000,
    })),
  }, 10000);
  snapshot.details["m1/native/failed"] = {
    queued: [],
    background: [],
    turns: [{
      id: "turn", state: "done", cause: "you", prompt: "", startedAt: 8000,
      blocks: [{ kind: "notice", id: "failure", tone: "error", text: "Test failed" }],
    }],
  };
  expect(buildTaskModel(snapshot).needs.map((need) => need.sessionId)).toEqual([
    "m1/native/failed", "m1/native/a", "m1/native/b",
  ]);
});
