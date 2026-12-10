import { readFileSync } from "node:fs";
import { fromJson, type JsonValue } from "@bufbuild/protobuf";
import { expect, test } from "vitest";

import { applyFleet, EMPTY_FLEET } from "@/net/fleet";
import { toSnapshot } from "@/net/mapping";
import { FleetUpdateSchema } from "@/protocol/bonfire/v1/client_pb";
import { buildHomeModel } from "./home";

interface SpaceVector {
  fleet: JsonValue;
  expected: unknown;
}

interface Vector extends SpaceVector {
  name: string;
  now: number;
  localMachineId?: string;
  otherSpace?: SpaceVector;
}

const vectors: Vector[] = JSON.parse(readFileSync(
  new URL("../../../../testdata/home-model/vectors.json", import.meta.url), "utf8",
));

test.each(vectors)("$name", (vector) => {
  const spaces = vector.otherSpace ? [vector, vector.otherSpace] : [vector];
  const snapshots = spaces.map(({ fleet, expected }, index) => ({
    expected,
    snapshot: toSnapshot({
      fleet: applyFleet(EMPTY_FLEET, fromJson(FleetUpdateSchema, fleet)), sessions: new Map(),
      open: new Set(), placed: new Map(), hubName: `Space ${index}`, connected: true, now: vector.now,
      caps: { ledger: true, userLeaders: true, trouble: true },
    }),
  }));
  if (vector.otherSpace) snapshots.push(snapshots[0]!);

  for (const { snapshot, expected } of snapshots) {
    expect(snapshot.homeFleet).toBeDefined();
    const model = buildHomeModel(snapshot.homeFleet!, {
      now: snapshot.now, localMachineId: vector.localMachineId,
      ledger: snapshot.hub.caps.ledger, owner: snapshot.hub.role === "owner",
      worktrees: Boolean(snapshot.hub.caps.userLeaders), trouble: Boolean(snapshot.hub.caps.trouble),
      canRespond: snapshot.hub.connected,
    });
    expect(model, snapshot.hub.name).toEqual(expected);
  }
});
