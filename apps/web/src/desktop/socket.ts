import type { SocketLike } from "@/net/link";

import type { DesktopBridge, WireEvent } from "./bridge";

export function desktopSocket(bridge: Pick<DesktopBridge, "connect" | "send" | "disconnect" | "onWire">): SocketLike {
  const id = crypto.randomUUID();
  const listeners = new Map<string, Array<(event: unknown) => void>>();
  let open = false;
  let closed = false;

  const emit = (type: string, event?: unknown) => {
    for (const listener of listeners.get(type) ?? []) listener(event);
  };
  const unsubscribe = bridge.onWire((event: WireEvent) => {
    if (event.id !== id || closed) return;
    switch (event.type) {
      case "open":
        open = true;
        emit("open");
        break;
      case "message":
        emit("message", { data: event.data });
        break;
      case "close":
        finish(event.code);
        break;
    }
  });
  function finish(code: number) {
    if (closed) return;
    closed = true;
    open = false;
    unsubscribe();
    emit("close", { code, reason: "" });
  }

  void bridge.connect(id).then((accepted) => {
    if (!accepted) finish(1001);
  }).catch(() => finish(1001));
  return {
    binaryType: "arraybuffer",
    addEventListener(type: string, listener: (event: never) => void) {
      const bucket = listeners.get(type) ?? [];
      bucket.push(listener as (event: unknown) => void);
      listeners.set(type, bucket);
    },
    send(data) {
      if (!open) throw new Error("Firelink 未连接");
      bridge.send(id, data);
    },
    close(code = 1000) {
      if (!closed) bridge.disconnect(id);
      finish(code);
    },
  };
}
