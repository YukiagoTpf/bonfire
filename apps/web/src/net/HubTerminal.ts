import { create } from "@bufbuild/protobuf";

import { MaybeDoneError } from "@/model/transport";
import type { TerminalConnection, TerminalListener, TerminalSize, TerminalStatus } from "@/model/terminal";
import { DeviceRole, SubscribeSchema, UnsubscribeSchema } from "@/protocol/bonfire/v1/client_pb";
import {
  TerminalControlSchema, TerminalInputSchema, TerminalMode, TerminalReleaseSchema, TerminalResizeSchema,
  TerminalScrollSchema, type TerminalState,
} from "@/protocol/bonfire/v1/terminal_pb";
import type { SessionRef } from "@/protocol/bonfire/v1/types_pb";
import type { Envelope } from "@/protocol/bonfire/v1/envelope_pb";

import type { Body } from "./envelope";
import { sessionKey } from "./fleet";
import { HubError, type HubLink, type LinkStatus } from "./link";

const GRACE_SECONDS = 25;
const MAX_COLS = 500;
const MAX_ROWS = 200;
const MAX_INPUT = 32 * 1024;
const MAX_FRAME = 4 * 1024 * 1024;

const modes: Record<TerminalMode, TerminalStatus["mode"]> = {
  [TerminalMode.UNSPECIFIED]: "connecting",
  [TerminalMode.MIRROR]: "mirror",
  [TerminalMode.CONTROL]: "control",
  [TerminalMode.BUSY]: "busy",
  [TerminalMode.TAKEN]: "taken",
  [TerminalMode.UNSUPPORTED]: "unsupported",
  [TerminalMode.ENDED]: "ended",
};

function validSize({ cols, rows }: TerminalSize) {
  return Number.isInteger(cols) && Number.isInteger(rows) && cols > 0 && cols <= MAX_COLS && rows > 0 && rows <= MAX_ROWS;
}

/** One terminal on the same socket as the rest of the app. */
export class HubTerminal implements TerminalConnection {
  private readonly key: string;
  private readonly topic: string;
  private offs: (() => void)[] = [];
  private readonly requests = new Set<Promise<Envelope>>();
  private closing?: Promise<void>;
  private closed = false;
  private epoch = "";
  private seq = 0n;
  private connected = false;
  private subscribed = false;
  private subscribing = false;
  private resync = false;
  private awaitingFull = false;
  private generation = 0;
  private state: TerminalStatus = { mode: "connecting" };
  private stateVersion = 0;
  private size?: TerminalSize;
  private visible = true;
  private graceUntil = 0;
  private taking = false;

  constructor(private link: HubLink, private session: SessionRef, private listener: TerminalListener, private previous?: Promise<void>) {
    this.key = sessionKey(session);
    this.topic = `terminal/${this.key}`;
    const start = () => {
      if (!this.closed) this.start();
    };
    if (previous) void previous.then(start);
    else start();
  }

  private start() {
    this.offs = [
      this.link.onEvent(({ body }) => {
        if (body.case === "terminalFrame" && sessionKey(body.value.session) === this.key) {
          const frame = body.value;
          if (!this.connected) return;
          if (frame.epoch === this.epoch && frame.seq <= this.seq) return;
          if (!frame.epoch || frame.seq < 1n || frame.data.byteLength > MAX_FRAME || (frame.full && !validSize(frame))) {
            this.release();
            this.awaitingFull = true;
            this.setState({ mode: "ended", reason: "error", error: "终端帧超出可显示的范围" });
            return;
          }
          if (this.awaitingFull && !frame.full) return;
          if (!frame.full && (frame.epoch !== this.epoch || frame.seq !== this.seq + 1n)) {
            this.fresh();
            return;
          }
          this.epoch = frame.epoch;
          this.seq = frame.seq;
          this.resync = false;
          if (this.awaitingFull) {
            this.awaitingFull = false;
            this.setState(this.state);
          }
          this.listener.frame(frame);
        } else if (body.case === "terminalState" && sessionKey(body.value.session) === this.key && this.connected) {
          this.applyState(body.value);
        }
      }),
      this.link.onStatus((status) => this.linkStatus(status)),
    ];
    this.linkStatus(this.link.getStatus());
  }

  private async call(body: Body) {
    const request = this.link.callOnline(body);
    this.requests.add(request);
    try {
      return await request;
    } finally {
      this.requests.delete(request);
    }
  }

  private setState(state: TerminalStatus) {
    this.state = state;
    this.stateVersion++;
    this.listener.status({ ...state, ready: this.connected && this.subscribed && !this.subscribing && !this.awaitingFull });
  }

  private applyState(state: TerminalState) {
    const mode = modes[state.mode] ?? "connecting";
    if (mode !== "control") this.graceUntil = 0;
    else if (!this.visible && !this.graceUntil) this.scheduleBackgroundRelease();
    this.setState({ mode, driver: state.driverName, reason: state.reason });
  }

  private linkStatus(status: LinkStatus) {
    const online = status.kind === "online";
    if (this.connected === online && online) return;
    this.connected = online;
    this.generation++;
    this.subscribing = this.subscribed = this.taking = false;
    this.awaitingFull = false;
    this.graceUntil = 0;
    this.size = undefined;
    this.setState({ mode: online || status.kind === "connecting" && !this.epoch ? "connecting" : "offline" });
    if (online) void this.subscribe();
  }

  private fresh() {
    if (this.awaitingFull) return;
    this.epoch = "";
    this.seq = 0n;
    this.resync = true;
    this.awaitingFull = true;
    this.listener.reset();
    if (!this.subscribing) void this.subscribe();
  }

  private async subscribe() {
    if (this.closed || !this.connected || this.subscribing) return;
    const generation = this.generation;
    this.subscribing = true;
    this.resync = false;
    this.setState(this.state);
    try {
      await this.call({
        case: "subscribe",
        value: create(SubscribeSchema, { topic: this.topic, since: this.seq, terminal: { epoch: this.epoch } }),
      });
      if (this.closed || generation !== this.generation) return;
      this.subscribed = true;
    } catch (e) {
      if (this.closed || generation !== this.generation) return;
      this.subscribed = false;
      this.resync = false;
      this.setState(e instanceof HubError && e.code === "unsupported"
        ? { mode: "unsupported" }
        : { mode: "ended", reason: e instanceof HubError && e.code === "not_found" ? "session_gone" : e instanceof HubError && e.code === "env_offline" ? "env_offline" : "error" });
    } finally {
      if (!this.closed && generation === this.generation) {
        this.subscribing = false;
        this.setState(this.state);
        if (this.resync) void this.subscribe();
      }
    }
  }

  async take(size: TerminalSize, force = false) {
    const status = this.link.getStatus();
    if (this.closed || !this.visible || !validSize(size) || !this.subscribed || this.subscribing || this.awaitingFull || this.taking ||
        status.kind !== "online" || status.welcome.role !== DeviceRole.OWNER ||
        (force && this.state.mode !== "busy") || this.state.mode === "ended" || this.state.mode === "unsupported") return;
    const generation = this.generation;
    const version = this.stateVersion;
    this.taking = true;
    try {
      const reply = await this.call({
        case: "terminalControl", value: create(TerminalControlSchema, { session: this.session, size, force }),
      });
      if (this.closed || generation !== this.generation) return;
      if (reply.body.case !== "terminalState") throw new Error("Firelink 没有返回终端状态");
      if (version === this.stateVersion) this.applyState(reply.body.value);
      if (this.state.mode === "control") this.size = size;
    } catch (e) {
      if (this.closed) return;
      if (generation !== this.generation) throw new MaybeDoneError("接管可能已经生效，先看看终端状态", { cause: e });
      if (e instanceof HubError && e.code === "attach_busy") {
        this.setState({ mode: "busy" });
        return;
      }
      if (e instanceof HubError && e.inFlight) throw new MaybeDoneError("接管可能已经生效，先看看终端状态", { cause: e });
      throw new Error("Firelink 没有完成接管", { cause: e });
    } finally {
      if (!this.closed && generation === this.generation) this.taking = false;
    }
  }

  private sendRelease(afterSeconds = 0) {
    this.link.notify({ case: "terminalRelease", value: create(TerminalReleaseSchema, { session: this.session, afterSeconds }) });
  }

  release() {
    if (this.state.mode !== "control") return;
    this.graceUntil = 0;
    this.sendRelease();
    this.setState({ mode: "mirror" });
  }

  private get driving() {
    return !this.closed && this.visible && this.connected && this.subscribed && !this.subscribing && !this.awaitingFull && this.state.mode === "control";
  }

  resize(size: TerminalSize) {
    if (!this.driving || !validSize(size) || (this.size?.cols === size.cols && this.size.rows === size.rows)) return;
    this.size = size;
    this.link.notify({ case: "terminalResize", value: create(TerminalResizeSchema, { session: this.session, size }) });
  }

  scroll(lines: number) {
    if (!this.driving || !Number.isInteger(lines) || !lines) return;
    this.link.notify({ case: "terminalScroll", value: create(TerminalScrollSchema, { session: this.session, lines: Math.max(-1000, Math.min(1000, lines)) }) });
  }

  input(text: string) {
    if (!this.driving || !text || text.length > MAX_INPUT) return;
    const data = new TextEncoder().encode(text);
    if (data.length <= MAX_INPUT) {
      this.link.notify({ case: "terminalInput", value: create(TerminalInputSchema, { session: this.session, data }) });
    }
  }

  private scheduleBackgroundRelease() {
    this.graceUntil = Date.now() + GRACE_SECONDS * 1000;
    this.sendRelease(GRACE_SECONDS);
  }

  visibility(visible: boolean) {
    if (visible === this.visible) return;
    this.visible = visible;
    if (!visible && this.state.mode === "control") this.scheduleBackgroundRelease();
    if (visible && this.graceUntil) {
      const resume = this.state.mode === "control" && Date.now() < this.graceUntil;
      this.graceUntil = 0;
      if (resume && this.size) {
        void this.take(this.size).catch(() => {
          if (!this.closed) this.setState({ ...this.state, error: "接管状态可能已经变化，先看看当前状态" });
        });
      } else if (this.state.mode === "control") {
        this.release();
      }
    }
  }

  retry() {
    if (!this.connected) {
      this.link.kick();
      return;
    }
    this.awaitingFull = false;
    this.fresh();
  }

  close() {
    if (this.closing) return this.closing;
    this.closed = true;
    for (const off of this.offs) off();
    const socket = this.link.getStatus();
    if (this.state.mode === "control") this.sendRelease();
    const pending = [...this.requests, this.previous];
    this.closing = Promise.allSettled(pending).then(async () => {
      if (!this.connected || socket !== this.link.getStatus()) return;
      // The hub handles requests concurrently. A late Subscribe or Control
      // has to finish before leaving, or it could reopen the pane afterwards.
      this.sendRelease();
      await this.link.callOnline({ case: "unsubscribe", value: create(UnsubscribeSchema, { topic: this.topic }) }).catch(() => undefined);
    });
    return this.closing;
  }
}
