import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";

import { FleetUpdateSchema } from "@/protocol/bonfire/v1/client_pb";
import {
  EnvSchema,
  InteractionSchema,
  InteractionState,
  InteractionVia,
  ItemKind,
  ItemSchema,
  PermissionScope,
  PlanMode,
  SessionRefSchema,
  SessionSummarySchema,
  StepKind,
  TurnSchema,
  TurnState,
} from "@/protocol/bonfire/v1/types_pb";

import { applyFleet, EMPTY_FLEET } from "./fleet";
import { interactionView, sessionDetail, turnView } from "./mapping";
import { resolutionOf } from "./resolution";
import { EMPTY_SESSION } from "./sessionData";

const ref = create(SessionRefSchema, { machineId: "m1", envId: "runtime", sessionId: "s1" });

describe("runtime session mapping", () => {
  it.each([
    [InteractionVia.HOOK, ["once", "session"]],
    [InteractionVia.RUNTIME, []],
  ])("maps empty permission options by source %s", (via, scopes) => {
    const permission = create(InteractionSchema, {
      id: "permission",
      via,
      state: InteractionState.PENDING,
      content: { case: "permission", value: { toolName: "Bash", summary: "npm test", scopes: [PermissionScope.SESSION] } },
    });
    expect(interactionView(permission)).toMatchObject({ scopes });
    if (via === InteractionVia.RUNTIME) {
      expect(() => resolutionOf(permission, { kind: "permission", allow: true, scope: "once" })).toThrow();
      expect(resolutionOf(permission, { kind: "permission", allow: false }).decision).toMatchObject({ value: { allow: false } });
    }
  });

  it.each([
    { agent: "claude", modes: ["default", "acceptEdits"], via: InteractionVia.HOOK, allowModeSwitch: false, allowedModes: [], expected: "acceptEdits" },
    { agent: "agy", modes: ["default", "accept-edits"], via: InteractionVia.RUNTIME, allowModeSwitch: true, allowedModes: ["accept-edits"], expected: "accept-edits" },
    { agent: "grok", modes: ["default", "always-approve"], via: InteractionVia.RUNTIME, allowModeSwitch: true, allowedModes: [], expected: undefined },
    { agent: "claude", modes: ["default", "acceptEdits"], via: InteractionVia.RUNTIME, allowModeSwitch: false, allowedModes: [], expected: undefined },
    { agent: "claude", modes: ["default", "acceptEdits"], via: InteractionVia.RUNTIME, allowModeSwitch: true, allowedModes: ["default"], expected: undefined },
  ])("uses the advertised plan mode for $agent ($allowedModes)", ({ agent, modes, via, allowModeSwitch, allowedModes, expected }) => {
    const session = create(SessionSummarySchema, { ref, agent });
    const interaction = create(InteractionSchema, {
      id: "plan",
      session: ref,
      via,
      state: InteractionState.PENDING,
      content: { case: "plan", value: { planMarkdown: "Update the docs", allowModeSwitch, allowedModes } },
    });
    const env = create(EnvSchema, { machineId: "m1", envId: "runtime", agents: [{ kind: agent, caps: { permissionModes: modes } }] });
    const fleet = applyFleet(EMPTY_FLEET, create(FleetUpdateSchema, { rev: 1n, full: true, sessions: [session], envs: [env], interactions: [interaction] }));
    const block = sessionDetail(session, undefined, fleet, new Map(), false).turns[0]?.blocks[0];
    expect(block).toMatchObject({ kind: "interaction", interaction: { kind: "plan" } });
    if (expected) expect(block).toMatchObject({ interaction: { acceptEditsMode: expected } });
    else expect(block).not.toHaveProperty("interaction.acceptEditsMode");
  });

  it("encodes Antigravity's accept-edits as the accept-edits plan decision", () => {
    const decision = resolutionOf(create(InteractionSchema), { kind: "plan", approve: true, mode: "accept-edits" });
    expect(decision.decision).toMatchObject({ case: "plan", value: { mode: PlanMode.ACCEPT_EDITS } });
  });

  it("preserves an option's original preformatted preview", () => {
    const interaction = create(InteractionSchema, {
      id: "question",
      state: InteractionState.PENDING,
      content: { case: "question", value: { questions: [{ question: "Use which layout?", options: [{ label: "Tree", preview: "root\n  leaf" }, { label: "Plain" }] }] } },
    });
    expect(interactionView(interaction)).toMatchObject({ questions: [{ options: [{ label: "Tree", preview: "root\n  leaf" }, { label: "Plain" }] }] });
  });

  it.each([true, false])("preserves a compaction notice at the start (has items: %s)", (hasItems) => {
    const turn = create(TurnSchema, {
      turnId: "t",
      seqFrom: 1n,
      seqTo: 1n,
      state: TurnState.DONE,
      steps: [{ kind: StepKind.NOTICE, label: "compacted", text: "Compaction complete" }],
    });
    const items = new Map([[1, create(ItemSchema, { seq: 1n, kind: ItemKind.NOTICE, noticeKind: "compacted", text: "Compaction complete" })]]);
    const data = hasItems ? { ...EMPTY_SESSION, items } : EMPTY_SESSION;
    expect(turnView(turn, data, 0)).toMatchObject({
      prompt: "",
      blocks: [{ kind: "notice", tone: "info", text: "上下文压缩过了" }],
    });
    expect(turnView({ ...turn, prompt: "/compact" }, data, 0)).toMatchObject({
      cause: "you",
      prompt: "/compact",
      blocks: [{ kind: "notice", text: "上下文压缩过了" }],
    });
  });

  it.each([true, false])("preserves a raw notice without putting its payload in the opener (has items: %s)", (hasItems) => {
    const turn = create(TurnSchema, {
      turnId: "t",
      seqFrom: 1n,
      seqTo: 1n,
      state: TurnState.DONE,
      steps: [{ kind: StepKind.NOTICE, label: "raw:event", text: "legacy payload" }],
    });
    const items = new Map([[1, create(ItemSchema, { seq: 1n, kind: ItemKind.NOTICE, noticeKind: "raw:event", text: "summary", rawJson: '{"step":1}' })]]);
    const data = hasItems ? { ...EMPTY_SESSION, items } : EMPTY_SESSION;
    expect(turnView(turn, data, 0)).toMatchObject({
      prompt: "",
      blocks: [{ kind: "rawNotice", event: "event", payload: hasItems ? '{"step":1}' : "legacy payload" }],
    });
  });

  it.each([true, false])("maps compaction counts and errors with stable sequence numbers (has items: %s)", (hasItems) => {
    const done = { manual: true, tokensBefore: 180_000n, tokensAfter: 42_000n };
    const failed = { manual: true, error: "上下文太短" };
    const turn = create(TurnSchema, {
      turnId: "t",
      seqFrom: 1n,
      seqTo: 2n,
      state: TurnState.DONE,
      steps: [done, failed].map((compaction, i) => ({
        kind: StepKind.NOTICE, label: "compacted", seqFrom: BigInt(i + 1), compaction,
      })),
    });
    const items = new Map([done, failed].map((compaction, i) => [
      i + 1, create(ItemSchema, { seq: BigInt(i + 1), kind: ItemKind.NOTICE, noticeKind: "compacted", compaction }),
    ]));
    expect(turnView(turn, hasItems ? { ...EMPTY_SESSION, items } : EMPTY_SESSION, 0)).toMatchObject({
      seqTo: 2,
      blocks: [
        { text: "已压缩上下文 · 180K → 42K", compaction: { seq: 1, manual: true, before: 180_000, after: 42_000 } },
        { tone: "error", text: "上下文没压缩：上下文太短", compaction: { seq: 2, manual: true, error: "上下文太短" } },
      ],
    });
  });

  it("keeps workflow and scheduled task types", () => {
    const session = create(SessionSummarySchema, {
      ref,
      background: [
        { toolUseId: "w", kind: "workflow", description: "Build docs", state: "running" },
        { toolUseId: "s", kind: "schedule", description: "Check inbox", state: "running" },
      ],
    });
    expect(sessionDetail(session, undefined, EMPTY_FLEET, new Map(), false).background.map((b) => b.kind)).toEqual(["workflow", "schedule"]);
  });
});
