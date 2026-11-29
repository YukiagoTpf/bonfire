// A WebSocket and a hub's side of it, for the tests of link.ts and
// HubTransport.ts. Not used by the app.

import { create, toBinary, type MessageInitShape } from "@bufbuild/protobuf";

import { OkSchema, WelcomeSchema } from "@/protocol/bonfire/v1/client_pb";
import { EnvelopeSchema, type Envelope } from "@/protocol/bonfire/v1/envelope_pb";
import { ErrorSchema } from "@/protocol/bonfire/v1/types_pb";

import { decode, encode, type Body } from "./envelope";
import type { SocketLike } from "./link";

type Listener = (ev: never) => void;

export class FakeSocket implements SocketLike {
  binaryType = "blob";
  readonly url: string;
  /** What the page sent, decoded. */
  readonly sent: Envelope[] = [];
  closed?: { code?: number; reason?: string };
  /** Make send() throw, as a socket that cannot write. */
  failSend = false;
  private readonly listeners = new Map<string, Listener[]>();

  constructor(url: string) {
    this.url = url;
  }

  addEventListener(type: string, listener: Listener): void {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), listener]);
  }

  send(data: Uint8Array): void {
    if (this.failSend) throw new Error("not open");
    this.sent.push(decode(data));
  }

  close(code?: number, reason?: string): void {
    this.closed = { code, reason };
  }

  private emit(type: string, ev: unknown) {
    for (const l of this.listeners.get(type) ?? []) (l as (e: unknown) => void)(ev);
  }

  // --- the hub's side ---

  open(): void {
    this.emit("open", {});
  }

  /** An event from the hub. */
  push(body: Body): void {
    this.emit("message", { data: toBuffer(encode(body)) });
  }

  /** A reply to the request with this id. */
  reply(id: bigint, body: Body): void {
    this.emit("message", { data: toBuffer(encode(body, 0n, id)) });
  }

  /** An error reply: no body, an Error (docs/protocol.md §2.2). */
  replyError(id: bigint, code: string, message = code, fields: Omit<MessageInitShape<typeof ErrorSchema>, "code" | "message"> = {}): void {
    const env = create(EnvelopeSchema, { v: 1, replyTo: id, error: create(ErrorSchema, { ...fields, code, message } as MessageInitShape<typeof ErrorSchema>) });
    this.emit("message", { data: toBuffer(toBinary(EnvelopeSchema, env)) });
  }

  serverClose(code: number, reason = ""): void {
    this.emit("close", { code, reason });
  }

  /** The requests of this kind the page sent. */
  requests(kind: NonNullable<Body["case"]>): Envelope[] {
    return this.sent.filter((e) => e.body.case === kind);
  }

  /** Opens and says welcome to the hello; resolves once the page took it in. */
  async welcome(hubName = "Firelink", extra: Omit<MessageInitShape<typeof WelcomeSchema>, "hubId" | "hubName" | "deviceId"> = {}): Promise<void> {
    this.open();
    const hello = this.requests("clientHello").at(-1);
    if (!hello) throw new Error("no hello");
    this.reply(hello.id, { case: "welcome", value: create(WelcomeSchema, { ...extra, hubId: "hub1", hubName, deviceId: "dev1" } as MessageInitShape<typeof WelcomeSchema>) });
    for (let i = 0; i < 5; i++) await Promise.resolve();
  }

  /** Answers every request of this kind with Ok. */
  okAll(kind: NonNullable<Body["case"]>): void {
    for (const r of this.requests(kind)) this.reply(r.id, { case: "ok", value: create(OkSchema) });
  }
}

function toBuffer(bytes: Uint8Array): ArrayBuffer {
  return bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength) as ArrayBuffer;
}

/** Every socket the link opened, in order. */
export function socketFactory(): { sockets: FakeSocket[]; make: (url: string) => FakeSocket } {
  const sockets: FakeSocket[] = [];
  return {
    sockets,
    make: (url) => {
      const s = new FakeSocket(url);
      sockets.push(s);
      return s;
    },
  };
}
