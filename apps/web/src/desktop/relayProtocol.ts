import { create, fromBinary } from "@bufbuild/protobuf";

import { encode, PROTOCOL_VERSION } from "@/net/envelope";
import { ClientStateSchema, type DesktopNotifyState } from "@/protocol/bonfire/v1/client_pb";
import { EnvelopeSchema } from "@/protocol/bonfire/v1/envelope_pb";

/** Bundled into the main process for authenticated relay and notification frames. */
export function relayMessage(frame: Uint8Array) {
  try {
    const { v, body, id, replyTo, error } = fromBinary(EnvelopeSchema, frame, { readUnknownFields: false, recursionLimit: 32 });
    if (v === PROTOCOL_VERSION && id === 0n && !error &&
      (body.case === "welcome" || body.case === "fleetUpdate" ||
        (body.case === "desktopNotification" && replyTo === 0n))) return body;
  } catch {
    // The renderer still receives the original frame and applies its own protocol handling.
  }
}

export function desktopNotifyState(state: Pick<DesktopNotifyState, "unlocked" | "ready" | "foreground">) {
  return encode({ case: "clientState", value: create(ClientStateSchema, { desktopNotify: state }) });
}
