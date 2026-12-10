import { readFileSync } from "node:fs";
import { fromJson, type JsonValue } from "@bufbuild/protobuf";
import { expect, test } from "vitest";

import { applyFleet, EMPTY_FLEET } from "@/net/fleet";
import { toSnapshot } from "@/net/mapping";
import { FleetUpdateSchema } from "@/protocol/bonfire/v1/client_pb";
import { buildHomeModel } from "./home";

interface Vector {
  name: string;
  now: number;
  localMachineId?: string;
  fleet: JsonValue;
  expected: unknown;
}

const vectors: Vector[] = JSON.parse(readFileSync(
  new URL("../../../../testdata/home-model/vectors.json", import.meta.url), "utf8",
));

test.each(vectors)("$name", ({ fleet, now, localMachineId, expected }) => {
  const snapshot = toSnapshot({
    fleet: applyFleet(EMPTY_FLEET, fromJson(FleetUpdateSchema, fleet)), sessions: new Map(),
    open: new Set(), placed: new Map(), hubName: "Fixture", connected: true, now,
    caps: { ledger: true, userLeaders: true, trouble: true },
  });
  expect(snapshot.homeFleet).toBeDefined();
  const model = buildHomeModel(snapshot.homeFleet!, {
    now: snapshot.now, localMachineId, ledger: snapshot.hub.caps.ledger, owner: snapshot.hub.role === "owner",
    worktrees: Boolean(snapshot.hub.caps.userLeaders), trouble: Boolean(snapshot.hub.caps.trouble),
    canRespond: snapshot.hub.connected,
  });
  expect(model).toEqual(expected);
});
