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

/** Extra space pairing returned by a cross-origin POST /v1/pair (includes the web device token). */
export interface ExtraSpacePairing extends Pairing {
  token: string;
}

/**
 * The code in what was pasted: the code itself, or the pairing link
 * `bonfire://kindle?hub=…&code=…` that `firelink kindle device` prints.
 */
export function codeOf(input: string): string {
  return parseKindleInput(input).code;
}

/** Extracts hub URL (when present) and pairing code from a raw code or `bonfire://kindle?...` link. */
export function parseKindleInput(input: string): { url?: string; code: string } {
  const text = input.trim();
  const query = text.includes("?") ? text.slice(text.indexOf("?") + 1) : "";
  if (!query) return { code: text };
  const params = new URLSearchParams(query);
  const code = params.get("code")?.trim();
  const hub = params.get("hub")?.trim();
  return {
    url: hub || undefined,
    code: code ?? text,
  };
}

/**
 * Validates and normalizes an extra space's hub origin (`https://work.example.com:8443`).
 * Rejects wildcards, paths, query strings, credentials and non-HTTPS remote origins.
 */
export function normalizeSpaceOrigin(input: string): string {
  const raw = input.trim().replace(/\/+$/u, "");
  if (!raw || raw.includes("*")) throw new PairError("地址格式不对，填像 https://work.example.com:8443 这样的地址");
  let parsed: URL;
  try {
    parsed = new URL(raw);
  } catch {
    throw new PairError("地址格式不对，填像 https://work.example.com:8443 这样的地址");
  }
  const isLocalHttp = parsed.protocol === "http:" && (parsed.hostname === "localhost" || parsed.hostname === "127.0.0.1" || parsed.hostname === "[::1]");
  if (parsed.protocol !== "https:" && !isLocalHttp) {
    throw new PairError("网页只能直连 HTTPS 地址的空间");
  }
  if (parsed.username || parsed.password || parsed.pathname !== "/" || parsed.search || parsed.hash) {
    throw new PairError("只填空间的协议、主机和端口，不要带路径或参数");
  }
  return parsed.origin;
}

/** WebSocket endpoint URL for a normalized space origin. */
export function wsUrlForOrigin(origin: string): string {
  const parsed = new URL(origin);
  return `${parsed.protocol === "https:" ? "wss" : "ws"}://${parsed.host}/v1/client`;
}

/** A pairing that did not go through, in the user's words (ui-guidelines 5.4). */
export class PairError extends Error {}

/** Rejected credential when requesting a cross-origin WebSocket ticket (401/403). */
export class TicketAuthError extends Error {
  readonly status: number;
  constructor(status: number, message: string) {
    super(message);
    this.name = "TicketAuthError";
    this.status = status;
  }
}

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

/**
 * Cross-origin pairing for an extra space (`POST <origin>/v1/pair`, no cookies).
 * Returns the device token to store locally for Authorization + /v1/ws-ticket.
 */
export async function pairExtraSpace(hubAddress: string, codeInput: string, fetcher: typeof fetch = fetch): Promise<ExtraSpacePairing> {
  const origin = normalizeSpaceOrigin(hubAddress);
  const code = codeOf(codeInput);
  if (!code) throw new PairError("请输入配对码");
  let res: Response;
  try {
    res = await fetcher(`${origin}/v1/pair`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      credentials: "omit",
      body: JSON.stringify({ code, platform: "web" }),
    });
  } catch {
    throw new PairError("连不上这个 Firelink，检查地址、证书，并确认服务器配置了允许当前网页跨域连接");
  }
  if (res.status === 401) throw new PairError("配对码不对、过期了或者用过了，在服务器上再生成一个");
  if (res.status === 429) throw new PairError("试错太多次了，10 分钟后再试");
  if (res.status === 403) {
    const said = await res.text().catch(() => "");
    if (said.includes("not for a browser")) throw new PairError("这是电脑的配对码，要用 firelink kindle device 生成的码");
    throw new PairError("这台 Firelink 不允许当前网页跨域连接，先在服务器配置 [web] allowed_origins");
  }
  if (res.status === 400) throw new PairError("这不是配对码，照服务器上打出来的原样贴进来");
  if (!res.ok) throw new PairError("这台 Firelink 出错了，过一会儿再试");
  let body: unknown;
  try {
    body = await res.json();
  } catch {
    body = undefined;
  }
  if (!isPairing(body)) throw new PairError("Firelink 的回复看不懂，可能版本太旧");
  const token = (body as unknown as Record<string, unknown>).token;
  if (typeof token !== "string" || token === "") {
    throw new PairError("这台 Firelink 没有返回跨域设备凭据，确认版本并检查 [web] allowed_origins");
  }
  return { ...only(body), token };
}

/**
 * Trades a cross-origin web device token for a single-use 30 s WebSocket ticket
 * (`POST <origin>/v1/ws-ticket`). Never puts the device token in a URL.
 */
export async function requestWsTicket(
  origin: string,
  token: string,
  fetcher: typeof fetch = fetch,
): Promise<{ ticket: string; expiresAtMs: number }> {
  let res: Response;
  try {
    res = await fetcher(`${origin}/v1/ws-ticket`, {
      method: "POST",
      headers: { Authorization: `Bonfire ${token}` },
      credentials: "omit",
    });
  } catch {
    throw new Error("连不上空间");
  }
  if (res.status === 401 || res.status === 403) {
    throw new TicketAuthError(res.status, res.status === 401 ? "配对已失效" : "不允许当前网页连接");
  }
  if (!res.ok) throw new Error(`获取连接票据失败（${res.status}）`);
  let body: unknown;
  try {
    body = await res.json();
  } catch {
    body = undefined;
  }
  if (!body || typeof body !== "object") throw new Error("连接票据格式无效");
  const rec = body as Record<string, unknown>;
  if (typeof rec.ticket !== "string" || rec.ticket === "") throw new Error("连接票据为空");
  const expiresAtMs = typeof rec.expires_at_ms === "number" ? rec.expires_at_ms : Date.now() + 30_000;
  return { ticket: rec.ticket, expiresAtMs };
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
