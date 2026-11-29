import { create } from "@bufbuild/protobuf";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { AttentionRulesSchema, MarkSeenSchema, OkSchema } from "@/protocol/bonfire/v1/client_pb";

import { decode, encode, PROTOCOL_VERSION } from "./envelope";
import { HubError, HubLink, TicketRejectedError, TIMING, type LinkStatus } from "./link";
import { socketFactory } from "./testing";

const markSeen = { case: "markSeen", value: create(MarkSeenSchema) } as const;

function setup(random = () => 0, expectedHubId?: string) {
  const { sockets, make } = socketFactory();
  const link = new HubLink({
    url: "wss://hub.example.com/v1/client",
    socket: make,
    random,
    expectedHubId,
    hello: () => ({ appVersion: "dev", platform: "web", deviceId: "dev1", capabilities: ["runtime"] }),
  });
  const statuses: LinkStatus[] = [];
  link.onStatus((s) => statuses.push(s));
  return { link, sockets, statuses, last: () => sockets.at(-1)! };
}

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

describe("envelope", () => {
  it("round-trips a request with its id and the protocol version", async () => {
    const env = decode(encode(markSeen, 7n));
    expect(env.v).toBe(PROTOCOL_VERSION);
    expect(env.id).toBe(7n);
    expect(env.replyTo).toBe(0n);
    expect(env.body.case).toBe("markSeen");
  });

  it("round-trips a reply and an event", async () => {
    expect(decode(encode({ case: "ok", value: create(OkSchema) }, 0n, 9n)).replyTo).toBe(9n);
    const ev = decode(encode({ case: "attentionRules", value: create(AttentionRulesSchema, { archiveIdleHours: 24 }) }));
    expect(ev.id).toBe(0n);
    expect(ev.body.case === "attentionRules" && ev.body.value.archiveIdleHours).toBe(24);
  });
});

describe("HubLink", () => {
  it("says hello as a web client and goes online on welcome", async () => {
    const { link, sockets, last } = setup();
    link.start();
    expect(sockets).toHaveLength(1);
    expect(last().url).toBe("wss://hub.example.com/v1/client");
    await last().welcome();
    const hello = last().requests("clientHello")[0]!;
    expect(hello.body.case === "clientHello" && hello.body.value).toMatchObject({ protocolVersion: 1, platform: "web", deviceId: "dev1", capabilities: ["runtime"] });
    expect(link.getStatus().kind).toBe("online");
  });

  it("drops early events and rejects a different hub even when close fires synchronously", async () => {
    const { link, sockets, last } = setup(() => 0, "another-hub");
    const event = vi.fn();
    link.onEvent(event);
    link.start();
    last().push({ case: "ok", value: create(OkSchema) });
    vi.spyOn(last(), "close").mockImplementation(() => last().serverClose(1000));
    await last().welcome();
    expect(event).not.toHaveBeenCalled();
    expect(link.getStatus()).toEqual({ kind: "rejected", code: 4401 });
    await vi.advanceTimersByTimeAsync(30_000);
    expect(sockets).toHaveLength(1);
  });

  it("backs off 1 s doubling to 30 s, times 0.7–1.0", async () => {
    const { link, sockets, last } = setup(() => 0);
    link.start();
    const waits: number[] = [];
    for (let i = 0; i < 7; i++) {
      last().serverClose(1006);
      const before = sockets.length;
      let waited = 0;
      while (sockets.length === before) {
        await vi.advanceTimersByTimeAsync(10);
        waited += 10;
      }
      waits.push(waited);
    }
    expect(waits).toEqual([700, 1400, 2800, 5600, 11200, 21000, 21000]);
  });

  it("waits the whole interval with the highest random factor", async () => {
    const { link, sockets, last } = setup(() => 0.999999);
    link.start();
    last().serverClose(1006);
    await vi.advanceTimersByTimeAsync(990);
    expect(sockets).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(20);
    expect(sockets).toHaveLength(2);
  });

  it("starts the backoff over after a connection that lasted 10 s", async () => {
    const { link, sockets, last } = setup(() => 0);
    link.start();
    for (let i = 0; i < 3; i++) {
      last().serverClose(1006);
      await vi.advanceTimersByTimeAsync(30_000);
    }
    await last().welcome();
    await vi.advanceTimersByTimeAsync(TIMING.stableAfter + 1);
    const before = sockets.length;
    last().serverClose(1006);
    await vi.advanceTimersByTimeAsync(699);
    expect(sockets).toHaveLength(before);
    await vi.advanceTimersByTimeAsync(2);
    expect(sockets).toHaveLength(before + 1);
  });

  // L2: stable means 10 s after welcome, not after the dial: a hello that hangs is no sign of health.
  it("does not start the backoff over for a connection that never said welcome", async () => {
    const { link, sockets, last } = setup(() => 0);
    link.start();
    for (let i = 0; i < 2; i++) {
      last().serverClose(1006);
      await vi.advanceTimersByTimeAsync(30_000);
    }
    last().open();
    await vi.advanceTimersByTimeAsync(TIMING.stableAfter + 1_000);
    const before = sockets.length;
    last().serverClose(1006);
    await vi.advanceTimersByTimeAsync(2_000);
    expect(sockets).toHaveLength(before);
    await vi.advanceTimersByTimeAsync(1_000);
    expect(sockets).toHaveLength(before + 1);
  });

  it("waits at least 5 s after 1013", async () => {
    const { link, sockets, last } = setup(() => 0);
    link.start();
    last().serverClose(1013);
    await vi.advanceTimersByTimeAsync(4_990);
    expect(sockets).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(20);
    expect(sockets).toHaveLength(2);
  });

  it.each([4400, 4401, 4409, 4410])("never dials again after %i", async (code) => {
    const { link, sockets, last } = setup();
    link.start();
    await last().welcome();
    last().serverClose(code);
    expect(link.getStatus()).toEqual({ kind: "rejected", code });
    await vi.advanceTimersByTimeAsync(120_000);
    expect(sockets).toHaveLength(1);
    await expect(link.call(markSeen)).rejects.toThrow(HubError);
  });

  it("dials again after 4429, with the backoff", async () => {
    const { link, sockets, last } = setup();
    link.start();
    last().serverClose(4429);
    await vi.advanceTimersByTimeAsync(1_000);
    expect(sockets).toHaveLength(2);
  });

  it("says connecting for the first 5 s of a drop, offline after", async () => {
    const { link, last, statuses } = setup();
    link.start();
    await last().welcome();
    last().serverClose(1006);
    expect(link.getStatus().kind).toBe("connecting");
    await vi.advanceTimersByTimeAsync(4_900);
    expect(statuses.some((s) => s.kind === "offline")).toBe(false);
    await vi.advanceTimersByTimeAsync(200);
    expect(link.getStatus().kind).toBe("offline");
  });

  it("a drop shorter than 5 s never says offline", async () => {
    const { link, last, statuses } = setup();
    link.start();
    await last().welcome();
    last().serverClose(1006);
    await vi.advanceTimersByTimeAsync(1_000);
    await last().welcome();
    await vi.advanceTimersByTimeAsync(10_000);
    expect(statuses.map((s) => s.kind)).not.toContain("offline");
  });

  it("a request made while away waits for the connection, then goes", async () => {
    const { link, last } = setup();
    link.start();
    const reply = link.call(markSeen);
    await vi.advanceTimersByTimeAsync(500);
    expect(last().requests("markSeen")).toHaveLength(0);
    await last().welcome();
    await vi.advanceTimersByTimeAsync(0);
    const req = last().requests("markSeen")[0]!;
    last().reply(req.id, { case: "ok", value: create(OkSchema) });
    await expect(reply).resolves.toMatchObject({ body: { case: "ok" } });
  });

  it("gives up after waiting 10 s for the hub", async () => {
    const { link } = setup();
    link.start();
    const reply = link.call(markSeen);
    const seen = expect(reply).rejects.toMatchObject({ code: "disconnected", inFlight: false });
    await vi.advanceTimersByTimeAsync(TIMING.waitForHub + 10);
    await seen;
  });

  it("sends again on the next connection a request that could not be written", async () => {
    const { link, sockets, last } = setup();
    link.start();
    await last().welcome();
    last().failSend = true;
    const reply = link.call(markSeen);
    await vi.advanceTimersByTimeAsync(0);
    // The socket that cannot write was dropped and a new one dialled at once.
    expect(sockets).toHaveLength(2);
    await last().welcome();
    await vi.advanceTimersByTimeAsync(0);
    const req = last().requests("markSeen")[0]!;
    last().reply(req.id, { case: "ok", value: create(OkSchema) });
    await expect(reply).resolves.toBeDefined();
  });

  it("never sends twice a request that was written: it fails as maybe done", async () => {
    const { link, sockets, last } = setup();
    link.start();
    await last().welcome();
    const reply = link.call(markSeen);
    await vi.advanceTimersByTimeAsync(0);
    expect(last().requests("markSeen")).toHaveLength(1);
    const seen = expect(reply).rejects.toMatchObject({ code: "disconnected", inFlight: true });
    last().serverClose(1006);
    await seen;
    await vi.advanceTimersByTimeAsync(2_000);
    await last().welcome();
    await vi.advanceTimersByTimeAsync(0);
    expect(sockets.at(-1)!.requests("markSeen")).toHaveLength(0);
  });

  it("an error reply rejects with the hub's code", async () => {
    const { link, last } = setup();
    link.start();
    await last().welcome();
    const reply = link.call(markSeen);
    await vi.advanceTimersByTimeAsync(0);
    last().replyError(last().requests("markSeen")[0]!.id, "not_found", "no such session");
    await expect(reply).rejects.toMatchObject({ code: "not_found", message: "no such session" });
  });

  it("asks the hub something after 20 s of quiet", async () => {
    const { link, last } = setup();
    link.start();
    await last().welcome();
    await vi.advanceTimersByTimeAsync(TIMING.probeEvery);
    expect(last().requests("getAttentionRules")).toHaveLength(1);
  });

  it("does not ask while the hub talks", async () => {
    const { link, last } = setup();
    link.start();
    await last().welcome();
    for (let i = 0; i < 6; i++) {
      await vi.advanceTimersByTimeAsync(5_000);
      last().push({ case: "ok", value: create(OkSchema) });
    }
    expect(last().requests("getAttentionRules")).toHaveLength(0);
  });

  it("drops a connection silent for a minute and dials again at once", async () => {
    const { link, sockets, last } = setup();
    link.start();
    await last().welcome();
    await vi.advanceTimersByTimeAsync(TIMING.deadAfter + TIMING.probeEvery);
    expect(sockets[0]!.closed).toBeDefined();
    expect(sockets).toHaveLength(2);
  });

  it("back to the page: a connection that does not answer in 3 s is dialled again", async () => {
    const { link, sockets, last } = setup();
    link.start();
    await last().welcome();
    link.kick();
    expect(last().requests("getAttentionRules")).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(TIMING.checkTimeout + 10);
    expect(sockets).toHaveLength(2);
  });

  it("back to the page: a connection that answers stays", async () => {
    const { link, sockets, last } = setup();
    link.start();
    await last().welcome();
    link.kick();
    const probe = last().requests("getAttentionRules")[0]!;
    await vi.advanceTimersByTimeAsync(1_000);
    last().reply(probe.id, { case: "attentionRules", value: create(AttentionRulesSchema) });
    await vi.advanceTimersByTimeAsync(TIMING.checkTimeout);
    expect(sockets).toHaveLength(1);
    expect(link.getStatus().kind).toBe("online");
  });

  it("back to the page while waiting out a backoff: dials now", async () => {
    const { link, sockets, last } = setup();
    link.start();
    for (let i = 0; i < 4; i++) {
      last().serverClose(1006);
      await vi.advanceTimersByTimeAsync(20_000);
    }
    last().serverClose(1006);
    const before = sockets.length;
    link.kick();
    expect(sockets).toHaveLength(before + 1);
  });

  it("tells the hub at the next hello how the last connections ended", async () => {
    const { link, last } = setup();
    link.start();
    await last().welcome();
    last().serverClose(1006, "gone");
    await vi.advanceTimersByTimeAsync(1_000);
    last().open();
    const hello = last().requests("clientHello")[0]!;
    const drops = hello.body.case === "clientHello" ? hello.body.value.drops : [];
    expect(drops).toHaveLength(1);
    expect(drops[0]).toMatchObject({ conn: 1, closeCode: 1006, welcomed: true });
  });

  it("stop: closes and never dials again", async () => {
    const { link, sockets, last } = setup();
    link.start();
    await last().welcome();
    link.stop();
    expect(sockets[0]!.closed).toBeDefined();
    await vi.advanceTimersByTimeAsync(60_000);
    expect(sockets).toHaveLength(1);
  });

  it("resolves a fresh single-use ticket URL before every dial and rejects on TicketRejectedError", async () => {
    const { sockets, make } = socketFactory();
    let calls = 0;
    const link = new HubLink({
      url: "wss://work.example.com:8443/v1/client",
      resolveUrl: async () => {
        calls++;
        if (calls === 3) throw new TicketRejectedError(4401, "revoked");
        return `wss://work.example.com:8443/v1/client?ticket=tk-${calls}`;
      },
      socket: make,
      random: () => 0,
      hello: () => ({ appVersion: "dev", platform: "web", deviceId: "dev-work", capabilities: ["runtime"] }),
    });
    link.start();
    await vi.advanceTimersByTimeAsync(0);
    expect(sockets).toHaveLength(1);
    expect(sockets[0]!.url).toBe("wss://work.example.com:8443/v1/client?ticket=tk-1");

    sockets[0]!.serverClose(1006);
    await vi.advanceTimersByTimeAsync(1_000);
    expect(sockets).toHaveLength(2);
    expect(sockets[1]!.url).toBe("wss://work.example.com:8443/v1/client?ticket=tk-2");

    sockets[1]!.serverClose(1006);
    await vi.advanceTimersByTimeAsync(2_000);
    expect(link.getStatus()).toEqual({ kind: "rejected", code: 4401 });
    expect(sockets).toHaveLength(2);
  });
});
