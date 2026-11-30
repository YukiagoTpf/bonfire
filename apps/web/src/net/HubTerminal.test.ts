import { create } from "@bufbuild/protobuf";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

import { DeviceRole, FleetUpdateSchema, ReturnedToComputerSchema, WelcomeSchema } from "@/protocol/bonfire/v1/client_pb";
import { TerminalFrameSchema, TerminalMode, TerminalStateSchema } from "@/protocol/bonfire/v1/terminal_pb";
import { EnvSchema, SessionRefSchema, SessionSummarySchema } from "@/protocol/bonfire/v1/types_pb";
import { MaybeDoneError } from "@/model/transport";

import { HubTransport } from "./HubTransport";
import { socketFactory, type FakeSocket } from "./testing";

const key = "m1/native/claude:a";
const runtimeKey = "m1/runtime/claude:b";
const ref = create(SessionRefSchema, { machineId: "m1", envId: "native", sessionId: "claude:a" });
const runtimeRef = create(SessionRefSchema, { machineId: "m1", envId: "runtime", sessionId: "claude:b" });
const size = { cols: 40, rows: 26 };
const flush = () => vi.advanceTimersByTimeAsync(0);
const body = (s: FakeSocket, kind: Parameters<FakeSocket["requests"]>[0]) => s.requests(kind).at(-1)?.body.value;
const terminalSub = (s: FakeSocket) => s.requests("subscribe").findLast((message) => message.body.case === "subscribe" && message.body.value.topic === `terminal/${key}`)!;

function setup() {
  const { sockets, make } = socketFactory();
  const transport = new HubTransport({ url: "wss://hub.example.com/v1/client", deviceId: "dev1", hubName: "Firelink", appVersion: "dev", socket: make, random: () => 0 });
  transport.start();
  return { transport, socket: () => sockets.at(-1)! };
}

async function welcome(s: FakeSocket, role = DeviceRole.OWNER) {
  s.open();
  s.reply(s.requests("clientHello").at(-1)!.id, {
    case: "welcome", value: create(WelcomeSchema, { role, capabilities: ["terminal"], deviceId: "dev1" }),
  });
  await flush();
  s.push({ case: "fleetUpdate", value: create(FleetUpdateSchema, {
    rev: 1n,
    full: true,
    envs: [create(EnvSchema, { machineId: "m1", envId: "native", hostKind: "herdr" }), create(EnvSchema, { machineId: "m1", envId: "runtime", hostKind: "runtime" })],
    sessions: [
      create(SessionSummarySchema, { ref, title: "Test", agent: "claude" }),
      create(SessionSummarySchema, { ref: runtimeRef, title: "Runtime", agent: "claude" }),
    ],
  }) });
  await flush();
}

const listener = () => ({ frame: vi.fn(), reset: vi.fn(), status: vi.fn() });
const state = (mode: TerminalMode) => create(TerminalStateSchema, { session: ref, mode });

function frame(s: FakeSocket, seq: bigint, full = false, epoch = "epoch-a") {
  s.push({ case: "terminalFrame", value: create(TerminalFrameSchema, {
    session: ref, epoch, seq, full, cols: 72, rows: 24, data: new Uint8Array([97]),
  }) });
}

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

it("advertises terminal, mirrors herdr for a limited device and hides runtime", async () => {
  const { transport, socket } = setup();
  const s = socket();
  await welcome(s, DeviceRole.LIMITED);
  expect(body(s, "clientHello")).toMatchObject({ capabilities: ["runtime", "terminal", "ledger", "plugins", "hub_plugins", "fire_keeper_swap"] });
  expect(transport.terminalAccess(key)).toEqual({ mirror: true, control: false, focus: false });
  expect(transport.terminalAccess(runtimeKey)).toEqual({ mirror: false, control: false, focus: false });
  expect(() => transport.openTerminal(runtimeKey, listener())).toThrow();
  const term = transport.openTerminal(key, listener());
  s.okAll("subscribe");
  await flush();
  await term.take(size);
  await expect(transport.returnToComputer(key)).rejects.toThrow();
  expect(s.requests("terminalControl")).toHaveLength(0);
  expect(s.requests("returnToComputer")).toHaveLength(0);
  transport.stop();
});

it("applies ordered frames including early replay, coalesces gaps, and resumes as mirror on reconnection", async () => {
  const { transport, socket } = setup();
  const s = socket();
  await welcome(s);
  const seen = listener();
  transport.openTerminal(key, seen);
  const sub = terminalSub(s);
  expect(sub.body.value).toMatchObject({ since: 0n, terminal: { epoch: "" } });
  expect(sub.body.value).not.toHaveProperty("terminal.control");
  frame(s, 1n, true);
  frame(s, 2n);
  frame(s, 2n);
  frame(s, 4n);
  frame(s, 5n);
  expect(seen.frame).toHaveBeenCalledTimes(2);
  expect(seen.reset).toHaveBeenCalledOnce();
  expect(s.requests("subscribe")).toHaveLength(2);
  s.okAll("subscribe");
  await flush();
  const resync = terminalSub(s);
  expect(resync.id).not.toBe(sub.id);
  expect(resync.body.value).toMatchObject({ since: 0n, terminal: { epoch: "" } });
  frame(s, 6n, true, "epoch-b");
  s.okAll("subscribe");
  await flush();
  s.serverClose(1006);
  await vi.advanceTimersByTimeAsync(1_000);
  await welcome(socket());
  const resumed = terminalSub(socket()).body.value;
  expect(resumed).toMatchObject({ since: 6n, terminal: { epoch: "epoch-b", force: false } });
  expect(resumed).not.toHaveProperty("terminal.control");
  transport.stop();
});

it("requires explicit force, sends only while driving, and disables input after loss or release", async () => {
  const { transport, socket } = setup();
  const s = socket();
  await welcome(s);
  const seen = listener();
  const term = transport.openTerminal(key, seen);
  s.push({ case: "terminalState", value: state(TerminalMode.MIRROR) });
  s.okAll("subscribe");
  await flush();
  term.input("x");
  expect(s.requests("terminalInput")).toHaveLength(0);

  const take = term.take(size);
  const attempt = s.requests("terminalControl")[0]!;
  expect(attempt.body.value).toMatchObject({ size, force: false });
  s.replyError(attempt.id, "attach_busy");
  await take;
  expect(seen.status).toHaveBeenLastCalledWith(expect.objectContaining({ mode: "busy" }));
  expect(s.requests("terminalControl")).toHaveLength(1);

  const force = term.take(size, true);
  const forced = s.requests("terminalControl")[1]!;
  expect(forced.body.value).toMatchObject({ force: true });
  s.reply(forced.id, { case: "terminalState", value: state(TerminalMode.CONTROL) });
  await force;
  term.input("你好");
  expect(body(s, "terminalInput")).toMatchObject({ data: new TextEncoder().encode("你好") });
  term.resize(size);
  expect(s.requests("terminalResize")).toHaveLength(0);
  term.resize({ cols: 45, rows: 26 });
  expect(body(s, "terminalResize")).toMatchObject({ size: { cols: 45, rows: 26 } });
  term.scroll(-2);
  expect(body(s, "terminalScroll")).toMatchObject({ lines: -2 });

  term.visibility(false);
  expect(body(s, "terminalRelease")).toMatchObject({ afterSeconds: 25 });
  term.input("x");
  expect(s.requests("terminalInput")).toHaveLength(1);
  term.visibility(true);
  expect(body(s, "terminalControl")).toMatchObject({ size: { cols: 45, rows: 26 }, force: false });
  s.push({ case: "terminalState", value: state(TerminalMode.TAKEN) });
  const resumed = s.requests("terminalControl").at(-1)!;
  s.reply(resumed.id, { case: "terminalState", value: state(TerminalMode.CONTROL) });
  await flush();
  term.input("x");
  expect(s.requests("terminalInput")).toHaveLength(1);
  term.close();
  await flush();
  expect(s.sent.at(-2)?.body.case).toBe("terminalRelease");
  expect(s.sent.at(-1)?.body.case).toBe("unsubscribe");
  transport.stop();
});

it("waits for an in-flight subscribe to settle before leaving and reopening the same terminal", async () => {
  const { transport, socket } = setup();
  const s = socket();
  await welcome(s);
  transport.openTerminal(key, listener()).close();
  transport.openTerminal(key, listener());
  expect(s.requests("unsubscribe")).toHaveLength(0);
  expect(s.requests("subscribe")).toHaveLength(2);
  s.okAll("subscribe");
  await flush();
  expect(s.requests("unsubscribe")).toHaveLength(1);
  expect(s.requests("subscribe")).toHaveLength(2);
  s.okAll("unsubscribe");
  await flush();
  expect(s.requests("subscribe")).toHaveLength(3);
  transport.stop();
});

it("returns a herdr session to the computer and does not replay an unanswered focus request", async () => {
  const { transport, socket } = setup();
  const s = socket();
  await welcome(s);
  const handoff = transport.returnToComputer(key);
  expect(body(s, "returnToComputer")).toMatchObject({ session: ref, focus: true });
  s.reply(s.requests("returnToComputer")[0]!.id, { case: "returnedToComputer", value: create(ReturnedToComputerSchema, { focused: true, handedBack: 2, released: true }) });
  await expect(handoff).resolves.toMatchObject({ focused: true, handedBack: 2, released: true });
  const next = expect(transport.returnToComputer(key)).rejects.toBeInstanceOf(MaybeDoneError);
  s.serverClose(1006);
  await next;
  await vi.advanceTimersByTimeAsync(1_000);
  await welcome(socket());
  expect(socket().requests("returnToComputer")).toHaveLength(0);
  transport.stop();
});
