import { create } from "@bufbuild/protobuf";
import { expect, it } from "vitest";

import { AttentionRulesSchema, DeviceRole } from "@/protocol/bonfire/v1/client_pb";

import { HubTransport } from "./HubTransport";
import { socketFactory } from "./testing";

const rules = { archiveIdleHours: 0, archiveTests: false, escalateAfterMinutes: 30 };

it("reads and writes all home rule values, including disabled options", async () => {
  const { transport, socket } = await connect(DeviceRole.OWNER, ["teams"]);
  try {
    const get = transport.getAttentionRules();
    const read = socket.requests("getAttentionRules")[0]!;
    socket.reply(read.id, { case: "attentionRules", value: create(AttentionRulesSchema, rules) });
    await expect(get).resolves.toEqual(rules);
    const save = transport.setAttentionRules(rules);
    expect(socket.requests("attentionRules")[0]?.body.value).toMatchObject(rules);
    socket.okAll("attentionRules");
    await save;
    await expect(transport.setAttentionRules({ ...rules, archiveIdleHours: 8761 })).rejects.toThrow();
    expect(socket.requests("attentionRules")).toHaveLength(1);
  } finally { transport.stop(); }
});

it.each([[DeviceRole.LIMITED, ["teams"]], [DeviceRole.OWNER, []]] as const)("requires owner permission and teams for both calls", async (role, caps) => {
  const { transport, socket } = await connect(role, [...caps]);
  try {
    await expect(transport.getAttentionRules()).rejects.toThrow();
    await expect(transport.setAttentionRules(rules)).rejects.toThrow();
    expect(socket.requests("getAttentionRules")).toHaveLength(0);
    expect(socket.requests("attentionRules")).toHaveLength(0);
  } finally { transport.stop(); }
});

async function connect(role: DeviceRole, capabilities: string[]) {
  const { sockets, make } = socketFactory();
  const transport = new HubTransport({ url: "wss://hub.example.com/v1/client", hubName: "Firelink", deviceId: "dev1", appVersion: "dev", socket: make });
  transport.start();
  const socket = sockets[0]!;
  await socket.welcome("Firelink", { role, capabilities });
  return { transport, socket };
}
