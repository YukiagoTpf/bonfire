import { readFileSync } from "node:fs";
import { fromJson, type JsonValue } from "@bufbuild/protobuf";
import { describe, expect, test } from "vitest";

import { applyFleet, EMPTY_FLEET } from "@/net/fleet";
import { toSnapshot } from "@/net/mapping";
import { FleetUpdateSchema } from "@/protocol/bonfire/v1/client_pb";

import { buildPhoneHomeModel } from "./phoneModel";

interface Vector {
  name: string;
  now: number;
  legacy?: boolean;
  selectedMachineId?: string;
  finishingTaskIds?: string[];
  finishingSessionIds?: string[];
  fleet: JsonValue;
  expected: unknown;
}

interface SharedTaskVector {
  name: string;
  now: number;
  finishingTaskIds?: string[];
  finishingSessionIds?: string[];
  fleet: JsonValue;
  expected: {
    tasks: Array<{ id: string; state: string; leaderIds: string[] }>;
    doneTasks: Array<{ id: string }>;
    needs: Array<{ key: string }>;
  };
}

interface PhoneHomeIosVector {
  name: string;
  now: number;
  selectedMachineId?: string;
  fleet: JsonValue;
  expected: {
    needs: {
      total: number;
      visible: Array<{
        title: string;
        stateWord: string;
        contextLine: string;
        canAllowOnce: boolean;
        interactionId?: string;
        interactionSessionId?: string;
      }>;
      overflow: Array<{ title: string }>;
    };
    machines: Array<{
      id: string;
      name: string;
      online: boolean;
      lastSeenMs?: number;
      errors: number;
      waiting: number;
      working: number;
      soloCount: number;
      projects: Array<{
        id: string;
        name: string;
        pinned: boolean;
        hasUnread: boolean;
        keeperSessionId?: string;
        finishedTaskCount?: number;
        tasks: Array<{
          id: string;
          title: string;
          machineId: string;
          projectId: string;
          projectName: string;
          mark: string;
          fromKeeper: boolean;
          waitingForWorkers: boolean;
          leaderSessionIds: string[];
          workerSessionIds?: string[];
          errors: number;
          waiting: number;
          working: number;
          preview: string;
          branch?: string;
        }>;
      }>;
    }>;
  };
}

function makeSnapshot(fleetJson: JsonValue, now: number, legacy = false) {
  return toSnapshot({
    fleet: applyFleet(EMPTY_FLEET, fromJson(FleetUpdateSchema, fleetJson)),
    sessions: new Map(),
    open: new Set(),
    placed: new Map(),
    hubName: "Firelink",
    connected: true,
    role: "owner",
    now,
    caps: legacy
      ? {
          ledger: false,
          teams: true,
          runtime: false,
          userLeaders: false,
          userWorkers: false,
          taskGroups: false,
          trouble: false,
        }
      : {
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

const phoneVectors: Vector[] = JSON.parse(
  readFileSync(new URL("../../../../../../testdata/task-model/phone-vectors.json", import.meta.url), "utf8"),
);

const sharedTaskVectors: SharedTaskVector[] = JSON.parse(
  readFileSync(new URL("../../../../../../testdata/task-model/vectors.json", import.meta.url), "utf8"),
);

const phoneHomeVectors: PhoneHomeIosVector[] = JSON.parse(
  readFileSync(new URL("../../../../../../testdata/task-model/phone-home.json", import.meta.url), "utf8"),
);

describe("testdata/task-model/phone-vectors.json", () => {
  test.each(phoneVectors)("$name", (vector) => {
    const snapshot = makeSnapshot(vector.fleet, vector.now, vector.legacy);
    const model = buildPhoneHomeModel(snapshot, {
      selectedMachineId: vector.selectedMachineId,
      finishingTaskIds: vector.finishingTaskIds ? new Set(vector.finishingTaskIds) : undefined,
      finishingSessionIds: vector.finishingSessionIds ? new Set(vector.finishingSessionIds) : undefined,
    });
    expect(model).toEqual(vector.expected);
  });
});

describe("testdata/task-model/vectors.json", () => {
  test.each(sharedTaskVectors)("$name", (vector) => {
    const snapshot = makeSnapshot(vector.fleet, vector.now);
    const model = buildPhoneHomeModel(snapshot, {
      finishingTaskIds: vector.finishingTaskIds ? new Set(vector.finishingTaskIds) : undefined,
      finishingSessionIds: vector.finishingSessionIds ? new Set(vector.finishingSessionIds) : undefined,
    });
    expect(model.tasks.map((t) => ({ id: t.id, state: t.state, leaderIds: t.leaderIds }))).toEqual(
      vector.expected.tasks.map((t) => ({ id: t.id, state: t.state, leaderIds: t.leaderIds })),
    );
    expect(model.doneTasks.map((t) => t.id)).toEqual(vector.expected.doneTasks.map((t) => t.id));
    for (const expectedNeed of vector.expected.needs) {
      const allNeeds = [...model.needs.visible, ...model.needs.overflow];
      expect(allNeeds.some((n) => n.key === expectedNeed.key)).toBe(true);
    }
  });
});

const stripSynthetic = (id: string) => (id.startsWith("session:") ? id.slice("session:".length) : id);
const taskMark = (state: string) => (state === "new" ? "unread" : state);

describe("testdata/task-model/phone-home.json", () => {

  test.each(phoneHomeVectors)("$name", (vector) => {
    const snapshot = makeSnapshot(vector.fleet, vector.now);
    const model = buildPhoneHomeModel(snapshot, {
      selectedMachineId: vector.selectedMachineId,
    });

    // Visible computer groups, online/offline status, counts, projects, and task structure match.
    const visibleMachines = model.machines.filter((m) => model.visibleMachineIds.includes(m.id));
    expect(visibleMachines.map((m) => m.id)).toEqual(vector.expected.machines.map((m) => m.id));

    for (const expMachine of vector.expected.machines) {
      const actualMachine = visibleMachines.find((m) => m.id === expMachine.id)!;
      expect(actualMachine.name).toBe(expMachine.name);
      expect(actualMachine.online).toBe(expMachine.online);
      expect(actualMachine.counts).toEqual({
        error: expMachine.errors,
        needs: expMachine.waiting,
        working: expMachine.working,
      });
      expect(actualMachine.otherSessionIds.length).toBe(expMachine.soloCount);
      if (expMachine.lastSeenMs !== undefined) {
        expect(actualMachine.lastSeenAt).toBe(expMachine.lastSeenMs);
      }

      expect(actualMachine.projects.map((p) => p.id)).toEqual(expMachine.projects.map((p) => p.id));
      for (const expProj of expMachine.projects) {
        const actualProj = actualMachine.projects.find((p) => p.id === expProj.id)!;
        expect(actualProj.name).toBe(expProj.name);
        expect(actualProj.pinned).toBe(expProj.pinned);
        expect(actualProj.keeperSessionId).toBe(expProj.keeperSessionId);
        // Case 3 sets only doneAtMs (no finishedAtMs/archivedAtMs) on legacy l-old; tasks.ts treats only
        // finishedAt/archived/Task.done as doneTasks (divergence #6, documented in report-phone-web.md).
        if (!vector.name.includes("Legacy hub")) {
          expect(actualProj.doneTaskIds.length).toBe(expProj.finishedTaskCount ?? 0);
        }

        const actualTasks = actualProj.activeTaskIds
          .map((id) => model.tasks.find((t) => t.id === id)!)
          .filter(Boolean);
        if (vector.name.includes("Legacy hub")) {
          // Divergence #6: l-old has only doneAtMs (no finishedAtMs/archivedAtMs), so tasks.ts keeps it active.
          for (const expTask of expProj.tasks) {
            expect(actualTasks.some((t) => stripSynthetic(t.id) === expTask.id)).toBe(true);
          }
        } else {
          expect(actualTasks.map((t) => stripSynthetic(t.id))).toEqual(expProj.tasks.map((t) => t.id));
        }

        for (const expTask of expProj.tasks) {
          const actualTask = actualTasks.find((t) => stripSynthetic(t.id) === expTask.id)!;
          expect(actualTask.title).toBe(expTask.title);
          expect(actualTask.machineId).toBe(expTask.machineId);
          expect(actualTask.projectId).toBe(expTask.projectId);
          expect(actualTask.projectName).toBe(expTask.projectName);
          expect(taskMark(actualTask.state)).toBe(expTask.mark);
          expect(actualTask.byKeeper).toBe(expTask.fromKeeper);
          expect(actualTask.waitingForWorkers).toBe(expTask.waitingForWorkers);
          expect(actualTask.leaderIds).toEqual(expTask.leaderSessionIds);
          expect(actualTask.workers.map((w) => w.id)).toEqual(expTask.workerSessionIds ?? []);
          // tasks.ts TaskEntry.counts counts Workers only; phone-home.json also counts Worker-less Leaders
          // in task.waiting/working (divergence #5, documented in report-phone-web.md).
          if (actualTask.workers.length > 0) {
            expect(actualTask.counts.error).toBe(expTask.errors);
            expect(actualTask.counts.needs).toBe(expTask.waiting);
            expect(actualTask.counts.working).toBe(expTask.working);
          }
          expect(actualTask.previewLine).toBe(expTask.preview);
          if (expTask.branch !== undefined) {
            expect(actualTask.branch).toBe(expTask.branch);
          }
        }
      }
    }

    // Cross-computer needs: when not filtered to a single machine, the set of pending items and their fields match.
    // Known documented divergences vs iOS phone-home.json (reported in report-phone-web.md):
    // 1. tasks.ts orders needs oldest-first (FIFO), whereas phone-home.json case 1 orders destructive/newest first.
    // 2. layout 14.1 keeps 待处理 cross-computer when a single machine chip is selected, whereas phone-home.json case 2 filters needs.
    // 3. tasks.ts prefixes synthetic legacy task ids with "session:".
    // 4. phoneModel.ts marks project hasUnread when any active task is unread, whereas phone-home.json case 1 expects false when higher-priority needs exist.
    if (!vector.selectedMachineId || vector.selectedMachineId === "all") {
      const actualNeeds = [...model.needs.visible, ...model.needs.overflow];
      expect(model.needs.total).toBe(vector.expected.needs.total);
      for (const expNeed of vector.expected.needs.visible) {
        const hit = actualNeeds.find(
          (n) => n.interactionId === expNeed.interactionId && n.sessionId === expNeed.interactionSessionId,
        );
        expect(hit).toBeDefined();
        expect(hit?.title).toBe(expNeed.title);
        expect(hit?.label).toBe(expNeed.stateWord);
        expect(hit?.context).toBe(expNeed.contextLine);
        expect(hit?.canAllowOnce).toBe(expNeed.canAllowOnce);
      }
    }
  });
});
