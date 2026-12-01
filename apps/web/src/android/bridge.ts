import type { PairInput, Space, WireEvent } from "@/desktop/bridge";

export const BRIDGE_VERSION = 1;
const REQUEST_TIMEOUT = 15_000;

export interface AndroidWebMessage {
  postMessage(message: string): void;
  onmessage?: ((event: { data: string }) => void) | null;
  addEventListener?(type: "message", listener: (event: { data: string }) => void): void;
}

declare global {
  interface Window {
    bonfireAndroid?: AndroidWebMessage;
  }
}

export type AndroidFeature = "ports" | "htmlPage" | "persona";

export interface AndroidState {
  spaces: Space[];
  current: Space | null;
  attention: string[];
  foreground: boolean;
  update: AndroidUpdate;
  bridgeVersion?: number;
  features?: readonly AndroidFeature[];
}

export interface AndroidUpdate {
  state: "none" | "available" | "downloading" | "ready" | "failed";
  build?: number;
  progress?: number;
  message?: string;
}

export type AndroidRoute =
  | { kind: "session"; key: string }
  | { kind: "project"; name: string }
  | { kind: "home" | "needs_you" | "space" }
  | { kind: "pair" | "approve"; link: string }
  | { kind: "pair_request"; id: string };

export type TurnDone = "TURN_DONE_PUSH_UNSPECIFIED" | "TURN_DONE_PUSH_ALWAYS" | "TURN_DONE_PUSH_LONG" | "TURN_DONE_PUSH_NEVER";

interface AndroidPreferences {
  turnDone: TurnDone;
  muteNeedsYou: boolean;
  pushAtComputer: boolean;
  liveNotification: boolean;
}

export interface AndroidSettings extends AndroidPreferences {
  pushStatus: string;
  notificationsAllowed: boolean;
  pushAvailable: boolean;
  version: { name: string; build: number; commit: string };
}

type SettingKey = keyof AndroidPreferences;
type FileToOpen = { path: string; name: string; type: string };
type UploadStart = { query: string; size: number; type: string; name: string };
type UploadReply = { status: number; body: unknown };
export type AndroidPortTarget = { machine: string; env: string; port: number };
export type AndroidPersonaRequest =
  | { family: string; method: "PUT"; b64: string; type: string }
  | { family: string; method: "DELETE" };
export type AndroidPersonaReply = { status: number; body: string };
type NativeWire = Exclude<WireEvent, { type: "message" }> | { id: string; type: "message"; b64: string };
type Events = { state: AndroidState; route: AndroidRoute; back: { id: number }; wire: NativeWire };

export class AndroidBridgeError extends Error {
  constructor(readonly code: string, message: string) {
    super(message);
  }
}

export function encodeBase64(bytes: Uint8Array): string {
  let binary = "";
  for (let i = 0; i < bytes.length; i += 8192) {
    binary += String.fromCharCode(...bytes.subarray(i, i + 8192));
  }
  return btoa(binary);
}

export function decodeBase64(value: string): ArrayBuffer {
  const binary = atob(value);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < bytes.length; i++) bytes[i] = binary.charCodeAt(i);
  return bytes.buffer;
}

export function createAndroidBridge(endpoint: AndroidWebMessage) {
  const listeners: { [K in keyof Events]: Set<(value: Events[K]) => void> } = {
    state: new Set(), route: new Set(), back: new Set(), wire: new Set(),
  };
  const pending = new Map<number, (reply: { ok: boolean; v?: unknown; err?: string; msg?: string }) => void>();
  let nextId = 0;
  let started = false;

  type EventMessage = { [K in keyof Events]: { t: "ev"; ev: K; v: Events[K] } }[keyof Events];
  type ResponseMessage = { t: "res"; id: number; ok: boolean; v?: unknown; err?: string; msg?: string };
  const receive = ({ data }: { data: string }) => {
    let message: EventMessage | ResponseMessage | null;
    try { message = JSON.parse(data); } catch { return; }
    if (message?.t === "res" && typeof message.ok === "boolean") {
      pending.get(message.id)?.(message);
    } else if (message?.t === "ev" && message.v && typeof message.v === "object") {
      switch (message.ev) {
        case "state": for (const fn of listeners.state) fn(message.v); break;
        case "route": for (const fn of listeners.route) fn(message.v); break;
        case "back": for (const fn of listeners.back) fn(message.v); break;
        case "wire": for (const fn of listeners.wire) fn(message.v); break;
      }
    }
  };
  if (endpoint.addEventListener) endpoint.addEventListener("message", receive);
  // oxlint-disable-next-line unicorn/prefer-add-event-listener -- Some injected WebMessageListener objects expose only onmessage.
  else endpoint.onmessage = receive;

  const subscribe = <K extends keyof Events>(event: K, listener: (value: Events[K]) => void) => {
    listeners[event].add(listener);
    return () => { listeners[event].delete(listener); };
  };
  const post = (message: object) => {
    // oxlint-disable-next-line unicorn/require-post-message-target-origin -- This is the origin-bound WebMessageListener, not Window.postMessage.
    endpoint.postMessage(JSON.stringify(message));
  };
  const cast = (op: string, a?: object) => post({ t: "cast", op, a });
  const request = <T>(op: string, a?: object, timeout = REQUEST_TIMEOUT) => new Promise<T>((resolve, reject) => {
    const id = ++nextId;
    const timer = setTimeout(() => {
      pending.delete(id);
      reject(new AndroidBridgeError("timeout", "Android 外壳响应超时"));
    }, timeout);
    pending.set(id, (reply) => {
      clearTimeout(timer);
      pending.delete(id);
      if (reply.ok) resolve(reply.v as T);
      else reject(new AndroidBridgeError(reply.err ?? "unknown", reply.msg || "Android 外壳操作失败"));
    });
    try {
      post({ t: "req", id, op, a });
    } catch (error) {
      clearTimeout(timer);
      pending.delete(id);
      reject(error);
    }
  });

  return {
    hello() {
      if (started) return;
      cast("hello", { v: BRIDGE_VERSION });
      started = true;
    },
    bootstrap: () => request<AndroidState>("bootstrap"),
    pair: (input: PairInput | { link: string }) => request<{ space: Space }>("pair", input, 90_000),
    scanQr: () => request<string | null>("scanQr", undefined, 300_000),
    switchSpace: (id: string) => request<void>("switchSpace", { id }),
    forget: () => request<void>("forget", undefined, 60_000),
    connect: (wire: string) => request<boolean>("connect", { wire }),
    send: (wire: string, bytes: Uint8Array) => cast("send", { wire, b64: encodeBase64(bytes) }),
    disconnect: (wire: string) => cast("disconnect", { wire }),
    uploadStart: (input: UploadStart) => request<{ upload: string }>("uploadStart", input),
    uploadChunk: (upload: string, b64: string) => request<void>("uploadChunk", { upload, b64 }, 600_000),
    uploadEnd: (upload: string) => request<UploadReply>("uploadEnd", { upload }, 600_000),
    uploadAbort: (upload: string) => cast("uploadAbort", { upload }),
    openExternal: (url: string) => request<void>("openExternal", { url }),
    openFile: (file: FileToOpen) => request<void>("openFile", file, 600_000),
    portTitle: (target: AndroidPortTarget) => request<string | null>("portTitle", target),
    openPort: (target: AndroidPortTarget & { path: string }) => request<void>("openPort", target),
    persona: (input: AndroidPersonaRequest) => request<AndroidPersonaReply>("persona", input, 60_000),
    settings: () => request<AndroidSettings>("settings"),
    setSetting: <K extends SettingKey>(key: K, value: AndroidPreferences[K]) => request<AndroidSettings>("setSetting", { key, value }),
    notificationSettings: () => cast("notificationSettings"),
    checkUpdate: () => request<AndroidUpdate>("checkUpdate", undefined, 60_000),
    installUpdate: () => request<AndroidUpdate>("installUpdate", undefined, 600_000),
    ready: () => cast("ready"),
    backResult: (id: number, handled: boolean) => cast("backResult", { id, handled }),
    onState: (fn: (value: AndroidState) => void) => subscribe("state", fn),
    onRoute: (fn: (value: AndroidRoute) => void) => subscribe("route", fn),
    onBack: (fn: (value: Events["back"]) => void) => subscribe("back", fn),
    onWire: (fn: (value: WireEvent) => void) => subscribe("wire", (event) => {
      if (event.type === "open" || event.type === "close") fn(event);
      else if (event.type === "message" && typeof event.b64 === "string") {
        let data: ArrayBuffer;
        try { data = decodeBase64(event.b64); } catch { return; }
        fn({ id: event.id, type: "message", data });
      }
    }),
  };
}

export type AndroidBridge = ReturnType<typeof createAndroidBridge>;
