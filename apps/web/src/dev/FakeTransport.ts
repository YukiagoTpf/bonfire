import type { ModelOption, Resolution, SessionOption, Transport } from "@/model/transport";
import { NO_TERMINAL, type TerminalAccess, type TerminalConnection, type TerminalListener, type TerminalSize, type TerminalStatus } from "@/model/terminal";
import type { Block, Delivery, HubSnapshot, SessionDetail, SessionView, TurnView } from "@/model/types";

import { AGENT_SHOWCASE } from "./fixtures/base";
import type { Scenario } from "./fixtures/scenarios";

const REPLY =
  "收到。这是演示数据，真的 agent 会在这里回答。\n\n- 消息照来的速度显示，不做打字机效果；\n- 回答里的 `代码` 和 **强调** 照常渲染。";

const SUPER_REPLY = "记下了。要交给哪个项目时跟我说一声。";

const STREAM_TAIL =
  "失败 0 个。慢查询巡检：billing 服务里 `invoices.list` 也没有超时，p95 1.2 秒，建议一起加上 2 秒上限。等测试全部跑完我再汇总。";

/**
 * A Firelink made of fixtures (docs/web-ui.md). It answers like the real
 * one would, slowly enough to see the in-between states: sending starts a
 * turn that streams a reply; while the agent works, a message is queued,
 * steered or held, as the session's delivery says; answering a card
 * resolves it. With `failActions`, one-off actions fail after a moment so
 * the screens show that the card is back (ui-guidelines 5.7).
 *
 * Nothing runs until something is clicked, so each gallery state looks
 * the same every time (except `streamInto`).
 */
export class FakeTransport implements Transport {
  private state: HubSnapshot;
  private readonly listeners = new Set<() => void>();
  private readonly timers = new Set<ReturnType<typeof setTimeout>>();
  private readonly options: NonNullable<Scenario["fake"]>;
  private readonly earlierPages = new Map<string, TurnView[][]>();

  private started = false;

  constructor(scenario: Scenario) {
    this.state = scenario.snapshot();
    this.options = scenario.fake ?? {};
    for (const [id, pages] of Object.entries(this.options.earlier ?? {})) {
      this.earlierPages.set(id, structuredClone(pages));
    }
  }

  getSnapshot = (): HubSnapshot => this.state;

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    // The scenario's own stream starts once someone watches.
    if (!this.started) {
      this.started = true;
      if (this.options.streamInto) this.streamInto(this.options.streamInto, STREAM_TAIL);
      const also = this.options.alsoStream;
      if (also) this.later(also.afterMs, () => this.streamInto(also.sessionId, also.text));
      const arrive = this.options.arrive;
      if (arrive) {
        this.later(arrive.afterMs, () =>
          this.update(arrive.sessionId, (s) => {
            s.attention = "waiting";
            s.escalation = { text: arrive.text.replace(/^Leader 求助：/u, ""), options: arrive.options, at: this.state.now };
            if (s.brief) s.brief.ask = s.escalation.text;
          }),
        );
      }
    }
    return () => this.listeners.delete(listener);
  };

  /** Every session's turns are in the fixtures already. */
  watch(_sessionId: string): () => void {
    return () => undefined;
  }

  async loadEarlier(sessionId: string): Promise<void> {
    await this.pause(200);
    if (this.options.failEarlier || this.options.failActions) throw new Error("连不上 Firelink，再点一次");
    const pages = this.earlierPages.get(sessionId);
    const page = pages?.shift();
    this.update(sessionId, (_s, d) => {
      if (page?.length) d.turns = [...page, ...d.turns];
      d.hasEarlier = (pages?.length ?? 0) > 0;
    });
  }

  /** Always connected, or never: the scenario says. */
  reconnect(): void {}

  terminalAccess(sessionId: string): TerminalAccess {
    if (sessionId !== AGENT_SHOWCASE.claude || this.session(sessionId)?.ended) return NO_TERMINAL;
    return { mirror: true, control: true, focus: true };
  }

  openTerminal(sessionId: string, listener: TerminalListener): TerminalConnection {
    if (!this.terminalAccess(sessionId).mirror) throw new Error("这个会话没有可打开的终端");
    let mode = this.options.terminal?.mode ?? "mirror";
    let typed = "";
    const encoder = new TextEncoder();
    const snapshot = (size: TerminalSize = { cols: 72, rows: 24 }) => {
      listener.frame({
        ...size,
        full: true,
        data: encoder.encode(
          "\x1b[1;36macme-api\x1b[0m  \x1b[90m~/project\x1b[0m\r\n\r\n"
          + "\x1b[32m❯\x1b[0m go test ./...\r\n"
          + "ok  acme-api/internal/auth    0.24s\r\n"
          + "ok  acme-api/internal/login   0.18s\r\n\r\n"
          + "\x1b[32m❯\x1b[0m " + typed,
        ),
      });
    };
    const status = (next: TerminalStatus["mode"], fields: Omit<TerminalStatus, "mode"> = {}) => {
      mode = next;
      listener.status({ ...fields, mode, ready: true });
    };
    status(mode, this.options.terminal);
    snapshot();
    return {
      take: async (size, force) => {
        if (mode === "busy" && !force) return;
        status("control");
        snapshot(size);
      },
      release: () => { status("mirror"); snapshot(); },
      resize: (size) => { if (mode === "control") snapshot(size); },
      input: (text) => {
        if (mode !== "control") return;
        typed = (typed + text).slice(-8192);
        listener.frame({ cols: 72, rows: 24, full: false, data: encoder.encode(text) });
      },
      scroll: () => undefined,
      visibility: () => undefined,
      retry: () => { status("mirror"); snapshot(); },
      close: () => undefined,
    };
  }

  async returnToComputer(sessionId: string) {
    if (!this.terminalAccess(sessionId).focus) throw new Error("这个会话不能从网页切回电脑");
    return { focused: true, handedBack: 1, released: false };
  }

  /** Stops every pending timer (tests). */
  dispose(): void {
    for (const timer of this.timers) clearTimeout(timer);
    this.timers.clear();
  }

  // --- actions ---------------------------------------------------------

  /** Message ids that went through: the same id again is not typed twice (docs/protocol.md §8.1). */
  private readonly sentIds = new Set<string>();

  async send(sessionId: string, text: string, delivery?: Delivery, messageId?: string): Promise<void> {
    await this.pause(150);
    if (messageId && this.sentIds.has(messageId)) return;
    const session = this.session(sessionId);
    if (!session) throw new Error("会话不在了");
    const way = delivery ?? session.busyDefault;
    // Like the daemon: steering needs the agent to steer (contract v4).
    if (session.attention === "working" && way === "steer" && !session.caps.steer) throw new Error("这个 agent 不能中途插话，消息没发出去");
    // Only now does it count as typed: a refused one may be sent again under its id.
    if (messageId) this.sentIds.add(messageId);
    if (session.attention === "working") {
      if (way === "steer") {
        this.update(sessionId, (_s, d) => {
          this.running(d)?.blocks.push({ kind: "interjection", id: this.id("int"), text });
        });
      } else {
        this.update(sessionId, (_s, d) => d.queued.push({ id: this.id("q"), text }));
      }
      return;
    }
    this.startTurn(sessionId, text);
  }

  async interrupt(sessionId: string): Promise<void> {
    await this.pause(400);
    this.failIfAsked("没中断成：连不上 Firelink，再点一次");
    this.update(sessionId, (s, d) => {
      const turn = this.running(d);
      if (turn) {
        turn.state = "interrupted";
        turn.endedAt = this.state.now;
        for (const block of turn.blocks) if ("streaming" in block) block.streaming = false;
        for (const block of turn.blocks) if (block.kind === "tools") for (const call of block.calls) call.running = false;
      }
      s.attention = "quiet";
      delete s.activity;
    });
  }

  async respond(sessionId: string, interactionId: string, resolution: Resolution): Promise<void> {
    await this.pause(500);
    // The reason only: the card says what did not go through (「没允许成：…」).
    this.failIfAsked("连不上 Firelink，再点一次");
    this.update(sessionId, (s, d) => {
      for (const turn of d.turns) {
        for (const block of turn.blocks) {
          if (block.kind !== "interaction" || block.interaction.id !== interactionId) continue;
          const ix = block.interaction;
          if (ix.kind === "permission" && resolution.kind === "permission") {
            ix.state = resolution.allow ? "allowed" : "denied";
            ix.scope = resolution.allow ? (resolution.scope ?? "once") : undefined;
            ix.message = resolution.message;
          }
          if (ix.kind === "question" && resolution.kind === "answer") {
            ix.state = "answered";
            ix.answer = resolution.text;
          }
          if (ix.kind === "plan" && resolution.kind === "plan") ix.state = resolution.approve ? "approved" : "rejected";
          if (ix.kind === "dialog" && resolution.kind === "dialog") {
            ix.state = "chosen";
            ix.chosen = ix.options.find((o) => o.key === resolution.key)?.label ?? resolution.key;
          }
          if (ix.kind === "form" && resolution.kind === "form") {
            if (resolution.action === "accept") {
              ix.state = "accepted";
              ix.contentJson = resolution.contentJson ?? "{}";
            } else if (resolution.action === "decline") {
              ix.state = "declined";
              delete ix.contentJson;
            } else {
              ix.state = "cancelled";
              delete ix.contentJson;
            }
          }
        }
      }
      s.attention = "working";
      delete s.escalation;
      if (s.brief) delete s.brief.ask;
    });
    this.streamInto(sessionId, "好，接着做。");
    // A card passed up (a Worker's through its Leader): the asker stops asking too.
    const askers = this.state.sessions.filter((s) => s.id !== sessionId && s.escalation?.card?.interactionId === interactionId);
    for (const asker of askers) {
      this.update(asker.id, (s) => {
        delete s.escalation;
        if (s.brief) delete s.brief.ask;
        s.attention = "working";
      });
      this.streamInto(asker.id, "收到，接着做。");
    }
  }

  async listModels(sessionId: string): Promise<ModelOption[]> {
    await this.pause(200);
    if (this.options.failModels || this.options.failActions) throw new Error("连不上 Firelink，再点一次");
    const custom = this.options.models?.[sessionId];
    if (custom) return structuredClone(custom);
    const session = this.session(sessionId);
    if (!session) throw new Error("会话不在了");
    return session.models.map((m) => ({ value: m, ...(m === session.model ? { current: true } : {}) }));
  }

  async setOption(sessionId: string, option: SessionOption, value: string, options?: { relaunch?: boolean }): Promise<void> {
    await this.pause(300);
    this.update(sessionId, (s) => {
      s[option] = value;
      if (option === "model" && options?.relaunch) {
        s.ended = false;
        s.sleeping = false;
      }
    });
  }

  async withdrawQueued(sessionId: string, queuedId: string): Promise<string> {
    await this.pause(200);
    this.failIfAsked("连不上 Firelink，再点一次");
    let taken = "";
    this.update(sessionId, (_s, d) => {
      const found = d.queued.find((q) => q.id === queuedId);
      if (found) taken = found.text;
      d.queued = d.queued.filter((q) => q.id !== queuedId);
    });
    if (!taken) throw new Error("那条已经不在排队了");
    return taken;
  }

  async sendQueuedNow(sessionId: string, queuedId: string): Promise<void> {
    await this.pause(200);
    if (!this.session(sessionId)?.caps.queueSendNow) throw new Error("这个 agent 不能中途插话，消息还在排队");
    this.update(sessionId, (_s, d) => {
      const message = d.queued.find((q) => q.id === queuedId);
      d.queued = d.queued.filter((q) => q.id !== queuedId);
      if (message) this.running(d)?.blocks.push({ kind: "interjection", id: this.id("int"), text: message.text });
    });
  }

  async stopTask(sessionId: string, taskId: string): Promise<void> {
    await this.pause(300);
    this.failIfAsked("没停下：连不上 Firelink，再点一次");
    this.update(sessionId, (_s, d) => {
      const task = d.background.find((t) => t.id === taskId);
      if (task) {
        task.state = "stopped";
        task.endedAt = this.state.now;
      }
    });
  }

  async endSession(sessionId: string): Promise<void> {
    await this.pause(500);
    this.update(sessionId, (s) => {
      s.ended = true;
      s.attention = "quiet";
    });
  }

  async resumeSession(sessionId: string): Promise<void> {
    await this.pause(500);
    this.failIfAsked("连不上 Firelink");
    this.update(sessionId, (s) => {
      s.ended = false;
      s.sleeping = false;
    });
  }

  markSeen(sessionId: string): void {
    const session = this.session(sessionId);
    if (!session || session.attention !== "new") return;
    this.update(sessionId, (s, d) => {
      s.attention = "quiet";
      for (const turn of d.turns) turn.unseen = false;
    });
  }

  async askKeeper(projectId: string, text: string): Promise<void> {
    await this.pause(200);
    const keeper = this.state.sessions.find((s) => s.project === projectId && s.role === "keeper");
    if (keeper) this.startTurn(keeper.id, text);
  }

  // --- simulation ------------------------------------------------------

  private startTurn(sessionId: string, prompt: string) {
    const role = this.session(sessionId)?.role;
    this.update(sessionId, (s, d) => {
      // A question with no card is answered by this message.
      if (s.escalation && !s.escalation.card) {
        delete s.escalation;
        if (s.brief) delete s.brief.ask;
      }
      d.turns.push({
        id: this.id("turn"),
        cause: "you",
        prompt,
        startedAt: this.state.now,
        state: "running",
        blocks: [{ kind: "thinking", id: this.id("th"), text: "想一想怎么回答。", seconds: 1, streaming: true }],
      });
      s.attention = "working";
      s.turnStartedAt = this.state.now;
      s.updatedAt = this.state.now;
    });
    if (role === "super") {
      // 「交给 acme-api：…」: like the Fire Keeper, write the handoff for the user to send (docs/layout.md 12.4).
      const handoff = this.handoffFor(prompt);
      this.later(700, () => this.streamInto(sessionId, handoff ? "写好了，你看一下再发：" : SUPER_REPLY, handoff));
    } else this.later(700, () => this.streamInto(sessionId, REPLY));
  }

  private handoffFor(prompt: string): Block | undefined {
    const match = /^交给\s*([^：:\s]+)\s*[：:]\s*([\s\S]+)$/u.exec(prompt);
    if (!match) return undefined;
    const [, project = "", words = ""] = match;
    const keeper = this.state.sessions.find((s) => s.role === "keeper" && s.project === project);
    const machine = keeper?.machine ?? this.state.projects.find((p) => p.name === project)?.machines[0] ?? "my-mac";
    return { kind: "handoff", id: this.id("handoff"), project, keeperId: keeper?.id, machine, text: words.trim() };
  }

  /** Streams `text` into the running turn's last text block, then ends the turn; `after` is added at the end. */
  private streamInto(sessionId: string, text: string, after?: Block) {
    const chunks = text.match(/.{1,6}/gsu) ?? [];
    let index = 0;
    const tick = () => {
      this.update(sessionId, (s, d) => {
        const turn = this.running(d);
        if (!turn) return;
        for (const block of turn.blocks) if (block.kind === "thinking") block.streaming = false;
        let last = turn.blocks.at(-1);
        if (!last || last.kind !== "text" || !last.streaming) {
          last = { kind: "text", id: this.id("t"), text: "", streaming: true };
          turn.blocks.push(last);
        }
        if (last.kind === "text") last.text += chunks[index] ?? "";
        s.updatedAt = this.state.now;
      });
      index++;
      if (index < chunks.length) this.later(60, tick);
      else
        this.later(200, () => {
          if (after) this.update(sessionId, (_s, d) => this.running(d)?.blocks.push(after));
          this.finishTurn(sessionId);
        });
    };
    this.later(60, tick);
  }

  private finishTurn(sessionId: string) {
    this.update(sessionId, (s, d) => {
      const turn = this.running(d);
      if (!turn) return;
      turn.state = "done";
      turn.endedAt = this.state.now;
      turn.unseen = true;
      for (const block of turn.blocks) if ("streaming" in block) block.streaming = false;
      for (const block of turn.blocks) if (block.kind === "tools") for (const call of block.calls) call.running = false;
      s.attention = "new";
      delete s.activity;
    });
    const next = this.state.details[sessionId]?.queued[0];
    if (next) {
      this.update(sessionId, (_s, d) => {
        d.queued.shift();
      });
      this.later(400, () => this.startTurn(sessionId, next.text));
    }
  }

  // --- plumbing --------------------------------------------------------

  private session(id: string): SessionView | undefined {
    return this.state.sessions.find((s) => s.id === id);
  }

  private running(detail: SessionDetail): TurnView | undefined {
    return detail.turns.findLast((t) => t.state === "running");
  }

  /** Copy, change, publish: screens always get a new snapshot. */
  private update(sessionId: string, change: (session: SessionView, detail: SessionDetail) => void) {
    const next = structuredClone(this.state);
    const session = next.sessions.find((s) => s.id === sessionId);
    const detail = (next.details[sessionId] ??= { turns: [], queued: [], background: [] });
    if (!session) return;
    change(session, detail);
    this.state = next;
    for (const listener of this.listeners) listener();
  }

  private failIfAsked(message: string) {
    if (this.options.failActions) throw new Error(message);
  }

  private pause(ms: number): Promise<void> {
    return new Promise((resolve) => this.later(ms, resolve));
  }

  private later(ms: number, run: () => void) {
    const timer = setTimeout(() => {
      this.timers.delete(timer);
      run();
    }, ms);
    this.timers.add(timer);
  }

  private seq = 0;
  private id(prefix: string): string {
    return `${prefix}-live-${++this.seq}`;
  }
}

