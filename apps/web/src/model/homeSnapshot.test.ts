import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";

import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { applyFleet, EMPTY_FLEET } from "@/net/fleet";
import { toSnapshot } from "@/net/mapping";
import { FleetUpdateSchema } from "@/protocol/bonfire/v1/client_pb";
import {
  Attention,
  HostStatus,
  MachineSchema,
  SessionRefSchema,
  SessionRole,
  SessionSummarySchema,
} from "@/protocol/bonfire/v1/types_pb";

import { buildHomeModel } from "./home";
import { homeModelOf } from "./homeSnapshot";

describe("homeModelOf", () => {
  it("drives the default fixture through buildHomeModel with priority cap, quick-allow gating, and machine order", () => {
    const snap = SCENARIOS.default.snapshot();
    const model = homeModelOf(snap);

    expect(model.needYou.visible.length).toBe(3);
    expect(model.needYou.overflow.length).toBeGreaterThan(0);
    // Worker permission for a safe shell command rolls up to its Leader with canAllowOnce = true.
    const allNeeds = [...model.needYou.visible, ...model.needYou.overflow];
    const loginNeed = allNeeds.find((r) => r.targetSessionId === "claude:l-login");
    expect(loginNeed).toBeDefined();
    expect(loginNeed?.kind).toBe("approval");
    expect(loginNeed?.canAllowOnce).toBe(true);
    expect(loginNeed?.worker?.id).toBe("codex:w-login-1");

    // Questions and plans never offer one-tap allow.
    const planNeed = allNeeds.find((r) => r.targetSessionId === "claude:s-plan");
    expect(planNeed?.canAllowOnce).toBe(false);

    // Fire Keeper live summary counts come from buildHomeModel.
    expect(model.fireKeeper.sessionId).toBe("claude:super");
    expect(model.fireKeeper.waiting).toBe(allNeeds.length);
    expect(model.fireKeeper.working).toBeGreaterThan(0);

    // Online machines precede offline ones, and projects carry task progress.
    expect(model.machines.length).toBeGreaterThanOrEqual(2);
    const firstOnline = model.machines[0]!;
    expect(firstOnline.online).toBe(true);
    expect(firstOnline.expandedByDefault).toBe(true);
    const acme = model.machines.flatMap((m) => m.projects).find((p) => p.id === "acme-api");
    expect(acme?.progress).toBeDefined();
    expect(acme?.progress?.total).toBeGreaterThan(0);
  });

  it("disables quick-allow when disconnected or for destructive permissions", () => {
    const offlineSnap = SCENARIOS.default.snapshot();
    offlineSnap.hub.connected = false;
    const offlineModel = homeModelOf(offlineSnap);
    for (const row of [...offlineModel.needYou.visible, ...offlineModel.needYou.overflow]) {
      expect(row.canAllowOnce).toBe(false);
    }

    const destructiveSnap = SCENARIOS.default.snapshot();
    const workerDetail = destructiveSnap.details["codex:w-login-1"];
    for (const turn of workerDetail?.turns ?? []) {
      for (const block of turn.blocks) {
        if (block.kind === "interaction" && block.interaction.kind === "permission") {
          block.interaction.destructive = true;
        }
      }
    }
    const destructiveModel = homeModelOf(destructiveSnap);
    const row = [...destructiveModel.needYou.visible, ...destructiveModel.needYou.overflow]
      .find((r) => r.targetSessionId === "claude:l-login");
    expect(row?.kind).toBe("destructive");
    expect(row?.canAllowOnce).toBe(false);
  });

  it("uses hub.homeFleet directly when present on real HubTransport snapshots", () => {
    const fleet = applyFleet(
      EMPTY_FLEET,
      create(FleetUpdateSchema, {
        full: true,
        rev: 1n,
        machines: [create(MachineSchema, { machineId: "m-1", name: "my-mac", online: true })],
        sessions: [
          create(SessionSummarySchema, {
            ref: create(SessionRefSchema, { machineId: "m-1", envId: "runtime", sessionId: "fk" }),
            role: SessionRole.FIRE_KEEPER,
            attention: Attention.RUNNING,
            hostStatus: HostStatus.WORKING,
            updatedAtMs: 1_000n,
          }),
        ],
      }),
    );
    const snap = toSnapshot({
      fleet,
      sessions: new Map(),
      open: new Set(),
      placed: new Map(),
      hubName: "Firelink",
      connected: true,
      now: 2_000,
    });
    expect(snap.homeFleet).toBe(fleet);
    expect(homeModelOf(snap)).toEqual(
      buildHomeModel(fleet, {
        now: 2_000,
        ledger: snap.hub.caps.ledger,
        owner: true,
        worktrees: Boolean(snap.hub.caps.userLeaders),
        trouble: Boolean(snap.hub.caps.trouble),
        pinnedOverrides: new Map(),
        canRespond: true,
      }),
    );
  });
});
