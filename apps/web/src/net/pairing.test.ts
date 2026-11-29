import { describe, expect, it } from "vitest";

import {
  clientUrl,
  codeOf,
  forgetPairing,
  loadPairing,
  logout,
  normalizeSpaceOrigin,
  pair,
  pairExtraSpace,
  parseKindleInput,
  requestWsTicket,
  savePairing,
  TicketAuthError,
  wsUrlForOrigin,
} from "./pairing";

function memory() {
  const m = new Map<string, string>();
  return { getItem: (k: string) => m.get(k) ?? null, setItem: (k: string, v: string) => void m.set(k, v), removeItem: (k: string) => void m.delete(k), raw: m };
}

const reply = (status: number, body?: unknown) => (async () => new Response(body === undefined ? null : JSON.stringify(body), { status })) as unknown as typeof fetch;

describe("pairing", () => {
  it("reads the code from a pairing link or as typed", () => {
    expect(codeOf("  abc-123 ")).toBe("abc-123");
    expect(codeOf("bonfire://kindle?hub=https%3A%2F%2Fhub.example.com&code=xyz789&pin=aa")).toBe("xyz789");
  });

  it("keeps only who it is paired as, never a token", async () => {
    const p = await pair("c", reply(200, { hub_id: "h", hub_name: "Firelink", device_id: "d", role: "owner", token: "secret" }));
    const store = memory();
    savePairing(p, store);
    expect(store.raw.get("bonfire.pairing")).not.toContain("secret");
    expect(loadPairing(store)).toEqual({ hub_id: "h", hub_name: "Firelink", device_id: "d", role: "owner" });
  });

  it("says why a pairing failed", async () => {
    await expect(pair("c", reply(401, { error: "bad code" }))).rejects.toThrow("配对码不对");
    await expect(pair("c", reply(403, { error: "this code is not for a browser; make a device code" }))).rejects.toThrow("firelink kindle device");
    await expect(pair("c", reply(403, { error: "cross-origin request" }))).rejects.toThrow("从 Firelink 自己的地址打开");
    await expect(pair("c", reply(429, { error: "too many attempts" }))).rejects.toThrow("10 分钟后再试");
    await expect(pair("c", (async () => Promise.reject(new TypeError("offline"))) as unknown as typeof fetch)).rejects.toThrow("连不上 Firelink");
  });

  it("logs out; a cookie already gone is fine", async () => {
    await expect(logout(reply(204))).resolves.toBeUndefined();
    await expect(logout(reply(401))).resolves.toBeUndefined();
    await expect(logout(reply(500))).rejects.toThrow();
  });

  it("connects to this page's own host", () => {
    expect(clientUrl({ protocol: "https:", host: "hub.example.com" })).toBe("wss://hub.example.com/v1/client");
    expect(clientUrl({ protocol: "http:", host: "127.0.0.1:8080" })).toBe("ws://127.0.0.1:8080/v1/client");
  });

  // M2: an old tab turned away must not forget the pairing a newer tab saved.
  it("forgets the stored pairing only when it is this tab's own", () => {
    const store = memory();
    savePairing({ hub_id: "h", hub_name: "Firelink", device_id: "new", role: "owner" }, store);
    forgetPairing("old", store);
    expect(loadPairing(store)?.device_id).toBe("new");
    forgetPairing("new", store);
    expect(loadPairing(store)).toBeUndefined();
  });

  it("parses kindle links, normalizes extra space origins, and maps ws URLs", () => {
    expect(parseKindleInput("bonfire://kindle?hub=https%3A%2F%2Fwork.example.com%3A8443&code=abc")).toEqual({
      url: "https://work.example.com:8443",
      code: "abc",
    });
    expect(normalizeSpaceOrigin("https://work.example.com:8443/")).toBe("https://work.example.com:8443");
    expect(normalizeSpaceOrigin("http://localhost:5173")).toBe("http://localhost:5173");
    expect(() => normalizeSpaceOrigin("http://work.example.com:8443")).toThrow("HTTPS");
    expect(() => normalizeSpaceOrigin("https://*.example.com")).toThrow();
    expect(() => normalizeSpaceOrigin("https://work.example.com/path")).toThrow();
    expect(wsUrlForOrigin("https://work.example.com:8443")).toBe("wss://work.example.com:8443/v1/client");
  });

  it("pairs an extra space cross-origin with credentials omit and requires a token", async () => {
    let seenUrl = "";
    let seenInit: RequestInit | undefined;
    const fetcher = (async (input: RequestInfo | URL, init?: RequestInit) => {
      seenUrl = String(input);
      seenInit = init;
      return new Response(
        JSON.stringify({ hub_id: "h-work", hub_name: "公司", device_id: "d-work", role: "owner", token: "tok-123" }),
        { status: 200 },
      );
    }) as unknown as typeof fetch;

    const paired = await pairExtraSpace("https://work.example.com:8443/", "code-1", fetcher);
    expect(seenUrl).toBe("https://work.example.com:8443/v1/pair");
    expect(seenInit?.credentials).toBe("omit");
    expect(paired).toEqual({ hub_id: "h-work", hub_name: "公司", device_id: "d-work", role: "owner", token: "tok-123" });

    await expect(
      pairExtraSpace("https://work.example.com:8443", "code-1", reply(200, { hub_id: "h", hub_name: "公司", device_id: "d", role: "owner" })),
    ).rejects.toThrow("allowed_origins");
    await expect(pairExtraSpace("https://work.example.com:8443", "code-1", reply(403, { error: "cross-origin request" }))).rejects.toThrow("allowed_origins");
  });

  it("requests a single-use ws ticket via Authorization header", async () => {
    let seenAuth = "";
    let seenCreds: RequestCredentials | undefined;
    const fetcher = (async (_input: RequestInfo | URL, init?: RequestInit) => {
      const h = new Headers(init?.headers);
      seenAuth = h.get("Authorization") ?? "";
      seenCreds = init?.credentials;
      return new Response(JSON.stringify({ ticket: "tk-abc", expires_at_ms: 123456 }), { status: 200 });
    }) as unknown as typeof fetch;

    const res = await requestWsTicket("https://work.example.com:8443", "dev-tok", fetcher);
    expect(res).toEqual({ ticket: "tk-abc", expiresAtMs: 123456 });
    expect(seenAuth).toBe("Bonfire dev-tok");
    expect(seenCreds).toBe("omit");

    await expect(requestWsTicket("https://work.example.com:8443", "dev-tok", reply(401))).rejects.toBeInstanceOf(TicketAuthError);
  });
});
