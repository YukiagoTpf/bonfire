import { fromBinary } from "@bufbuild/protobuf";

import { PROTOCOL_VERSION } from "@/net/envelope";
import { EnvelopeSchema } from "@/protocol/bonfire/v1/envelope_pb";

/** Bundled into the main process. The renderer cannot supply relay advertisements. */
export function relayMessage(frame: Uint8Array) {
  try {
    const { v, body, id, error } = fromBinary(EnvelopeSchema, frame, { readUnknownFields: false, recursionLimit: 32 });
    if (v === PROTOCOL_VERSION && id === 0n && !error &&
      (body.case === "welcome" || body.case === "fleetUpdate")) return body;
  } catch {
    // The renderer still receives the original frame and applies its own protocol handling.
  }
}
