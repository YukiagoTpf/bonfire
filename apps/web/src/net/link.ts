// One connection to a Firelink (docs/protocol.md §3): says hello, carries
// requests and their replies, hands events on, and dials again with
// backoff until stopped or turned away. The iOS client does the same in
// apps/apple/Bonfire/Net/HubLink.swift; this follows its rules.
//
// A browser cannot send WebSocket pings, nor see the hub's (it answers
// them by itself). So the link checks the hub with a cheap request of its
// own: GetAttentionRules, which the hub answers from memory, for any role
// (docs/protocol.md §3.2). Any frame from the hub counts as a sign of life.

import { create } from "@bufbuild/protobuf";

import { ClientHelloSchema, GetAttentionRulesSchema, LinkDropSchema, type LinkDrop, type Welcome } from "@/protocol/bonfire/v1/client_pb";
import type { Envelope } from "@/protocol/bonfire/v1/envelope_pb";
import type { Error as ProtoError } from "@/protocol/bonfire/v1/types_pb";

import { CLOSE, FINAL_CLOSE } from "./closeCodes";
import { decode, encode, MAX_FRAME, PROTOCOL_VERSION, type Body } from "./envelope";

export { CLOSE, FINAL_CLOSE };

export const TIMING = {
  backoffMin: 1_000,
  backoffMax: 30_000,
  /** A connection welcomed this long before it ended resets the backoff. */
  stableAfter: 10_000,
  /** At least this long after the hub said it is overloaded (1013). */
  overloadedWait: 5_000,
  /** Quiet this long: ask the hub something (the browser's stand-in for a ping). */
  probeEvery: 20_000,
  /** Nothing heard this long (three checks): the connection is dead. */
  deadAfter: 60_000,
  /** Lost for less than this, the link shows as connecting, not offline. */
  offlineAfter: 5_000,
  /** Back to the page: the open connection must answer this soon. */
  checkTimeout: 3_000,
  /** How long a request waits for the hub to come back. */
  waitForHub: 10_000,
  callTimeout: 40_000,
} as const;

export type LinkStatus =
  | { kind: "connecting" }
  | { kind: "online"; welcome: Welcome }
  /** Lost for a while; dialling again. */
  | { kind: "offline"; since: number; reason: string }
  /** Turned away for good (a close code in FINAL_CLOSE). */
  | { kind: "rejected"; code: number };

/** An error reply from the hub (docs/protocol.md §10), or the link's own. */
export class HubError extends Error {
  readonly code: string;
  /** It may have taken effect: never retried by itself. */
  readonly inFlight: boolean;
  readonly detail?: ProtoError;

  constructor(code: string, message: string, inFlight = false, detail?: ProtoError) {
    super(message);
    this.name = "HubError";
    this.code = code;
    this.inFlight = inFlight;
    this.detail = detail;
  }
}

/** The request never left: safe to send again on the next connection. */
class NotSent extends Error {}

/** Thrown by `LinkOptions.resolveUrl` when the credential itself is rejected (401/403). */
export class TicketRejectedError extends Error {
  readonly code: number;
  constructor(code: number, message = "not authorized") {
    super(message);
    this.name = "TicketRejectedError";
    this.code = code;
  }
}

/** What a WebSocket has to do for the link; the browser's does, and tests pass a fake. */
export interface SocketLike {
  binaryType: string;
  addEventListener(type: "open" | "error", listener: () => void): void;
  addEventListener(type: "message", listener: (ev: { data: unknown }) => void): void;
  addEventListener(type: "close", listener: (ev: { code: number; reason: string }) => void): void;
  send(data: Uint8Array): void;
  close(code?: number, reason?: string): void;
}

export interface LinkOptions {
  /** wss://<host>/v1/client. */
  url: string;
  /**
   * Optional async URL resolver called before every dial (used by cross-origin
   * spaces to mint a fresh single-use `/v1/ws-ticket` and append `?ticket=`).
   * The returned URL is never logged.
   */
  resolveUrl?: () => Promise<string>;
  expectedHubId?: string;
  /** ClientHello's fields; the link adds the version and the drops. */
  hello: () => { appVersion: string; platform: string; deviceId: string; capabilities: string[] };
  socket?: (url: string) => SocketLike;
  /** 0 ≤ x < 1; Math.random by default. */
  random?: () => number;
  /** Whether the page is in front, for the drops' log. */
  foreground?: () => boolean;
}

interface Conn {
  n: number;
  socket: SocketLike;
  openedAt: number;
  /** When the hub said welcome; 0 until then. */
  welcomedAt: number;
  lastHeard: number;
  /** Frames heard, to tell whether any came since a moment. */
  heard: number;
  welcomed: boolean;
  /** Ended as dead: dial again without the backoff. */
  hurry: boolean;
  /** Why the link ended it, for its drop. */
  why?: string;
  probing: boolean;
  pinger?: ReturnType<typeof setInterval>;
}

interface Pending {
  conn: number;
  resolve: (env: Envelope) => void;
  reject: (e: Error) => void;
  timer: ReturnType<typeof setTimeout>;
}

const MAX_DROPS = 10;

export class HubLink {
  private readonly opts: LinkOptions;
  private status: LinkStatus = { kind: "connecting" };
  private conn: Conn | null = null;
  private count = 0;
  private dialSeq = 0;
  private dialing = false;
  private ids = 0n;
  private readonly pending = new Map<bigint, Pending>();
  private backoff: number = TIMING.backoffMin;
  private retry: ReturnType<typeof setTimeout> | undefined;
  private offlineTimer: ReturnType<typeof setTimeout> | undefined;
  private downSince: number | undefined;
  private started = false;
  private stopped = false;
  private drops: LinkDrop[] = [];
  private readonly events = new Set<(env: Envelope) => void>();
  private readonly statuses = new Set<(status: LinkStatus) => void>();
  private readonly onlines = new Set<(welcome: Welcome) => void>();
  private readonly waiters = new Set<() => void>();

  constructor(opts: LinkOptions) {
    this.opts = opts;
  }

  getStatus(): LinkStatus {
    return this.status;
  }

  /** The hub's events (id 0), in order. */
  onEvent(listener: (env: Envelope) => void): () => void {
    this.events.add(listener);
    return () => this.events.delete(listener);
  }

  onStatus(listener: (status: LinkStatus) => void): () => void {
    this.statuses.add(listener);
    return () => this.statuses.delete(listener);
  }

  /** After every hello: subscribe again. */
  onOnline(listener: (welcome: Welcome) => void): () => void {
    this.onlines.add(listener);
    return () => this.onlines.delete(listener);
  }

  start(): void {
    if (this.started || this.stopped) return;
    this.started = true;
    this.markDown("connecting");
    this.dial();
  }

  /** For good (signed out, turned away): nothing dials again. */
  stop(): void {
    if (this.stopped) return;
    this.stopped = true;
    this.dialSeq++;
    this.dialing = false;
    clearTimeout(this.retry);
    clearTimeout(this.offlineTimer);
    const c = this.conn;
    if (c) {
      c.socket.close(1000, "stopped");
      this.ended(c, 1000, "stopped", false);
    }
    for (const done of this.waiters) done();
    this.waiters.clear();
  }

  /**
   * Back to the page, or 「重新连接」: dial now instead of waiting out the
   * backoff. A connection that looks open may have died meanwhile (a
   * laptop asleep, a network change): it must answer within 3 s, or it is
   * dropped and dialled again at once (docs/protocol.md §3.2).
   */
  kick(): void {
    if (this.stopped || this.status.kind === "rejected" || !this.started) return;
    const c = this.conn;
    if (!c) {
      this.dialNow();
      return;
    }
    if (!c.welcomed) return;
    const heard = c.heard;
    this.probe(c, true);
    setTimeout(() => {
      if (this.conn === c && c.heard === heard) this.drop(c, "foreground check");
    }, TIMING.checkTimeout);
  }

  /**
   * A request and its reply; an error reply rejects with a HubError. While
   * the hub is away it waits for it up to 10 s; one that could not even be
   * written goes again on the next connection; one that was written is
   * never sent twice (docs/protocol.md §3.2).
   */
  async call(body: Body, timeout: number = TIMING.callTimeout): Promise<Envelope> {
    for (let attempt = 0; attempt < 2; attempt++) {
      const c = await this.waitOnline(Math.min(timeout, TIMING.waitForHub));
      if (!c) break;
      try {
        return await this.request(c, body, timeout);
      } catch (e) {
        if (!(e instanceof NotSent)) throw e;
      }
    }
    throw new HubError("disconnected", "没连上 Firelink");
  }

  /** A request on this socket only. Closing a terminal must not leave a
   * subscription or a control request waiting to be sent after reconnect. */
  async callOnline(body: Body, timeout: number = TIMING.callTimeout): Promise<Envelope> {
    const c = this.conn;
    if (!c?.welcomed) throw new HubError("disconnected", "没连上 Firelink");
    try {
      return await this.request(c, body, timeout);
    } catch (e) {
      if (e instanceof NotSent) throw new HubError("disconnected", "没连上 Firelink");
      throw e;
    }
  }

  /** An event; false when not connected. */
  notify(body: Body): boolean {
    const c = this.conn;
    if (!c?.welcomed) return false;
    try {
      c.socket.send(encode(body));
      return true;
    } catch {
      return false;
    }
  }

  // --- the connection ----------------------------------------------------

  private setStatus(status: LinkStatus) {
    this.status = status;
    for (const listener of this.statuses) listener(status);
  }

  private dialNow() {
    clearTimeout(this.retry);
    this.retry = undefined;
    this.backoff = TIMING.backoffMin;
    this.dial();
  }

  private dial() {
    this.retry = undefined;
    if (this.stopped || this.status.kind === "rejected" || this.conn || this.dialing) return;
    if (!this.opts.resolveUrl) {
      this.openSocket(this.opts.url);
      return;
    }
    const seq = ++this.dialSeq;
    this.dialing = true;
    this.opts
      .resolveUrl()
      .then(
        (resolvedUrl) => {
          if (this.stopped || this.dialSeq !== seq) return;
          this.dialing = false;
          if (this.status.kind === "rejected" || this.conn) return;
          this.openSocket(resolvedUrl);
        },
        (e: unknown) => {
          if (this.stopped || this.dialSeq !== seq) return;
          this.dialing = false;
          if (e instanceof TicketRejectedError) {
            clearTimeout(this.offlineTimer);
            this.setStatus({ kind: "rejected", code: e.code });
            for (const done of this.waiters) done();
            this.waiters.clear();
            return;
          }
          this.markDown("ticket failed");
          this.schedule(false, 0, 0);
        },
      );
  }

  private openSocket(targetUrl: string) {
    const make = this.opts.socket ?? ((url: string) => new WebSocket(url) as unknown as SocketLike);
    let socket: SocketLike;
    try {
      socket = make(targetUrl);
    } catch {
      this.schedule(false, 0, 0);
      return;
    }
    socket.binaryType = "arraybuffer";
    const now = Date.now();
    const c: Conn = { n: ++this.count, socket, openedAt: now, welcomedAt: 0, lastHeard: now, heard: 0, welcomed: false, hurry: false, probing: false };
    this.conn = c;
    // Each handler checks that its connection is still the one: an old one's late words are not heard.
    socket.addEventListener("open", () => {
      if (this.conn === c) void this.hello(c);
    });
    socket.addEventListener("message", (ev) => this.received(c, ev.data));
    socket.addEventListener("close", (ev) => {
      if (this.conn === c) this.ended(c, ev.code, ev.reason, true);
    });
  }

  private async hello(c: Conn) {
    const told = this.drops;
    let reply: Envelope;
    try {
      reply = await this.request(
        c,
        {
          case: "clientHello",
          value: create(ClientHelloSchema, { ...this.opts.hello(), protocolVersion: PROTOCOL_VERSION, drops: told }),
        },
        TIMING.callTimeout,
      );
    } catch (e) {
      if (this.conn === c) this.drop(c, `hello failed: ${e instanceof Error ? e.message : String(e)}`, false);
      return;
    }
    if (this.conn !== c) return;
    if (reply.body.case !== "welcome") {
      this.drop(c, "hello failed: no welcome", false);
      return;
    }
    if (this.opts.expectedHubId && reply.body.value.hubId !== this.opts.expectedHubId) {
      this.ended(c, 4401, "Firelink identity changed", false);
      c.socket.close();
      return;
    }
    c.welcomed = true;
    c.welcomedAt = Date.now();
    this.drops = this.drops.slice(told.length);
    this.downSince = undefined;
    clearTimeout(this.offlineTimer);
    c.pinger = setInterval(() => this.check(c), TIMING.probeEvery);
    const welcome = reply.body.value;
    this.setStatus({ kind: "online", welcome });
    for (const done of this.waiters) done();
    this.waiters.clear();
    for (const listener of this.onlines) listener(welcome);
  }

  private received(c: Conn, data: unknown) {
    if (this.conn !== c) return;
    c.lastHeard = Date.now();
    c.heard++;
    if (!(data instanceof ArrayBuffer)) return;
    let env: Envelope;
    try {
      env = decode(new Uint8Array(data));
    } catch {
      return;
    }
    if (env.replyTo !== 0n) {
      const p = this.pending.get(env.replyTo);
      if (!p) return;
      this.pending.delete(env.replyTo);
      clearTimeout(p.timer);
      if (env.error) p.reject(new HubError(env.error.code, env.error.message, env.error.inFlight, env.error));
      else p.resolve(env);
      return;
    }
    if (env.id !== 0n) return; // the hub does not ask a client anything yet
    if (this.opts.expectedHubId && !c.welcomed) return;
    for (const listener of this.events) listener(env);
  }

  /** Every 20 s: dead after a minute without a word; quiet for 20 s, ask. */
  private check(c: Conn) {
    if (this.conn !== c) return;
    const quiet = Date.now() - c.lastHeard;
    if (quiet >= TIMING.deadAfter) this.drop(c, "no pong");
    else if (quiet >= TIMING.probeEvery - 1_000) this.probe(c, false);
  }

  private probe(c: Conn, always: boolean) {
    if (c.probing && !always) return;
    c.probing = true;
    this.request(c, { case: "getAttentionRules", value: create(GetAttentionRulesSchema) }, TIMING.deadAfter)
      .catch(() => undefined)
      .finally(() => {
        c.probing = false;
      });
  }

  /**
   * Ends a connection found dead and dials again at once. Not by waiting
   * for the browser's close: on a dead connection that can take minutes.
   */
  private drop(c: Conn, why: string, hurry = true) {
    if (this.conn !== c) return;
    c.why = why;
    c.hurry = hurry;
    try {
      c.socket.close(1000, why.slice(0, 100));
    } catch {
      // Already closed.
    }
    this.ended(c, 0, why, false);
  }

  private ended(c: Conn, code: number, reason: string, byPeer: boolean) {
    if (this.conn !== c) return;
    this.conn = null;
    clearInterval(c.pinger);
    for (const [id, p] of this.pending) {
      if (p.conn !== c.n) continue;
      this.pending.delete(id);
      clearTimeout(p.timer);
      p.reject(new HubError("disconnected", "等回复时和 Firelink 断开了", true));
    }
    const now = Date.now();
    this.drops = [
      ...this.drops,
      create(LinkDropSchema, {
        conn: c.n,
        openedAt: BigInt(c.openedAt),
        closedAt: BigInt(now),
        reason: (c.why ?? (byPeer ? (reason ? `closed: ${reason}` : "closed") : reason)).slice(0, 200),
        closeCode: code,
        foreground: this.opts.foreground?.() ?? true,
        welcomed: c.welcomed,
      }),
    ].slice(-MAX_DROPS);
    if (this.stopped) {
      this.setStatus({ kind: "offline", since: now, reason: "stopped" });
      return;
    }
    if (FINAL_CLOSE.has(code)) {
      clearTimeout(this.offlineTimer);
      this.setStatus({ kind: "rejected", code });
      for (const done of this.waiters) done();
      this.waiters.clear();
      return;
    }
    this.markDown(code ? `closed ${code}` : reason);
    this.schedule(c.hurry, code, c.welcomedAt);
  }

  /** `welcomedAt`: a connection the hub welcomed 10 s before it ended was a good one, and the backoff starts over. */
  private schedule(hurry: boolean, code: number, welcomedAt: number) {
    const now = Date.now();
    let wait = 0;
    if (hurry) this.backoff = TIMING.backoffMin;
    else {
      if (welcomedAt > 0 && now - welcomedAt > TIMING.stableAfter) this.backoff = TIMING.backoffMin;
      const random = this.opts.random ?? Math.random;
      wait = this.backoff * (0.7 + 0.3 * random());
      if (code === CLOSE.overloaded) wait = Math.max(wait, TIMING.overloadedWait);
      this.backoff = Math.min(this.backoff * 2, TIMING.backoffMax);
    }
    clearTimeout(this.retry);
    this.retry = setTimeout(() => this.dial(), wait);
  }

  /** The hub is away: connecting for the first 5 s after it went, offline after that. */
  private markDown(reason: string) {
    const now = Date.now();
    const since = this.downSince ?? now;
    this.downSince = since;
    const left = TIMING.offlineAfter - (now - since);
    if (left <= 0) {
      if (this.status.kind !== "offline") this.setStatus({ kind: "offline", since, reason });
      return;
    }
    if (this.status.kind !== "connecting") this.setStatus({ kind: "connecting" });
    clearTimeout(this.offlineTimer);
    this.offlineTimer = setTimeout(() => {
      if (this.downSince === since && this.status.kind === "connecting") this.setStatus({ kind: "offline", since, reason });
    }, left);
  }

  /** The connection once the hub said welcome; undefined if it does not come in time. */
  private async waitOnline(timeout: number): Promise<Conn | undefined> {
    const ready = () => (this.conn?.welcomed ? this.conn : undefined);
    if (ready()) return ready();
    if (this.stopped || this.status.kind === "rejected" || !this.started) return undefined;
    // Waiting out a backoff: try now, someone is waiting.
    if (!this.conn && this.retry !== undefined) this.dialNow();
    await new Promise<void>((resolve) => {
      const done = () => {
        clearTimeout(timer);
        this.waiters.delete(done);
        resolve();
      };
      const timer = setTimeout(done, timeout);
      this.waiters.add(done);
    });
    return ready();
  }

  /** One request on this connection. */
  private request(c: Conn, body: Body, timeout: number): Promise<Envelope> {
    const id = ++this.ids;
    const bytes = encode(body, id);
    if (bytes.byteLength > MAX_FRAME) return Promise.reject(new HubError("too_large", "内容太大，发不出去"));
    return new Promise<Envelope>((resolve, reject) => {
      const timer = setTimeout(() => {
        if (this.pending.delete(id)) reject(new HubError("timeout", "Firelink 没有回应", true));
      }, timeout);
      this.pending.set(id, { conn: c.n, resolve, reject, timer });
      try {
        if (this.conn !== c) throw new Error("gone");
        c.socket.send(bytes);
      } catch {
        this.pending.delete(id);
        clearTimeout(timer);
        reject(new NotSent());
        // A connection that cannot write is dead.
        if (this.conn === c) this.drop(c, "send failed");
      }
    });
  }
}
