import { readFileSync } from "node:fs";
import { fromJson, type JsonValue } from "@bufbuild/protobuf";
import { expect, test } from "vitest";

import { applyFleet, EMPTY_FLEET } from "@/net/fleet";
import { toSnapshot } from "@/net/mapping";
import { FleetUpdateSchema } from "@/protocol/bonfire/v1/client_pb";
import { buildHomeModel } from "./home";
import { buildTaskModel } from "./tasks";

interface PhoneHomeMachineExpected {
  id: string;
  name: string;
  online: boolean;
  errors: number;
  waiting: number;
  working: number;
  soloCount: number;
  projects: { id: string; name: string; tasks: { id: string; title: string }[] }[];
}

interface PhoneHomeVector {
  name: string;
  now: number;
  selectedMachineId?: string;
  fleet: JsonValue;
  expected: {
    needs: { total: number; visible: unknown[]; overflow: unknown[] };
    fireKeeper: { sessionId?: string; working: number; waiting: number };
    machines: PhoneHomeMachineExpected[];
  };
}

const vectors: PhoneHomeVector[] = JSON.parse(
  readFileSync(new URL("../../../../testdata/task-model/phone-home.json", import.meta.url), "utf8"),
);

test.each(vectors)("$name", (vector) => {
  const fleet = applyFleet(EMPTY_FLEET, fromJson(FleetUpdateSchema, vector.fleet));
  const home = buildHomeModel(fleet, {
    now: vector.now,
    ledger: true,
    owner: true,
    worktrees: true,
    trouble: true,
  });

  expect(home.fireKeeper).toEqual(vector.expected.fireKeeper);

  const filteredMachines = vector.selectedMachineId
    ? home.machines.filter((m) => m.id === vector.selectedMachineId)
    : home.machines;
  expect(
    filteredMachines.map((m) => ({
      id: m.id,
      name: m.name,
      online: m.online,
      errors: m.errors ?? 0,
      waiting: m.waiting,
      working: m.working,
      soloCount: m.soloCount,
    })),
  ).toEqual(
    vector.expected.machines.map((m) => ({
      id: m.id,
      name: m.name,
      online: m.online,
      errors: m.errors,
      waiting: m.waiting,
      working: m.working,
      soloCount: m.soloCount,
    })),
  );

  const snapshot = toSnapshot({
    fleet,
    sessions: new Map(),
    open: new Set(),
    placed: new Map(),
    hubName: "Firelink",
    connected: true,
    role: "owner",
    now: vector.now,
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
  const tasks = buildTaskModel(snapshot);
  const activeTaskTitles = new Map(tasks.tasks.map((t) => [t.title, t]));
  for (const machine of vector.expected.machines) {
    for (const proj of machine.projects) {
      for (const expectedTask of proj.tasks) {
        const matched = activeTaskTitles.get(expectedTask.title);
        expect(matched?.machineId).toBe(machine.id);
        expect(matched?.projectId).toBe(proj.id);
      }
    }
  }
});
