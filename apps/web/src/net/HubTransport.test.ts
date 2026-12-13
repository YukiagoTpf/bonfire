import { create } from "@bufbuild/protobuf";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import {
  DeletedSchema,
  DeviceRole,
  FleetUpdateSchema,
  ItemsPageSchema,
  KeeperReplySchema,
  LauncherListSchema,
  ModelListSchema,
  ModelOptionSchema,
  OkSchema,
  PersonaSchema,
  QueueActionResultSchema,
  SendResultSchema,
  SessionItemsSchema,
  SessionSnapshotSchema,
  TurnsPageSchema,
  WorktreeAction,
  FinishResultSchema,
  WorktreeResultSchema,
} from "@/protocol/bonfire/v1/client_pb";
import {
  FolderEntrySchema,
  FolderListSchema,
  LedgerEntrySchema,
  LedgerNoteKind,
  LedgerNoteSchema,
  LedgerNotesReplySchema,
  LedgerPageReplySchema,
  LedgerSource,
  LedgerUpdateSchema,
  FireKeeperSwapHandoff,
  FireKeeperSwapPhase,
  FireKeeperSwapStatusSchema,
  ProjectLocationSchema,
  ProjectSchema,
  TaskState as PTaskState,
} from "@/protocol/bonfire/v1/ledger_pb";
import {
  HubPluginAgentCallSchema,
  HubPluginApprovalPageSchema,
  HubPluginToolApprovalSchema,
} from "@/protocol/bonfire/v1/hub_plugins_pb";
import {
  InstalledPluginSchema,
  PluginApprovalSchema,
  PluginAuditEntrySchema,
  PluginAuditPageSchema,
  PluginManifestSchema,
  PluginReplySchema,
  PluginSecretStatusSchema,
  PluginStateSchema,
} from "@/protocol/bonfire/v1/plugins_pb";
import {
  Delivery,
  EnvSchema,
  EnvStatus,
  HandoffSchema,
  HandoffState,
  HostProblemKind,
  HostProblemSchema,
  InteractionSchema,
  InteractionState,
  ItemSchema,
  LauncherSchema,
  MachineSchema,
  Refusal,
  SendRefusalSchema,
  SessionRefSchema,
  SessionRole,
  SessionState,
  SessionSummarySchema,
  TurnSchema,
  TurnState,
} from "@/protocol/bonfire/v1/types_pb";

import { RUNTIME_DISABLED_MESSAGE } from "@/model/machine";
import {
  ConflictError,
  HostUnavailableError,
  HubPluginDecideLostError,
  InteractionUnconfirmedError,
  MaybeDoneError,
  PluginApprovalExpiredError,
  SCREEN_UNRECOGNIZED_MESSAGE,
  ScreenUnrecognizedError,
  failureText,
  putBack,
} from "@/model/transport";

import { CAPABILITIES, HubTransport } from "./HubTransport";
import { socketFactory, type FakeSocket } from "./testing";

const ref = (sessionId: string) => create(SessionRefSchema, { machineId: "m1", envId: "native", sessionId });
const KEY = "m1/native/claude:a";

function setup(fetchMock?: typeof fetch) {
  const { sockets, make } = socketFactory();
  const rejected: number[] = [];
  const t = new HubTransport({
    url: "wss://hub.example.com/v1/client",
    deviceId: "dev1",
    hubName: "Firelink",
    appVersion: "dev",
    socket: make,
    fetch: fetchMock,
    random: () => 0,
    visible: () => true,
    onRejected: (c) => rejected.push(c),
  });
  t.start();
  return { t, sockets, rejected, last: () => sockets.at(-1)! };
}

const flush = () => vi.advanceTimersByTimeAsync(0);

/** Says welcome, answers the fleet subscription and pushes one session. */
async function online(s: FakeSocket, sessions = [create(SessionSummarySchema, { ref: ref("claude:a"), agent: "claude", title: "Fix it", workspaceName: "acme-api" })], rev = 5n) {
  await s.welcome();
  await flush();
  s.okAll("subscribe");
  s.push({ case: "fleetUpdate", value: create(FleetUpdateSchema, { rev, full: true, sessions }) });
  await flush();
}

const lastBody = (s: FakeSocket, kind: Parameters<FakeSocket["requests"]>[0]) => s.requests(kind).at(-1)!.body.value as never;

function runtimeEnv(machineId: string, envId = "runtime") {
  return create(EnvSchema, {
    machineId,
    envId,
    name: envId,
    hostKind: "runtime",
    status: EnvStatus.ONLINE,
    caps: ["folders", "ledger"],
  });
}

async function pushEnvs(s: FakeSocket, envs: ReturnType<typeof runtimeEnv>[]) {
  s.push({ case: "fleetUpdate", value: create(FleetUpdateSchema, { rev: 6n, envs }) });
  await flush();
}

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

describe("HubTransport", () => {
  it("starts a session in the chosen environment and reports a written request as uncertain if its reply is lost", async () => {
    const { t, last } = setup();
    await online(last());
    const started = t.startSession({ machineId: "m1", envId: "runtime", launcher: "claude", cwd: "/home/me/project" });
    const result = expect(started).rejects.toBeInstanceOf(MaybeDoneError);
    await flush();
    expect(lastBody(last(), "startSession")).toMatchObject({ machineId: "m1", envId: "runtime", role: SessionRole.UNSPECIFIED, requestId: expect.stringMatching(/.+/), effectId: "" });
    last().serverClose(1006);
    await result;
    await vi.advanceTimersByTimeAsync(1_000);
    await online(last());
    expect(last().requests("startSession")).toHaveLength(0);
  });

  it("subscribes to the fleet after hello, says it is in front, and shows the sessions", async () => {
    const { t, last } = setup();
    await online(last());
    expect(last().requests("clientState")).toHaveLength(1);
    expect(lastBody(last(), "subscribe")).toMatchObject({ topic: "fleet", since: 0n });
    expect(t.getSnapshot().sessions.map((s) => s.id)).toEqual([KEY]);
    expect(t.getSnapshot().hub).toMatchObject({ name: "Firelink", connected: true });
  });

  it("follows a watched session and picks up from where it was after a drop", async () => {
    const { t, last } = setup();
    await online(last());
    const unwatch = t.watch(KEY);
    await flush();
    expect(lastBody(last(), "subscribe")).toMatchObject({ topic: `session/${KEY}`, since: 0n, history: "", lazyImages: true });
    last().okAll("subscribe");
    last().push({ case: "sessionSnapshot", value: create(SessionSnapshotSchema, { session: ref("claude:a"), history: "h1", turns: [create(TurnSchema, { turnId: "t1", seqFrom: 1n, seqTo: 7n, prompt: "go" })] }) });
    await vi.advanceTimersByTimeAsync(200);
    expect(t.getSnapshot().details[KEY]!.turns.map((x) => x.id)).toEqual(["t1"]);

    last().serverClose(1006);
    await vi.advanceTimersByTimeAsync(1_000);
    await last().welcome();
    await flush();
    const subs = last().requests("subscribe").map((r) => r.body.value as { topic: string; since: bigint; history: string });
    expect(subs).toEqual(expect.arrayContaining([expect.objectContaining({ topic: "fleet", since: 5n }), expect.objectContaining({ topic: `session/${KEY}`, since: 7n, history: "h1" })]));

    unwatch();
    expect(lastBody(last(), "unsubscribe")).toMatchObject({ topic: `session/${KEY}` });
  });

  it("sends a message once, with an id to keep it from being typed twice", async () => {
    const { t, last } = setup();
    await online(last());
    const sent = t.send(KEY, "hello", "steer");
    await flush();
    const req = last().requests("sendMessage")[0]!;
    // Idle: a new turn; how it lands while busy does not apply.
    expect(req.body.value).toMatchObject({ text: "hello", delivery: "" });
    expect((req.body.value as { clientMsgId: string }).clientMsgId).toMatch(/^[0-9a-f-]{36}$/u);
    last().reply(req.id, { case: "sendResult", value: create(SendResultSchema, { delivery: Delivery.YES }) });
    await expect(sent).resolves.toBeUndefined();
  });

  it("posts a Blob in the browser and sends the returned file in an attachment-only message", async () => {
    const blobId = "0123456789abcdef0123456789abcdef";
    const http = vi.fn<typeof fetch>().mockResolvedValue(Response.json({
      blob_id: blobId, name: "my_notes.txt", mime: "text/plain", size: 5,
    }, { status: 201 }));
    const { t, last } = setup(http);
    await online(last());
    const blob = new Blob(["hello"], { type: "text/plain" });
    const signal = new AbortController().signal;
    expect(t.canUpload(KEY)).toBe(true);
    const uploaded = await t.upload(KEY, blob, "my notes.txt", signal);
    expect(http).toHaveBeenCalledWith("/v1/uploads?session=m1%2Fnative%2Fclaude%3Aa&name=my+notes.txt", {
      method: "POST", credentials: "same-origin", headers: { "Content-Type": "text/plain" }, body: blob, signal,
    });
    expect(uploaded).toEqual({ blobId, name: "my_notes.txt", mime: "text/plain", size: 5 });

    const sent = t.send(KEY, "", undefined, "draft-id", [uploaded]);
    await flush();
    expect(lastBody(last(), "sendMessage")).toMatchObject({
      text: "", clientMsgId: "draft-id", attachments: [{ ...uploaded, size: 5n }],
    });
    last().reply(last().requests("sendMessage")[0]!.id, { case: "sendResult", value: create(SendResultSchema, { delivery: Delivery.YES }) });
    await expect(sent).resolves.toBeUndefined();
    t.stop();
  });

  it("streams the desktop upload through the relative protocol URL", async () => {
    const http = vi.fn<typeof fetch>().mockResolvedValue(Response.json({
      blob_id: "0123456789abcdef0123456789abcdef", name: "notes.txt", mime: "application/octet-stream", size: 5,
    }, { status: 201 }));
    const { t } = setup(http);
    vi.stubGlobal("window", { bonfireDesktop: {} });
    try {
      await t.upload(KEY, new Blob(["hello"]), "notes.txt");
      const [url, init] = http.mock.calls[0]!;
      expect(String(url)).toMatch(/^\/v1\/uploads\?/u);
      expect(init).toMatchObject({
        method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/octet-stream" },
        duplex: "half", body: expect.any(ReadableStream),
      });
      expect(await new Response(init?.body).text()).toBe("hello");
    } finally {
      vi.unstubAllGlobals();
      t.stop();
    }
  });

  it.each([
    [413, "文件太大"],
    [507, "文件区满了"],
    [503, "电脑离线了"],
    [502, "文件没传到"],
    [404, "会话或文件区不可用"],
    [403, "没有上传权限"],
  ])("explains upload HTTP %s", async (status, message) => {
    const { t } = setup(async () => new Response(null, { status }));
    await expect(t.upload(KEY, new Blob(), "notes.txt")).rejects.toThrow(message);
    t.stop();
  });

  it("while it works, the delivery the user picked goes along", async () => {
    const { t, last } = setup();
    await online(last(), [create(SessionSummarySchema, { ref: ref("claude:a"), agent: "claude", state: SessionState.WORKING })]);
    void t.send(KEY, "also this", "steer").catch(() => undefined);
    await flush();
    expect(lastBody(last(), "sendMessage")).toMatchObject({ delivery: "steer" });
  });

  it("rejects with the reason in the user's words", async () => {
    const { t, last } = setup();
    await online(last());
    const sent = t.interrupt(KEY);
    await flush();
    last().replyError(last().requests("interrupt")[0]!.id, "env_offline");
    await expect(sent).rejects.toThrow("那台电脑离线了");
  });

  it("maps the queue, the stop and ending a Leader to their requests", async () => {
    const { t, last } = setup();
    await online(last(), [create(SessionSummarySchema, { ref: ref("claude:a"), agent: "claude", role: SessionRole.LEADER, queued: ["one", "two"] })]);
    const queuedId = t.getSnapshot().details[KEY]!.queued[1]!.id;
    void t.withdrawQueued(KEY, queuedId).catch(() => undefined);
    void t.stopTask(KEY, "toolu_1").catch(() => undefined);
    void t.endSession(KEY).catch(() => undefined);
    await flush();
    expect(lastBody(last(), "queueAction")).toMatchObject({ index: 1, text: "two", action: 2 });
    expect(lastBody(last(), "stopBackgroundTask")).toMatchObject({ toolUseId: "toolu_1", all: false });
    expect(last().requests("stopTeam")).toHaveLength(1);
    expect(last().requests("endSession")).toHaveLength(0);
  });

  it("sends TakeOver for a worker when teams cap is present and maps SessionSummary.takenOver", async () => {
    const { t, last } = setup();
    const sock = last();
    await sock.welcome("Firelink", { role: DeviceRole.OWNER, capabilities: ["teams"] });
    await flush();
    sock.okAll("subscribe");
    const workerKey = "m1/native/codex:w1";
    sock.push({
      case: "fleetUpdate",
      value: create(FleetUpdateSchema, {
        rev: 6n,
        full: true,
        sessions: [
          create(SessionSummarySchema, {
            ref: ref("codex:w1"),
            agent: "codex",
            role: SessionRole.WORKER,
            takenOver: false,
          }),
        ],
      }),
    });
    await flush();
    expect(t.getSnapshot().sessions.find((s) => s.id === workerKey)?.takenOver).toBeUndefined();

    const p = t.takeOver(workerKey);
    await flush();
    expect(lastBody(sock, "takeOver")).toMatchObject({ session: { machineId: "m1", envId: "native", sessionId: "codex:w1" } });
    sock.okAll("takeOver");
    await p;

    // Hub pushes updated summary with taken_over = true -> reflected on SessionView.takenOver.
    sock.push({
      case: "fleetUpdate",
      value: create(FleetUpdateSchema, {
        rev: 7n,
        full: true,
        sessions: [
          create(SessionSummarySchema, {
            ref: ref("codex:w1"),
            agent: "codex",
            role: SessionRole.WORKER,
            takenOver: true,
          }),
        ],
      }),
    });
    await flush();
    expect(t.getSnapshot().sessions.find((s) => s.id === workerKey)?.takenOver).toBe(true);
  });

  it("asks a project's Keeper on the computer where it runs", async () => {
    const { t, last } = setup();
    const keeper = create(SessionSummarySchema, { ref: ref("claude:k"), agent: "claude", role: SessionRole.KEEPER, workspaceName: "acme-api" });
    await online(last(), [keeper]);
    await pushEnvs(last(), [runtimeEnv("m1")]);
    void t.askKeeper("acme-api", "ship it").catch(() => undefined);
    await flush();
    expect(lastBody(last(), "askKeeper")).toMatchObject({ project: "acme-api", projectId: "", machineId: "m1", envId: "runtime", text: "ship it", requestId: expect.stringMatching(/.+/) });
  });

  it("sets AskKeeper.projectId for canonical projects on ledger hubs and disambiguates same-named projects", async () => {
    const { t, last } = setup();
    const sock = last();
    await sock.welcome("Firelink", { role: DeviceRole.OWNER, capabilities: ["runtime", "ledger"] });
    await flush();
    sock.okAll("subscribe");
    const projA = create(ProjectSchema, {
      id: "dir:m1:native:/home/me/a/app",
      name: "app",
      keys: ["dir:m1:native:/home/me/a/app"],
      locations: [create(ProjectLocationSchema, { machineId: "m1", envId: "native", dir: "/home/me/a/app" })],
    });
    const projB = create(ProjectSchema, {
      id: "dir:m2:native:/home/me/b/app",
      name: "app",
      keys: ["dir:m2:native:/home/me/b/app"],
      locations: [create(ProjectLocationSchema, { machineId: "m2", envId: "native", dir: "/home/me/b/app" })],
    });
    const keeperA = create(SessionSummarySchema, {
      ref: ref("claude:ka"),
      agent: "claude",
      role: SessionRole.KEEPER,
      workspaceName: "app",
      projectId: projA.id,
      cwd: "/home/me/a/app",
    });
    sock.push({
      case: "fleetUpdate",
      value: create(FleetUpdateSchema, { rev: 5n, full: true, projects: [projA, projB], sessions: [keeperA] }),
    });
    await flush();
    await pushEnvs(sock, [runtimeEnv("m1"), runtimeEnv("m2")]);

    // Asking projB routes by canonical projectId and projB's location rather than projA's same-named session.
    void t.askKeeper(projB.id, "start b").catch(() => undefined);
    await flush();
    expect(lastBody(sock, "askKeeper")).toMatchObject({
      project: "app",
      projectId: projB.id,
      machineId: "m2",
      envId: "runtime",
      cwd: "/home/me/b/app",
      text: "start b",
    });

    // Asking projA sends projA's canonical projectId and its running Keeper.
    void t.askKeeper(projA.id, "ask a").catch(() => undefined);
    await flush();
    expect(lastBody(sock, "askKeeper")).toMatchObject({
      project: "app",
      projectId: projA.id,
      machineId: "m1",
      envId: "runtime",
      cwd: "",
      text: "ask a",
    });

    t.stop();
  });

  // The desktop started a Keeper for a project without one and then could not open it: the reply names the Keeper.
  it("starts a project's Keeper and resolves with it, already in the fleet", async () => {
    const { t, last } = setup();
    const solo = create(SessionSummarySchema, { ref: ref("claude:s"), agent: "claude", role: SessionRole.UNSPECIFIED, workspaceName: "acme-api", cwd: "/home/me/acme-api" });
    await online(last(), [solo]);
    await pushEnvs(last(), [runtimeEnv("m1")]);
    const asked = t.askKeeper("acme-api", "ship it");
    await flush();
    expect(lastBody(last(), "askKeeper")).toMatchObject({ project: "acme-api", machineId: "m1", envId: "runtime", cwd: "/home/me/acme-api" });
    const keeper = create(SessionSummarySchema, { ref: ref("claude:k-new"), agent: "claude", role: SessionRole.KEEPER, workspaceName: "acme-api" });
    last().reply(last().requests("askKeeper").at(-1)!.id, { case: "keeperReply", value: create(KeeperReplySchema, { keeper, started: true }) });
    const id = await asked;
    expect(id).toBe("m1/native/claude:k-new");
    expect(t.getSnapshot().sessions.find((s) => s.id === id)?.role).toBe("keeper");
  });

  it("refuses to start a Keeper without a runtime instead of sending a herdr env", async () => {
    const { t, last } = setup();
    const solo = create(SessionSummarySchema, { ref: ref("claude:s"), agent: "claude", role: SessionRole.UNSPECIFIED, workspaceName: "acme-api", cwd: "/home/me/acme-api" });
    await online(last(), [solo]);
    await expect(t.askKeeper("acme-api", "ship it")).rejects.toThrow(RUNTIME_DISABLED_MESSAGE);
    expect(last().requests("askKeeper")).toHaveLength(0);
    t.stop();
  });

  it("says connected through a short drop, and not after 5 s", async () => {
    const { t, last } = setup();
    await online(last());
    last().serverClose(1006);
    await vi.advanceTimersByTimeAsync(500);
    expect(t.getSnapshot().hub.connected).toBe(true);
    await vi.advanceTimersByTimeAsync(5_000);
    // Dialled again by now, still no welcome: what shows is from when the hub last spoke.
    expect(t.getSnapshot().hub.connected).toBe(false);
    expect(t.getSnapshot().hub.cachedAt).toBeGreaterThan(0);
  });

  it("hands a final close code on, and stops", async () => {
    const { last, rejected, sockets } = setup();
    await online(last());
    last().serverClose(4410);
    expect(rejected).toEqual([4410]);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(sockets).toHaveLength(1);
  });

  it("a session ended elsewhere leaves the snapshot", async () => {
    const { t, last } = setup();
    await online(last());
    last().push({ case: "fleetUpdate", value: create(FleetUpdateSchema, { rev: 6n, deleted: [create(DeletedSchema, { kind: "session", key: KEY })] }) });
    await flush();
    expect(t.getSnapshot().sessions).toEqual([]);
  });

  // H3: one id per draft, so a retry is not typed twice; a written request that got no answer may have gone through.
  it("sends with the caller's message id, and a lost answer says it may have gone through", async () => {
    const { t, last } = setup();
    await online(last());
    const sent = t.send(KEY, "hello", undefined, "draft-1");
    await flush();
    expect(lastBody(last(), "sendMessage")).toMatchObject({ clientMsgId: "draft-1" });
    const seen = expect(sent).rejects.toThrow(/可能已经发出去/u);
    last().serverClose(1006);
    await seen;
    await expect(sent.catch((e: unknown) => e instanceof MaybeDoneError)).resolves.toBe(true);
    await expect(sent.catch((e: Error) => e.message)).resolves.not.toMatch(/再点一次/u);
  });

  // M3: the hub may start a Keeper first; iOS waits 60 s. H3: a lost answer is not 「再点一次」.
  it("waits 60 s for a Keeper, and a lost answer says to look before asking again", async () => {
    const { t, last } = setup();
    const keeper = create(SessionSummarySchema, { ref: ref("claude:k"), agent: "claude", role: SessionRole.KEEPER, workspaceName: "acme-api" });
    await online(last(), [keeper]);
    let settled = false;
    const asked = t.askKeeper("acme-api", "ship it").finally(() => {
      settled = true;
    });
    const said = asked.catch((e: Error) => e.message);
    await vi.advanceTimersByTimeAsync(41_000);
    expect(settled).toBe(false);
    await vi.advanceTimersByTimeAsync(20_000);
    expect(await said).toMatch(/可能已经交给/u);
  });

  // L1: the newest turns' details first: those are on screen.
  it("fetches the items of the newest turns first", async () => {
    const { t, last } = setup();
    await online(last());
    t.watch(KEY);
    await flush();
    last().okAll("subscribe");
    const turns = [create(TurnSchema, { turnId: "a", seqFrom: 1n, seqTo: 4n }), create(TurnSchema, { turnId: "b", seqFrom: 5n, seqTo: 9n }), create(TurnSchema, { turnId: "c", seqFrom: 10n, seqTo: 12n })];
    last().push({ case: "sessionSnapshot", value: create(SessionSnapshotSchema, { session: ref("claude:a"), history: "h1", turns, toSeq: 12n }) });
    last().push({ case: "sessionItems", value: create(SessionItemsSchema, { session: ref("claude:a"), fromSeq: 10n, toSeq: 12n, backlog: true, items: [10n, 11n, 12n].map((seq) => create(ItemSchema, { seq })) }) });
    await vi.advanceTimersByTimeAsync(300);
    expect(last().requests("itemsRequest")[0]?.body.value).toMatchObject({ seqFrom: 5n, seqTo: 9n });
  });

  // L7: a session nobody shows any more is not drawn from turns that stopped updating.
  it("shows no stale turns for a session no longer watched", async () => {
    const { t, last } = setup();
    await online(last());
    const unwatch = t.watch(KEY);
    await flush();
    last().okAll("subscribe");
    last().push({ case: "sessionSnapshot", value: create(SessionSnapshotSchema, { session: ref("claude:a"), history: "h1", turns: [create(TurnSchema, { turnId: "t1", seqFrom: 1n, seqTo: 3n, state: TurnState.RUNNING })] }) });
    await vi.advanceTimersByTimeAsync(200);
    expect(t.getSnapshot().details[KEY]!.turns.map((x) => x.state)).toEqual(["running"]);
    unwatch();
    await flush();
    expect(t.getSnapshot().details[KEY]!.turns).toEqual([]);
    // Watched again, it still picks up from where it was.
    t.watch(KEY);
    await flush();
    expect(lastBody(last(), "subscribe")).toMatchObject({ topic: `session/${KEY}`, since: 3n, history: "h1" });
  });

  // Round 2, 1: typed halfway is not 「没发出去」: the box must not invite a resend.
  it("a send that may have been typed (delivery unknown) is a MaybeDoneError, refused or answered", async () => {
    const { t, last } = setup();
    await online(last());
    const refused = t.send(KEY, "one", undefined, "d1");
    await flush();
    last().replyError(last().requests("sendMessage")[0]!.id, "refused", "typing failed", {
      inFlight: true,
      detail: { case: "refusal", value: create(SendRefusalSchema, { delivery: Delivery.UNKNOWN, refusal: Refusal.UNSPECIFIED }) },
    });
    await expect(refused.catch((e: unknown) => e instanceof MaybeDoneError && e.message)).resolves.toMatch(/可能已经发出去/u);
    const answered = t.send(KEY, "two", undefined, "d2");
    await flush();
    last().reply(last().requests("sendMessage")[1]!.id, { case: "sendResult", value: create(SendResultSchema, { delivery: Delivery.UNKNOWN }) });
    await expect(answered.catch((e: unknown) => e instanceof MaybeDoneError && e.message)).resolves.toMatch(/可能已经发出去/u);
  });

  // Review round 2, L1: 「nothing was typed」 is not a success, so nothing marks the question answered; the words may go again.
  it("a send answered with delivery none is a plain failure, not a maybe", async () => {
    const { t, last } = setup();
    await online(last());
    const none = t.send(KEY, "one", undefined, "d1");
    await flush();
    last().reply(last().requests("sendMessage")[0]!.id, { case: "sendResult", value: create(SendResultSchema, { delivery: Delivery.NONE }) });
    const e = await none.then(
      () => undefined,
      (err: unknown) => err,
    );
    expect(e).toBeInstanceOf(Error);
    expect(e).not.toBeInstanceOf(MaybeDoneError);
  });

  it("maps NOT_SUBMITTED and NOT_CONFIRMED send refusals to SendUnconfirmedError and sends retryOf", async () => {
    const { t, last } = setup();
    await online(last());

    const notSubmitted = t.send(KEY, "first try", undefined, "m-1");
    await flush();
    last().replyError(last().requests("sendMessage")[0]!.id, "refused", "submit not verified", {
      detail: { case: "refusal", value: create(SendRefusalSchema, { delivery: Delivery.UNKNOWN, refusal: Refusal.NOT_SUBMITTED, draft: "first try" }) },
    });
    const err1 = await notSubmitted.catch((err: unknown) => err);
    expect(err1).toMatchObject({ name: "SendUnconfirmedError", reason: "not_submitted", draft: "first try" });

    const notConfirmed = t.send(KEY, "retry try", undefined, "m-2", [], { retryOf: "m-1" });
    await flush();
    const req2 = last().requests("sendMessage")[1]!;
    expect(req2.body.value).toMatchObject({ clientMsgId: "m-2", retryOf: "m-1" });
    last().replyError(req2.id, "refused", "submit could not be confirmed", {
      detail: { case: "refusal", value: create(SendRefusalSchema, { delivery: Delivery.UNKNOWN, refusal: Refusal.NOT_CONFIRMED }) },
    });
    const err2 = await notConfirmed.catch((err: unknown) => err);
    expect(err2).toMatchObject({ name: "SendUnconfirmedError", reason: "not_confirmed" });
  });

  it("maps DIALOG_OPEN + screenUnrecognized to ScreenUnrecognizedError, sends sendAnyway, and leaves plain DIALOG_OPEN unchanged", async () => {
    const { t, last } = setup();
    await online(last());

    const unrecognized = t.send(KEY, "continue", undefined, "m-u1");
    await flush();
    const req1 = last().requests("sendMessage")[0]!;
    expect(req1.body.value).toMatchObject({ clientMsgId: "m-u1", sendAnyway: false });
    last().replyError(req1.id, "refused", "screen unrecognized", {
      detail: {
        case: "refusal",
        value: create(SendRefusalSchema, {
          delivery: Delivery.NONE,
          refusal: Refusal.DIALOG_OPEN,
          screenUnrecognized: true,
        }),
      },
    });
    const err1 = await unrecognized.catch((err: unknown) => err);
    expect(err1).toBeInstanceOf(ScreenUnrecognizedError);
    expect(err1).not.toBeInstanceOf(MaybeDoneError);
    expect(putBack(err1)).toBe(true);
    expect(failureText("没发出去", err1)).toBe(SCREEN_UNRECOGNIZED_MESSAGE);

    const anyway = t.send(KEY, "continue", undefined, "m-u2", [], { sendAnyway: true });
    await flush();
    const req2 = last().requests("sendMessage")[1]!;
    expect(req2.body.value).toMatchObject({ clientMsgId: "m-u2", sendAnyway: true });
    last().reply(req2.id, { case: "sendResult", value: create(SendResultSchema, { delivery: Delivery.YES }) });
    await expect(anyway).resolves.toBeUndefined();

    const plainDialog = t.send(KEY, "blocked", undefined, "m-u3");
    await flush();
    const req3 = last().requests("sendMessage")[2]!;
    last().replyError(req3.id, "refused", "dialog open", {
      detail: {
        case: "refusal",
        value: create(SendRefusalSchema, {
          delivery: Delivery.NONE,
          refusal: Refusal.DIALOG_OPEN,
          screenUnrecognized: false,
        }),
      },
    });
    const err3 = await plainDialog.catch((err: unknown) => err);
    expect(err3).toBeInstanceOf(Error);
    expect(err3).not.toBeInstanceOf(ScreenUnrecognizedError);
    expect(failureText("没发出去", err3)).toBe("没发出去：终端里有对话框挡着，先处理它");
  });

  it("maps Refusal.NOT_CONFIRMED on question answer to InteractionUnconfirmedError and sends picked label + note text", async () => {
    const { t, last } = setup();
    await online(last());
    last().push({
      case: "fleetUpdate",
      value: create(FleetUpdateSchema, {
        rev: 6n,
        interactions: [
          create(InteractionSchema, {
            id: "ix-q1",
            session: ref("claude:a"),
            state: InteractionState.PENDING,
            content: {
              case: "question",
              value: {
                questions: [
                  {
                    id: "q1",
                    question: "选哪种排法？",
                    options: [
                      { label: "留在电脑下 (Recommended)", preview: "my-mac\n  bonfire" },
                      { label: "其他会话提到顶层", preview: "其他会话" },
                    ],
                  },
                ],
              },
            },
          }),
        ],
      }),
    });
    await flush();

    const p = t.respond(KEY, "ix-q1", {
      kind: "answer",
      text: "留在电脑下、先保留图标",
      answers: [{ picked: ["留在电脑下"], own: "先保留图标" }],
    });
    await flush();
    const req = last().requests("resolveInteraction")[0]!;
    expect(req.body.value).toMatchObject({
      interactionId: "ix-q1",
      resolution: {
        decision: {
          case: "answers",
          value: {
            answers: [{ questionId: "q1", selected: ["留在电脑下 (Recommended)"], text: "先保留图标" }],
          },
        },
      },
    });
    last().replyError(req.id, "refused", "screen did not confirm", {
      detail: { case: "refusal", value: create(SendRefusalSchema, { delivery: Delivery.NONE, refusal: Refusal.NOT_CONFIRMED }) },
    });
    const err = await p.catch((e: unknown) => e);
    expect(err).toBeInstanceOf(InteractionUnconfirmedError);
    expect((err as Error).message).toBe("没答上，去终端看看");
    expect(failureText("没回答成", err)).toBe("没答上，去终端看看");
  });

  it("lists models only on demand via ListModels, never on watch, and maps descriptions and relaunch", async () => {
    const { t, last } = setup();
    await online(last(), [create(SessionSummarySchema, { ref: ref("claude:a"), agent: "claude", model: "claude-opus-5-5[1m]", cwd: "/home/me/app", launcher: "claude", workspaceName: "acme-api", permissionMode: "acceptEdits" })]);
    t.watch(KEY);
    await flush();
    last().okAll("subscribe");
    await flush();
    expect(last().requests("listModels")).toHaveLength(0);

    const pending = t.listModels(KEY);
    await flush();
    const req = last().requests("listModels")[0]!;
    expect(req.body.value).toMatchObject({ session: ref("claude:a") });
    last().reply(req.id, {
      case: "modelList",
      value: create(ModelListSchema, {
        models: [
          create(ModelOptionSchema, { label: "claude-opus-5-5[1m]", description: "Most capable", current: true }),
          create(ModelOptionSchema, { label: "gw/claude-sonnet-5-5", description: "Fast gateway", relaunch: true }),
        ],
      }),
    });
    await expect(pending).resolves.toEqual([
      { value: "claude-opus-5-5[1m]", description: "Most capable", current: true },
      { value: "gw/claude-sonnet-5-5", description: "Fast gateway", relaunch: true },
    ]);

    // A drop while reading models is retryable, not a MaybeDoneError.
    const dropped = t.listModels(KEY);
    await flush();
    last().serverClose(1006);
    const err = await dropped.then(
      () => undefined,
      (e: unknown) => e,
    );
    expect(err).toBeInstanceOf(Error);
    expect(err).not.toBeInstanceOf(MaybeDoneError);
  });

  it("relaunches a session when switching to a relaunch model", async () => {
    const { t, last } = setup();
    await online(last(), [create(SessionSummarySchema, { ref: ref("claude:a"), agent: "claude", model: "claude-opus-5-5", cwd: "/home/me/app", launcher: "claude", workspaceName: "acme-api", permissionMode: "acceptEdits" })]);
    const switched = t.setOption(KEY, "model", "gw/claude-sonnet-5-5", { relaunch: true });
    await flush();
    const endReq = last().requests("endSession")[0]!;
    expect(endReq.body.value).toMatchObject({ session: ref("claude:a"), closePane: true });
    last().okAll("endSession");
    await flush();
    const startReq = last().requests("startSession")[0]!;
    expect(startReq.body.value).toMatchObject({
      machineId: "m1",
      envId: "native",
      cwd: "/home/me/app",
      launcher: "claude",
      workspace: "acme-api",
      resumeAgentSessionId: "claude:a",
      model: "gw/claude-sonnet-5-5",
      permissionMode: "acceptEdits",
    });
    last().okAll("startSession");
    await expect(switched).resolves.toBeUndefined();
  });

  it("pages earlier turns and their items on demand via loadEarlier", async () => {
    const { t, last } = setup();
    await online(last());
    t.watch(KEY);
    await flush();
    last().okAll("subscribe");
    const t2 = create(TurnSchema, { turnId: "t20", seqFrom: 20n, seqTo: 22n, prompt: "second" });
    last().push({ case: "sessionSnapshot", value: create(SessionSnapshotSchema, { session: ref("claude:a"), history: "h1", turns: [t2], toSeq: 22n }) });
    last().push({ case: "sessionItems", value: create(SessionItemsSchema, { session: ref("claude:a"), fromSeq: 20n, toSeq: 22n, backlog: true, items: [20n, 21n, 22n].map((seq) => create(ItemSchema, { seq })) }) });
    await vi.advanceTimersByTimeAsync(200);
    expect(t.getSnapshot().details[KEY]!.hasEarlier).toBe(true);

    // Concurrent calls deduplicate to one TurnsPageRequest.
    const p1 = t.loadEarlier(KEY);
    const p2 = t.loadEarlier(KEY);
    await flush();
    expect(last().requests("turnsPageRequest")).toHaveLength(1);
    const pageReq = last().requests("turnsPageRequest")[0]!;
    expect(pageReq.body.value).toMatchObject({ session: ref("claude:a"), beforeTurnId: "t20", limit: 20 });
    const t1 = create(TurnSchema, { turnId: "t1", seqFrom: 1n, seqTo: 3n, prompt: "first" });
    last().reply(pageReq.id, { case: "turnsPage", value: create(TurnsPageSchema, { history: "h1", turns: [t1], hasMore: false }) });
    await flush();

    // Items for the older turn are fetched on demand too.
    const itemReq = last().requests("itemsRequest").at(-1)!;
    expect(itemReq.body.value).toMatchObject({ seqFrom: 1n, seqTo: 3n });
    last().reply(itemReq.id, { case: "itemsPage", value: create(ItemsPageSchema, { history: "h1", items: [1n, 2n, 3n].map((seq) => create(ItemSchema, { seq })), toSeq: 3n, moreAfter: false }) });
    await Promise.all([p1, p2]);
    await flush();
    expect(t.getSnapshot().details[KEY]!.turns.map((x) => x.id)).toEqual(["t1", "t20"]);
    expect(t.getSnapshot().details[KEY]!.hasEarlier).toBeFalsy();
  });

  it("pages remaining items beyond the eager 6 pages via loadEarlier", async () => {
    const { t, last } = setup();
    await online(last());
    t.watch(KEY);
    await flush();
    last().okAll("subscribe");
    // 8 turns, each missing items: initial eager fetch stops after 6 pages.
    const turns = Array.from({ length: 8 }, (_, i) => create(TurnSchema, { turnId: `t${i + 1}`, seqFrom: BigInt(i * 2 + 1), seqTo: BigInt(i * 2 + 2), prompt: `p${i + 1}` }));
    last().push({ case: "sessionSnapshot", value: create(SessionSnapshotSchema, { session: ref("claude:a"), history: "h1", turns, toSeq: 16n }) });
    await vi.advanceTimersByTimeAsync(200);
    // Answer the 6 eager item requests one by one.
    for (let k = 0; k < 6; k++) {
      await flush();
      const req = last().requests("itemsRequest")[k]!;
      const { seqFrom, seqTo } = req.body.value as { seqFrom: bigint; seqTo: bigint };
      last().reply(req.id, {
        case: "itemsPage",
        value: create(ItemsPageSchema, { history: "h1", items: [create(ItemSchema, { seq: seqFrom }), create(ItemSchema, { seq: seqTo })], toSeq: seqTo, moreAfter: false }),
      });
    }
    await flush();
    expect(last().requests("itemsRequest")).toHaveLength(6);
    expect(t.getSnapshot().details[KEY]!.hasEarlier).toBe(true);

    // Calling loadEarlier fetches the remaining 2 turns' items.
    const done = t.loadEarlier(KEY);
    for (let k = 6; k < 8; k++) {
      await flush();
      const req = last().requests("itemsRequest")[k]!;
      const { seqFrom, seqTo } = req.body.value as { seqFrom: bigint; seqTo: bigint };
      last().reply(req.id, {
        case: "itemsPage",
        value: create(ItemsPageSchema, { history: "h1", items: [create(ItemSchema, { seq: seqFrom }), create(ItemSchema, { seq: seqTo })], toSeq: seqTo, moreAfter: false }),
      });
    }
    await done;
    await flush();
    expect(last().requests("itemsRequest")).toHaveLength(8);
    expect(t.getSnapshot().details[KEY]!.hasEarlier).toBeFalsy();
  });

  it("withdrawQueued returns the full text from QueueActionResult and explains invalid withdraw", async () => {
    const { t, last } = setup();
    await online(last(), [create(SessionSummarySchema, { ref: ref("claude:a"), agent: "claude", queued: ["short preview"] })]);
    const queuedId = t.getSnapshot().details[KEY]!.queued[0]!.id;

    const taken = t.withdrawQueued(KEY, queuedId);
    await flush();
    const req = last().requests("queueAction")[0]!;
    last().reply(req.id, { case: "queueActionResult", value: create(QueueActionResultSchema, { text: "full withdrawn text beyond summary" }) });
    await expect(taken).resolves.toBe("full withdrawn text beyond summary");

    const invalid = t.withdrawQueued(KEY, queuedId);
    await flush();
    last().replyError(last().requests("queueAction")[1]!.id, "invalid");
    await expect(invalid).rejects.toThrow("排队里还有电脑上打的消息，没法只撤这一条");
  });

  it("gates ledger subscriptions on hub capability, subscribes/refetches on reconnect, and handles merged_into and refetch", async () => {
    const { t, last } = setup();
    // Announce ledger capability in hello, receive ledger in Welcome.
    await last().welcome("Firelink", { capabilities: ["runtime", "terminal", "teams", "ledger"], role: DeviceRole.OWNER });
    await flush();
    expect(lastBody(last(), "clientHello")).toMatchObject({ capabilities: expect.arrayContaining(["ledger"]) });
    expect(t.getSnapshot().hub.caps.ledger).toBe(true);
    expect(t.getSnapshot().hub.role).toBe("owner");
    last().okAll("subscribe");
    last().push({
      case: "fleetUpdate",
      value: create(FleetUpdateSchema, { rev: 1n, full: true, projects: [create(ProjectSchema, { id: "p1", name: "acme-api" })] }),
    });
    await flush();

    const unwatch = t.watchLedger("p1");
    await flush();
    const sub = last().requests("subscribe").find((r) => (r.body.value as { topic: string }).topic === "ledger/p1")!;
    expect(sub).toBeDefined();
    last().okAll("subscribe");
    await flush();
    const pageReq = last().requests("ledgerPage").at(-1)!;
    const notesReq = last().requests("ledgerNotes").at(-1)!;
    last().reply(pageReq.id, {
      case: "ledgerPageReply",
      value: create(LedgerPageReplySchema, {
        entries: [create(LedgerEntrySchema, { id: "e1", projectId: "p1", atMs: 1000n, source: LedgerSource.USER, text: "first" })],
        moreBefore: true,
      }),
    });
    last().reply(notesReq.id, {
      case: "ledgerNotesReply",
      value: create(LedgerNotesReplySchema, {
        notes: [create(LedgerNoteSchema, { id: "n1", projectId: "p1", kind: LedgerNoteKind.DECISION, title: "Use SQLite", body: "local", rev: 1n })],
      }),
    });
    await flush();
    expect(t.getSnapshot().ledgers.p1?.entries.map((e) => e.id)).toEqual(["e1"]);
    expect(t.getSnapshot().ledgers.p1?.moreBefore).toBe(true);

    // Reconnect resubscribes ledger/p1 and refetches initial page + notes.
    last().serverClose(1006);
    await vi.advanceTimersByTimeAsync(1_000);
    await last().welcome("Firelink", { capabilities: ["runtime", "terminal", "teams", "ledger"], role: DeviceRole.OWNER });
    await flush();
    expect(last().requests("subscribe").some((r) => (r.body.value as { topic: string }).topic === "ledger/p1")).toBe(true);
    last().okAll("subscribe");
    await flush();
    expect(last().requests("ledgerPage")).toHaveLength(1);
    expect(last().requests("ledgerNotes")).toHaveLength(1);

    // LedgerUpdate.refetch triggers silent refetch; merged_into records destination.
    last().push({ case: "ledgerUpdate", value: create(LedgerUpdateSchema, { projectId: "p1", refetch: true }) });
    await flush();
    expect(last().requests("ledgerPage")).toHaveLength(2);
    last().push({ case: "ledgerUpdate", value: create(LedgerUpdateSchema, { projectId: "p1", mergedInto: "p2" }) });
    await flush();
    expect(t.getSnapshot().ledgers.p1?.mergedInto).toBe("p2");

    unwatch();
  });

  it("maps SaveLedgerNote and StartFireKeeper conflicts to ConflictError and ConfirmHandoff drop to MaybeDoneError", async () => {
    const { t, last } = setup();
    await last().welcome("Firelink", { capabilities: ["runtime", "ledger", "teams"], role: DeviceRole.OWNER });
    await flush();
    last().okAll("subscribe");

    const noteConflict = t.saveLedgerNote("p1", { id: "n1", kind: "decision", title: "T", body: "B", reviewed: true, rev: 1 });
    await flush();
    last().replyError(last().requests("saveLedgerNote")[0]!.id, "conflict", "rev mismatch");
    await expect(noteConflict).rejects.toBeInstanceOf(ConflictError);

    const launchersPromise = t.listLaunchers("m1", "runtime");
    await flush();
    last().reply(last().requests("listLaunchers")[0]!.id, {
      case: "launcherList",
      value: create(LauncherListSchema, { launchers: [create(LauncherSchema, { name: "claude", agent: "claude" })] }),
    });
    await expect(launchersPromise).resolves.toEqual([{ name: "claude", agent: "claude" }]);

    const fkConflict = t.startFireKeeper({ machineId: "m1", envId: "runtime", launcher: "claude", cwd: "/home/me/fk" });
    await flush();
    expect(lastBody(last(), "startSession")).toMatchObject({ role: SessionRole.FIRE_KEEPER, cwd: "/home/me/fk" });
    last().replyError(last().requests("startSession")[0]!.id, "conflict", "already exists");
    await expect(fkConflict).rejects.toBeInstanceOf(ConflictError);

    // ConfirmHandoff success updates handoff state; disconnect in-flight throws MaybeDoneError.
    const confirmed = t.confirmHandoff("h-ok");
    await flush();
    last().reply(last().requests("confirmHandoff")[0]!.id, {
      case: "handoff",
      value: create(HandoffSchema, { id: "h-ok", projectId: "p1", text: "go", state: HandoffState.SENT }),
    });
    await expect(confirmed).resolves.toMatchObject({ id: "h-ok", state: "sent" });

    const maybe = t.confirmHandoff("h-drop");
    await flush();
    last().serverClose(1006);
    await expect(maybe).rejects.toBeInstanceOf(MaybeDoneError);
    await expect(maybe).rejects.toThrow("可能已经发出去了，先看看对话里有没有");
  });

  it("subscribes to Fire Keeper swap status and treats a lost swap response as ambiguous", async () => {
    const { t, last } = setup();
    await last().welcome("Firelink", { capabilities: ["ledger", "fire_keeper_swap"], role: DeviceRole.OWNER });
    await flush();
    expect(last().requests("subscribe").some((r) => r.body.case === "subscribe" && r.body.value.topic === "fire_keeper_swap")).toBe(true);
    last().okAll("subscribe");

    const result = t.swapFireKeeper({ previous: KEY, machineId: "m1", envId: "runtime", launcher: "claude", handoff: "interrupt" });
    await flush();
    expect(lastBody(last(), "swapFireKeeper")).toMatchObject({
      previous: ref("claude:a"), machineId: "m1", envId: "runtime", launcher: "claude", handoff: FireKeeperSwapHandoff.INTERRUPT,
    });
    last().push({ case: "fireKeeperSwapStatus", value: create(FireKeeperSwapStatusSchema, { phase: FireKeeperSwapPhase.HANDOFF }) });
    await flush();
    expect(t.getSnapshot().fireKeeperSwap).toMatchObject({ phase: "handoff" });
    last().serverClose(1006);
    await expect(result).rejects.toBeInstanceOf(MaybeDoneError);
  });

  it("uploads and deletes the Fire Keeper avatar over same-origin /v1/personas/fire_keeper", async () => {
    const calls: Array<{ url: string; init?: RequestInit }> = [];
    const fetchMock: typeof fetch = async (input, init) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
      calls.push({ url, init });
      if (init?.method === "PUT") {
        return new Response(
          JSON.stringify({ family: "fire_keeper", image_id: "abc123", mime: "image/webp", size: 2048, updated_at_ms: 9_000 }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (init?.method === "DELETE") {
        return new Response(null, { status: 404 });
      }
      return new Response(null, { status: 403 });
    };
    const { t, last } = setup(fetchMock);
    await last().welcome("Firelink", { capabilities: ["runtime", "ledger"], role: DeviceRole.OWNER });
    await flush();
    last().okAll("subscribe");

    await t.uploadFireKeeperAvatar(new Blob([new Uint8Array([1, 2, 3])], { type: "image/webp" }));
    await flush();
    expect(calls[0]?.url).toBe("/v1/personas/fire_keeper");
    expect(calls[0]?.init?.method).toBe("PUT");
    expect(calls[0]?.init?.credentials).toBe("same-origin");
    expect(t.getSnapshot().fireKeeperAvatar).toEqual({
      imageId: "abc123",
      url: "/v1/personas/fire_keeper?v=abc123",
      size: 2048,
      updatedAt: 9_000,
    });

    // DELETE treats 404 as idempotent success and clears snapshot avatar.
    await t.deleteFireKeeperAvatar();
    await flush();
    expect(calls[1]?.url).toBe("/v1/personas/fire_keeper");
    expect(calls[1]?.init?.method).toBe("DELETE");
    expect(calls[1]?.init?.credentials).toBe("same-origin");
    expect(t.getSnapshot().fireKeeperAvatar).toBeUndefined();

    // Non-owner 403 surfaces a clear Chinese error.
    const forbidden = setup(async () => new Response(JSON.stringify({ error: "forbidden" }), { status: 403 }));
    await expect(forbidden.t.uploadFireKeeperAvatar(new Blob([new Uint8Array([1])], { type: "image/jpeg" }))).rejects.toThrow("只有 owner 设备可以换头像");
  });

  it("negotiates plugins capability, subscribes/resubscribes, enforces revision ordering, and handles approval/expiry/secret wiping/TLS/audit", async () => {
    const { t, last } = setup();
    await last().welcome("Firelink", { capabilities: ["runtime", "ledger", "plugins"], role: DeviceRole.OWNER });
    await flush();
    expect(lastBody(last(), "clientHello")).toMatchObject({ capabilities: expect.arrayContaining(["plugins"]) });
    expect(t.getSnapshot().hub.caps.plugins).toBe(true);
    last().okAll("subscribe");

    // Subscribe to owner-only plugins topic and receive state snapshots with revision ordering.
    const unwatch = t.watchPlugins();
    await flush();
    expect(last().requests("subscribe").some((r) => r.body.case === "subscribe" && r.body.value.topic === "plugins")).toBe(true);
    last().okAll("subscribe");

    last().push({
      case: "pluginState",
      value: create(PluginStateSchema, {
        machineId: "m1",
        revision: 5n,
        online: true,
        supported: true,
        installed: [
          create(InstalledPluginSchema, {
            manifest: create(PluginManifestSchema, { pluginId: "work-im", version: "0.2.0", source: "internal" }),
          }),
        ],
      }),
    });
    await flush();
    expect(t.getSnapshot().plugins["m1"]?.revision).toBe(5);
    expect(t.getSnapshot().plugins["m1"]?.installed).toHaveLength(1);

    // Older revision 4 is dropped.
    last().push({
      case: "pluginState",
      value: create(PluginStateSchema, { machineId: "m1", revision: 4n, online: true, supported: true, installed: [] }),
    });
    await flush();
    expect(t.getSnapshot().plugins["m1"]?.revision).toBe(5);
    expect(t.getSnapshot().plugins["m1"]?.installed).toHaveLength(1);

    // Two-step install preview -> expired token -> PluginApprovalExpiredError.
    const previewP = t.installPlugin("m1", "ops-alerts", "internal");
    await flush();
    const previewReq = last().requests("pluginRequest").at(-1)!;
    last().reply(previewReq.id, {
      case: "pluginReply",
      value: create(PluginReplySchema, {
        result: {
          case: "approval",
          value: create(PluginApprovalSchema, {
            token: "ABCDEFGHIJKLMNOPQRSTUVWXYZ",
            expiresAtMs: 200_000n,
            after: create(PluginManifestSchema, { pluginId: "ops-alerts", version: "0.4.0", source: "internal", permissions: ["notify"] }),
          }),
        },
      }),
    });
    const preview = await previewP;
    expect(preview.kind).toBe("approval");

    const confirmExpiredP = t.installPlugin("m1", "ops-alerts", "internal", "ABCDEFGHIJKLMNOPQRSTUVWXYZ");
    await flush();
    const confirmReq = last().requests("pluginRequest").at(-1)!;
    last().replyError(confirmReq.id, "expired", "plugin confirmation expired or already used");
    await expect(confirmExpiredP).rejects.toBeInstanceOf(PluginApprovalExpiredError);

    // Write-only secret: wipes caller buffer even on success and maps hub TLS error cleanly.
    const secretBuf = new TextEncoder().encode("super-secret-value");
    const secretOkP = t.setPluginSecret("m1", "work-im", "AGENT_TOKEN", secretBuf);
    await flush();
    const secReq = last().requests("pluginRequest").at(-1)!;
    last().reply(secReq.id, {
      case: "pluginReply",
      value: create(PluginReplySchema, {
        result: { case: "secretStatus", value: create(PluginSecretStatusSchema, { set: true }) },
      }),
    });
    await expect(secretOkP).resolves.toBe(true);
    expect([...secretBuf].every((b) => b === 0)).toBe(true);

    const secretTlsBuf = new TextEncoder().encode("another-secret");
    const secretTlsP = t.setPluginSecret("m1", "work-im", "AGENT_TOKEN", secretTlsBuf);
    await flush();
    const secTlsReq = last().requests("pluginRequest").at(-1)!;
    last().replyError(secTlsReq.id, "forbidden", "both plugin secret connections must use TLS");
    await expect(secretTlsP).rejects.toThrow("TLS");
    expect([...secretTlsBuf].every((b) => b === 0)).toBe(true);

    // Audit pagination.
    const auditP = t.listPluginAudit(0, 50);
    await flush();
    const auditReq = last().requests("pluginAudit").at(-1)!;
    last().reply(auditReq.id, {
      case: "pluginAuditPage",
      value: create(PluginAuditPageSchema, {
        entries: [
          create(PluginAuditEntrySchema, { id: 12n, tsMs: 5_000n, deviceId: "d1", machineId: "m1", pluginId: "work-im", action: "set_secret", result: "ok" }),
        ],
        nextBeforeId: 12n,
      }),
    });
    await expect(auditP).resolves.toMatchObject({ nextBeforeId: 12, entries: [{ id: 12, action: "set_secret", result: "ok" }] });

    // Unsubscribe when leaving plugins page.
    unwatch();
    await flush();
    expect(last().requests("unsubscribe").some((e) => e.body.case === "unsubscribe" && e.body.value.topic === "plugins")).toBe(true);
  });

  it("negotiates hub_plugins, stores Firelink catalog at @hub, and refetches approvals on connect", async () => {
    const { t, last } = setup();
    await last().welcome("Firelink", {
      capabilities: ["runtime", "ledger", "plugins", "hub_plugins"],
      role: DeviceRole.OWNER,
    });
    await flush();
    expect(lastBody(last(), "clientHello")).toMatchObject({ capabilities: expect.arrayContaining(["hub_plugins"]) });
    expect(t.getSnapshot().hub.caps.hubPlugins).toBe(true);
    last().okAll("subscribe");
    await flush();

    const pageReq = last().requests("hubPluginApprovals").at(-1)!;
    last().reply(pageReq.id, {
      case: "hubPluginApprovalPage",
      value: create(HubPluginApprovalPageSchema, {
        approvals: [
          create(HubPluginToolApprovalSchema, {
            id: "appr-1",
            pending: true,
            expiresAtMs: 200_000n,
            call: create(HubPluginAgentCallSchema, {
              pluginId: "hub-echo",
              command: "echo",
              args: ['{"text":"hi"}'],
              session: ref("claude:super"),
            }),
          }),
        ],
      }),
    });
    await flush();
    expect(t.getSnapshot().pluginApprovals).toHaveLength(1);
    expect(t.getSnapshot().pluginApprovals?.[0]?.pluginId).toBe("hub-echo");

    last().push({
      case: "pluginState",
      value: create(PluginStateSchema, {
        hub: true,
        revision: 4n,
        online: true,
        supported: true,
        installed: [
          create(InstalledPluginSchema, {
            manifest: create(PluginManifestSchema, { pluginId: "hub-echo", version: "0.1.0" }),
          }),
        ],
      }),
    });
    await flush();
    expect(t.getSnapshot().plugins["@hub"]?.revision).toBe(4);
    expect(t.getSnapshot().plugins["@hub"]?.hub).toBe(true);

    const stateP = t.refreshPluginState("@hub");
    await flush();
    const stateReq = last().requests("pluginRequest").at(-1)!;
    expect(stateReq.body.case).toBe("pluginRequest");
    if (stateReq.body.case === "pluginRequest") {
      expect(stateReq.body.value.hub).toBe(true);
      expect(stateReq.body.value.machineId).toBe("");
    }
    last().reply(stateReq.id, {
      case: "pluginState",
      value: create(PluginStateSchema, { hub: true, revision: 5n, online: true, supported: true }),
    });
    await expect(stateP).resolves.toMatchObject({ machineId: "@hub", revision: 5 });

    const decideP = t.decideHubPlugin("appr-1", true);
    await flush();
    last().okAll("hubPluginDecide");
    await decideP;
    expect(t.getSnapshot().pluginApprovals).toHaveLength(0);

    last().push({
      case: "hubPluginToolApproval",
      value: create(HubPluginToolApprovalSchema, {
        id: "appr-2",
        pending: true,
        expiresAtMs: 300_000n,
        call: create(HubPluginAgentCallSchema, { pluginId: "hub-echo", command: "ping", args: [] }),
      }),
    });
    await flush();
    expect(t.getSnapshot().pluginApprovals?.map((a) => a.id)).toEqual(["appr-2"]);

    const lostP = t.decideHubPlugin("appr-2", true);
    await flush();
    const lostReq = last().requests("hubPluginDecide").at(-1)!;
    last().replyError(lostReq.id, "expired", "tool approval expired");
    await expect(lostP).rejects.toBeInstanceOf(HubPluginDecideLostError);
    expect(t.getSnapshot().pluginApprovals).toHaveLength(0);

    last().push({
      case: "hubPluginToolApproval",
      value: create(HubPluginToolApprovalSchema, {
        id: "appr-3",
        pending: true,
        expiresAtMs: 400_000n,
        call: create(HubPluginAgentCallSchema, { pluginId: "hub-echo", command: "echo", args: [] }),
      }),
    });
    await flush();
    last().push({ case: "hubPluginToolApproval", value: create(HubPluginToolApprovalSchema, { id: "appr-3" }) });
    await flush();
    expect(t.getSnapshot().pluginApprovals).toHaveLength(0);
  });

  it("connects a cross-origin extra space via /v1/ws-ticket, loads media with Authorization, and never puts token in URL", async () => {
    const { sockets, make } = socketFactory();
    const fetchCalls: Array<{ url: string; auth: string | null; creds: RequestCredentials | undefined }> = [];
    const created: string[] = [];
    const revoked: string[] = [];
    const origCreate = URL.createObjectURL;
    const origRevoke = URL.revokeObjectURL;
    URL.createObjectURL = () => {
      const next = `blob:test-${created.length + 1}`;
      created.push(next);
      return next;
    };
    URL.revokeObjectURL = (u: string) => {
      revoked.push(u);
    };

    try {
      const fetcher = (async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        const h = new Headers(init?.headers);
        fetchCalls.push({ url, auth: h.get("Authorization"), creds: init?.credentials });
        if (url.endsWith("/v1/ws-ticket")) {
          return new Response(JSON.stringify({ ticket: "single-use-tk", expires_at_ms: Date.now() + 30_000 }), { status: 200 });
        }
        return new Response(new Uint8Array([137, 80, 78, 71]), { status: 200, headers: { "Content-Type": "image/png" } });
      }) as unknown as typeof fetch;

      const t = new HubTransport({
        spaceId: "space-work",
        baseUrl: "https://work.example.com:8443",
        authToken: "secret-work-token",
        url: "wss://work.example.com:8443/v1/client",
        deviceId: "dev-work",
        hubName: "公司",
        appVersion: "dev",
        socket: make,
        fetch: fetcher,
        random: () => 0,
      });

      // Cross-origin space starts disconnected until Welcome arrives.
      expect(t.crossOrigin).toBe(true);
      expect(t.getSnapshot().hub.connected).toBe(false);

      t.start();
      await flush();
      expect(fetchCalls[0]).toEqual({
        url: "https://work.example.com:8443/v1/ws-ticket",
        auth: "Bonfire secret-work-token",
        creds: "omit",
      });
      expect(sockets).toHaveLength(1);
      expect(sockets[0]!.url).toBe("wss://work.example.com:8443/v1/client?ticket=single-use-tk");
      expect(sockets[0]!.url).not.toContain("secret-work-token");

      await sockets[0]!.welcome("公司", { role: DeviceRole.OWNER });
      await flush();
      expect(t.getSnapshot().hub.connected).toBe(true);

      // Media GETs use Authorization header and return a cached local blob: URL.
      const blob1 = await t.resolveMediaUrl("/v1/personas/fire_keeper?v=img1");
      const blob2 = await t.resolveMediaUrl("/v1/personas/fire_keeper?v=img1");
      expect(blob1).toBe("blob:test-1");
      expect(blob2).toBe("blob:test-1");
      expect(fetchCalls).toHaveLength(2);
      expect(fetchCalls[1]).toEqual({
        url: "https://work.example.com:8443/v1/personas/fire_keeper?v=img1",
        auth: "Bonfire secret-work-token",
        creds: "omit",
      });

      // Avatar writes are refused on cross-origin extra spaces (GET-only CORS).
      await expect(t.uploadFireKeeperAvatar(new Blob([new Uint8Array([1])], { type: "image/png" }))).rejects.toThrow("网页地址");
      expect(t.canUpload(KEY)).toBe(false);
      await expect(t.upload(KEY, new Blob(["hello"]), "notes.txt")).rejects.toThrow("网页地址");
      expect(fetchCalls).toHaveLength(2);

      // Stopping revokes cached object URLs.
      t.stop();
      expect(revoked).toEqual(["blob:test-1"]);
    } finally {
      URL.createObjectURL = origCreate;
      URL.revokeObjectURL = origRevoke;
    }
  });

  it("revokes object URLs on LRU eviction, persona updates/deletes, session deletes, and guards shared in-flight/stop races", async () => {
    const { sockets, make } = socketFactory();
    const created: string[] = [];
    const revoked: string[] = [];
    const origCreate = URL.createObjectURL;
    const origRevoke = URL.revokeObjectURL;
    URL.createObjectURL = () => {
      const next = `blob:obj-${created.length + 1}`;
      created.push(next);
      return next;
    };
    URL.revokeObjectURL = (u: string) => {
      revoked.push(u);
    };

    try {
      let releaseSlow!: () => void;
      const slowGate = new Promise<void>((resolve) => {
        releaseSlow = resolve;
      });
      let slowCalls = 0;

      const fetcher = (async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url.endsWith("/v1/ws-ticket")) {
          return new Response(JSON.stringify({ ticket: "tk-cache", expires_at_ms: Date.now() + 30_000 }), { status: 200 });
        }
        if (url.includes("slow=1")) {
          slowCalls++;
          await slowGate;
          if (init?.signal?.aborted) throw new DOMException("Aborted", "AbortError");
        }
        return new Response(new Uint8Array([137, 80, 78, 71]), { status: 200, headers: { "Content-Type": "image/png" } });
      }) as unknown as typeof fetch;

      const t = new HubTransport({
        spaceId: "space-cache",
        baseUrl: "https://work.example.com:8443",
        authToken: "secret-cache-token",
        url: "wss://work.example.com:8443/v1/client",
        deviceId: "dev-cache",
        hubName: "公司",
        appVersion: "dev",
        socket: make,
        fetch: fetcher,
        random: () => 0,
      });

      t.start();
      await flush();
      await sockets[0]!.welcome("公司", { role: DeviceRole.OWNER });
      await flush();
      sockets[0]!.okAll("subscribe");
      sockets[0]!.push({
        case: "fleetUpdate",
        value: create(FleetUpdateSchema, {
          rev: 1n,
          full: true,
          sessions: [create(SessionSummarySchema, { ref: ref("claude:a"), agent: "claude", workspaceName: "acme-api" })],
          personas: [create(PersonaSchema, { family: "claude", imageId: "v1" })],
        }),
      });
      await flush();

      // 1) Shared in-flight dedup: caller A aborting its own signal does not abort caller B.
      const ctrlA = new AbortController();
      const ctrlB = new AbortController();
      const pA = t.resolveMediaUrl("/v1/personas/gpt?v=g1&slow=1", ctrlA.signal);
      const pB = t.resolveMediaUrl("/v1/personas/gpt?v=g1&slow=1", ctrlB.signal);
      ctrlA.abort();
      releaseSlow();
      const [uA, uB] = await Promise.all([pA, pB]);
      expect(slowCalls).toBe(1);
      expect(uA).toBe("blob:obj-1");
      expect(uB).toBe("blob:obj-1");

      // 2) Persona update revokes the replaced object URL immediately; delete revokes the new one.
      const c1 = await t.resolveMediaUrl("/v1/personas/claude?v=v1");
      expect(c1).toBe("blob:obj-2");
      sockets[0]!.push({
        case: "fleetUpdate",
        value: create(FleetUpdateSchema, {
          rev: 2n,
          personas: [create(PersonaSchema, { family: "claude", imageId: "v2" })],
        }),
      });
      await flush();
      expect(revoked).toContain("blob:obj-2");

      const c2 = await t.resolveMediaUrl("/v1/personas/claude?v=v2");
      expect(c2).toBe("blob:obj-3");
      sockets[0]!.push({
        case: "fleetUpdate",
        value: create(FleetUpdateSchema, {
          rev: 3n,
          deleted: [create(DeletedSchema, { kind: "persona", key: "claude" })],
        }),
      });
      await flush();
      expect(revoked).toContain("blob:obj-3");

      // 3) Session deletion revokes cached repo-avatar blob URLs belonging to that session.
      const repoBlob = await t.resolveMediaUrl(`/v1/blobs/${"a".repeat(32)}?session=${encodeURIComponent(KEY)}`);
      expect(repoBlob).toBe("blob:obj-4");
      sockets[0]!.push({
        case: "fleetUpdate",
        value: create(FleetUpdateSchema, {
          rev: 4n,
          deleted: [create(DeletedSchema, { kind: "session", key: KEY })],
        }),
      });
      await flush();
      expect(revoked).toContain("blob:obj-4");

      // 4) LRU eviction past 128 revokes the least-recently-used entry (and touching refreshes order).
      const evictedBefore = revoked.length;
      // Cache currently holds only blob:obj-1 (/v1/personas/gpt?v=g1&slow=1). Add 127 more to reach 128.
      const blobUrls: string[] = [];
      for (let i = 0; i < 127; i++) {
        const hex = i.toString(16).padStart(32, "0");
        const u = await t.resolveMediaUrl(`/v1/blobs/${hex}?session=m1%2Fnative%2Fclaude%3Ab`);
        blobUrls.push(u!);
      }
      expect(revoked.length).toBe(evictedBefore);
      // Touch blob:obj-1 so blobUrls[0] becomes the oldest entry.
      expect(await t.resolveMediaUrl("/v1/personas/gpt?v=g1&slow=1")).toBe("blob:obj-1");
      // Adding 129th entry evicts blobUrls[0], NOT blob:obj-1.
      const hex128 = (128).toString(16).padStart(32, "0");
      await t.resolveMediaUrl(`/v1/blobs/${hex128}?session=m1%2Fnative%2Fclaude%3Ab`);
      expect(revoked).toContain(blobUrls[0]);
      expect(revoked).not.toContain("blob:obj-1");

      // 5) Stopping revokes remaining cached URLs and ignores late in-flight resolutions.
      t.stop();
      expect(revoked).toContain("blob:obj-1");
      expect(await t.resolveMediaUrl("/v1/personas/claude?v=after-stop")).toBeUndefined();
    } finally {
      URL.createObjectURL = origCreate;
      URL.revokeObjectURL = origRevoke;
    }
  });

  it("maps host_unavailable with each HostProblem kind into plain messages without doubling failureText", async () => {
    const cases = [
      {
        label: "MISSING",
        problem: create(HostProblemSchema, { kind: HostProblemKind.MISSING, minVersion: "0.9.2" }),
        expected: "这台电脑没装 herdr。装好 herdr 0.9.2 或更新的版本后再试",
      },
      {
        label: "TOO_OLD with version",
        problem: create(HostProblemSchema, { kind: HostProblemKind.TOO_OLD, version: "0.9.1", minVersion: "0.9.2" }),
        expected: "这台电脑的 herdr 0.9.1 太旧，需要 0.9.2 或更新。在电脑上运行 herdr update 后再试",
      },
      {
        label: "TOO_OLD without version",
        problem: create(HostProblemSchema, { kind: HostProblemKind.TOO_OLD, version: "", minVersion: "0.9.2" }),
        expected: "这台电脑的 herdr 版本读不出来，需要 0.9.2 或更新。在电脑上运行 herdr update 后再试",
      },
      {
        label: "START_FAILED",
        problem: create(HostProblemSchema, {
          kind: HostProblemKind.START_FAILED,
          version: "0.9.2",
          minVersion: "0.9.2",
          detail: "exit status 1: socket in use",
        }),
        expected: "herdr 没能启动。在电脑上运行 herdr 看看报错，或查看 Bonfire 目录里的 herdr-server.log",
        detail: "exit status 1: socket in use",
      },
      {
        label: "AUTOSTART_OFF",
        problem: create(HostProblemSchema, { kind: HostProblemKind.AUTOSTART_OFF, version: "0.9.2", minVersion: "0.9.2" }),
        expected: "herdr 没在运行，这台电脑关了自动启动。在电脑上打开 herdr 后再试",
      },
      {
        label: "no detail",
        problem: undefined,
        expected: "herdr 没在运行，在电脑上打开 herdr 后再试",
      },
    ];

    const { t, last } = setup();
    await online(last());

    for (const c of cases) {
      const started = t.startSession({ machineId: "m1", envId: "native", launcher: "claude", cwd: "/home/me/app" });
      await flush();
      const req = last().requests("startSession").at(-1)!;
      last().replyError(
        req.id,
        "host_unavailable",
        "raw english fallback",
        c.problem ? { detail: { case: "hostProblem", value: c.problem } } : {},
      );
      let caught: unknown;
      try {
        await started;
      } catch (err) {
        caught = err;
      }
      expect(caught, c.label).toBeInstanceOf(HostUnavailableError);
      expect((caught as HostUnavailableError).message, c.label).toBe(c.expected);
      expect((caught as HostUnavailableError).detail, c.label).toBe(c.detail);
      expect(failureText("没开成会话", caught), c.label).toBe(c.expected);
      expect(failureText("没恢复成", caught, "，再点一次"), c.label).toBe(c.expected);
    }

    t.stop();
  });

  it("announces add_project, parses Welcome capability, browses folders, adds a project into fleet immediately, and maps errors", async () => {
    expect(CAPABILITIES).toContain("add_project");

    const { t, last } = setup();
    const sock = last();
    await sock.welcome("Firelink", { role: DeviceRole.OWNER, capabilities: ["runtime", "ledger", "add_project"] });
    await flush();
    sock.okAll("subscribe");
    sock.push({
      case: "fleetUpdate",
      value: create(FleetUpdateSchema, { rev: 5n, full: true }),
    });
    await flush();

    expect(t.getSnapshot().hub.caps.addProject).toBe(true);
    const clientHello = sock.requests("clientHello").at(-1);
    expect(clientHello?.body.case).toBe("clientHello");
    if (clientHello?.body.case === "clientHello") {
      expect(clientHello.body.value.capabilities).toContain("add_project");
    }

    // browseFolders forwards parameters and maps FolderList
    const browsePromise = t.browseFolders({ machineId: "m1", envId: "native", path: "~/code", query: "", limit: 50 });
    await flush();
    const browseReq = sock.requests("browseFolders").at(-1)!;
    if (browseReq.body.case !== "browseFolders") throw new Error("expected browseFolders");
    expect(browseReq.body.value.machineId).toBe("m1");
    expect(browseReq.body.value.envId).toBe("native");
    expect(browseReq.body.value.path).toBe("~/code");
    sock.reply(browseReq.id, {
      case: "folderList",
      value: create(FolderListSchema, {
        dir: "/home/me/code",
        home: "/home/me",
        more: false,
        folders: [
          create(FolderEntrySchema, {
            path: "/home/me/code/new-app",
            name: "new-app",
            git: true,
            source: "child",
            branch: "main",
            remote: "github.com/acme/new-app",
          }),
        ],
      }),
    });
    const list = await browsePromise;
    expect(list.home).toBe("/home/me");
    expect(list.folders[0]?.name).toBe("new-app");

    // addProject updates snapshot immediately before waiting for a subsequent FleetUpdate
    const addPromise = t.addProject({ machineId: "m1", envId: "native", dir: "/home/me/code/new-app" });
    await flush();
    const addReq = sock.requests("addProject").at(-1)!;
    sock.reply(addReq.id, {
      case: "project",
      value: create(ProjectSchema, {
        id: "dir:m1:native:/home/me/code/new-app",
        name: "new-app",
        keys: ["dir:m1:native:/home/me/code/new-app"],
        remote: "github.com/acme/new-app",
        locations: [create(ProjectLocationSchema, { machineId: "m1", envId: "native", dir: "/home/me/code/new-app" })],
        createdAtMs: 9_000n,
        rev: 1n,
      }),
    });
    const added = await addPromise;
    expect(added.id).toBe("dir:m1:native:/home/me/code/new-app");
    expect(t.getSnapshot().projects.some((p) => p.id === added.id)).toBe(true);

    // Exact error mapping for not_found, forbidden, env_offline, other, and timeout (MaybeDoneError)
    for (const [code, expected] of [
      ["not_found", "找不到这个文件夹"],
      ["forbidden", "这台电脑的设置不允许用这个文件夹"],
      ["env_offline", "这台电脑现在不在线"],
      ["invalid", "没加成：not a directory"],
    ] as const) {
      const failCall = t.addProject({ machineId: "m1", envId: "native", dir: "/bad" });
      await flush();
      const req = sock.requests("addProject").at(-1)!;
      sock.replyError(req.id, code, code === "invalid" ? "not a directory" : "raw");
      await expect(failCall).rejects.toThrowError(expected);
    }

    const timeoutCall = t.addProject({ machineId: "m1", envId: "native", dir: "/slow" });
    await flush();
    const timeoutReq = sock.requests("addProject").at(-1)!;
    sock.replyError(timeoutReq.id, "timeout", "timed out");
    await expect(timeoutCall).rejects.toBeInstanceOf(MaybeDoneError);

    t.stop();
  });

  it("negotiates remove_project capability, sends RemoveProject, deletes from fleet immediately, and maps errors", async () => {
    const { t, last } = setup();
    const sock = last();
    await sock.welcome("Firelink", { role: DeviceRole.OWNER, capabilities: ["runtime", "ledger", "add_project", "remove_project"] });
    await flush();
    sock.okAll("subscribe");
    sock.push({
      case: "fleetUpdate",
      value: create(FleetUpdateSchema, {
        rev: 5n,
        full: true,
        projects: [
          create(ProjectSchema, {
            id: "p-remove",
            name: "p-remove",
            keys: ["p-remove"],
            locations: [create(ProjectLocationSchema, { machineId: "m1", envId: "native", dir: "/home/me/p-remove" })],
            createdAtMs: 5_000n,
            rev: 1n,
          }),
        ],
      }),
    });
    await flush();

    expect(t.getSnapshot().hub.caps.removeProject).toBe(true);
    const clientHello = sock.requests("clientHello").at(-1);
    if (clientHello?.body.case !== "clientHello") throw new Error("expected clientHello");
    expect(clientHello.body.value.capabilities).toContain("remove_project");
    expect(t.getSnapshot().projects.some((p) => p.id === "p-remove")).toBe(true);

    const removePromise = t.removeProject("p-remove");
    await flush();
    const removeReq = sock.requests("removeProject").at(-1)!;
    if (removeReq.body.case !== "removeProject") throw new Error("expected removeProject");
    expect(removeReq.body.value.projectId).toBe("p-remove");
    sock.reply(removeReq.id, { case: "ok", value: create(OkSchema, {}) });
    await removePromise;
    expect(t.getSnapshot().projects.some((p) => p.id === "p-remove")).toBe(false);

    for (const [code, expected] of [
      ["not_found", "找不到这个项目，可能已经移除了"],
      ["permission_denied", "只有主人能移除"],
      ["internal", "boom"],
    ] as const) {
      const failCall = t.removeProject("p-missing");
      await flush();
      const req = sock.requests("removeProject").at(-1)!;
      sock.replyError(req.id, code, code === "internal" ? "boom" : "raw");
      await expect(failCall).rejects.toThrowError(expected);
    }

    const timeoutCall = t.removeProject("p-slow");
    await flush();
    const timeoutReq = sock.requests("removeProject").at(-1)!;
    sock.replyError(timeoutReq.id, "timeout", "timed out");
    await expect(timeoutCall).rejects.toThrowError("可能已经移除了，看看项目列表");

    const disconnected = setup().t;
    await expect(disconnected.removeProject("p-remove")).rejects.toThrowError("连不上 Firelink");

    t.stop();
    disconnected.stop();
  });

  it("negotiates trouble capability and sends NudgeSession and ResolveTrouble without retrying", async () => {
    expect(CAPABILITIES).toContain("trouble");

    const { t, last } = setup();
    const sock = last();
    await sock.welcome("Firelink", { role: DeviceRole.OWNER, capabilities: ["runtime", "ledger", "trouble"] });
    await flush();
    sock.okAll("subscribe");
    await flush();

    expect(t.getSnapshot().hub.caps.trouble).toBe(true);
    const clientHello = sock.requests("clientHello").at(-1);
    if (clientHello?.body.case !== "clientHello") throw new Error("expected clientHello");
    expect(clientHello.body.value.capabilities).toContain("trouble");

    const nudgePromise = t.nudgeSession(KEY);
    await flush();
    const nudgeReq = sock.requests("nudgeSession").at(-1)!;
    expect(nudgeReq.body.case).toBe("nudgeSession");
    if (nudgeReq.body.case !== "nudgeSession") throw new Error("expected nudgeSession");
    expect(nudgeReq.body.value.session).toMatchObject({ machineId: "m1", envId: "native", sessionId: "claude:a" });
    sock.reply(nudgeReq.id, { case: "ok", value: create(OkSchema, {}) });
    await nudgePromise;

    const resolveAck = t.resolveTrouble(KEY);
    await flush();
    const ackReq = sock.requests("resolveTrouble").at(-1)!;
    if (ackReq.body.case !== "resolveTrouble") throw new Error("expected resolveTrouble");
    expect(ackReq.body.value.session).toMatchObject({ machineId: "m1", envId: "native", sessionId: "claude:a" });
    expect(ackReq.body.value.taskState).toBe(PTaskState.UNSPECIFIED);
    sock.reply(ackReq.id, { case: "ok", value: create(OkSchema, {}) });
    await resolveAck;

    const resolveDone = t.resolveTrouble(KEY, "done");
    await flush();
    const doneReq = sock.requests("resolveTrouble").at(-1)!;
    if (doneReq.body.case !== "resolveTrouble") throw new Error("expected resolveTrouble");
    expect(doneReq.body.value.taskState).toBe(PTaskState.DONE);
    sock.reply(doneReq.id, { case: "ok", value: create(OkSchema, {}) });
    await resolveDone;

    const resolveFailed = t.resolveTrouble(KEY, "failed");
    await flush();
    const failedReq = sock.requests("resolveTrouble").at(-1)!;
    if (failedReq.body.case !== "resolveTrouble") throw new Error("expected resolveTrouble");
    expect(failedReq.body.value.taskState).toBe(PTaskState.FAILED);
    sock.reply(failedReq.id, { case: "ok", value: create(OkSchema, {}) });
    await resolveFailed;

    // In-flight drop yields MaybeDoneError and never auto-retries on reconnect.
    const dropCall = t.nudgeSession(KEY);
    await flush();
    sock.serverClose(1006);
    await expect(dropCall).rejects.toBeInstanceOf(MaybeDoneError);
    await vi.advanceTimersByTimeAsync(1_000);
    await online(last());
    expect(last().requests("nudgeSession")).toHaveLength(0);

    t.stop();
  });

  it("negotiates headless_move capability and sends MoveToHeadless with interrupt, cancel, and hub errors", async () => {
    expect(CAPABILITIES).toContain("headless_move");

    const { t, last } = setup();
    const sock = last();
    await sock.welcome("Firelink", { role: DeviceRole.OWNER, capabilities: ["runtime", "ledger", "headless_move"] });
    await flush();
    sock.okAll("subscribe");
    await flush();

    expect(t.getSnapshot().hub.caps.headlessMove).toBe(true);
    const clientHello = sock.requests("clientHello").at(-1);
    if (clientHello?.body.case !== "clientHello") throw new Error("expected clientHello");
    expect(clientHello.body.value.capabilities).toContain("headless_move");

    const startCall = t.moveToHeadless(KEY);
    await flush();
    const startReq = sock.requests("moveToHeadless").at(-1)!;
    if (startReq.body.case !== "moveToHeadless") throw new Error("expected moveToHeadless");
    expect(startReq.body.value).toMatchObject({
      session: { machineId: "m1", envId: "native", sessionId: "claude:a" },
      interrupt: false,
      cancel: false,
    });
    sock.reply(startReq.id, { case: "ok", value: create(OkSchema, {}) });
    await startCall;

    const interruptCall = t.moveToHeadless(KEY, { interrupt: true });
    await flush();
    const interruptReq = sock.requests("moveToHeadless").at(-1)!;
    if (interruptReq.body.case !== "moveToHeadless") throw new Error("expected moveToHeadless");
    expect(interruptReq.body.value).toMatchObject({ interrupt: true, cancel: false });
    sock.reply(interruptReq.id, { case: "ok", value: create(OkSchema, {}) });
    await interruptCall;

    const cancelCall = t.moveToHeadless(KEY, { cancel: true });
    await flush();
    const cancelReq = sock.requests("moveToHeadless").at(-1)!;
    if (cancelReq.body.case !== "moveToHeadless") throw new Error("expected moveToHeadless");
    expect(cancelReq.body.value).toMatchObject({ interrupt: false, cancel: true });
    sock.reply(cancelReq.id, { case: "ok", value: create(OkSchema, {}) });
    await cancelCall;

    // Hub error message is preserved for the notice slot.
    const errCall = t.moveToHeadless(KEY, { cancel: true });
    await flush();
    const errReq = sock.requests("moveToHeadless").at(-1)!;
    sock.replyError(errReq.id, "conflict", "已经开始结束旧会话，不能取消");
    await expect(errCall).rejects.toThrowError("已经开始结束旧会话，不能取消");

    // In-flight drop yields MaybeDoneError and does not auto-retry on reconnect.
    const dropCall = t.moveToHeadless(KEY);
    await flush();
    sock.serverClose(1006);
    await expect(dropCall).rejects.toBeInstanceOf(MaybeDoneError);
    await vi.advanceTimersByTimeAsync(1_000);
    await online(last());
    expect(last().requests("moveToHeadless")).toHaveLength(0);

    t.stop();
  });

  it("negotiates user_leaders, sends startSession/startLeader/resolveWorktree/listStartModels/uploadForEnv, and enforces caps", async () => {
    expect(CAPABILITIES).toContain("user_leaders");

    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      expect(url).toContain("/v1/uploads?");
      expect(url).toContain("env=m1%2Fruntime");
      expect(url).toContain("name=shot.png");
      return new Response(
        JSON.stringify({ blob_id: "0123456789abcdef0123456789abcdef", name: "shot.png", mime: "image/png", size: 4 }),
        { status: 201, headers: { "Content-Type": "application/json" } },
      );
    });
    const { t, last } = setup(fetchMock as unknown as typeof fetch);
    const sock = last();
    await sock.welcome("Firelink", { role: DeviceRole.OWNER, capabilities: ["runtime", "ledger", "user_leaders"] });
    await flush();
    sock.okAll("subscribe");
    await flush();

    const hello = sock.requests("clientHello").at(-1);
    if (hello?.body.case !== "clientHello") throw new Error("expected clientHello");
    expect(hello.body.value.capabilities).toContain("user_leaders");
    expect(t.getSnapshot().hub.caps.userLeaders).toBe(true);

    // Seed an env with worktrees cap and one without.
    sock.push({
      case: "fleetUpdate",
      value: create(FleetUpdateSchema, {
        rev: 1n,
        full: true,
        machines: [create(MachineSchema, { machineId: "m1", name: "my-mac", online: true })],
        envs: [
          create(EnvSchema, { machineId: "m1", envId: "runtime", hostKind: "runtime", status: EnvStatus.ONLINE, caps: ["worktrees", "folders"] }),
          create(EnvSchema, { machineId: "m1", envId: "legacy", hostKind: "runtime", status: EnvStatus.ONLINE, caps: ["folders"] }),
        ],
      }),
    });
    await flush();

    // listLaunchersInfo returns takesFiles.
    const launchersInfoPromise = t.listLaunchersInfo("m1", "runtime");
    await flush();
    const lReq = sock.requests("listLaunchers").at(-1)!;
    sock.reply(lReq.id, {
      case: "launcherList",
      value: create(LauncherListSchema, {
        launchers: [{ name: "claude-code", agent: "claude", description: "Claude Code" }],
        takesFiles: true,
      }),
    });
    await expect(launchersInfoPromise).resolves.toEqual({
      launchers: [{ name: "claude-code", agent: "claude", description: "Claude Code" }],
      takesFiles: true,
    });

    // listStartModels sends machineId/envId/launcher and preserves efforts.
    const startModelsPromise = t.listStartModels("m1", "runtime", "claude-code");
    await flush();
    const mReq = sock.requests("listModels").at(-1)!;
    if (mReq.body.case !== "listModels") throw new Error("expected listModels");
    expect(mReq.body.value).toMatchObject({ machineId: "m1", envId: "runtime", launcher: "claude-code" });
    sock.reply(mReq.id, {
      case: "modelList",
      value: create(ModelListSchema, {
        models: [
          create(ModelOptionSchema, {
            label: "claude-opus-5-5",
            description: "200k",
            current: true,
            efforts: ["low", "medium", "high"],
            supportsImage: true,
            contextWindow: 200_000n,
          }),
        ],
      }),
    });
    await expect(startModelsPromise).resolves.toEqual([
      { value: "claude-opus-5-5", description: "200k", current: true, efforts: ["low", "medium", "high"], supportsImage: true, contextWindow: 200_000 },
    ]);

    // uploadForEnv posts to /v1/uploads?env=<machine>/<env>&name=<name>.
    const uploaded = await t.uploadForEnv("m1", "runtime", new Blob(["abcd"], { type: "image/png" }), "shot.png");
    expect(uploaded.blobId).toBe("0123456789abcdef0123456789abcdef");

    // startLeader sends role=LEADER, taskTitle, prompt, options, attachments, and worktree.
    const leaderPromise = t.startLeader({
      machineId: "m1",
      envId: "runtime",
      launcher: "claude-code",
      cwd: "/home/me/web-shop",
      title: "Fix checkout coupon",
      prompt: "Fix checkout coupon validation",
      model: "claude-opus-5-5",
      effort: "high",
      permissionMode: "acceptEdits",
      sandboxMode: "workspace-write",
      attachments: [uploaded],
      worktree: { branch: "fix-checkout-coupon", base: "main" },
    });
    await flush();
    const sReq = sock.requests("startSession").at(-1)!;
    if (sReq.body.case !== "startSession") throw new Error("expected startSession");
    expect(sReq.body.value).toMatchObject({
      machineId: "m1",
      envId: "runtime",
      launcher: "claude-code",
      cwd: "/home/me/web-shop",
      role: SessionRole.LEADER,
      taskTitle: "Fix checkout coupon",
      prompt: "Fix checkout coupon validation",
      model: "claude-opus-5-5",
      effort: "high",
      permissionMode: "acceptEdits",
      sandboxMode: "workspace-write",
      worktree: { branch: "fix-checkout-coupon", base: "main" },
    });
    expect(sReq.body.value.attachments).toHaveLength(1);
    expect(sReq.body.value.attachments[0]?.blobId).toBe(uploaded.blobId);
    sock.reply(sReq.id, {
      case: "sessionSummary",
      value: create(SessionSummarySchema, {
        ref: create(SessionRefSchema, { machineId: "m1", envId: "runtime", sessionId: "claude:new-l" }),
        agent: "claude",
        role: SessionRole.LEADER,
        userDriven: true,
        state: SessionState.WORKING,
      }),
    });
    const startedLeader = await leaderPromise;
    expect(startedLeader.id).toBe("m1/runtime/claude:new-l");
    expect(startedLeader.starting).toBe(true);
    expect(startedLeader.userDriven).toBe(true);

    // Env without "worktrees" rejects worktree start before sending over the wire.
    const beforeCount = sock.requests("startSession").length;
    await expect(
      t.startSession({
        machineId: "m1",
        envId: "legacy",
        launcher: "claude-code",
        cwd: "/home/me/web-shop",
        prompt: "hi",
        worktree: { branch: "fix-it" },
      }),
    ).rejects.toThrow(/worktree/u);
    expect(sock.requests("startSession")).toHaveLength(beforeCount);

    // resolveWorktree KEEP and DELETE (with done=false then force=true).
    const keepCall = t.resolveWorktree("m1/runtime/claude:new-l", "keep", false);
    await flush();
    const keepReq = sock.requests("resolveWorktree").at(-1)!;
    if (keepReq.body.case !== "resolveWorktree") throw new Error("expected resolveWorktree");
    expect(keepReq.body.value).toMatchObject({
      session: { machineId: "m1", envId: "runtime", sessionId: "claude:new-l" },
      action: WorktreeAction.KEEP,
      force: false,
    });
    sock.reply(keepReq.id, {
      case: "worktreeResult",
      value: create(WorktreeResultSchema, { done: true, uncommittedFiles: 0, unmergedCommits: 0, branchKept: true }),
    });
    await expect(keepCall).resolves.toEqual({ done: true, uncommittedFiles: 0, unmergedCommits: 0, branchKept: true });

    const delCall = t.resolveWorktree("m1/runtime/claude:new-l", "delete", false);
    await flush();
    const delReq = sock.requests("resolveWorktree").at(-1)!;
    if (delReq.body.case !== "resolveWorktree") throw new Error("expected resolveWorktree");
    expect(delReq.body.value).toMatchObject({ action: WorktreeAction.DELETE, force: false });
    sock.reply(delReq.id, {
      case: "worktreeResult",
      value: create(WorktreeResultSchema, { done: false, uncommittedFiles: 3, unmergedCommits: 2, branchKept: false }),
    });
    await expect(delCall).resolves.toEqual({ done: false, uncommittedFiles: 3, unmergedCommits: 2, branchKept: false });

    const forceCall = t.resolveWorktree("m1/runtime/claude:new-l", "delete", true);
    await flush();
    const forceReq = sock.requests("resolveWorktree").at(-1)!;
    if (forceReq.body.case !== "resolveWorktree") throw new Error("expected resolveWorktree");
    expect(forceReq.body.value).toMatchObject({ action: WorktreeAction.DELETE, force: true });
    sock.reply(forceReq.id, {
      case: "worktreeResult",
      value: create(WorktreeResultSchema, { done: true, uncommittedFiles: 0, unmergedCommits: 0, branchKept: true }),
    });
    await expect(forceCall).resolves.toEqual({ done: true, uncommittedFiles: 0, unmergedCommits: 0, branchKept: true });

    // A slow worktree delete is still waited for past the default 40 s call timeout (the hub waits 60 s).
    const slowDel = t.resolveWorktree("m1/runtime/claude:new-l", "delete", false);
    let slowDelSettled = false;
    void slowDel.then(() => { slowDelSettled = true; }, () => { slowDelSettled = true; });
    await flush();
    const slowDelReq = sock.requests("resolveWorktree").at(-1)!;
    await vi.advanceTimersByTimeAsync(45_000);
    expect(slowDelSettled).toBe(false);
    sock.reply(slowDelReq.id, { case: "worktreeResult", value: create(WorktreeResultSchema, { done: true }) });
    await expect(slowDel).resolves.toMatchObject({ done: true });

    // A start with a worktree is still waited for past 60 s (the hub waits 120 s for the checkout).
    const slowStart = t.startLeader({
      machineId: "m1",
      envId: "runtime",
      launcher: "claude-code",
      cwd: "/home/me/web-shop",
      prompt: "Big repo checkout",
      worktree: { branch: "big-repo-checkout" },
    });
    let slowStartSettled = false;
    void slowStart.then(() => { slowStartSettled = true; }, () => { slowStartSettled = true; });
    await flush();
    const slowStartReq = sock.requests("startSession").at(-1)!;
    // 100 s in steps, answering the link's liveness probes as a live hub would.
    for (let i = 0; i < 4; i++) {
      await vi.advanceTimersByTimeAsync(25_000);
      sock.okAll("getAttentionRules");
      await flush();
    }
    expect(slowStartSettled).toBe(false);
    sock.reply(slowStartReq.id, {
      case: "sessionSummary",
      value: create(SessionSummarySchema, { ref: create(SessionRefSchema, { machineId: "m1", envId: "runtime", sessionId: "claude:big" }) }),
    });
    await flush();
    expect(slowStartSettled).toBe(true);

    // In-flight drop on startSession yields MaybeDoneError and never double-starts on reconnect.
    const dropStart = t.startSession({
      machineId: "m1",
      envId: "runtime",
      launcher: "claude-code",
      cwd: "/home/me/web-shop",
      prompt: "hello",
    });
    await flush();
    sock.serverClose(1006);
    await expect(dropStart).rejects.toBeInstanceOf(MaybeDoneError);
    await vi.advanceTimersByTimeAsync(1_000);
    await online(last());
    expect(last().requests("startSession")).toHaveLength(0);

    t.stop();
  });

  it("joins a task and returns busy session keys before confirmation", async () => {
    const { t, last } = setup();
    const sock = last();
    await sock.welcome("Firelink", { role: DeviceRole.OWNER, capabilities: ["task_groups", "user_leaders"] });
    await flush();
    sock.okAll("subscribe");
    await flush();
    expect(CAPABILITIES).toContain("task_groups");
    const join = t.startLeader({ machineId: "m1", envId: "native", launcher: "claude", cwd: "/work", taskId: "g" });
    await flush();
    const req = sock.requests("startSession").at(-1)!;
    expect(lastBody(sock, "startSession")).toMatchObject({ taskId: "g", role: SessionRole.LEADER });
    sock.reply(req.id, { case: "sessionSummary", value: create(SessionSummarySchema, { ref: ref("claude:a"), taskId: "g" }) });
    await expect(join).resolves.toMatchObject({ taskId: "g" });
    const pending = t.finish({ taskId: "g", requestId: "first" });
    await flush();
    const check = sock.requests("finish").at(-1)!;
    expect(lastBody(sock, "finish")).toMatchObject({ taskId: "g", confirm: false, requestId: "first" });
    sock.reply(check.id, { case: "finishResult", value: create(FinishResultSchema, { running: [ref("claude:a")] }) });
    await expect(pending).resolves.toEqual([KEY]);
    t.stop();
  });

  it("negotiates user_workers and passes a stable command id and selected parent", async () => {
    const { t, last } = setup();
    const sock = last();
    await sock.welcome("Firelink", { role: DeviceRole.OWNER, capabilities: ["user_workers"] });
    await flush();
    sock.okAll("subscribe");
    await flush();
    expect(CAPABILITIES).toContain("user_workers");
    expect(t.getSnapshot().hub.caps.userWorkers).toBe(true);
    const pending = t.startWorker({ parentId: KEY, prompt: "cover the parser", title: "Tests", requestId: "worker-retry" });
    await flush();
    const req = sock.requests("startSession").at(-1);
    if (req?.body.case !== "startSession") throw new Error("missing startSession");
    expect(req.body.value).toMatchObject({
      requestId: "worker-retry", parentSessionId: "claude:a", machineId: "m1", envId: "native",
      prompt: "cover the parser", role: SessionRole.WORKER, taskTitle: "Tests", effectId: "", deferFirstMessage: false,
    });
    sock.reply(req.id, { case: "sessionSummary", value: create(SessionSummarySchema, {
      ref: ref("claude:child"), parent: ref("claude:a"), role: SessionRole.WORKER, userDriven: true,
    }) });
    await expect(pending).resolves.toMatchObject({ role: "worker", parentId: KEY, userDriven: true });
    const refused = expect(t.startWorker({ parentId: KEY })).rejects.toThrow("Leader has ended");
    await flush();
    const retry = sock.requests("startSession").at(-1)!;
    expect(lastBody(sock, "startSession")).toMatchObject({ requestId: expect.stringMatching(/.+/) });
    sock.replyError(retry.id, "invalid", "the parent Leader has ended");
    await refused;
    t.stop();
  });

  it("gates startLeader and resolveWorktree when hub lacks user_leaders", async () => {
    const { t, last } = setup();
    const sock = last();
    await sock.welcome("Firelink", { role: DeviceRole.OWNER, capabilities: ["runtime", "ledger"] });
    await flush();
    sock.okAll("subscribe");
    await flush();

    expect(t.getSnapshot().hub.caps.userLeaders).toBe(false);
    await expect(
      t.startLeader({
        machineId: "m1",
        envId: "runtime",
        launcher: "claude-code",
        cwd: "/home/me/app",
        prompt: "hi",
      }),
    ).rejects.toThrow(/Leader/u);
    await expect(t.startWorker({ parentId: KEY })).rejects.toThrow(/Worker/u);
    await expect(t.resolveWorktree(KEY, "delete", false)).rejects.toThrow(/worktree/u);
    expect(sock.requests("startSession")).toHaveLength(0);
    expect(sock.requests("resolveWorktree")).toHaveLength(0);

    t.stop();
  });
});
