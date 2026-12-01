import { create } from "@bufbuild/protobuf";
import { expect, it } from "vitest";

import { DeviceRole, InviteKind, InviteSchema } from "@/protocol/bonfire/v1/client_pb";

import { HubTransport } from "./HubTransport";
import { socketFactory } from "./testing";

it("encodes device and computer invites and keeps the Firelink's result", async () => {
  const { transport, socket } = await connect(DeviceRole.OWNER, ["invites"]);
  try {
    for (const kind of ["device", "machine"] as const) {
      const pending = transport.createInvite(kind, " my-device ", true);
      const sent = socket.requests("createInvite").at(-1)!;
      expect(sent.body.value).toMatchObject({ name: "my-device", kind: kind === "device" ? InviteKind.DEVICE : InviteKind.MACHINE, limited: kind === "device" });
      const invite = create(InviteSchema, { code: "SAMPLE", expiresAtMs: 1000n, link: "bonfire://kindle", installSh: "bonfire kindle", installPs1: "bonfire.exe kindle", cli: "bonfire kindle" });
      socket.reply(sent.id, { case: "invite", value: invite });
      await expect(pending).resolves.toMatchObject({ code: invite.code, link: invite.link, cli: invite.cli, installSh: invite.installSh, installPs1: invite.installPs1, expiresAtMs: 1000 });
    }
    await expect(transport.createInvite("device", "字".repeat(22), false)).rejects.toThrow("64");
    expect(socket.requests("createInvite")).toHaveLength(2);
  } finally { transport.stop(); }
});

it.each([[DeviceRole.OWNER, []], [DeviceRole.LIMITED, ["invites"]]] as const)("does not offer invites without permission and capability", async (role, caps) => {
  const { transport, socket } = await connect(role, [...caps]);
  try {
    await expect(transport.createInvite("machine", "my-computer", false)).rejects.toThrow();
    expect(socket.requests("createInvite")).toHaveLength(0);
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
