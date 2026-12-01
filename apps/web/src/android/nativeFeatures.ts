import type { PortOpener } from "@/model/ports";

import { encodeBase64, type AndroidBridge, type AndroidFeature } from "./bridge";

/** Persona writes over the bridge: WebView interception cannot see a PUT body (docs/android.md 6). */
export function androidPersonaWriter(bridge: Pick<AndroidBridge, "persona">) {
  return async (family: string, method: "PUT" | "DELETE", body?: Blob): Promise<Response> => {
    const reply = method === "PUT"
      ? await bridge.persona({
        family,
        method,
        b64: encodeBase64(new Uint8Array(await (body ?? new Blob()).arrayBuffer())),
        type: body?.type || "image/jpeg",
      })
      : await bridge.persona({ family, method });
    const empty = reply.status === 204 || reply.status === 205 || reply.status === 304;
    return new Response(empty ? null : reply.body || null, { status: reply.status });
  };
}

/** The native port page and its title probe (docs/protocol.md 9.6, docs/android.md 5.2). */
export function androidPortOpener(bridge: Pick<AndroidBridge, "portTitle" | "openPort">): PortOpener {
  return {
    title: (machine, env, port) => bridge.portTitle({ machine, env, port }),
    open: (machine, env, port, path) => bridge.openPort({ machine, env, port, path }),
  };
}

export function hasFeature(features: readonly AndroidFeature[] | undefined, feature: AndroidFeature): boolean {
  return features?.includes(feature) ?? false;
}
