import { create } from "@bufbuild/protobuf";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { homeSessions } from "@/model/boards";
import { namedPorts } from "@/model/ports";
import { keeperHome } from "@/model/selectors";
import { DeviceRole, FleetUpdateSchema, HubUpdateSchema, UpdateStartedSchema } from "@/protocol/bonfire/v1/client_pb";
import { Attention, SessionRole } from "@/protocol/bonfire/v1/types_pb";
import { fleetBranches, soloSplit } from "@/screens/main/layoutH/fleet";
import { soloSessionsOf, treeReposOf } from "@/screens/main/layoutI/model";
import { spaceHasWaiting } from "@/spaces/waiting";

import { HubTransport, type HubTransportOptions } from "./HubTransport";
import { socketFactory } from "./testing";

const NOW = 10_000_000;
const machineId = "m1";
const envId = "plugin:board";
const ref = (sessionId: string, env = envId) => ({ machineId, envId: env, sessionId });
const columns = [
  { id: "open", name: "待处理", droppable: true },
  { id: "closed", name: "完成", droppable: true, terminal: true, confirm: true },
];
const fleet = create(FleetUpdateSchema, {
  rev: 1n, full: true,
  machines: [
    { machineId, online: true, daemonBuild: 12n, latestBuild: 14n, latestAtMs: BigInt(NOW - 2_400_000), updatesItself: true },
    { machineId: "m2", online: true, daemonBuild: 5n, latestBuild: 6n, latestAtMs: BigInt(NOW - 100), updatesItself: false },
    { machineId: "m3", online: true, latestBuild: 6n },
  ],
  envs: [
    { machineId, envId, name: "Board", caps: ["board", "tunnel"], board: { columns } },
    { machineId, envId: "native", setup: {
      herdrVersion: "herdr 0.9.2-preview", agents: [{ name: "agy", found: true }, { name: "codex", found: false }],
    } },
    { machineId: "m2", envId: "native", setup: { agents: [{ name: "pi", found: false }] } },
  ],
  sessions: [
    { ref: ref("claude:quiet"), agent: "claude", boardColumn: "open", group: " beta ", updatedAtMs: 900n, role: SessionRole.LEADER },
    { ref: ref("claude:waiting"), agent: "claude", boardColumn: "open", group: "alpha", updatedAtMs: 300n, attention: Attention.WAITING_ON_YOU },
    { ref: ref("claude:old"), agent: "claude", boardColumn: "open", group: "beta", updatedAtMs: 200n },
    { ref: ref("claude:stray"), agent: "claude", boardColumn: "removed", attention: Attention.NEW, role: SessionRole.KEEPER },
    { ref: ref("claude:plain", "native"), agent: "claude", draft: { text: "", editedAtMs: 500n, deviceName: "平板" } },
  ],
});

const transports: HubTransport[] = [];
const flush = () => vi.advanceTimersByTimeAsync(0);

function setup(options: Partial<HubTransportOptions> = {}) {
  const { sockets, make } = socketFactory();
  const t = new HubTransport({
    url: "wss://hub.example.com/v1/client", deviceId: "dev1", hubName: "Firelink", appVersion: "dev",
    socket: make, visible: () => false, random: () => 0, ...options,
  });
  transports.push(t);
  t.start();
  return { t, last: () => sockets.at(-1)! };
}

async function welcome(connection: ReturnType<typeof setup>, role = DeviceRole.OWNER) {
  const s = connection.last();
  await s.welcome("Firelink", { role, serverVersion: "0.8.1", update: { build: 88n, version: "0.8.2" } });
  await flush();
  s.okAll("subscribe");
  s.push({ case: "fleetUpdate", value: fleet });
  await flush();
  return s;
}

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(NOW);
});
afterEach(() => {
  for (const t of transports.splice(0)) t.stop();
  vi.useRealTimers();
});

describe("Compose parity over the wire", () => {
  it("orders board lanes and cards, hides them from the home lists, and preserves the waiting badge", async () => {
    const connection = setup();
    await welcome(connection);
    const snap = connection.t.getSnapshot();
    expect(snap.boards).toHaveLength(1);
    const board = snap.boards[0]!;
    expect(board).toMatchObject({ id: "m1/plugin:board", groups: ["alpha", "beta"], waiting: 1, total: 4 });
    expect(board.lanes.map((lane) => [lane.column.name, lane.waiting, lane.cards.map((s) => s.id.split("/").at(-1))])).toEqual([
      ["待处理", 1, ["claude:waiting", "claude:quiet", "claude:old"]], ["完成", 0, []], ["没分列", 0, ["claude:stray"]],
    ]);
    expect(board.lanes.at(-1)?.column.droppable).toBe(false);
    expect(homeSessions(snap).map((s) => s.id)).toEqual(["m1/native/claude:plain"]);
    expect(keeperHome(snap)).toMatchObject({ keepers: [], waiting: [], leaderGroups: [] });
    expect(fleetBranches(snap)).toEqual([]);
    expect([...soloSplit(snap).asking, ...soloSplit(snap).folded].map((s) => s.id)).toEqual(["m1/native/claude:plain"]);
    expect(soloSessionsOf(snap).map((s) => s.id)).toEqual(["m1/native/claude:plain"]);
    expect(treeReposOf(snap).flatMap((r) => r.leaders)).toEqual([]);
    expect(spaceHasWaiting(snap)).toBe(true);
    expect(snap.sessions.at(-1)?.draft).toEqual({ text: "", at: 500, deviceName: "平板" });
  });

  it("sends MoveCard and waits for the fleet to change the column", async () => {
    const connection = setup();
    const s = await welcome(connection, DeviceRole.LIMITED);
    const pending = connection.t.moveCard("m1/plugin:board/claude:waiting", "closed");
    const result = expect(pending).resolves.toBeUndefined();
    await flush();
    expect(s.requests("moveCard").at(-1)?.body.value).toMatchObject({ session: ref("claude:waiting"), column: "closed" });
    s.okAll("moveCard");
    await result;
    expect(connection.t.getSnapshot().boards[0]?.lanes[0]?.cards[0]?.boardColumn).toBe("open");
    const moved = { ...fleet.sessions[1]!, boardColumn: "closed" };
    s.push({ case: "fleetUpdate", value: create(FleetUpdateSchema, { rev: 2n, sessions: [moved] }) });
    await flush();
    expect(connection.t.getSnapshot().boards[0]?.lanes[1]?.cards[0]?.id).toBe("m1/plugin:board/claude:waiting");
  });

  it("shows the self-update grace, honors owner update eligibility, and leaves builds to fleet", async () => {
    const connection = setup();
    const s = await welcome(connection);
    expect(connection.t.getSnapshot().machines).toMatchObject([
      { build: 12, latestBuild: 14, updatesItself: true, behind: false, canUpdate: true },
      { build: 5, latestBuild: 6, updatesItself: false, behind: true, canUpdate: false },
      { build: 0, latestBuild: 6, behind: false },
    ]);
    await vi.advanceTimersByTimeAsync(30_000);
    expect(connection.t.getSnapshot().machines[0]?.behind).toBe(true);
    const pending = connection.t.updateMachine(machineId);
    const result = expect(pending).resolves.toEqual({ build: 14, message: "started" });
    await flush();
    const req = s.requests("updateMachine").at(-1)!;
    expect(req?.body.value).toMatchObject({ machineId });
    s.reply(req.id, { case: "updateStarted", value: create(UpdateStartedSchema, { build: 14n, message: "started" }) });
    await result;
    expect(connection.t.getSnapshot().machines[0]?.build).toBe(12);
  });

  it("maps native setup and counts only rows with a fix", async () => {
    const connection = setup();
    await welcome(connection);
    expect(connection.t.getSnapshot().machines).toMatchObject([
      { setupProblems: 2, setup: [
        { name: "herdr", detail: "herdr 0.9.2-preview · 没在运行" },
        { name: "Antigravity CLI", fix: "运行 herdr integration install antigravity-cli" },
        { name: "Codex", detail: "没装", fix: "" },
      ] },
      { setupProblems: 2, setup: [{ name: "herdr" }, { name: "Pi", fix: "" }, { name: "agent", detail: "一个都没装" }] },
      { setupProblems: 0 },
    ]);
    expect(connection.t.getSnapshot().machines[2]?.setup).toBeUndefined();
  });

  it("announces hub_update, accepts updates for owner and clears on build zero", async () => {
    const connection = setup();
    const s = await welcome(connection);
    expect(s.requests("clientHello")[0]?.body.value).toMatchObject({ capabilities: expect.arrayContaining(["hub_update"]) });
    expect(connection.t.getSnapshot().hub).toMatchObject({ serverVersion: "0.8.1", firelinkUpdate: { build: 88, version: "0.8.2" } });
    s.push({ case: "hubUpdate", value: create(HubUpdateSchema, { build: 0n }) });
    await flush();
    expect(connection.t.getSnapshot().hub.firelinkUpdate).toBeUndefined();
    s.push({ case: "hubUpdate", value: create(HubUpdateSchema, { build: 89n, version: "0.8.3" }) });
    await flush();
    expect(connection.t.getSnapshot().hub.firelinkUpdate).toEqual({ build: 89, version: "0.8.3" });
    const limited = setup();
    await welcome(limited, DeviceRole.LIMITED);
    expect(limited.t.getSnapshot().hub.firelinkUpdate).toBeUndefined();
    expect(limited.t.getSnapshot().machines[0]?.canUpdate).toBe(false);
  });

  it("routes owner persona writes to the injected writer and updates the selected family", async () => {
    const writer = vi.fn<NonNullable<HubTransportOptions["personaWriter"]>>()
      .mockResolvedValueOnce(Response.json({ image_id: "persona-1", mime: "image/png", size: 3, updated_at_ms: NOW }))
      .mockResolvedValueOnce(new Response(null, { status: 404 }));
    const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(Response.json({ ticket: "ticket", expires_at_ms: NOW + 30_000 }));
    const connection = setup({ baseUrl: "https://hub.example.com", authToken: "device-token", personaWriter: writer, fetch });
    await flush();
    await welcome(connection);
    expect(connection.t.getSnapshot().hub.canEditPersonas).toBe(true);
    const blob = new Blob(["img"], { type: "image/png" });
    await connection.t.setPersona("gpt", blob);
    await flush();
    expect(writer).toHaveBeenNthCalledWith(1, "gpt", "PUT", blob);
    expect(connection.t.getSnapshot().personas?.gpt?.url).toBe("/v1/personas/gpt?v=persona-1");
    await connection.t.deletePersona("gpt");
    await flush();
    expect(writer).toHaveBeenNthCalledWith(2, "gpt", "DELETE");
    expect(connection.t.getSnapshot().personas?.gpt).toBeUndefined();
    expect(fetch).toHaveBeenCalledTimes(1);
    const shell = setup({ platform: "android" });
    await welcome(shell);
    expect(shell.t.getSnapshot().hub.canEditPersonas).toBe(false);
    const limited = setup({ personaWriter: writer });
    await welcome(limited, DeviceRole.LIMITED);
    expect(limited.t.getSnapshot().hub.canEditPersonas).toBe(false);
    await expect(limited.t.setPersona("gpt", blob)).rejects.toThrow();
    expect(writer).toHaveBeenCalledTimes(2);
  });

  it("matches the native port gate by owner role, host kind, and tunnel capability", async () => {
    const envs = [
      { envId: "native", hostKind: "" },
      { envId: "wsl:example", hostKind: "herdr" },
      { envId: "runtime", hostKind: "runtime" },
      { envId: "runtime:preview", hostKind: "runtime", caps: ["tunnel"] },
      { envId: "plugin:preview", hostKind: "plugin", caps: ["tunnel"] },
      { envId: "plugin:board", hostKind: "plugin" },
      { envId: "plugin:legacy", hostKind: "" },
    ];
    const portFleet = create(FleetUpdateSchema, {
      rev: 2n,
      full: true,
      envs: envs.map((env) => ({ machineId, ...env })),
      sessions: envs.map((env) => ({ ref: ref("claude:preview", env.envId), agent: "claude" })),
    });
    const allowed = async (role: DeviceRole) => {
      const connection = setup();
      const s = await welcome(connection, role);
      s.push({ case: "fleetUpdate", value: portFleet });
      await flush();
      return connection.t.getSnapshot().sessions.filter((session) => connection.t.canForwardPorts(session)).map((session) => session.id);
    };

    expect(await allowed(DeviceRole.OWNER)).toEqual(
      ["native", "wsl:example", "runtime:preview", "plugin:preview", "plugin:legacy"]
        .map((env) => `${machineId}/${env}/claude:preview`),
    );
    expect(await allowed(DeviceRole.LIMITED)).toEqual([]);
    expect(await allowed(DeviceRole.UNSPECIFIED)).toEqual([]);
  });

  it("resumes a limited device's draft after fleet catch-up and stops writing when the hub declines support", async () => {
    const connection = setup();
    const s = await welcome(connection, DeviceRole.LIMITED);
    const id = "m1/native/claude:plain";
    s.serverClose(1006);
    connection.t.drafts.edit(id, "offline text");
    await vi.advanceTimersByTimeAsync(1_000);
    const resumed = connection.last();
    expect(resumed).not.toBe(s);
    await resumed.welcome("Firelink", { role: DeviceRole.LIMITED });
    await flush();
    resumed.okAll("subscribe");
    expect(resumed.requests("saveDraft")).toHaveLength(0);

    // The catch-up omits this unchanged session, but it remains in the fleet.
    resumed.push({ case: "fleetUpdate", value: create(FleetUpdateSchema, { rev: 2n }) });
    await flush();
    const req = resumed.requests("saveDraft")[0]!;
    expect(req?.body.value).toMatchObject({ session: ref("claude:plain", "native"), text: "offline text", editedAtMs: BigInt(NOW) });
    resumed.replyError(req.id, "unsupported");
    await flush();
    connection.t.drafts.edit(id, "kept locally");
    await vi.advanceTimersByTimeAsync(1_000);
    expect(connection.t.drafts.get(id)).toBe("kept locally");
    expect(resumed.requests("saveDraft")).toHaveLength(1);
  });
});

describe("namedPorts", () => {
  it("uses the first path per valid loopback port and stops after three", () => {
    expect(namedPorts("localhost:00, localhost:65536; HTTPS://[::1]:5173/a.,;: localhost:5173/other 0.0.0.0:10 127.0.0.1:8000/docs。） localhost:3389")).toEqual([
      { port: 5173, path: "/a" }, { port: 10, path: "/" }, { port: 8000, path: "/docs" },
    ]);
    expect(namedPorts("https://example.com:8080/docs localhost:3")).toEqual([]);
  });
});
