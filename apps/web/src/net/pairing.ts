// Pairing the browser with the Firelink it is served from (docs/protocol.md
// §3.4, docs/web-ui.md 8). The hub keeps the device's token in an HttpOnly
// cookie: the page never sees it. What the page keeps is only who it is
// paired as, to say hello and to show the hub's name.

/** What the page remembers of its pairing (localStorage). No token, ever. */
export interface Pairing {
  hub_id: string;
  hub_name: string;
  device_id: string;
  role: string;
}

const KEY = "bonfire.pairing";

function isPairing(v: unknown): v is Pairing {
  if (!v || typeof v !== "object") return false;
  const p = v as Record<string, unknown>;
  return typeof p.device_id === "string" && p.device_id !== "" && typeof p.hub_id === "string" && typeof p.hub_name === "string" && typeof p.role === "string";
}

/** Only the four fields, whatever else the hub said (an older hub also sends the token). */
function only(p: Pairing): Pairing {
  return { hub_id: p.hub_id, hub_name: p.hub_name, device_id: p.device_id, role: p.role };
}

export function loadPairing(storage: Pick<Storage, "getItem"> = localStorage): Pairing | undefined {
  try {
    const v: unknown = JSON.parse(storage.getItem(KEY) ?? "null");
    return isPairing(v) ? only(v) : undefined;
  } catch {
    return undefined;
  }
}

export function savePairing(p: Pairing, storage: Pick<Storage, "setItem"> = localStorage): void {
  storage.setItem(KEY, JSON.stringify(only(p)));
}

export function clearPairing(storage: Pick<Storage, "removeItem"> = localStorage): void {
  storage.removeItem(KEY);
}

/**
 * Forgets the stored pairing if it is this tab's device. An older tab
 * turned away (its device revoked when the browser paired again in a newer
 * one) must not wipe the newer pairing all tabs share.
 */
export function forgetPairing(deviceId: string, storage: Pick<Storage, "getItem" | "removeItem"> = localStorage): void {
  if (loadPairing(storage)?.device_id === deviceId) clearPairing(storage);
}

/**
 * The code in what was pasted: the code itself, or the pairing link
 * `bonfire://kindle?hub=…&code=…` that `firelink kindle device` prints.
 */
export function codeOf(input: string): string {
  const text = input.trim();
  const query = text.includes("?") ? text.slice(text.indexOf("?") + 1) : "";
  const code = query ? new URLSearchParams(query).get("code") : null;
  return (code ?? text).trim();
}

/** A pairing that did not go through, in the user's words (ui-guidelines 5.4). */
export class PairError extends Error {}

/** wss://<this host>/v1/client; ws:// when the page came over http. */
export function clientUrl(location: Pick<Location, "protocol" | "host"> = window.location): string {
  return `${location.protocol === "https:" ? "wss" : "ws"}://${location.host}/v1/client`;
}

export async function pair(code: string, fetcher: typeof fetch = fetch): Promise<Pairing> {
  let res: Response;
  try {
    res = await fetcher("/v1/pair", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      credentials: "same-origin",
      body: JSON.stringify({ code, platform: "web" }),
    });
  } catch {
    throw new PairError("连不上 Firelink，检查网络后再试");
  }
  if (res.status === 401) throw new PairError("配对码不对、过期了或者用过了，在服务器上再生成一个");
  if (res.status === 429) throw new PairError("试错太多次了，10 分钟后再试");
  if (res.status === 403) {
    // A machine's code (the hub pairs a browser only with `firelink kindle device`'s), or a page not from the hub itself.
    const said = await res.text().catch(() => "");
    if (said.includes("not for a browser")) throw new PairError("这是电脑的配对码，要用 firelink kindle device 生成的码");
    throw new PairError("Firelink 不收这个页面的请求，从 Firelink 自己的地址打开");
  }
  if (res.status === 400) throw new PairError("这不是配对码，照服务器上打出来的原样贴进来");
  if (!res.ok) throw new PairError("Firelink 出错了，过一会儿再试");
  let body: unknown;
  try {
    body = await res.json();
  } catch {
    body = undefined;
  }
  if (!isPairing(body)) throw new PairError("Firelink 的回复看不懂，可能版本太旧");
  return only(body);
}

/** Revokes this browser on the hub and clears its cookie (POST /v1/web/logout). */
export async function logout(fetcher: typeof fetch = fetch): Promise<void> {
  let res: Response;
  try {
    res = await fetcher("/v1/web/logout", { method: "POST", credentials: "same-origin" });
  } catch {
    throw new Error("连不上 Firelink，再试一次");
  }
  // 401: the cookie is gone already; nothing left to revoke.
  if (!res.ok && res.status !== 401) throw new Error("Firelink 出错了，再试一次");
}
