import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { expect, it } from "vitest";

import { MaybeDoneError } from "@/model/transport";
import { DeviceRole, FleetUpdateSchema } from "@/protocol/bonfire/v1/client_pb";
import { Attention, SessionRefSchema, SessionState, SessionSummarySchema } from "@/protocol/bonfire/v1/types_pb";

import { HubTransport } from "./HubTransport";
import { socketFactory } from "./testing";

const id = "m/native/codex:a";
const ref = create(SessionRefSchema, { machineId: "m", envId: "native", sessionId: "codex:a" });

async function connect(role = DeviceRole.LIMITED, capabilities = ["titles", "briefs"]) {
  const { sockets, make } = socketFactory();
  const transport = new HubTransport({ url: "wss://hub.example.com/v1/client", hubName: "Firelink", deviceId: "dev1", appVersion: "dev", socket: make });
  transport.start();
  const socket = sockets[0]!;
  await socket.welcome("Firelink", { role, capabilities });
  let rev = 0n;
  const fleet = async (fields: MessageInitShape<typeof SessionSummarySchema> = {}) => {
    socket.push({ case: "fleetUpdate", value: create(FleetUpdateSchema, { rev: ++rev, sessions: [summary(fields)] }) });
    await Promise.resolve();
  };
  await fleet();
  return { transport, socket, fleet, session: () => transport.getSnapshot().sessions[0] };
}

const summary = (fields: MessageInitShape<typeof SessionSummarySchema> = {}) =>
  create(SessionSummarySchema, { ref, agent: "codex", title: "Agent title", ...fields });

it("renames and restores a session, reconciling fleet confirmations and rolling back to newer authority on failure", async () => {
  const { transport, socket, fleet, session } = await connect();
  try {
    const rename = transport.setSessionTitle(id, " New\nname ");
    expect(socket.requests("setSessionTitle").at(-1)?.body.value).toMatchObject({ session: ref, title: "New name" });
    await Promise.resolve();
    expect(session()).toMatchObject({ title: "New name", titleByUser: true, agentTitle: "Agent title" });
    await fleet({ title: "New name", titleByUser: true, agentTitle: "Agent title" });
    socket.okAll("setSessionTitle");
    await rename;

    const reset = transport.setSessionTitle(id, "");
    expect(socket.requests("setSessionTitle").at(-1)?.body.value).toMatchObject({ title: "" });
    await Promise.resolve();
    expect(session()).toMatchObject({ title: "Agent title", titleByUser: false });
    await fleet({ title: "From another device", titleByUser: true, agentTitle: "Agent title" });
    socket.replyError(socket.requests("setSessionTitle").at(-1)!.id, "invalid");
    await expect(reset).rejects.toThrow();
    expect(session()).toMatchObject({ title: "From another device", titleByUser: true });
  } finally { transport.stop(); }
});

it("encodes mute and archive while leaving the attention grouping to fleet", async () => {
  const { transport, socket, fleet, session } = await connect();
  try {
    const mute = transport.setSessionMuted(id, true);
    const archive = transport.archiveSession(id, true);
    expect(socket.requests("setSessionMuted")[0]?.body.value).toMatchObject({ session: ref, muted: true });
    expect(socket.requests("archiveSession")[0]?.body.value).toMatchObject({ session: ref, archived: true });
    await Promise.resolve();
    expect(session()).toMatchObject({ muted: true, archived: true, attention: "quiet" });
    socket.okAll("setSessionMuted");
    socket.okAll("archiveSession");
    await Promise.all([mute, archive]);
    await fleet({ muted: true, archivedAtMs: 1000n, attention: Attention.ARCHIVED });
    expect(session()).toMatchObject({ muted: true, archived: true, attention: "archived" });
    await fleet({ muted: false, archivedAtMs: 0n, attention: Attention.QUIET });
    expect(session()).toMatchObject({ muted: false, archived: false, attention: "quiet" });
  } finally { transport.stop(); }
});

it("encodes compact and refuses it while the agent is working even when muted", async () => {
  const { transport, socket, fleet } = await connect();
  try {
    const compact = transport.compactSession(id);
    expect(socket.requests("compact")[0]?.body.value).toMatchObject({ session: ref });
    socket.okAll("compact");
    await compact;
    await fleet({ muted: true, state: SessionState.WORKING, attention: Attention.QUIET });
    await expect(transport.compactSession(id)).rejects.toThrow("工作");
    expect(socket.requests("compact")).toHaveLength(1);
  } finally { transport.stop(); }
});

it("treats a legacy Firelink compact timeout as uncertain delivery", async () => {
  const { transport, socket } = await connect();
  try {
    const compact = transport.compactSession(id);
    socket.replyError(socket.requests("compact")[0]!.id, "internal", "internal error");
    await expect(compact).rejects.toBeInstanceOf(MaybeDoneError);
  } finally { transport.stop(); }
});

it.each([
  { role: DeviceRole.UNSPECIFIED, caps: ["titles", "briefs"] },
  { role: DeviceRole.OWNER, caps: [] },
])("gates title, mute and archive by Welcome permissions", async ({ role, caps }) => {
  const { transport, socket } = await connect(role, caps);
  try {
    await expect(transport.setSessionTitle(id, "Name")).rejects.toThrow();
    await expect(transport.setSessionMuted(id, true)).rejects.toThrow();
    await expect(transport.archiveSession(id, true)).rejects.toThrow();
    expect(socket.requests("setSessionTitle")).toHaveLength(0);
    expect(socket.requests("setSessionMuted")).toHaveLength(0);
    expect(socket.requests("archiveSession")).toHaveLength(0);
  } finally { transport.stop(); }
});
