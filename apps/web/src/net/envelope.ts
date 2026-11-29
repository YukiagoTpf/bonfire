// One WebSocket binary frame carries one Envelope (docs/protocol.md §2.2).
// Requests have an id; replies name it in reply_to and carry a body or an
// error; events have neither.

import { create, fromBinary, toBinary } from "@bufbuild/protobuf";

import { EnvelopeSchema, type Envelope } from "@/protocol/bonfire/v1/envelope_pb";

/** The protocol's major version (docs/protocol.md §2.2). */
export const PROTOCOL_VERSION = 1;

/** A hub frame is at most 2 MB; the sender does not send a bigger one (docs/protocol.md §10). */
export const MAX_FRAME = 2 << 20;

export type Body = Envelope["body"];

/** The kind of a body, e.g. "fleetUpdate". */
export type BodyCase = NonNullable<Body["case"]>;

export function encode(body: Body, id = 0n, replyTo = 0n): Uint8Array {
  return toBinary(EnvelopeSchema, create(EnvelopeSchema, { v: PROTOCOL_VERSION, id, replyTo, body }));
}

/** A frame as an Envelope; throws on bytes that are not one. */
export function decode(bytes: Uint8Array): Envelope {
  return fromBinary(EnvelopeSchema, bytes);
}
