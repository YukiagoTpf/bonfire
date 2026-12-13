import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

import { FleetUpdateSchema, SessionSnapshotSchema, type Subscribe } from "@/protocol/bonfire/v1/client_pb";
import { SessionSummarySchema, type SessionSummary } from "@/protocol/bonfire/v1/types_pb";

import { HubTransport } from "./HubTransport";
import { socketFactory } from "./testing";

const cursor = (seq: bigint) => ({ seq, epoch: `position-${seq}` });
const ref = (id: string) => ({ machineId: "m", envId: "env", sessionId: id });
const caps = ["fleet_resume", "spaces", "ledger"];
const flush = () => vi.advanceTimersByTimeAsync(0);
const transports: HubTransport[] = [];

function fixture() {
  const { make, sockets } = socketFactory();
  const t = new HubTransport({
    url: "wss://hub.example.com/v1/client", deviceId: "dev1", hubName: "Firelink", appVersion: "dev",
    platform: "android", socket: make, visible: () => true, random: () => 0,
  });
  transports.push(t);
  t.start();
  const socket = () => sockets.at(-1)!;
  const subscriptions = () => socket().requests("subscribe").map((r) => r.body.value as Subscribe);
  async function welcome(capabilities = caps) {
    await socket().welcome("Firelink", { capabilities });
    await flush();
    socket().okAll("subscribe");
  }
  async function reconnect(capabilities = caps) {
    const previous = socket();
    previous.serverClose(1006);
    // Three short-lived connections back off for 700, 1400 and 2800 ms.
    await vi.advanceTimersByTimeAsync(3_000);
    expect(socket()).not.toBe(previous);
    await welcome(capabilities);
  }
  async function push(update: MessageInitShape<typeof FleetUpdateSchema>) {
    socket().push({ case: "fleetUpdate", value: create(FleetUpdateSchema, update) });
    await flush();
  }
  return { t, socket, subscriptions, welcome, reconnect, push };
}

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(1_800_000_000_000);
});
afterEach(() => {
  for (const t of transports.splice(0)) t.stop();
  vi.useRealTimers();
});

it("recovers one gap from the last applied cursor and keeps session history separate", async () => {
  const { t, socket, subscriptions, welcome, reconnect, push } = fixture();
  await welcome();
  expect(socket().requests("clientHello")[0]?.body.value).toMatchObject({ capabilities: expect.arrayContaining(["fleet_resume"]) });
  expect(subscriptions()[0]?.fleetCursor).toBeUndefined();
  await push({ full: true, rev: 3n, cursor: cursor(8n), sessions: [{ ref: ref("a"), title: "first" }] });
  t.watch("m/env/a");
  await flush();
  socket().okAll("subscribe");
  socket().push({ case: "sessionSnapshot", value: create(SessionSnapshotSchema, {
    session: ref("a"), history: "h", turns: [{ turnId: "turn", seqFrom: 1n, seqTo: 5n }],
  }) });
  await vi.advanceTimersByTimeAsync(200);
  await push({ rev: 4n, afterCursor: cursor(8n), cursor: cursor(11n), sessions: [{ ref: ref("a"), title: "live" }] });
  await reconnect();
  expect(subscriptions()).toMatchObject([
    { topic: "fleet", since: 0n, fleetCursor: cursor(11n) },
    { topic: "session/m/env/a", since: 5n, history: "h" },
  ]);
  await push({ rev: 4n, afterCursor: cursor(11n), cursor: cursor(11n), replaceSpaces: true });
  for (const seq of [13n, 14n]) {
    await push({ afterCursor: cursor(seq - 1n), cursor: cursor(seq), deleted: [{ kind: "session", key: "m/env/a" }] });
  }
  expect(t.getSnapshot().sessions[0]?.title).toBe("live");
  expect(subscriptions()).toHaveLength(3);
  expect(subscriptions().at(-1)).toMatchObject({ topic: "fleet", fleetCursor: cursor(11n) });
  socket().okAll("subscribe");
  await push({ rev: 7n, afterCursor: cursor(11n), cursor: cursor(14n), replay: [
    { rev: 5n, deleted: [{ kind: "session", key: "m/env/a" }] },
    { rev: 6n, sessions: [{ ref: ref("a"), title: "new" }] },
    { rev: 7n, sessions: [{ ref: ref("b"), title: "other" }] },
  ] });
  expect(t.getSnapshot().sessions.map((s) => s.title).sort()).toEqual(["new", "other"]);
  await push({ afterCursor: { seq: 14n, epoch: "fork" }, cursor: cursor(15n) });
  expect(subscriptions().at(-1)?.fleetCursor).toMatchObject(cursor(14n));
  await push({ full: true, rev: 1n, cursor: cursor(2n), sessions: [{ ref: ref("c") }] });
  expect(t.getSnapshot().sessions.map((s) => s.id)).toEqual(["m/env/c"]);
  await reconnect(["spaces"]);
  expect(subscriptions()[0]).toMatchObject({ since: 0n });
  expect(subscriptions()[0]?.fleetCursor).toBeUndefined();
  await push({ full: true, rev: 99n });
  await reconnect();
  expect(subscriptions()[0]?.fleetCursor).toBeUndefined();
});

it("maps a seeded stream of removals and replacements like a fresh snapshot over fake sockets", async () => {
  const a = fixture();
  const b = fixture();
  await a.welcome();
  await b.welcome();
  await a.push({ full: true, cursor: cursor(0n) });
  const sessions = new Map<string, SessionSummary>();
  let seed = 41;
  for (let round = 0; round < 6; round++) {
    const replay: MessageInitShape<typeof FleetUpdateSchema>[] = [];
    const start = BigInt(round * 32);
    for (let j = 1; j <= 32; j++) {
      seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
      const id = String((seed >>> 8) % 10);
      const rev = start + BigInt(j);
      if (seed % 3 === 0) {
        replay.push({ rev, deleted: [{ kind: "session", key: `m/env/${id}` }] });
        sessions.delete(id);
      } else {
        const row = create(SessionSummarySchema, { ref: ref(id), title: String(seed), updatedAtMs: rev, rev });
        replay.push({ rev, sessions: [row] });
        sessions.set(id, row);
      }
    }
    const rev = start + 32n;
    await a.push({ afterCursor: cursor(start), cursor: cursor(rev), rev, replay });
    await b.push({ full: true, cursor: cursor(rev), rev, sessions: [...sessions.values()] });
    expect(a.t.getSnapshot().homeFleet).toEqual(b.t.getSnapshot().homeFleet);
    expect(a.t.getSnapshot().sessions).toEqual(b.t.getSnapshot().sessions);
  }
});
