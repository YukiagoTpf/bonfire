import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";

import { DeletedSchema, FleetUpdateSchema, PersonaSchema, SessionSnapshotSchema } from "@/protocol/bonfire/v1/client_pb";
import {
  FolderEntrySchema,
  FolderListSchema,
  ProjectLocationSchema,
  ProjectSchema,
  TaskAcceptanceSchema,
  TaskCriterionSchema,
  TaskEvidenceSchema,
  TaskSchema,
  TaskState as PTaskState,
} from "@/protocol/bonfire/v1/ledger_pb";
import {
  AgentCapsSchema,
  AgentInfoSchema,
  AttachmentSchema,
  Attention,
  BriefSchema,
  DialogOptionSchema,
  DialogSchema,
  EnvSchema,
  EnvStatus,
  EscalationSchema,
  FormDecisionSchema,
  FormRequestSchema,
  HandoffSchema,
  HandoffState,
  HeadlessMoveMethod,
  HeadlessMovePhase,
  HeadlessMoveSchema,
  HostStatus,
  ImageSchema,
  InteractionSchema,
  InteractionState,
  InteractionVia,
  ItemKind,
  ItemSchema,
  MachineSchema,
  PermissionGrantSchema,
  PermissionOptionSchema,
  PermissionRequestSchema,
  PlanMode,
  PlanReviewSchema,
  PermissionScope,
  QuestionOptionSchema,
  QuestionSchema,
  QuestionsSchema,
  ResolutionSchema,
  Role,
  SessionRefSchema,
  SessionRole,
  SessionState,
  SessionSummarySchema,
  SessionTroubleKind,
  SessionTroubleSchema,
  SessionWorktreeSchema,
  StepKind,
  StepSchema,
  TeamCountsSchema,
  WorktreeState as PWorktreeState,
  ToolKind,
  ToolTallySchema,
  TurnSchema,
  TurnState,
  WorkerOutcome,
  type Interaction,
  type Item,
  type SessionSummary,
  type Turn,
} from "@/protocol/bonfire/v1/types_pb";

import { applyFleet, EMPTY_FLEET, sessionKey, type Fleet } from "./fleet";
import { capsOf, folderListView, interactionView, parseQueuedId, projectView, sessionDetail, sessionView, toSnapshot, turnView } from "./mapping";
import { answerData, waitingCard } from "@/model/cards";

import { resolutionOf } from "./resolution";
import { addItems, applySnapshot, EMPTY_SESSION, type SessionData } from "./sessionData";

const ref = (sessionId: string, machineId = "m1", envId = "native") => create(SessionRefSchema, { machineId, envId, sessionId });

function summary(sessionId: string, fields: Partial<MessageInitShape<typeof SessionSummarySchema>> = {}): SessionSummary {
  return create(SessionSummarySchema, {
    ref: ref(sessionId),
    agent: "claude",
    title: "Fix the login timeout",
    cwd: "/home/me/acme-api",
    workspaceName: "acme-api",
    updatedAtMs: 1_000n,
    ...fields,
  } as MessageInitShape<typeof SessionSummarySchema>);
}

function fleetOf(fields: Partial<MessageInitShape<typeof FleetUpdateSchema>>): Fleet {
  return applyFleet(EMPTY_FLEET, create(FleetUpdateSchema, { rev: 1n, full: true, machines: [create(MachineSchema, { machineId: "m1", name: "my-mac", online: true })], ...fields } as MessageInitShape<typeof FleetUpdateSchema>));
}

const item = (seq: number, fields: Partial<MessageInitShape<typeof ItemSchema>>): Item => create(ItemSchema, { seq: BigInt(seq), tsMs: BigInt(seq * 1000), ...fields } as MessageInitShape<typeof ItemSchema>);

const turn = (fields: Partial<MessageInitShape<typeof TurnSchema>>): Turn => create(TurnSchema, { turnId: "t1", seqFrom: 1n, seqTo: 5n, state: TurnState.DONE, startedAtMs: 1_000n, endedAtMs: 9_000n, ...fields } as MessageInitShape<typeof TurnSchema>);

const loaded = (turns: Turn[], items: Item[] = []): SessionData => addItems(applySnapshot(EMPTY_SESSION, create(SessionSnapshotSchema, { history: "h1", turns })), items);

describe("fleet", () => {
  it("applies changes in order, deletions and a full update that starts over", () => {
    let f = fleetOf({ sessions: [summary("claude:a"), summary("claude:b")] });
    expect([...f.sessions.keys()]).toEqual(["m1/native/claude:a", "m1/native/claude:b"]);
    f = applyFleet(f, create(FleetUpdateSchema, { rev: 2n, deleted: [create(DeletedSchema, { kind: "session", key: "m1/native/claude:a" })] }));
    expect([...f.sessions.keys()]).toEqual(["m1/native/claude:b"]);
    expect(f.rev).toBe(2n);
    f = applyFleet(f, create(FleetUpdateSchema, { rev: 1n, full: true, sessions: [summary("claude:c")] }));
    expect([...f.sessions.keys()]).toEqual(["m1/native/claude:c"]);
    expect(f.machines.size).toBe(0);
    expect(f.rev).toBe(1n);
  });
});

describe("sessions", () => {
  it("reads a summary: key, project, machine, role, attention, brief, team", () => {
    const leader = summary("claude:l", {
      role: SessionRole.LEADER,
      attention: Attention.RUNNING,
      state: SessionState.WORKING,
      activityKind: ToolKind.RUN,
      activity: "npm test",
      brief: create(BriefSchema, { goal: "Fix the login", now: "Running the tests" }),
      team: create(TeamCountsSchema, { workers: 2, working: 1, failed: 1 }),
      parent: ref("claude:k"),
      contextTokens: 64_000n,
      contextWindow: 200_000n,
      queued: ["after this, the docs"],
    });
    const f = fleetOf({ sessions: [leader] });
    const v = sessionView(leader, f);
    expect(v).toMatchObject({
      id: "m1/native/claude:l",
      project: "acme-api",
      machine: "my-mac",
      role: "leader",
      attention: "working",
      activity: "正在运行 npm test",
      brief: { goal: "Fix the login", now: "Running the tests" },
      workers: { total: 2, working: 1, waiting: 0, failed: 1 },
      parentId: "m1/native/claude:k",
      context: { used: 64_000, window: 200_000 },
    });
    expect(v.ended).toBeUndefined();
  });

  it("a project without a workspace is its directory's last part", () => {
    expect(sessionView(summary("pi:a", { workspaceName: "", cwd: "/home/me/notes/" }), fleetOf({})).project).toBe("notes");
  });

  it("an ended session, and a hub from before briefs: attention from the state", () => {
    const s = summary("codex:a", { hostStatus: HostStatus.NOT_RUNNING, state: SessionState.UNREAD });
    expect(sessionView(s, fleetOf({}))).toMatchObject({ ended: true, attention: "new" });
    expect(sessionView(summary("x", { state: SessionState.NEEDS_YOU }), fleetOf({})).attention).toBe("waiting");
  });

  it("an escalation names the card where it lives and never a Worker", () => {
    const worker = summary("claude:w", { role: SessionRole.WORKER });
    const card = create(InteractionSchema, { id: "ix1", session: ref("claude:w"), state: InteractionState.PENDING });
    const leader = summary("claude:l", {
      role: SessionRole.LEADER,
      attention: Attention.WAITING_ON_YOU,
      escalation: create(EscalationSchema, { text: "Delete the old API?", from: ref("claude:w"), interactionId: "ix1", atMs: 5_000n }),
    });
    const v = sessionView(leader, fleetOf({ sessions: [worker, leader], interactions: [card] }));
    expect(v.escalation).toEqual({ text: "Delete the old API?", card: { sessionId: "m1/native/claude:w", interactionId: "ix1" }, at: 5_000 });
  });

  // A card the Firelink counts but that is not here yet (or a Leader handles) still means 「not a question in words」.
  it("keeps how many cards wait on a session, as the Firelink counts them", () => {
    expect(sessionView(summary("claude:a", { pendingInteractions: 2 }), fleetOf({})).pendingCards).toBe(2);
    expect(sessionView(summary("claude:b"), fleetOf({})).pendingCards).toBeUndefined();
  });

  it("takes the agent's own capabilities, and works out a herdr session's from its actions", () => {
    const env = create(EnvSchema, {
      machineId: "m1",
      envId: "native",
      hostKind: "herdr",
      agents: [
        create(AgentInfoSchema, { kind: "codex", caps: create(AgentCapsSchema, { steer: true, steerWithAttachments: true, queueSendNow: true, interrupt: true, permissionModes: ["a", "b"] }) }),
        create(AgentInfoSchema, { kind: "claude", actions: ["queue.withdraw", "background.stop"] }),
      ],
    });
    expect(capsOf(summary("codex:a", { agent: "codex" }), env)).toMatchObject({ steer: true, steerWithAttachments: true, queueSendNow: true, interrupt: true, permissionModes: ["a", "b"] });
    expect(capsOf(summary("claude:a"), env)).toMatchObject({ steer: false, steerWithAttachments: false, withdrawQueued: true, stopSingleTask: true, rewindConversation: false, interrupt: true });
  });

  it("derives projects from the sessions; no tasks or ledger yet", () => {
    const snap = toSnapshot({
      fleet: fleetOf({ sessions: [summary("a"), summary("b", { workspaceName: "web" })] }),
      sessions: new Map(),
      open: new Set(),
      placed: new Map(),
      hubName: "Firelink",
      connected: true,
      now: 0,
    });
    expect(snap.projects.map((p) => p.id)).toEqual(["acme-api", "web"]);
    expect(snap.projects[0]).toMatchObject({ machines: ["my-mac"], dirs: ["/home/me/acme-api"] });
    expect(snap.tasks).toEqual([]);
    expect(snap.details["m1/native/a"]).toEqual({ turns: [], queued: [], background: [] });
  });

  it("queued messages carry their place and words, which QueueAction names", () => {
    const snap = toSnapshot({ fleet: fleetOf({ sessions: [summary("a", { queued: ["one", "two: more"] })] }), sessions: new Map(), open: new Set(), placed: new Map(), hubName: "", connected: true, now: 0 });
    const queued = snap.details["m1/native/a"]!.queued;
    expect(queued.map((q) => parseQueuedId(q.id))).toEqual([
      { index: 0, text: "one" },
      { index: 1, text: "two: more" },
    ]);
  });
});

describe("turns", () => {
  it("keeps a tool at its first position and uses its latest details and result", () => {
    const t = turn({ seqTo: 4n });
    const items = [
      item(1, { kind: ItemKind.TOOL_USE, toolUseId: "edit", toolName: "Edit", toolKind: ToolKind.OTHER }),
      item(2, { kind: ItemKind.TEXT, role: Role.ASSISTANT, text: "Working on it" }),
      item(3, { kind: ItemKind.TOOL_USE, toolUseId: "edit", toolKind: ToolKind.EDIT, filePath: "a.txt", diff: "-old\n+new", linesAdded: 1, linesRemoved: 1 }),
      item(4, { kind: ItemKind.TOOL_RESULT, toolUseId: "edit", diff: "+final", linesAdded: 1 }),
    ];
    const initial = loaded([t], items.slice(0, 2));
    const blocks = turnView(t, addItems(initial, items.slice(2)), 0).blocks;
    expect(blocks).toEqual(turnView(t, loaded([t], items), 0).blocks);
    expect(blocks.map((b) => b.kind)).toEqual(["tools", "text"]);
    const first = blocks[0];
    expect(first?.kind === "tools" && first.calls).toEqual([
      { id: "edit", kind: "edit", summary: "a.txt", diff: "+final", added: 1, startedAt: 1000, endedAt: 4000 },
    ]);
  });

  it("from items: words, tools with their results, a failed one, an interjection where it came", () => {
    const t = turn({ prompt: "Fix it", seqTo: 7n, interjections: ["also the docs"], interjectionSeqs: [5n], digest: "你：Fix it → fixed" });
    const items = [
      item(1, { kind: ItemKind.TEXT, role: Role.USER, text: "Fix it", turnStart: true }),
      item(2, { kind: ItemKind.TOOL_USE, toolUseId: "u1", toolKind: ToolKind.RUN, toolSummary: "npm test" }),
      item(3, { kind: ItemKind.TOOL_RESULT, toolUseId: "u1", text: "1 failed", isError: true }),
      item(4, { kind: ItemKind.TOOL_USE, toolUseId: "u2", toolKind: ToolKind.EDIT, filePath: "src/login.ts", diff: "+a", linesAdded: 1 }),
      item(5, { kind: ItemKind.TEXT, role: Role.USER, text: "also the docs", queued: true }),
      item(6, { kind: ItemKind.TEXT, role: Role.ASSISTANT, text: "Done." }),
      item(7, { kind: ItemKind.MARKER, noticeKind: "queue_take" }),
    ];
    const v = turnView(t, loaded([t], items), 0);
    expect(v).toMatchObject({ id: "t1", cause: "you", prompt: "Fix it", digest: "Fix it → fixed", state: "done", unseen: true });
    expect(v.blocks.map((b) => b.kind)).toEqual(["tools", "interjection", "text"]);
    const tools = v.blocks[0];
    expect(tools?.kind === "tools" && tools.calls).toEqual([
      { id: "u1", kind: "run", summary: "npm test", output: "1 failed", failed: true, startedAt: 2000, endedAt: 3000 },
      // No result: it never went through, so no lines are counted.
      { id: "u2", kind: "edit", summary: "src/login.ts", diff: "+a", startedAt: 4000 },
    ]);
  });

  it("a runtime turn that failed without a model API error reads as an error, not as a model API failure", () => {
    const t = turn({ prompt: "Fix it", seqTo: 3n });
    const items = [
      item(1, { kind: ItemKind.TEXT, role: Role.USER, text: "Fix it", turnStart: true }),
      item(2, { kind: ItemKind.TEXT, role: Role.ASSISTANT, text: "Trying." }),
      item(3, { kind: ItemKind.NOTICE, role: Role.SYSTEM, noticeKind: "error", text: "这一轮出错了", isError: true, turnEnd: true }),
    ];
    const blocks = turnView(t, loaded([t], items), 0).blocks;
    expect(blocks.at(-1)).toMatchObject({ kind: "notice", tone: "error", text: "这一轮出错了" });
  });

  it("from steps while the items are not here; seen ones are not new", () => {
    const t = turn({
      prompt: "",
      steps: [
        create(StepSchema, { kind: StepKind.NOTICE, label: "wakeup", text: "check CI" }),
        create(StepSchema, { kind: StepKind.TOOLS, label: "Bash", tools: [create(ToolTallySchema, { kind: ToolKind.RUN, count: 2 })] }),
        create(StepSchema, { kind: StepKind.TEXT, text: "CI is green" }),
      ],
    });
    const v = turnView(t, loaded([t]), 10_000);
    expect(v).toMatchObject({ cause: "wake", prompt: "check CI" });
    expect(v.unseen).toBeUndefined();
    expect(v.blocks.map((b) => b.kind)).toEqual(["tools", "text"]);
  });

  it("a running turn shows what is being written", () => {
    const t = turn({ state: TurnState.RUNNING, endedAtMs: 0n, prompt: "go" });
    const data = { ...loaded([t]), live: { turnId: "t1", text: "Halfway" } as SessionData["live"] };
    const v = turnView(t, data, 0);
    expect(v.state).toBe("running");
    expect(v.blocks.at(-1)).toMatchObject({ kind: "text", text: "Halfway", streaming: true });
  });

  it("maps a Leader wait, launch and wake without reading the prompt", () => {
    expect(sessionView(summary("member", { taskId: "g", finishedAtMs: 345n }), EMPTY_FLEET)).toMatchObject({ taskId: "g", finishedAt: 345 });
    expect(sessionView(summary("l", { waitingForWorkers: true }), EMPTY_FLEET).waitingForWorkers).toBe(true);
    const t = turn({
      launchedWorkers: [ref("a")],
      workerNotices: [{ worker: ref("b"), launchTurnId: "launch", outcome: WorkerOutcome.NEEDS_YOU, atMs: 8000n }],
    });
    expect(turnView(t, loaded([]), 0)).toMatchObject({
      launchedWorkers: ["m1/native/a"],
      workerNotices: [{ workerId: "m1/native/b", outcome: "needs_you", launchTurnId: "launch", at: 8000 }],
    });
  });

  it("the team's words are not the user's", () => {
    expect(turnView(turn({ prompt: "Do part 2", fromTeam: true }), loaded([]), 0).cause).toBe("team");
  });

  it("carries Item.clientMsgId onto TurnView prompts and interjection blocks", () => {
    const t = turn({
      prompt: "First ask",
      seqFrom: 1n,
      seqTo: 4n,
      interjections: ["Follow up"],
      interjectionSeqs: [3n],
    });
    const items = [
      item(1, { kind: ItemKind.TEXT, role: Role.USER, text: "First ask", clientMsgId: "cm-1", turnStart: true }),
      item(2, { kind: ItemKind.TEXT, role: Role.ASSISTANT, text: "Working." }),
      item(3, { kind: ItemKind.TEXT, role: Role.USER, text: "Follow up", clientMsgId: "cm-2" }),
      item(4, { kind: ItemKind.TEXT, role: Role.ASSISTANT, text: "Done.", turnEnd: true }),
    ];
    const coveredView = turnView(t, loaded([t], items), 0);
    expect(coveredView.clientMsgId).toBe("cm-1");
    expect(coveredView.blocks.find((b) => b.kind === "interjection")).toMatchObject({ text: "Follow up", clientMsgId: "cm-2" });

    // Even when items are only partially cached (!covered), interjections from steps keep their clientMsgId.
    const partial = turnView(
      turn({ ...t, steps: [create(StepSchema, { kind: StepKind.TEXT, seqFrom: 2n, seqTo: 4n, text: "Done." })] }),
      loaded([t], [items[0]!, items[2]!]),
      0,
    );
    expect(partial.clientMsgId).toBe("cm-1");
    expect(partial.blocks.find((b) => b.kind === "interjection")).toMatchObject({ text: "Follow up", clientMsgId: "cm-2" });
  });

  it("leaves out unchanged turns left behind by closing a model picker (§8.3)", () => {
    const s = summary("claude:a");
    const real = turn({ turnId: "t1", seqFrom: 1n, seqTo: 2n, prompt: "hello" });
    const unchanged = turn({
      turnId: "t2",
      seqFrom: 3n,
      seqTo: 4n,
      prompt: "/model",
      steps: [create(StepSchema, { kind: StepKind.NOTICE, label: "unchanged", text: "Kept model as Opus" })],
    });
    const snap = toSnapshot({
      fleet: fleetOf({ sessions: [s] }),
      sessions: new Map([[sessionKey(s.ref), loaded([real, unchanged])]]),
      open: new Set([sessionKey(s.ref)]),
      placed: new Map(),
      hubName: "",
      connected: true,
      now: 0,
    });
    expect(snap.details["m1/native/claude:a"]!.turns.map((x) => x.id)).toEqual(["t1"]);
  });

  it("maps prompt attachments, interjection attachments, Turn.images, Item.image, and shared files into timeline blocks", () => {
    const b1 = "11111111111111111111111111111111";
    const b2 = "22222222222222222222222222222222";
    const b3 = "33333333333333333333333333333333";
    const b4 = "44444444444444444444444444444444";
    const s = summary("claude:a");
    const tSteps = turn({
      turnId: "t1",
      seqFrom: 1n,
      seqTo: 8n,
      prompt: "",
      promptAttachments: [create(AttachmentSchema, { blobId: b1, name: "ui.png", mime: "image/png", size: 4096n, width: 800, height: 600 })],
      interjections: ["看看这个"],
      interjectionSeqs: [5n],
      interjectionAttachments: [create(AttachmentSchema, { blobId: b2, name: "note.pdf", mime: "application/pdf", size: 2048n, seq: 5n })],
      images: [create(AttachmentSchema, { blobId: b3, mime: "image/png", size: 8192n })],
      shared: [create(AttachmentSchema, { blobId: b4, name: "report.html", mime: "text/html", size: 1024n, seq: 3n })],
      steps: [
        create(StepSchema, { kind: StepKind.TOOLS, seqFrom: 2n, seqTo: 4n, label: "Bash", tools: [create(ToolTallySchema, { kind: ToolKind.RUN, count: 1 })] }),
        create(StepSchema, { kind: StepKind.TEXT, seqFrom: 6n, seqTo: 8n, text: "Done." }),
      ],
    });
    const snapSteps = toSnapshot({
      fleet: fleetOf({ sessions: [s] }),
      sessions: new Map([[sessionKey(s.ref), loaded([tSteps])]]),
      open: new Set([sessionKey(s.ref)]),
      placed: new Map(),
      hubName: "",
      connected: true,
      now: 0,
    });
    const tvSteps = snapSteps.details["m1/native/claude:a"]!.turns[0]!;
    expect(tvSteps.cause).toBe("you");
    expect(tvSteps.attachments).toEqual([
      { id: b1, name: "ui.png", mime: "image/png", size: 4096, width: 800, height: 600, url: `/v1/blobs/${b1}?session=m1%2Fnative%2Fclaude%3Aa` },
    ]);
    const fileBlocksSteps = tvSteps.blocks.filter((b) => b.kind === "files");
    expect(fileBlocksSteps.flatMap((b) => b.files.map((f) => f.id))).toEqual([b4, b3]);
    const interjSteps = tvSteps.blocks.find((b) => b.kind === "interjection");
    expect(interjSteps?.kind === "interjection" && interjSteps.attachments?.[0]).toMatchObject({
      id: b2,
      name: "note.pdf",
      url: `/v1/blobs/${b2}?session=m1%2Fnative%2Fclaude%3Aa`,
    });

    // With full items loaded, ItemKind.IMAGE and Turn.shared still become files blocks without duplicating prompt attachments.
    const items = [
      item(1, { kind: ItemKind.IMAGE, role: Role.USER, image: create(ImageSchema, { blobId: b1, mime: "image/png", size: 4096n }) }),
      item(2, { kind: ItemKind.TOOL_USE, toolUseId: "u1", toolKind: ToolKind.RUN, toolSummary: "bonfire share report.html" }),
      item(3, { kind: ItemKind.TOOL_RESULT, toolUseId: "u1", text: "shared" }),
      item(4, { kind: ItemKind.IMAGE, role: Role.ASSISTANT, image: create(ImageSchema, { blobId: b3, mime: "image/png", size: 8192n }) }),
      item(5, { kind: ItemKind.TEXT, role: Role.USER, text: "看看这个", queued: true }),
      item(6, { kind: ItemKind.TEXT, role: Role.ASSISTANT, text: "Done." }),
      item(8, { kind: ItemKind.MARKER }),
    ];
    const snapItems = toSnapshot({
      fleet: fleetOf({ sessions: [s] }),
      sessions: new Map([[sessionKey(s.ref), loaded([tSteps], items)]]),
      open: new Set([sessionKey(s.ref)]),
      placed: new Map(),
      hubName: "",
      connected: true,
      now: 0,
    });
    const tvItems = snapItems.details["m1/native/claude:a"]!.turns[0]!;
    const fileIds = tvItems.blocks.filter((b) => b.kind === "files").flatMap((b) => b.files.map((f) => f.id));
    expect(fileIds).toContain(b3);
    expect(fileIds).toContain(b4);
    expect(fileIds).not.toContain(b1);
  });
});

const permission = (fields: Partial<MessageInitShape<typeof InteractionSchema>> = {}): Interaction =>
  create(InteractionSchema, {
    id: "ix1",
    session: ref("claude:a"),
    state: InteractionState.PENDING,
    createdAtMs: 3_000n,
    content: {
      case: "permission",
      value: create(PermissionRequestSchema, {
        toolName: "Bash",
        summary: "rm -rf build",
        scopes: [PermissionScope.ONCE, PermissionScope.SESSION],
        options: [create(PermissionOptionSchema, { id: "o1", kind: "allow_once" }), create(PermissionOptionSchema, { id: "o2", kind: "deny_once", destructive: false })],
      }),
    },
    ...fields,
  } as MessageInitShape<typeof InteractionSchema>);

describe("cards", () => {
  it("a permission card, pending and answered", () => {
    expect(interactionView(permission())).toMatchObject({ kind: "permission", tool: "shell", summary: "rm -rf build", scopes: ["once"], state: "pending" });
    const done = permission({
      state: InteractionState.RESOLVED,
      resolution: { decision: { case: "permission", value: { allow: true, scope: PermissionScope.SESSION } } } as Interaction["resolution"],
    });
    expect(interactionView(done)).toMatchObject({ state: "allowed", scope: "session" });
    expect(interactionView(permission({ state: InteractionState.EXPIRED }))).toBeUndefined();
  });

  it("a destructive permission, by the request's own flag or an option's", () => {
    expect(interactionView(permission())).not.toHaveProperty("destructive");
    const flagged = permission();
    if (flagged.content.case === "permission") {
      flagged.content.value.destructive = true;
      flagged.content.value.destructiveReason = "会递归或强制删除文件";
    }
    expect(interactionView(flagged)).toMatchObject({ destructive: true, destructiveReason: "会递归或强制删除文件" });
    const byOption = permission();
    if (byOption.content.case === "permission") byOption.content.value.options[0]!.destructive = true;
    expect(interactionView(byOption)).toMatchObject({ destructive: true });
    expect(interactionView(byOption)).not.toHaveProperty("destructiveReason");
  });

  it("shows a session's cards in its latest turn, and keeps them there", () => {
    const s = summary("claude:a");
    const t1 = turn({ turnId: "t1" });
    const placed = new Map<string, string>();
    const input = (turns: Turn[]) => ({
      fleet: fleetOf({ sessions: [s], interactions: [permission()] }),
      sessions: new Map([[sessionKey(s.ref), loaded(turns)]]),
      open: new Set([sessionKey(s.ref)]),
      placed,
      hubName: "",
      connected: true,
      now: 0,
    });
    let turns = toSnapshot(input([t1])).details["m1/native/claude:a"]!.turns;
    expect(turns[0]!.blocks.at(-1)).toMatchObject({ kind: "interaction", interaction: { id: "ix1" } });
    turns = toSnapshot(input([t1, turn({ turnId: "t2", seqFrom: 6n, seqTo: 9n })])).details["m1/native/claude:a"]!.turns;
    expect(turns[0]!.blocks.at(-1)).toMatchObject({ kind: "interaction" });
    expect(turns[1]!.blocks).toEqual([]);
  });

  it("a session nobody opened still has its card, for the home page", () => {
    const s = summary("claude:a");
    const turns = toSnapshot({ fleet: fleetOf({ sessions: [s], interactions: [permission()] }), sessions: new Map(), open: new Set(), placed: new Map(), hubName: "", connected: true, now: 0 })
      .details["m1/native/claude:a"]!.turns;
    expect(turns).toHaveLength(1);
    expect(turns[0]).toMatchObject({ startedAt: 3_000, blocks: [{ kind: "interaction" }] });
  });

  it("answers in the protocol's words", () => {
    const allow = resolutionOf(permission(), { kind: "permission", allow: true, scope: "once" });
    expect(allow.decision).toMatchObject({ case: "permission", value: { allow: true, scope: PermissionScope.ONCE, optionId: "o1" } });
    const deny = resolutionOf(permission(), { kind: "permission", allow: false, message: "not now" });
    expect(deny.decision).toMatchObject({ case: "permission", value: { allow: false, message: "not now", optionId: "o2" } });

    const question = create(InteractionSchema, {
      id: "q1",
      content: {
        case: "question",
        value: create(QuestionsSchema, {
          questions: [
            create(QuestionSchema, { id: "a", question: "Where?", options: [create(QuestionOptionSchema, { label: "S3 (Recommended)", value: "s3" }), create(QuestionOptionSchema, { label: "Disk" })] }),
            create(QuestionSchema, { question: "Why?", multiSelect: true, options: [create(QuestionOptionSchema, { label: "Cost" }), create(QuestionOptionSchema, { label: "Speed" })] }),
          ],
        }),
      },
    });
    const parsed = resolutionOf(question, { kind: "answer", text: "S3；Cost、Speed、and habit" });
    expect(parsed.decision.case === "answers" && parsed.decision.value.answers.map((a) => ({ id: a.questionId, selected: a.selected, text: a.text }))).toEqual([
      { id: "a", selected: ["s3"], text: "" },
      { id: "", selected: ["Cost", "Speed"], text: "and habit" },
    ]);
    const given = resolutionOf(question, { kind: "answer", text: "", answers: [{ picked: ["Disk"], own: "" }, { picked: [], own: "speed" }] });
    expect(given.decision.case === "answers" && given.decision.value.answers.map((a) => [a.selected, a.text])).toEqual([
      [["Disk"], ""],
      [[], "speed"],
    ]);

    const dialog = create(InteractionSchema, { id: "d1", content: { case: "dialog", value: create(DialogSchema, { rev: "r9", options: [create(DialogOptionSchema, { key: "1", label: "Yes" })] }) } });
    expect(resolutionOf(dialog, { kind: "dialog", key: "1" }).decision).toMatchObject({ case: "dialog", value: { optionKey: "1", rev: "r9" } });
    expect(resolutionOf(dialog, { kind: "plan", approve: false, feedback: "smaller" }).decision).toMatchObject({ case: "plan", value: { approve: false, action: "revise", feedback: "smaller" } });

    const form = create(InteractionSchema, {
      id: "f1",
      title: "部署表单",
      state: InteractionState.PENDING,
      content: {
        case: "form",
        value: create(FormRequestSchema, {
          title: "部署参数",
          message: "选好目标环境再继续",
          schemaJson: `{"type":"object","properties":{"env":{"type":"string"}}}`,
        }),
      },
    });
    expect(interactionView(form)).toEqual({
      kind: "form",
      id: "f1",
      title: "部署参数",
      message: "选好目标环境再继续",
      schemaJson: `{"type":"object","properties":{"env":{"type":"string"}}}`,
      canHandBack: true,
      state: "pending",
    });
    expect(resolutionOf(form, { kind: "form", action: "accept", contentJson: `{"env":"staging"}` }).decision).toMatchObject({
      case: "form",
      value: { action: "accept", contentJson: `{"env":"staging"}` },
    });
    expect(resolutionOf(form, { kind: "form", action: "decline" }).decision).toMatchObject({
      case: "form",
      value: { action: "decline", contentJson: "" },
    });
    expect(resolutionOf(form, { kind: "form", action: "cancel" }).decision).toMatchObject({
      case: "form",
      value: { action: "cancel", contentJson: "" },
    });

    const resolvedForm = create(InteractionSchema, {
      ...form,
      state: InteractionState.RESOLVED,
      resolution: create(ResolutionSchema, { decision: { case: "form", value: create(FormDecisionSchema, { action: "accept", contentJson: `{"env":"staging"}` }) } }),
    });
    expect(interactionView(resolvedForm)).toMatchObject({ kind: "form", state: "accepted", contentJson: `{"env":"staging"}` });
  });

  it("allows handBack only for pending non-runtime cards and drops HANDED_BACK cards from view", () => {
    const hookPerm = permission({ via: InteractionVia.HOOK });
    expect(interactionView(hookPerm)?.canHandBack).toBe(true);
    expect(resolutionOf(hookPerm, { kind: "handBack" }).decision).toMatchObject({ case: "handBack" });

    const runtimePerm = permission({ via: InteractionVia.RUNTIME });
    expect(interactionView(runtimePerm)?.canHandBack).toBeUndefined();
    expect(() => resolutionOf(runtimePerm, { kind: "handBack" })).toThrow("这个问题不能交给电脑处理");

    const handedBack = permission({ via: InteractionVia.SCREEN, state: InteractionState.HANDED_BACK });
    expect(interactionView(handedBack)).toBeUndefined();
  });
});

const runtime = (kinds: Array<[string, string]>) =>
  permission({
    content: {
      case: "permission",
      value: create(PermissionRequestSchema, {
        toolName: "Bash",
        summary: "npm test",
        scopes: [PermissionScope.ONCE, PermissionScope.SESSION, PermissionScope.ALWAYS],
        options: kinds.map(([id, kind]) => create(PermissionOptionSchema, { id, kind })),
      }),
    },
  });

const legacy = (fields: Partial<MessageInitShape<typeof PermissionRequestSchema>>) =>
  permission({ content: { case: "permission", value: create(PermissionRequestSchema, { toolName: "Bash", summary: "npm test", ...fields } as MessageInitShape<typeof PermissionRequestSchema>) } });

const deny = (card: Interaction) => resolutionOf(card, { kind: "permission", allow: false }).decision;

describe("runtime alignment: permission headings", () => {
  it("groups each agent's edit and run tools, whatever the agent calls them", () => {
    for (const name of ["Edit", "apply_patch", "write_file", "fileChange"]) {
      expect(interactionView(legacy({ toolName: name, summary: "/home/me/acme-api/a.txt" }))).toMatchObject({ tool: "edit" });
    }
    for (const name of ["Bash", "exec", "run_command", "execute", "commandExecution", "shell"]) {
      expect(interactionView(legacy({ toolName: name, summary: "ls" }))).toMatchObject({ tool: "shell" });
    }
    expect(interactionView(legacy({ toolName: "WebFetch", summary: "https://example.com" }))).toMatchObject({ tool: "WebFetch" });
  });
});

describe("review fixes: plans and permissions", () => {
  const plan = create(InteractionSchema, { id: "p1", content: { case: "plan", value: create(PlanReviewSchema, { planMarkdown: "1. do it" }) } });

  // H1: an approval without a mode turned into auto mode on herdr Claude.
  it("approves a plan with a mode, never unspecified", () => {
    expect(resolutionOf(plan, { kind: "plan", approve: true }).decision).toMatchObject({ case: "plan", value: { approve: true, mode: PlanMode.DEFAULT } });
    expect(resolutionOf(plan, { kind: "plan", approve: true, mode: "acceptEdits" }).decision).toMatchObject({ case: "plan", value: { mode: PlanMode.ACCEPT_EDITS } });
    expect(resolutionOf(plan, { kind: "plan", approve: false, feedback: "no" }).decision).toMatchObject({ case: "plan", value: { approve: false } });
  });


  // H2: a runtime card offers only what its options allow, and every answer names an option.
  it("a runtime card offers only the scopes its options have", () => {
    const card = runtime([["s1", "allow_session"], ["d1", "deny_once"]]);
    expect(interactionView(card)).toMatchObject({ scopes: ["session"] });
    expect(() => resolutionOf(card, { kind: "permission", allow: true, scope: "once" })).toThrow();
    expect(resolutionOf(card, { kind: "permission", allow: true, scope: "session" }).decision).toMatchObject({ value: { optionId: "s1" } });
  });

  // L3: deny with deny_once, else cancel, else deny_always; none: refused here.
  it("denies with the narrowest option there is", () => {
    expect(deny(runtime([["a", "allow_once"], ["c1", "cancel"], ["da", "deny_always"], ["d1", "deny_once"]]))).toMatchObject({ value: { optionId: "d1" } });
    expect(deny(runtime([["a", "allow_once"], ["da", "deny_always"], ["c1", "cancel"]]))).toMatchObject({ value: { optionId: "c1" } });
    expect(deny(runtime([["a", "allow_once"], ["da", "deny_always"]]))).toMatchObject({ value: { optionId: "da" } });
    expect(() => deny(runtime([["a", "allow_once"]]))).toThrow();
  });

  // L4: 「以后都允许」 only when the agent says what it lets through (grants); session from scopes, as iOS.
  it("a card without runtime options: once, then the grants, else session from its scopes", () => {
    expect(interactionView(legacy({ scopes: [PermissionScope.ONCE, PermissionScope.SESSION, PermissionScope.ALWAYS] }))).toMatchObject({ scopes: ["once", "session"] });
    expect(interactionView(legacy({ scopes: [PermissionScope.ONCE], grants: [create(PermissionGrantSchema, { scope: PermissionScope.ALWAYS, note: "以 npm 开头的命令" })] }))).toMatchObject({
      scopes: ["once", "always"],
      alwaysNote: "以 npm 开头的命令",
    });
  });
});

const card = (id: string, createdAtMs: bigint, state = InteractionState.RESOLVED) =>
  permission({ id, createdAtMs, state, ...(state === InteractionState.RESOLVED ? { resolution: { decision: { case: "permission", value: { allow: true, scope: PermissionScope.ONCE } } } as Interaction["resolution"] } : {}) });
const blocksOf = (t: { blocks: Array<{ kind: string; id: string }> }) => t.blocks.filter((b) => b.kind === "interaction").map((b) => b.id);

describe("end-to-end fixes", () => {
  // E1: on a fresh page every answered card was piled into the newest turn.
  it("puts each card in the turn it came up in; an answered one with no such turn is left out", () => {
    const s = summary("claude:a");
    const t1 = turn({ turnId: "t1", seqFrom: 1n, seqTo: 5n, startedAtMs: 1_000n, endedAtMs: 9_000n });
    const t2 = turn({ turnId: "t2", seqFrom: 6n, seqTo: 9n, startedAtMs: 10_000n, endedAtMs: 0n, state: TurnState.RUNNING });
    const fleet = fleetOf({ sessions: [s], interactions: [card("old", 500n), card("a", 5_000n), card("now", 12_000n, InteractionState.PENDING)] });
    const turns = toSnapshot({ fleet, sessions: new Map([[sessionKey(s.ref), loaded([t1, t2])]]), open: new Set([sessionKey(s.ref)]), placed: new Map(), hubName: "", connected: true, now: 0 })
      .details["m1/native/claude:a"]!.turns;
    expect(turns.map(blocksOf)).toEqual([["ix-a"], ["ix-now"]]);
  });

  // E2: a solo session asking through a card had nothing to show on its row.
  it("a session waiting on its own card names it, so its row can show and answer it", () => {
    const s = summary("claude:a", { attention: Attention.WAITING_ON_YOU, state: SessionState.NEEDS_YOU });
    const snap = toSnapshot({ fleet: fleetOf({ sessions: [s], interactions: [card("ix1", 3_000n, InteractionState.PENDING)] }), sessions: new Map(), open: new Set(), placed: new Map(), hubName: "", connected: true, now: 0 });
    const v = snap.sessions[0]!;
    expect(v.escalation).toMatchObject({ card: { sessionId: "m1/native/claude:a", interactionId: "ix1" }, at: 3_000 });
    expect(answerData(snap, v)).toEqual({ kind: "allow" });
    expect(waitingCard(snap, v, "home").code).toBe("rm -rf build");
  });

  // Minor: an edit waiting for permission has not changed anything yet.
  it("counts an edit's lines only once it went through", () => {
    const t = turn({ prompt: "write it", state: TurnState.RUNNING, endedAtMs: 0n, seqTo: 2n });
    const items = [item(1, { kind: ItemKind.TEXT, role: Role.USER, text: "write it" }), item(2, { kind: ItemKind.TOOL_USE, toolUseId: "w1", toolKind: ToolKind.EDIT, filePath: "a.txt", linesAdded: 1, diff: "+x" })];
    const tools = turnView(t, loaded([t], items), 0).blocks.find((b) => b.kind === "tools");
    expect(tools?.kind === "tools" && tools.calls[0]).toMatchObject({ summary: "a.txt", diff: "+x", running: true });
    expect(tools?.kind === "tools" && tools.calls[0]?.added).toBeUndefined();
  });

  // Round 2, 4: a card raised after its turn's last item (a dialog between turns) stays with the turn before it.
  it("an answered card after a turn's end goes in the nearest earlier turn", () => {
    const s = summary("claude:a");
    const t1 = turn({ turnId: "t1", seqFrom: 1n, seqTo: 5n, startedAtMs: 1_000n, endedAtMs: 9_000n });
    const t2 = turn({ turnId: "t2", seqFrom: 6n, seqTo: 9n, startedAtMs: 60_000n, endedAtMs: 70_000n });
    const fleet = fleetOf({ sessions: [s], interactions: [card("late", 30_000n), card("early", 500n)] });
    const turns = toSnapshot({ fleet, sessions: new Map([[sessionKey(s.ref), loaded([t1, t2])]]), open: new Set([sessionKey(s.ref)]), placed: new Map(), hubName: "", connected: true, now: 0 })
      .details["m1/native/claude:a"]!.turns;
    expect(turns.map(blocksOf)).toEqual([["ix-late"], []]);
  });
});

describe("L3 ledger, project, task and Fire Keeper mapping", () => {
  it("groups sessions by canonical project_id when ledger cap is enabled and keeps empty project_id in solo", () => {
    const project = create(ProjectSchema, {
      id: "proj-1",
      name: "Acme API",
      keys: ["github.com/acme/api"],
      locations: [
        create(ProjectLocationSchema, { machineId: "m1", envId: "native", dir: "/home/me/acme-api" }),
        create(ProjectLocationSchema, { machineId: "m2", envId: "wsl:Ubuntu", dir: "/home/me/acme-api" }),
      ],
      pinned: true,
      rev: 3n,
    });
    const inProj = summary("claude:a", { workspaceName: "old-name", projectId: "proj-1", repoKey: "github.com/acme/api" });
    const noProj = summary("claude:solo", { workspaceName: "scratch", cwd: "/tmp/scratch", projectId: "" });
    const fleet = applyFleet(
      EMPTY_FLEET,
      create(FleetUpdateSchema, {
        full: true,
        rev: 10n,
        machines: [
          create(MachineSchema, { machineId: "m1", name: "my-mac", online: true }),
          create(MachineSchema, { machineId: "m2", name: "dev-box", online: true }),
        ],
        envs: [create(EnvSchema, { machineId: "m1", envId: "runtime", name: "runtime", status: EnvStatus.ONLINE, hostKind: "runtime" })],
        projects: [project],
        sessions: [inProj, noProj],
      }),
    );

    const ledgerSnap = toSnapshot({
      fleet,
      sessions: new Map(),
      open: new Set(),
      placed: new Map(),
      hubName: "Firelink",
      connected: true,
      now: 1000,
      caps: { ledger: true, teams: true, runtime: true },
    });
    expect(ledgerSnap.hub.caps.ledger).toBe(true);
    expect(ledgerSnap.projects).toHaveLength(1);
    expect(ledgerSnap.projects[0]).toMatchObject({ id: "proj-1", name: "Acme API", machines: ["my-mac", "dev-box"], pinned: true });
    expect(ledgerSnap.sessions.find((s) => s.id === "m1/native/claude:a")).toMatchObject({ projectId: "proj-1", project: "Acme API" });
    expect(ledgerSnap.sessions.find((s) => s.id === "m1/native/claude:solo")?.projectId).toBeUndefined();
    expect(ledgerSnap.sessions.find((s) => s.id === "m1/native/claude:solo")?.project).toBe("");
    expect(ledgerSnap.envs).toEqual([expect.objectContaining({ machineId: "m1", envId: "runtime", hostKind: "runtime", online: true })]);

    // Legacy hub without ledger capability derives projects from workspaceName/cwd and omits tasks.
    const legacySnap = toSnapshot({
      fleet,
      sessions: new Map(),
      open: new Set(),
      placed: new Map(),
      hubName: "Firelink",
      connected: true,
      now: 1000,
      caps: { ledger: false },
    });
    expect(legacySnap.hub.caps.ledger).toBe(false);
    expect(legacySnap.projects.map((p) => p.name)).toEqual(["old-name", "scratch"]);
    expect(legacySnap.tasks).toEqual([]);
  });

  it("maps tasks, evidence blob URLs via leader_session_id, Fire Keeper role and handoffs, and deletes project/task tombstones", () => {
    const task = create(TaskSchema, {
      id: "task-1",
      projectId: "proj-1",
      goal: "Ship OAuth login",
      state: PTaskState.REVIEW,
      leaderSessionId: "m1/native/claude:lead",
      dir: "/home/me/acme-api-wt",
      updatedAtMs: 5_000n,
      rev: 2n,
      acceptance: create(TaskAcceptanceSchema, {
        criteria: [create(TaskCriterionSchema, { text: "All tests pass", met: true })],
        tools: ["go test ./..."],
        evidence: [
          create(TaskEvidenceSchema, {
            blob: create(AttachmentSchema, { blobId: "0123456789abcdef0123456789abcdef", name: "shot.png", mime: "image/png", size: 2048n }),
            kind: "screenshot",
            note: "Login flow passed",
            reviewed: false,
          }),
        ],
      }),
    });
    const fk = summary("claude:fk", {
      role: SessionRole.FIRE_KEEPER,
      handoffs: [
        create(HandoffSchema, { id: "h1", projectId: "proj-1", text: "Fix timeout", state: HandoffState.DRAFT, createdAtMs: 1_000n }),
        create(HandoffSchema, { id: "h2", projectId: "proj-1", text: "Retry login", state: HandoffState.FAILED, createdAtMs: 2_000n, error: "Keeper offline" }),
      ],
    });
    let fleet = applyFleet(
      EMPTY_FLEET,
      create(FleetUpdateSchema, {
        full: true,
        rev: 1n,
        projects: [create(ProjectSchema, { id: "proj-1", name: "acme-api" })],
        tasks: [task],
        sessions: [fk],
      }),
    );
    const snap = toSnapshot({
      fleet,
      sessions: new Map(),
      open: new Set(),
      placed: new Map(),
      hubName: "Firelink",
      connected: true,
      now: 6_000,
      caps: { ledger: true },
    });
    expect(snap.tasks[0]).toMatchObject({
      id: "task-1",
      projectId: "proj-1",
      state: "review",
      leaderSessionId: "m1/native/claude:lead",
      leaderSessionIds: ["m1/native/claude:lead"],
    });
    expect(snap.tasks[0]?.acceptance.evidence[0]?.attachment.url).toBe("/v1/blobs/0123456789abcdef0123456789abcdef?session=m1%2Fnative%2Fclaude%3Alead");
    expect(snap.sessions[0]?.role).toBe("super");
    expect(snap.sessions[0]?.handoffs?.map((h) => `${h.id}:${h.state}`)).toEqual(["h1:draft", "h2:failed"]);

    // Tombstone deletion removes project and task from fleet.
    fleet = applyFleet(
      fleet,
      create(FleetUpdateSchema, {
        rev: 2n,
        deleted: [
          create(DeletedSchema, { kind: "task", key: "task-1" }),
          create(DeletedSchema, { kind: "project", key: "proj-1" }),
        ],
      }),
    );
    expect(fleet.tasks.size).toBe(0);
    expect(fleet.projects.size).toBe(0);
  });

  it("maps the fire_keeper persona into HubSnapshot.fireKeeperAvatar and clears it on tombstone delete", () => {
    let fleet = applyFleet(
      EMPTY_FLEET,
      create(FleetUpdateSchema, {
        full: true,
        rev: 1n,
        personas: [
          create(PersonaSchema, { family: "claude", imageId: "c111", mime: "image/png", size: 1200n, updatedAtMs: 1_000n }),
          create(PersonaSchema, { family: "fire_keeper", imageId: "fk999", mime: "image/webp", size: 4096n, updatedAtMs: 5_000n }),
        ],
      }),
    );
    const snap1 = toSnapshot({
      fleet,
      sessions: new Map(),
      open: new Set(),
      placed: new Map(),
      hubName: "Firelink",
      connected: true,
      now: 6_000,
    });
    expect(snap1.fireKeeperAvatar).toEqual({
      imageId: "fk999",
      url: "/v1/personas/fire_keeper?v=fk999",
      size: 4096,
      updatedAt: 5_000,
    });

    fleet = applyFleet(
      fleet,
      create(FleetUpdateSchema, {
        rev: 2n,
        deleted: [create(DeletedSchema, { kind: "persona", key: "fire_keeper" })],
      }),
    );
    const snap2 = toSnapshot({
      fleet,
      sessions: new Map(),
      open: new Set(),
      placed: new Map(),
      hubName: "Firelink",
      connected: true,
      now: 7_000,
    });
    expect(snap2.fireKeeperAvatar).toBeUndefined();
  });

  it("maps SessionSummary.repoAvatar onto sessions and projects (newest updatedAt wins) and all model personas", () => {
    const oldBlob = "11111111111111111111111111111111";
    const newBlob = "22222222222222222222222222222222";
    const p1 = create(ProjectSchema, { id: "proj-1", name: "acme-api" });
    const p2 = create(ProjectSchema, { id: "proj-2", name: "web-shop" });
    const older = summary("claude:old", {
      projectId: "proj-1",
      workspaceName: "acme-api",
      repoAvatar: oldBlob,
      updatedAtMs: 1_000n,
    });
    const newer = summary("claude:new", {
      projectId: "proj-1",
      workspaceName: "acme-api",
      repoAvatar: newBlob,
      updatedAtMs: 5_000n,
    });
    const bad = summary("claude:bad", {
      projectId: "proj-2",
      workspaceName: "web-shop",
      repoAvatar: "../escape",
      updatedAtMs: 9_000n,
    });
    let fleet = applyFleet(
      EMPTY_FLEET,
      create(FleetUpdateSchema, {
        full: true,
        rev: 1n,
        projects: [p1, p2],
        sessions: [older, newer, bad],
        personas: [
          create(PersonaSchema, { family: "claude", imageId: "c111", mime: "image/png", size: 1024n, updatedAtMs: 1_000n }),
          create(PersonaSchema, { family: "gpt", imageId: "g222", mime: "image/webp", size: 2048n, updatedAtMs: 2_000n }),
          create(PersonaSchema, { family: "other", imageId: "o333", mime: "image/jpeg", size: 512n, updatedAtMs: 3_000n }),
          create(PersonaSchema, { family: "INVALID FAMILY", imageId: "x999" }),
        ],
      }),
    );

    // Ledger mode: canonical projects pick newest valid repoAvatar by projectId.
    const ledgerSnap = toSnapshot({
      fleet,
      sessions: new Map(),
      open: new Set(),
      placed: new Map(),
      hubName: "Firelink",
      connected: true,
      now: 10_000,
      caps: { ledger: true },
    });
    expect(ledgerSnap.sessions.find((s) => s.id === "m1/native/claude:old")?.repoAvatar).toBe(
      `/v1/blobs/${oldBlob}?session=m1%2Fnative%2Fclaude%3Aold`,
    );
    expect(ledgerSnap.sessions.find((s) => s.id === "m1/native/claude:bad")?.repoAvatar).toBeUndefined();
    expect(ledgerSnap.projects.find((p) => p.id === "proj-1")?.repoAvatar).toBe(
      `/v1/blobs/${newBlob}?session=m1%2Fnative%2Fclaude%3Anew`,
    );
    expect(ledgerSnap.projects.find((p) => p.id === "proj-2")?.repoAvatar).toBeUndefined();

    // Legacy mode (no ledger cap) also derives project repoAvatar from newest session.
    const legacySnap = toSnapshot({
      fleet,
      sessions: new Map(),
      open: new Set(),
      placed: new Map(),
      hubName: "Firelink",
      connected: true,
      now: 10_000,
      caps: { ledger: false },
    });
    expect(legacySnap.projects.find((p) => p.name === "acme-api")?.repoAvatar).toBe(
      `/v1/blobs/${newBlob}?session=m1%2Fnative%2Fclaude%3Anew`,
    );
    expect(legacySnap.projects.find((p) => p.name === "web-shop")?.repoAvatar).toBeUndefined();

    // All valid persona families map to HubSnapshot.personas; invalid keys are ignored.
    expect(ledgerSnap.personas).toEqual({
      claude: { family: "claude", imageId: "c111", url: "/v1/personas/claude?v=c111", size: 1024, updatedAt: 1_000 },
      gpt: { family: "gpt", imageId: "g222", url: "/v1/personas/gpt?v=g222", size: 2048, updatedAt: 2_000 },
      other: { family: "other", imageId: "o333", url: "/v1/personas/other?v=o333", size: 512, updatedAt: 3_000 },
    });

    // Tombstone delete removes only the deleted family.
    fleet = applyFleet(
      fleet,
      create(FleetUpdateSchema, {
        rev: 2n,
        deleted: [create(DeletedSchema, { kind: "persona", key: "claude" })],
      }),
    );
    const afterDelete = toSnapshot({
      fleet,
      sessions: new Map(),
      open: new Set(),
      placed: new Map(),
      hubName: "Firelink",
      connected: true,
      now: 11_000,
      caps: { ledger: true },
    });
    expect(afterDelete.personas?.claude).toBeUndefined();
    expect(afterDelete.personas?.gpt?.url).toBe("/v1/personas/gpt?v=g222");
  });

  it("maps herdr HOST_DOWN and HOST_STARTING as launchable with hostState while keeping online unchanged", () => {
    const fleet = applyFleet(
      EMPTY_FLEET,
      create(FleetUpdateSchema, {
        full: true,
        rev: 1n,
        machines: [
          create(MachineSchema, { machineId: "m1", name: "my-mac", online: true }),
          create(MachineSchema, { machineId: "m2", name: "off-box", online: false }),
        ],
        envs: [
          create(EnvSchema, { machineId: "m1", envId: "native", name: "herdr", status: EnvStatus.ONLINE, hostKind: "herdr" }),
          create(EnvSchema, { machineId: "m1", envId: "herdr-down", name: "herdr-down", status: EnvStatus.HOST_DOWN, hostKind: "herdr" }),
          create(EnvSchema, { machineId: "m1", envId: "herdr-starting", name: "herdr-starting", status: EnvStatus.HOST_STARTING, hostKind: "herdr" }),
          create(EnvSchema, { machineId: "m1", envId: "wsl:Ubuntu", name: "wsl:Ubuntu", status: EnvStatus.SLEEPING, hostKind: "herdr" }),
          create(EnvSchema, { machineId: "m1", envId: "runtime-down", name: "runtime-down", status: EnvStatus.HOST_DOWN, hostKind: "runtime" }),
          create(EnvSchema, { machineId: "m2", envId: "native", name: "herdr-off", status: EnvStatus.HOST_DOWN, hostKind: "herdr" }),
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
      now: 1000,
    });
    const byId = (machineId: string, envId: string) => snap.envs.find((e) => e.machineId === machineId && e.envId === envId);
    expect(byId("m1", "native")).toMatchObject({ online: true, hostState: "ready", launchable: true });
    expect(byId("m1", "herdr-down")).toMatchObject({ online: false, hostState: "down", launchable: true });
    expect(byId("m1", "herdr-starting")).toMatchObject({ online: false, hostState: "starting", launchable: true });
    expect(byId("m1", "wsl:Ubuntu")).toMatchObject({ online: false, hostState: "down", launchable: false });
    expect(byId("m1", "runtime-down")).toMatchObject({ online: false, hostState: "down", launchable: false });
    expect(byId("m2", "native")).toMatchObject({ online: false, hostState: "down", launchable: false });
  });
});

describe("background task mapping", () => {
  it("maps summary only when non-empty and different from description, and marks host NOT_RUNNING as ended", () => {
    const endedSummary = summary("claude:ended-bg", {
      hostStatus: HostStatus.NOT_RUNNING,
      background: [
        { toolUseId: "bg-1", kind: "shell", description: "npm test", summary: "passed (exit code 0)", state: "running", startedAtMs: 1_000n },
        { toolUseId: "bg-2", kind: "agent", description: "audit", summary: "audit", state: "completed", startedAtMs: 2_000n, endedAtMs: 8_000n },
        { toolUseId: "bg-3", kind: "workflow", description: "", summary: "build finished", state: "completed", startedAtMs: 3_000n, endedAtMs: 9_000n },
        { toolUseId: "bg-4", kind: "monitor", description: "watch logs", summary: "   ", state: "failed", startedAtMs: 4_000n, endedAtMs: 5_000n },
      ],
    });
    const fleet = fleetOf({ sessions: [endedSummary] });
    expect(sessionView(endedSummary, fleet).ended).toBe(true);
    const { background } = sessionDetail(endedSummary, undefined, fleet, new Map(), false);
    expect(background).toEqual([
      { id: "bg-1", kind: "shell", description: "npm test", summary: "passed (exit code 0)", state: "running", startedAt: 1_000 },
      { id: "bg-2", kind: "agent", description: "audit", state: "completed", startedAt: 2_000, endedAt: 8_000 },
      { id: "bg-3", kind: "workflow", description: "build finished", state: "completed", startedAt: 3_000, endedAt: 9_000 },
      { id: "bg-4", kind: "monitor", description: "watch logs", state: "failed", startedAt: 4_000, endedAt: 5_000 },
    ]);
  });

  it("maps Project.remote and FolderList entries (branch, remote, agent, usedAt, projectId)", () => {
    const fleet = fleetOf({
      projects: [
        create(ProjectSchema, {
          id: "dir:m1:native:/home/me/app",
          name: "app",
          keys: ["dir:m1:native:/home/me/app"],
          remote: "github.com/acme/app",
          locations: [create(ProjectLocationSchema, { machineId: "m1", envId: "native", dir: "/home/me/app" })],
          createdAtMs: 5_000n,
          rev: 1n,
        }),
      ],
    });
    const pv = projectView(fleet.projects.get("dir:m1:native:/home/me/app")!, fleet);
    expect(pv.remote).toBe("github.com/acme/app");

    const fl = folderListView(
      create(FolderListSchema, {
        dir: "/home/me",
        home: "/home/me",
        more: true,
        folders: [
          create(FolderEntrySchema, {
            path: "/home/me/app",
            name: "app",
            git: true,
            source: "running",
            usedAtMs: 12_000n,
            projectId: "dir:m1:native:/home/me/app",
            branch: "main",
            remote: "github.com/acme/app",
            agent: "claude",
          }),
          create(FolderEntrySchema, {
            path: "/home/me/notes",
            name: "notes",
            git: false,
            source: "recent",
          }),
        ],
      }),
    );
    expect(fl).toEqual({
      dir: "/home/me",
      home: "/home/me",
      more: true,
      folders: [
        {
          path: "/home/me/app",
          name: "app",
          git: true,
          source: "running",
          usedAt: 12_000,
          projectId: "dir:m1:native:/home/me/app",
          branch: "main",
          remote: "github.com/acme/app",
          agent: "claude",
        },
        {
          path: "/home/me/notes",
          name: "notes",
          git: false,
          source: "recent",
        },
      ],
    });
  });

  it("maps SessionSummary.trouble, TaskState.INTERRUPTED, and trouble hub capability", () => {
    const stalled = summary("claude:stalled", {
      state: SessionState.WORKING,
      attention: Attention.WAITING_ON_YOU,
      trouble: create(SessionTroubleSchema, {
        kind: SessionTroubleKind.STALLED,
        sinceMs: 120_000n,
        step: 2,
        parentTold: false,
        nudgedAtMs: 90_000n,
      }),
    });
    const interrupted = summary("codex:intr", {
      hostStatus: HostStatus.NOT_RUNNING,
      attention: Attention.WAITING_ON_YOU,
      trouble: create(SessionTroubleSchema, {
        kind: SessionTroubleKind.INTERRUPTED,
        sinceMs: 300_000n,
        batchId: "batch-herdr-1",
        batchSize: 3,
      }),
    });
    const parentTold = summary("codex:child", {
      role: SessionRole.WORKER,
      parent: ref("claude:stalled"),
      state: SessionState.WORKING,
      attention: Attention.RUNNING,
      trouble: create(SessionTroubleSchema, {
        kind: SessionTroubleKind.STALLED,
        sinceMs: 60_000n,
        step: 1,
        parentTold: true,
      }),
    });
    const task = create(TaskSchema, {
      id: "task-intr",
      projectId: "proj-1",
      goal: "Fix interrupt",
      state: PTaskState.INTERRUPTED,
      leaderSessionId: "m1/native/claude:stalled",
      dir: "/home/me/acme-api",
      createdAtMs: 1_000n,
      updatedAtMs: 5_000n,
      rev: 2n,
    });

    const fleet = fleetOf({
      projects: [create(ProjectSchema, { id: "proj-1", name: "acme-api" })],
      tasks: [task],
      sessions: [stalled, interrupted, parentTold],
    });

    const defaultSnap = toSnapshot({
      fleet,
      sessions: new Map(),
      open: new Set(),
      placed: new Map(),
      hubName: "Firelink",
      connected: true,
      now: 900_000,
    });
    expect(defaultSnap.hub.caps.trouble).toBe(false);
    expect(defaultSnap.sessions.find((s) => s.id === "m1/native/claude:stalled")?.trouble).toEqual({
      kind: "stalled",
      sinceMs: 120_000,
      step: 2,
      parentTold: false,
      nudgedAtMs: 90_000,
    });
    expect(defaultSnap.sessions.find((s) => s.id === "m1/native/codex:intr")).toMatchObject({
      ended: true,
      attention: "waiting",
      trouble: {
        kind: "interrupted",
        sinceMs: 300_000,
        step: 0,
        parentTold: false,
        batchId: "batch-herdr-1",
        batchSize: 3,
      },
    });
    expect(defaultSnap.sessions.find((s) => s.id === "m1/native/codex:child")?.trouble).toEqual({
      kind: "stalled",
      sinceMs: 60_000,
      step: 1,
      parentTold: true,
    });

    const troubleSnap = toSnapshot({
      fleet,
      sessions: new Map(),
      open: new Set(),
      placed: new Map(),
      hubName: "Firelink",
      connected: true,
      now: 900_000,
      caps: { ledger: true, trouble: true },
    });
    expect(troubleSnap.hub.caps.trouble).toBe(true);
    expect(troubleSnap.tasks[0]?.state).toBe("interrupted");
  });

  it("maps SessionSummary.headlessMove, hostBusy, and headlessMove hub capability", () => {
    const offer = summary("claude:offer", {
      role: SessionRole.KEEPER,
      hostStatus: HostStatus.IDLE,
      headlessMove: create(HeadlessMoveSchema, {
        targetEnvId: "runtime",
        offerMethod: HeadlessMoveMethod.RESUME,
      }),
    });
    const waiting = summary("claude:waiting", {
      role: SessionRole.LEADER,
      state: SessionState.WORKING,
      hostStatus: HostStatus.BLOCKED,
      headlessMove: create(HeadlessMoveSchema, {
        phase: HeadlessMovePhase.WAITING,
        offerMethod: HeadlessMoveMethod.HANDOFF,
        method: HeadlessMoveMethod.HANDOFF,
        interrupt: true,
        startedAtMs: 10_000n,
        updatedAtMs: 12_000n,
      }),
    });
    const failed = summary("claude:failed", {
      hostStatus: HostStatus.NOT_RUNNING,
      headlessMove: create(HeadlessMoveSchema, {
        phase: HeadlessMovePhase.FAILED,
        method: HeadlessMoveMethod.RESUME,
        problem: "end_unconfirmed",
        detail: "pane did not exit",
        oldRunning: false,
        handoffUnconfirmed: true,
      }),
    });
    const succeeded = summary("claude:old", {
      hostStatus: HostStatus.NOT_RUNNING,
      headlessMove: create(HeadlessMoveSchema, {
        phase: HeadlessMovePhase.SUCCEEDED,
        method: HeadlessMoveMethod.RESUME,
        replacement: create(SessionRefSchema, { machineId: "m1", envId: "runtime", sessionId: "claude:new" }),
      }),
    });
    const movedNew = summary("claude:new", {
      ref: create(SessionRefSchema, { machineId: "m1", envId: "runtime", sessionId: "claude:new" }),
      headlessMove: create(HeadlessMoveSchema, {
        movedFrom: create(SessionRefSchema, { machineId: "m1", envId: "native", sessionId: "claude:old" }),
      }),
    });
    const lonelyUnconfirmed = summary("claude:lonely", {
      headlessMove: create(HeadlessMoveSchema, {
        handoffUnconfirmed: true,
      }),
    });

    const fleet = fleetOf({ sessions: [offer, waiting, failed, succeeded, movedNew, lonelyUnconfirmed] });
    const snap = toSnapshot({
      fleet,
      sessions: new Map(),
      open: new Set(),
      placed: new Map(),
      hubName: "Firelink",
      connected: true,
      now: 50_000,
      caps: { headlessMove: true },
    });

    expect(snap.hub.caps.headlessMove).toBe(true);
    const mappedOffer = snap.sessions.find((s) => s.id === "m1/native/claude:offer");
    expect(mappedOffer?.hostBusy).toBeUndefined();
    expect(mappedOffer?.headlessMove).toEqual({ targetEnvId: "runtime", offerMethod: "resume" });
    expect(snap.sessions.find((s) => s.id === "m1/native/claude:waiting")).toMatchObject({
      hostBusy: true,
      headlessMove: {
        phase: "waiting",
        offerMethod: "handoff",
        method: "handoff",
        interrupt: true,
        startedAtMs: 10_000,
        updatedAtMs: 12_000,
      },
    });
    expect(snap.sessions.find((s) => s.id === "m1/native/claude:failed")?.headlessMove).toEqual({
      phase: "failed",
      method: "resume",
      problem: "end_unconfirmed",
      detail: "pane did not exit",
      oldRunning: false,
      handoffUnconfirmed: true,
    });
    expect(snap.sessions.find((s) => s.id === "m1/native/claude:old")?.headlessMove).toEqual({
      phase: "succeeded",
      method: "resume",
      replacement: "m1/runtime/claude:new",
    });
    expect(snap.sessions.find((s) => s.id === "m1/runtime/claude:new")?.headlessMove).toEqual({
      movedFrom: "m1/native/claude:old",
    });
    expect(snap.sessions.find((s) => s.id === "m1/native/claude:lonely")?.headlessMove).toBeUndefined();
  });

  it("maps userDriven, SessionWorktree states, Task.branch, and Env worktrees/agent modes", () => {
    const env = create(EnvSchema, {
      machineId: "m1",
      envId: "runtime",
      name: "runtime",
      hostKind: "runtime",
      status: EnvStatus.ONLINE,
      caps: ["ledger", "folders", "worktrees"],
      agents: [
        create(AgentInfoSchema, {
          kind: "claude",
          caps: create(AgentCapsSchema, {
            permissionModes: ["default", "acceptEdits", "plan"],
          }),
        }),
        create(AgentInfoSchema, {
          kind: "codex",
          caps: create(AgentCapsSchema, {
            permissionModes: ["untrusted", "on-request", "never"],
            sandboxModes: ["read-only", "workspace-write", "danger-full-access"],
          }),
        }),
      ],
    });
    const activeLeader = create(SessionSummarySchema, {
      ref: create(SessionRefSchema, { machineId: "m1", envId: "runtime", sessionId: "claude:l1" }),
      agent: "claude",
      role: SessionRole.LEADER,
      userDriven: true,
      state: SessionState.WORKING,
      hostStatus: HostStatus.WORKING,
      worktree: create(SessionWorktreeSchema, {
        dir: "/home/me/app/.bonfire/worktrees/fix-auth",
        branch: "fix-auth",
        base: "main",
        repoRoot: "/home/me/app",
        state: PWorktreeState.ACTIVE,
      }),
    });
    const askSession = create(SessionSummarySchema, {
      ref: create(SessionRefSchema, { machineId: "m1", envId: "runtime", sessionId: "claude:l2" }),
      agent: "claude",
      role: SessionRole.LEADER,
      userDriven: true,
      hostStatus: HostStatus.NOT_RUNNING,
      worktree: create(SessionWorktreeSchema, {
        dir: "/home/me/app/.bonfire/worktrees/fix-coupon",
        branch: "fix-coupon",
        base: "main",
        repoRoot: "/home/me/app",
        state: PWorktreeState.ASK,
      }),
    });
    const keptSession = create(SessionSummarySchema, {
      ref: create(SessionRefSchema, { machineId: "m1", envId: "runtime", sessionId: "claude:l3" }),
      agent: "claude",
      hostStatus: HostStatus.NOT_RUNNING,
      worktree: create(SessionWorktreeSchema, {
        dir: "/home/me/app/.bonfire/worktrees/keep-me",
        branch: "keep-me",
        state: PWorktreeState.KEPT,
      }),
    });
    const removedSession = create(SessionSummarySchema, {
      ref: create(SessionRefSchema, { machineId: "m1", envId: "runtime", sessionId: "claude:l4" }),
      agent: "claude",
      hostStatus: HostStatus.NOT_RUNNING,
      worktree: create(SessionWorktreeSchema, {
        dir: "/home/me/app/.bonfire/worktrees/gone",
        branch: "gone",
        state: PWorktreeState.REMOVED,
      }),
    });
    const task = create(TaskSchema, {
      id: "task-1",
      projectId: "proj-1",
      goal: "Fix auth timeout",
      state: PTaskState.WORKING,
      leaderSessionId: "m1/runtime/claude:l1",
      dir: "/home/me/app/.bonfire/worktrees/fix-auth",
      branch: "fix-auth",
    });

    const fleet = applyFleet(
      EMPTY_FLEET,
      create(FleetUpdateSchema, {
        rev: 1n,
        full: true,
        machines: [create(MachineSchema, { machineId: "m1", name: "my-mac", online: true })],
        envs: [env],
        sessions: [activeLeader, askSession, keptSession, removedSession],
        tasks: [task],
      }),
    );

    const snap = toSnapshot({
      fleet,
      sessions: new Map(),
      open: new Set(),
      placed: new Map(),
      startingSessions: new Set(["m1/runtime/claude:l1"]),
      hubName: "Firelink",
      connected: true,
      now: 100_000,
      caps: { ledger: true, userLeaders: true },
    });

    expect(snap.hub.caps.userLeaders).toBe(true);
    expect(snap.envs[0]).toMatchObject({
      caps: ["ledger", "folders", "worktrees"],
      agentPermissionModes: {
        claude: ["default", "acceptEdits", "plan"],
        codex: ["untrusted", "on-request", "never"],
      },
      agentSandboxModes: {
        codex: ["read-only", "workspace-write", "danger-full-access"],
      },
    });
    expect(snap.sessions.find((s) => s.id === "m1/runtime/claude:l1")).toMatchObject({
      userDriven: true,
      starting: true,
      worktree: {
        dir: "/home/me/app/.bonfire/worktrees/fix-auth",
        branch: "fix-auth",
        base: "main",
        repoRoot: "/home/me/app",
        state: "active",
      },
    });
    expect(snap.sessions.find((s) => s.id === "m1/runtime/claude:l2")?.worktree?.state).toBe("ask");
    expect(snap.sessions.find((s) => s.id === "m1/runtime/claude:l3")?.worktree?.state).toBe("kept");
    expect(snap.sessions.find((s) => s.id === "m1/runtime/claude:l4")?.worktree?.state).toBe("removed");
    expect(snap.tasks[0]?.branch).toBe("fix-auth");
  });
});

const agentCall = (seq: number, id: string, background: boolean) =>
  item(seq, {
    kind: ItemKind.TOOL_USE,
    role: Role.ASSISTANT,
    toolUseId: id,
    toolName: "Agent",
    toolKind: ToolKind.AGENT,
    toolSummary: "Summarize the parser",
    toolInput: JSON.stringify({ description: "Summarize the parser", subagent_type: "Explore", run_in_background: background }),
  });

describe("subagent rows (design-system 6)", () => {
  it("every Agent call is a subagent row, even before its first step, kept outside the fold", () => {
    const data = loaded([turn({ seqTo: 2n })], [agentCall(1, "toolu_a", false), item(2, { kind: ItemKind.TEXT, role: Role.ASSISTANT, text: "done" })]);
    const view = turnView(data.turns[0]!, data, 0);
    expect(view.blocks).toEqual([
      expect.objectContaining({ kind: "subagent", toolUseId: "toolu_a", task: "Summarize the parser", calls: [] }),
      expect.objectContaining({ kind: "text", text: "done" }),
    ]);
  });

  it("a background subagent keeps running after its turn, then finishes in place from the session's task list", () => {
    const data = loaded([turn({ seqTo: 2n })], [agentCall(1, "toolu_b", true), item(2, { kind: ItemKind.TEXT, role: Role.ASSISTANT, text: "started it" })]);
    const running = summary("claude:s1", {
      background: [
        {
          toolUseId: "toolu_b", taskId: "a1", kind: "agent", description: "Summarize the parser", state: "running", startedAtMs: 1_000n,
          agentType: "Explore", progress: "Running List repo structure", toolUses: 13, totalTokens: 90_232n,
        },
      ],
    });
    const fleet = fleetOf({ sessions: [running] });
    const row = sessionDetail(running, data, fleet, new Map(), true).turns[0]!.blocks[0];
    expect(row).toMatchObject({ kind: "subagent", state: "running", agentType: "Explore", progress: "Running List repo structure", toolUses: 13, totalTokens: 90_232, background: true });

    const done = summary("claude:s1", {
      background: [{ toolUseId: "toolu_b", taskId: "a1", kind: "agent", description: "Summarize the parser", state: "completed", startedAtMs: 1_000n, endedAtMs: 99_000n, agentType: "Explore", progress: "Running List repo structure" }],
    });
    const finished = sessionDetail(done, data, fleetOf({ sessions: [done] }), new Map(), true).turns[0]!.blocks[0];
    expect(finished).toMatchObject({ kind: "subagent", state: "done", endedAt: 99_000 });
    expect(finished).not.toHaveProperty("progress", "Running List repo structure");
  });

  it("the report handed back is the Agent call's result, in full, and the row is done", () => {
    const report = "## Findings\n\n" + "x".repeat(20_000);
    const data = loaded(
      [turn({ seqTo: 2n })],
      [agentCall(1, "toolu_c", true), item(2, { kind: ItemKind.TOOL_RESULT, role: Role.USER, toolUseId: "toolu_c", text: report })],
    );
    const row = turnView(data.turns[0]!, data, 0).blocks[0];
    expect(row).toMatchObject({ kind: "subagent", state: "done", result: report });
  });
});
