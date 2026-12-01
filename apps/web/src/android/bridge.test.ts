import { afterEach, describe, expect, it, vi } from "vitest";

import { createAndroidBridge, decodeBase64, encodeBase64, type AndroidWebMessage } from "./bridge";

function fakeEndpoint() {
  const endpoint: AndroidWebMessage = { onmessage: null, postMessage: vi.fn() };
  const receive = (value: unknown) => endpoint.onmessage?.({ data: JSON.stringify(value) });
  return { endpoint, receive, bridge: createAndroidBridge(endpoint) };
}

afterEach(() => vi.useRealTimers());

describe("Android bridge", () => {
  it("registers before hello and sends it only once", () => {
    const { endpoint, bridge, receive } = fakeEndpoint();
    const route = vi.fn();
    const off = bridge.onRoute(route);
    vi.mocked(endpoint.postMessage).mockImplementation(() => receive({ t: "ev", ev: "route", v: { kind: "home" } }));
    bridge.hello();
    bridge.hello();
    off();
    receive({ t: "ev", ev: "route", v: { kind: "needs_you" } });
    expect(endpoint.postMessage).toHaveBeenCalledExactlyOnceWith('{"t":"cast","op":"hello","a":{"v":1}}');
    expect(route).toHaveBeenCalledExactlyOnceWith({ kind: "home" });
  });

  it("listens through addEventListener when the injected object supports it", () => {
    let receive!: (event: { data: string }) => void;
    const bridge = createAndroidBridge({
      postMessage: vi.fn(),
      addEventListener: (type, listener) => {
        expect(type).toBe("message");
        receive = listener;
      },
    });
    const listener = vi.fn();
    bridge.onBack(listener);
    receive({ data: '{"t":"ev","ev":"back","v":{"id":42}}' });
    expect(listener).toHaveBeenCalledExactlyOnceWith({ id: 42 });
  });

  it("correlates concurrent replies and exposes the native error", async () => {
    const { endpoint, bridge, receive } = fakeEndpoint();
    const one = bridge.connect("wire-one");
    const two = bridge.connect("wire-two");
    const [first, second] = vi.mocked(endpoint.postMessage).mock.calls.map(([message]) => JSON.parse(message));
    expect(first).toMatchObject({ t: "req", op: "connect", a: { wire: "wire-one" } });
    expect(second.id).not.toBe(first.id);
    receive({ t: "res", id: second.id, ok: true, v: false });
    receive({ t: "res", id: first.id, ok: false, err: "disconnected", msg: "连接已关闭" });
    await expect(two).resolves.toBe(false);
    await expect(one).rejects.toMatchObject({ code: "disconnected", message: "连接已关闭" });
  });

  it("times out, ignores late and malformed messages, and sends casts", async () => {
    vi.useFakeTimers();
    const { endpoint, bridge, receive } = fakeEndpoint();
    const req = bridge.bootstrap();
    const timeout = expect(req).rejects.toMatchObject({ code: "timeout" });
    endpoint.onmessage?.({ data: "{" });
    receive({ t: "res", id: 999, ok: true });
    await vi.runAllTimersAsync();
    receive({ t: "res", id: 1, ok: true });
    await timeout;
    bridge.backResult(42, true);
    expect(JSON.parse(vi.mocked(endpoint.postMessage).mock.lastCall![0])).toEqual({
      t: "cast", op: "backResult", a: { id: 42, handled: true },
    });
  });

  it("encodes views without neighboring bytes and decodes wire frames", () => {
    const { bridge, receive } = fakeEndpoint();
    const wire = vi.fn();
    bridge.onWire(wire);
    const buffer = Uint8Array.from([9, 0, 255, 128, 9]);
    const b64 = encodeBase64(buffer.subarray(1, 4));
    expect(b64).toBe("AP+A");
    expect([...new Uint8Array(decodeBase64(b64))]).toEqual([0, 255, 128]);
    receive({ t: "ev", ev: "wire", v: { id: "one", type: "message", b64: "!" } });
    receive({ t: "ev", ev: "wire", v: { id: "one", type: "message", b64 } });
    expect(wire).toHaveBeenCalledExactlyOnceWith({ id: "one", type: "message", data: decodeBase64(b64) });
  });

  it("uses the native port operations and preserves an empty or unavailable title", async () => {
    const { endpoint, bridge, receive } = fakeEndpoint();
    const target = { machine: "machine", env: "env", port: 5173 };
    const empty = bridge.portTitle(target);
    const unavailable = bridge.portTitle(target);
    const open = bridge.openPort({ ...target, path: "/docs?tab=1#intro" });
    expect(vi.mocked(endpoint.postMessage).mock.calls.map(([message]) => JSON.parse(message))).toEqual([
      { t: "req", id: 1, op: "portTitle", a: target },
      { t: "req", id: 2, op: "portTitle", a: target },
      { t: "req", id: 3, op: "openPort", a: { ...target, path: "/docs?tab=1#intro" } },
    ]);
    receive({ t: "res", id: 2, ok: true, v: null });
    receive({ t: "res", id: 1, ok: true, v: "" });
    receive({ t: "res", id: 3, ok: true, v: null });
    await expect(empty).resolves.toBe("");
    await expect(unavailable).resolves.toBeNull();
    await expect(open).resolves.toBeNull();
  });

  it("sends both persona methods and exposes the hub reply text", async () => {
    const { endpoint, bridge, receive } = fakeEndpoint();
    const put = { family: "fire_keeper", method: "PUT", b64: "AQI=", type: "image/png" } as const;
    const remove = { family: "fire_keeper", method: "DELETE" } as const;
    const writing = bridge.persona(put);
    const deleting = bridge.persona(remove);
    expect(vi.mocked(endpoint.postMessage).mock.calls.map(([message]) => JSON.parse(message))).toEqual([
      { t: "req", id: 1, op: "persona", a: put },
      { t: "req", id: 2, op: "persona", a: remove },
    ]);
    receive({ t: "res", id: 1, ok: true, v: { status: 200, body: '{"blob_id":"avatar"}' } });
    receive({ t: "res", id: 2, ok: true, v: { status: 204, body: "" } });
    await expect(writing).resolves.toEqual({ status: 200, body: '{"blob_id":"avatar"}' });
    await expect(deleting).resolves.toEqual({ status: 204, body: "" });
  });

  it("keeps optional features compatible with bridge version 1", async () => {
    const { bridge, receive } = fakeEndpoint();
    const state = { spaces: [], current: null, attention: [], foreground: true, update: { state: "none" }, bridgeVersion: 1 };
    const bootstrap = bridge.bootstrap();
    receive({ t: "res", id: 1, ok: true, v: state });
    expect((await bootstrap).features).toBeUndefined();
    const listener = vi.fn();
    bridge.onState(listener);
    const extended = { ...state, features: ["ports", "htmlPage", "persona"] };
    receive({ t: "ev", ev: "state", v: extended });
    expect(listener).toHaveBeenCalledExactlyOnceWith(extended);
  });
});
