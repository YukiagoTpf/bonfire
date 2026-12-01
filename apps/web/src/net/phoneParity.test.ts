import { create } from "@bufbuild/protobuf";
import { expect, it } from "vitest";

import { DeviceRole } from "@/protocol/bonfire/v1/client_pb";
import { PairRequestSchema, PairRequestsUpdateSchema } from "@/protocol/bonfire/v1/pair_requests_pb";

import { HubTransport, type HubTransportOptions } from "./HubTransport";
import { socketFactory } from "./testing";

function setup(options: Record<string, unknown> = {}) {
  const { sockets, make } = socketFactory();
  const transport = new HubTransport({
    url: "wss://hub.example.com/v1/client", hubName: "Firelink", deviceId: "dev1", appVersion: "dev", socket: make,
    ...options,
  } as HubTransportOptions);
  transport.start();
  return { transport, socket: sockets[0]! };
}

it("opts in to sign-in requests and handles a full list and both RPCs", async () => {
  const { transport, socket } = setup({ announcePairRequests: true });
  try {
    await socket.welcome("Firelink", { role: DeviceRole.OWNER, capabilities: ["pair_requests"] });
    expect(socket.requests("clientHello")[0]?.body.value).toMatchObject({ capabilities: expect.arrayContaining(["pair_requests"]) });
    expect(transport.getSnapshot().hub.caps).toMatchObject({ pairRequests: true });
    const request = create(PairRequestSchema, { requestId: "r1", matchCode: "0427", expiresAtMs: BigInt(Date.now() + 60_000) });
    socket.push({ case: "pairRequestsUpdate", value: create(PairRequestsUpdateSchema, { pending: [request, request] }) });
    await Promise.resolve();
    expect(transport.getSnapshot().pairRequests).toMatchObject([{ requestId: "r1" }]);

    const get = transport.getPairRequest("r1");
    const lookup = socket.requests("getPairRequest")[0]!;
    expect(lookup.body.value).toMatchObject({ requestId: "r1" });
    socket.reply(lookup.id, { case: "pairRequest", value: request });
    await expect(get).resolves.toMatchObject({ requestId: "r1", matchCode: "0427" });

    const answer = transport.answerPairRequest("r1", true, true);
    expect(socket.requests("answerPairRequest")[0]?.body.value).toMatchObject({ requestId: "r1", approve: true, limited: true });
    socket.okAll("answerPairRequest");
    await answer;
    expect(transport.getSnapshot().pairRequests).toEqual([]);
    const deny = transport.answerPairRequest("r2", false, false);
    expect(socket.requests("answerPairRequest").at(-1)?.body.value).toMatchObject({ requestId: "r2", approve: false, limited: false });
    socket.okAll("answerPairRequest");
    await deny;
  } finally {
    transport.stop();
  }
});

it.each([
  { options: {}, role: DeviceRole.OWNER, capabilities: ["pair_requests"] },
  { options: { announcePairRequests: true }, role: DeviceRole.LIMITED, capabilities: ["pair_requests"] },
  { options: { announcePairRequests: true }, role: DeviceRole.OWNER, capabilities: [] },
])("requires both an owner and a negotiated sign-in capability", async ({ options, role, capabilities }) => {
  const { transport, socket } = setup(options);
  try {
    await socket.welcome("Firelink", { role, capabilities });
    expect(transport.getSnapshot().hub.caps.pairRequests).toBe(false);
    socket.push({ case: "pairRequestsUpdate", value: create(PairRequestsUpdateSchema, { pending: [create(PairRequestSchema, { requestId: "r1" })] }) });
    await Promise.resolve();
    expect(transport.getSnapshot().pairRequests).toEqual([]);
    await expect(transport.getPairRequest("r1")).rejects.toThrow();
    await expect(transport.answerPairRequest("r1", false, false)).rejects.toThrow();
    expect(socket.requests("getPairRequest")).toHaveLength(0);
    expect(socket.requests("answerPairRequest")).toHaveLength(0);
  } finally {
    transport.stop();
  }
});
