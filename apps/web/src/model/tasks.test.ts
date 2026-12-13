import { readFileSync } from "node:fs";
import { fromJson, type JsonValue } from "@bufbuild/protobuf";
import { expect, test } from "vitest";

import { applyFleet, EMPTY_FLEET } from "@/net/fleet";
import { toSnapshot } from "@/net/mapping";
import { FleetUpdateSchema } from "@/protocol/bonfire/v1/client_pb";
import { buildTaskModel } from "./tasks";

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

test.each(vectors)("$name", (vector) => {
  const snapshot = toSnapshot({
    fleet: applyFleet(EMPTY_FLEET, fromJson(FleetUpdateSchema, vector.fleet)),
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
  const model = buildTaskModel(snapshot, {
    finishingTaskIds: vector.finishingTaskIds ? new Set(vector.finishingTaskIds) : undefined,
    finishingSessionIds: vector.finishingSessionIds ? new Set(vector.finishingSessionIds) : undefined,
  });
  expect(model).toEqual(vector.expected);
});
