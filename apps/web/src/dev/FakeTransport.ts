import {
  ConflictError,
  HostUnavailableError,
  HubPluginDecideLostError,
  InteractionUnconfirmedError,
  MaybeDoneError,
  PluginApprovalExpiredError,
  SCREEN_UNRECOGNIZED_MESSAGE,
  ScreenUnrecognizedError,
  SendUnconfirmedError,
  hostProblemMessage,
  type AddProjectInput,
  type BrowseFoldersInput,
  type FinishInput,
  type LauncherListResult,
  type LauncherOption,
  type ModelOption,
  type MoveToHeadlessOptions,
  type PluginChangeResult,
  type Resolution,
  type SaveLedgerNoteInput,
  type SendOptions,
  type SessionOption,
  type StartLeaderInput,
  type StartSessionInput,
  type StartWorkerInput,
  type Transport,
  type UploadedFile,
  type WorktreeResultView,
} from "@/model/transport";
import {
  ADD_PROJECT_MAYBE,
  canAddProject,
  canAddProjectEnv,
  isStrictAncestorPath,
  mapAddProjectHubError,
  mapBrowseFoldersHubError,
  normalizePathKey,
  pathTailName,
} from "@/model/addProject";
import { canRemoveProject, mapRemoveProjectHubError, REMOVE_PROJECT_MAYBE } from "@/model/removeProject";
import { attachmentKind } from "@/model/attachments";
import { FIRE_KEEPER_FAMILY, MAX_AVATAR_BYTES } from "@/model/avatarImage";
import { boardForSession, boardsOf } from "@/model/boards";
import { clearDraftFiles } from "@/model/draftFiles";
import { clearOutgoingMessages, outgoingMessagesFor } from "@/model/outgoingMessages";
import { isValidPersonaFamily } from "@/model/personas";
import { canForwardPorts } from "@/model/ports";
import { MAX_DRAFT_BYTES, SessionDraftStore } from "@/model/sessionDrafts";
import { sessionEnv } from "@/model/selectors";
import { NO_TERMINAL, type TerminalAccess, type TerminalConnection, type TerminalListener, type TerminalSize, type TerminalStatus } from "@/model/terminal";
import type {
  AttentionRulesView,
  AttachmentView,
  Delivery,
  FolderEntryView,
  FolderListView,
  HandoffView,
  HubSnapshot,
  InteractionView,
  InviteTarget,
  InviteView,
  LedgerEntry,
  LedgerNote,
  PairRequestView,
  PluginApprovalView,
  PluginAuditEntryView,
  PluginAuditPageView,
  PluginMachineStateView,
  PluginManifestView,
  PluginSourceView,
  ProjectLedgerState,
  ProjectView,
  SessionDetail,
  SessionView,
  ToolCall,
  TurnView,
} from "@/model/types";
import { agentName } from "@/model/words";
import { firstSentenceTitle, worktreePath } from "@/screens/main/start/worktreeSlug";
import { formatPluginError, HUB_PLUGIN_KEY, isHubPluginTarget, wipeBytes } from "@/net/pluginData";

import { AGENT_SHOWCASE, SAMPLE_PNG_WARM, minutesAgo } from "./fixtures/base";
import { fakeEnvFolders } from "./fixtures/folders";
import { BUSY_DEFAULT, CAPS, MODELS } from "./fixtures/caps";
import { sampleInvite } from "./fixtures/invite";
import { SAMPLE_INSTALL_APPROVAL, SAMPLE_UPGRADE_APPROVAL, type Scenario, type StreamChunk } from "./fixtures/scenarios";

const REPLY =
  "收到。这是演示数据，真的 agent 会在这里回答。\n\n- 消息照来的速度显示，不做打字机效果；\n- 回答里的 `代码` 和 **强调** 照常渲染。";

const SUPER_REPLY = "记下了。要交给哪个项目时跟我说一声。";

const STREAM_TAIL =
  "失败 0 个。慢查询巡检：billing 服务里 `invoices.list` 也没有超时，p95 1.2 秒，建议一起加上 2 秒上限。等测试全部跑完我再汇总。";

const DEFAULT_LAUNCHERS: LauncherOption[] = [
  { name: "codex-default", agent: "codex", description: "Codex CLI" },
  { name: "claude-default", agent: "claude", description: "Claude Code" },
  { name: "grok-default", agent: "grok", description: "Grok CLI" },
];

const OLDER_LEDGER_ENTRIES: LedgerEntry[] = [
  { id: "le-old-1", projectId: "acme-api", at: minutesAgo(60 * 14), source: "git", text: "main 合并：sessions 查询加慢日志", ref: "7c8d9e0f1a2b" },
  { id: "le-old-2", projectId: "acme-api", at: minutesAgo(60 * 18), source: "user", text: "排查高峰期登录抖动，先拉 7 天慢查询" },
];

const FAKE_AVAILABLE_BY_SOURCE: Record<string, PluginManifestView[]> = {
  internal: [
    {
      pluginId: "work-im",
      version: "0.2.0",
      source: "internal",
      commit: "a1b2c3d4e5f678901234567890abcdef12345678",
      provides: ["agent_tools"],
      permissions: ["fleet.read", "network:im.example.com"],
      mcpServers: [{ name: "work-im", roles: ["fire_keeper"] }],
      description: "把工作 IM 接给 Fire Keeper 的 MCP 服务",
    },
    {
      pluginId: "calendar-brief",
      version: "0.3.1",
      source: "internal",
      commit: "9876543210fedcba0123456789abcdef87654321",
      provides: ["tools", "ui"],
      permissions: ["device.calendar.read"],
      mcpServers: [],
      description: "汇总当日会议与日程提醒",
    },
    {
      ...SAMPLE_INSTALL_APPROVAL.after,
    },
  ],
  "local-dev": [
    {
      pluginId: "sandbox-tool",
      version: "0.1.0",
      source: "local-dev",
      commit: "",
      provides: ["tools"],
      permissions: ["fleet.read"],
      mcpServers: [],
      description: "本机开发中的工具插件",
    },
  ],
};

function initialPluginAudit(): PluginAuditEntryView[] {
  return [
    { id: 108, tsMs: minutesAgo(12), deviceId: "owner-iphone", machineId: "m-1", pluginId: "work-im", action: "set_secret", result: "ok" },
    { id: 107, tsMs: minutesAgo(26), deviceId: "owner-iphone", machineId: "m-1", pluginId: "work-im", action: "set_config", result: "ok" },
    { id: 106, tsMs: minutesAgo(45), deviceId: "owner-web", machineId: "m-1", pluginId: "work-im", action: "install", result: "ok" },
    { id: 105, tsMs: minutesAgo(46), deviceId: "owner-web", machineId: "m-1", pluginId: "work-im", action: "install", result: "confirmation_required" },
    { id: 104, tsMs: minutesAgo(60 * 3), deviceId: "owner-web", machineId: "m-1", pluginId: "", action: "add_source", result: "ok" },
    { id: 103, tsMs: minutesAgo(60 * 6), deviceId: "owner-mac", machineId: "m-1", pluginId: "calendar-brief", action: "upgrade", result: "ok" },
    { id: 102, tsMs: minutesAgo(60 * 12), deviceId: "owner-mac", machineId: "m-2", pluginId: "", action: "state", result: "env_offline" },
    { id: 101, tsMs: minutesAgo(60 * 18), deviceId: "owner-web", machineId: "", pluginId: "hub-echo", action: "set_secret", result: "ok", hub: true },
  ];
}

/**
 * A Firelink made of fixtures (docs/web-ui.md). It answers like the real
 * one would, slowly enough to see the in-between states: sending starts a
 * turn that streams a reply; while the agent works, a message is queued,
 * steered or held, as the session's delivery says; answering a card
 * resolves it. With `failActions`, one-off actions fail after a moment so
 * the screens show that the card is back (ui-guidelines 5.7).
 *
 * Nothing runs until something is clicked, so each gallery state looks
 * the same every time (except scenes with a configured stream).
 */
export class FakeTransport implements Transport {
  readonly drafts = new SessionDraftStore((id, text, at) => this.saveDraft(id, text, at));
  private state: HubSnapshot;
  private readonly listeners = new Set<() => void>();
  private readonly timers = new Set<ReturnType<typeof setTimeout>>();
  private readonly options: NonNullable<Scenario["fake"]>;
  private readonly earlierPages = new Map<string, TurnView[][]>();
  private readonly conflictOnce = new Set<string>();
  private readonly headlessMoveRuns = new Map<string, number>();
  private readonly archivedProjects = new Map<string, { project: ProjectView; sessionIds: Set<string> }>();
  private readonly pluginPending = new Map<
    string,
    { machineId: string; pluginId: string; source: string; mode: "install" | "upgrade"; approval: PluginApprovalView }
  >();
  private pluginAudit: PluginAuditEntryView[] = initialPluginAudit();
  private pluginExpireOnce = false;

  private started = false;

  constructor(scenario: Scenario) {
    this.state = scenario.snapshot();
    this.syncDrafts();
    this.state.hub.canEditPersonas = this.state.hub.role === "owner";
    if (!this.state.pluginApprovals) this.state.pluginApprovals = [];
    this.options = scenario.fake ?? {};
    this.pluginExpireOnce = Boolean(this.options.pluginTokenExpiresOnce);
    for (const [id, pages] of Object.entries(this.options.earlier ?? {})) {
      this.earlierPages.set(id, structuredClone(pages));
    }
    for (const noteId of this.options.conflictNoteIds ?? []) {
      this.conflictOnce.add(noteId);
    }
    if (this.options.seedOutgoing?.length) {
      const bySession = new Map<string, NonNullable<Scenario["fake"]>["seedOutgoing"]>();
      for (const item of this.options.seedOutgoing) {
        const list = bySession.get(item.sessionId) ?? [];
        list.push(item);
        bySession.set(item.sessionId, list);
      }
      for (const [sid, list] of bySession) {
        outgoingMessagesFor(this, sid).seed(list ?? []);
      }
    }
  }

  getSnapshot = (): HubSnapshot => this.state;

  private attentionRules: AttentionRulesView = { archiveIdleHours: 24, archiveTests: true, escalateAfterMinutes: 10 };

  async getAttentionRules(): Promise<AttentionRulesView> {
    return { ...this.attentionRules };
  }

  async setAttentionRules(rules: AttentionRulesView): Promise<void> {
    if (this.options.failActions) throw new Error("Firelink 没有回应");
    this.attentionRules = { ...rules };
  }

  async getPairRequest(id: string): Promise<PairRequestView> {
    const request = this.state.pairRequests?.find((entry) => entry.requestId === id);
    if (!request) throw new Error("这个登录请求已经过期或已被处理");
    return request;
  }

  async answerPairRequest(id: string, _approve: boolean, _limited: boolean): Promise<void> {
    await this.getPairRequest(id);
    this.mutate((next) => { next.pairRequests = next.pairRequests?.filter((entry) => entry.requestId !== id); });
  }

  async createInvite(kind: InviteTarget, _name: string, _limited: boolean): Promise<InviteView> {
    return sampleInvite(kind, Date.now());
  }

  async setSessionTitle(id: string, title: string): Promise<void> {
    this.update(id, (session) => {
      session.agentTitle ??= session.titleByUser ? "" : session.title;
      session.titleByUser = Boolean(title);
      session.title = title || session.agentTitle || session.project;
    });
  }

  async setSessionMuted(id: string, muted: boolean): Promise<void> {
    this.update(id, (session) => { session.muted = muted; });
  }

  async archiveSession(id: string, archived: boolean): Promise<void> {
    this.update(id, (session) => {
      session.archived = archived;
      session.attention = archived ? "archived" : "quiet";
    });
  }

  async compactSession(id: string): Promise<void> {
    this.update(id, (session) => { session.compacting = true; });
    this.later(800, () => this.update(id, (session) => {
      session.compacting = false;
      if (session.context) session.context.used = Math.round(session.context.used / 4);
    }));
  }

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    // The scenario's own stream starts once someone watches.
    if (!this.started) {
      this.started = true;
      if (this.options.streamInto) this.streamInto(this.options.streamInto, STREAM_TAIL);
      const also = this.options.alsoStream;
      if (also) this.later(also.afterMs, () => this.streamInto(also.sessionId, also.text));
      const stream = this.options.stream;
      if (stream) this.streamInto(stream.sessionId, stream.chunks);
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
      const timeoutMs = this.options.pluginApprovalTimeoutMs;
      if (timeoutMs && timeoutMs > 0) {
        this.later(timeoutMs, () => {
          this.mutate((next) => {
            next.pluginApprovals = [];
          });
        });
      }
      const arriveApprovals = this.options.pluginApprovalsArrive;
      if (arriveApprovals) {
        this.later(arriveApprovals.afterMs, () => {
          this.mutate((next) => {
            next.pluginApprovals = structuredClone(arriveApprovals.approvals);
          });
        });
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
  reconnect(): void {
    if (this.options.pluginApprovalsOnReconnect) {
      this.mutate((next) => {
        next.pluginApprovals = structuredClone(this.options.pluginApprovalsOnReconnect);
      });
    }
  }

  terminalAccess(sessionId: string): TerminalAccess {
    const allowed = sessionId === AGENT_SHOWCASE.claude || Boolean(this.options.terminalSessionIds?.includes(sessionId));
    if (!allowed || this.session(sessionId)?.ended) return NO_TERMINAL;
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
          "\x1b[1;36macme-api\x1b[0m  \x1b[90m~/project\x1b[0m\r\n\r\n" +
            "\x1b[32m❯\x1b[0m go test ./...\r\n" +
            "ok  acme-api/internal/auth    0.24s\r\n" +
            "ok  acme-api/internal/login   0.18s\r\n\r\n" +
            "\x1b[32m❯\x1b[0m " +
            typed,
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
      release: () => {
        status("mirror");
        snapshot();
      },
      resize: (size) => {
        if (mode === "control") snapshot(size);
      },
      input: (text) => {
        if (mode !== "control") return;
        typed = (typed + text).slice(-8192);
        listener.frame({ cols: 72, rows: 24, full: false, data: encoder.encode(text) });
      },
      scroll: () => undefined,
      visibility: () => undefined,
      retry: () => {
        status("mirror");
        snapshot();
      },
      close: () => undefined,
    };
  }

  async returnToComputer(sessionId: string) {
    if (!this.terminalAccess(sessionId).focus) throw new Error("这个会话不能从网页切回电脑");
    return { focused: true, handedBack: 1, released: false };
  }

  /** Stops every pending timer (tests). */
  dispose(): void {
    this.drafts.dispose();
    clearDraftFiles(this);
    clearOutgoingMessages(this);
    for (const timer of this.timers) clearTimeout(timer);
    this.timers.clear();
  }

  // --- actions ---------------------------------------------------------

  /** Message ids that went through: the same id again is not typed twice (docs/protocol.md §8.1). */
  private readonly sentIds = new Set<string>();
  private readonly queuedFiles = new Map<string, AttachmentView[]>();

  canUpload(_sessionId: string): boolean {
    return true;
  }

  canUploadForEnv(_machineId: string, _envId: string): boolean {
    return this.state.hub.role === "owner";
  }

  async upload(_sessionId: string, file: Blob, name: string, signal?: AbortSignal): Promise<UploadedFile> {
    await this.pause(300);
    signal?.throwIfAborted();
    this.failIfAsked("连不上 Firelink");
    return { blobId: crypto.randomUUID().replaceAll("-", ""), name, mime: file.type || "application/octet-stream", size: file.size };
  }

  async uploadForEnv(_machineId: string, _envId: string, file: Blob, name: string, signal?: AbortSignal): Promise<UploadedFile> {
    await this.pause(200);
    signal?.throwIfAborted();
    this.failIfAsked("连不上 Firelink");
    return { blobId: crypto.randomUUID().replaceAll("-", ""), name, mime: file.type || "application/octet-stream", size: file.size };
  }

  async send(sessionId: string, text: string, delivery?: Delivery, messageId?: string, attachments: UploadedFile[] = [], options?: SendOptions): Promise<void> {
    const outcome = options?.sendAnyway
      ? (this.options.sendAnywayOutcome ?? (this.options.sendOutcome === "screen_unrecognized" ? "yes" : (this.options.sendOutcome ?? "yes")))
      : options?.retryOf && this.options.retryOutcome
        ? this.options.retryOutcome
        : (this.options.sendOutcome ?? "yes");
    if (outcome === "pending") {
      await new Promise<void>(() => undefined);
    }
    await this.pause(this.options.sendDelayMs ?? 150);
    if (messageId && this.sentIds.has(messageId)) return;
    const session = this.session(sessionId);
    if (!session) throw new Error("会话不在了");
    const way = delivery ?? session.busyDefault;
    const files = attachments.map(({ blobId, name, mime, size }) => ({
      id: blobId, name, mime, size, url: attachmentKind(mime, name) === "image" ? SAMPLE_PNG_WARM : undefined,
    }));
    // Like the daemon: steering needs the agent to steer (contract v4).
    if (session.attention === "working" && way === "steer" && !session.caps.steer) throw new Error("这个 agent 不能中途插话，消息没发出去");
    if (session.attention === "working" && way === "steer" && files.length && !session.caps.steerWithAttachments) throw new Error("带文件的消息不能中途插话");
    if (outcome === "not_submitted") throw new SendUnconfirmedError("可能没发出去", "not_submitted", text);
    if (outcome === "not_confirmed") throw new SendUnconfirmedError("可能没发出去", "not_confirmed");
    if (outcome === "unknown") throw new MaybeDoneError("可能已经发出去了，先看看对话里有没有，再决定要不要重发");
    if (outcome === "screen_unrecognized") throw new ScreenUnrecognizedError(SCREEN_UNRECOGNIZED_MESSAGE);
    if (outcome === "none") throw new Error("终端里有对话框挡着，先处理它");
    // Only now does it count as typed: a refused one may be sent again under its id.
    if (messageId) this.sentIds.add(messageId);
    if (session.attention === "working") {
      if (way === "steer") {
        this.update(sessionId, (_s, d) => {
          this.running(d)?.blocks.push({ kind: "interjection", id: this.id("int"), text, attachments: files, ...(messageId ? { clientMsgId: messageId } : {}) });
        });
      } else {
        const id = this.id("q");
        if (files.length) this.queuedFiles.set(id, files);
        this.update(sessionId, (_s, d) => d.queued.push({ id, text }));
      }
      return;
    }
    this.startTurn(sessionId, text, files, messageId);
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

  /** Delivers a card from the agent while a user is already in the conversation. */
  receiveInteraction(sessionId: string, interaction: InteractionView): void {
    this.update(sessionId, (session, detail) => {
      const turn = this.running(detail);
      if (!turn) throw new Error("An arriving interaction needs a running turn");
      turn.blocks.push({ kind: "interaction", id: this.id("ix"), interaction: structuredClone(interaction) });
      session.attention = "waiting";
    });
  }

  async respond(sessionId: string, interactionId: string, resolution: Resolution): Promise<void> {
    await this.pause(500);
    if (resolution.kind === "answer" && this.options.respondOutcome === "not_confirmed") {
      throw new InteractionUnconfirmedError("没答上，去终端看看");
    }
    // The reason only: the card says what did not go through (「没允许成：…」).
    this.failIfAsked("连不上 Firelink，再点一次");
    if (resolution.kind === "handBack") {
      this.update(sessionId, (s, d) => {
        for (const turn of d.turns) {
          turn.blocks = turn.blocks.filter(
            (b) => !(b.kind === "interaction" && b.interaction.id === interactionId),
          );
        }
        const hasMorePending = d.turns.some((t) =>
          t.blocks.some((b) => b.kind === "interaction" && b.interaction.state === "pending"),
        );
        if (!hasMorePending) {
          s.attention = "quiet";
          delete s.escalation;
          if (s.brief) delete s.brief.ask;
        }
      });
      const askers = this.state.sessions.filter(
        (s) => s.id !== sessionId && s.escalation?.card?.interactionId === interactionId,
      );
      for (const asker of askers) {
        this.update(asker.id, (s) => {
          delete s.escalation;
          if (s.brief) delete s.brief.ask;
          s.attention = "quiet";
        });
      }
      return;
    }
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

  async listStartModels(_machineId: string, _envId: string, launcher: string): Promise<ModelOption[]> {
    if (!this.options.instantLaunchers) await this.pause(120);
    if (this.options.failModels || this.options.failActions) throw new Error("连不上 Firelink，再点一次");
    const custom = this.options.startModels?.[launcher];
    if (custom) return structuredClone(custom);
    const list = this.options.launchers ?? DEFAULT_LAUNCHERS;
    const hit = list.find((l) => l.name === launcher);
    const raw = (hit?.agent ?? launcher).toLowerCase();
    const agent: SessionView["agent"] = raw.includes("codex")
      ? "codex"
      : raw.includes("agy")
        ? "agy"
        : raw.includes("grok")
          ? "grok"
          : raw === "pi" || raw.startsWith("pi-")
            ? "pi"
            : "claude";
    const info = MODELS[agent] ?? MODELS.claude;
    return info.models.map((m, idx) => ({
      value: m,
      ...(idx === 0 ? { current: true } : {}),
      efforts: [...info.efforts],
      supportsImage: true,
    }));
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
    let taken: string | undefined;
    this.update(sessionId, (_s, d) => {
      const found = d.queued.find((q) => q.id === queuedId);
      if (found) taken = found.text;
      d.queued = d.queued.filter((q) => q.id !== queuedId);
    });
    if (taken === undefined) throw new Error("那条已经不在排队了");
    this.queuedFiles.delete(queuedId);
    return taken;
  }

  async sendQueuedNow(sessionId: string, queuedId: string): Promise<void> {
    await this.pause(200);
    const caps = this.session(sessionId)?.caps;
    if (!caps?.queueSendNow) throw new Error("这个 agent 不能中途插话，消息还在排队");
    const attachments = this.queuedFiles.get(queuedId);
    if (attachments?.length && !caps.steerWithAttachments) throw new Error("带文件的消息不能中途插话");
    this.queuedFiles.delete(queuedId);
    this.update(sessionId, (_s, d) => {
      const message = d.queued.find((q) => q.id === queuedId);
      d.queued = d.queued.filter((q) => q.id !== queuedId);
      if (message) this.running(d)?.blocks.push({ kind: "interjection", id: this.id("int"), text: message.text, attachments });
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

  private clearTrouble(next: HubSnapshot, session: SessionView) {
    const batchId = session.trouble?.batchId;
    session.trouble = undefined;
    if (!batchId) return;
    const remaining = next.sessions.filter((x) => x.trouble?.kind === "interrupted" && x.trouble.batchId === batchId);
    for (const sibling of remaining) {
      if (!sibling.trouble) continue;
      if (remaining.length <= 1) {
        sibling.trouble = { ...sibling.trouble, batchId: undefined, batchSize: undefined };
      } else {
        sibling.trouble = { ...sibling.trouble, batchSize: remaining.length };
      }
    }
  }

  async takeOver(sessionId: string): Promise<void> {
    await this.pause(200);
    this.failIfAsked("连不上 Firelink");
    if (!this.state.hub.caps.teams) throw new Error("这个 Firelink 不支持接管 Worker");
    this.update(sessionId, (s) => {
      s.takenOver = true;
    });
  }

  async endSession(sessionId: string): Promise<void> {
    await this.pause(500);
    this.failIfAsked("连不上 Firelink");
    this.update(sessionId, (s, _d, next) => {
      s.ended = true;
      s.attention = "quiet";
      this.clearTrouble(next, s);
    });
  }

  private async ensureHerdr(machineId: string, envId: string, delayMs: number, actionFailure: string): Promise<void> {
    const target = this.state.envs.find((e) => e.machineId === machineId && e.envId === envId);
    const needsStart = Boolean(target && !target.online && target.launchable && target.hostKind === "herdr");
    if (needsStart) {
      this.mutate((next) => {
        const env = next.envs.find((e) => e.machineId === machineId && e.envId === envId);
        if (env) env.hostState = "starting";
      });
    }
    await this.pause(this.options.startDelayMs ?? delayMs);
    this.failIfAsked(actionFailure);
    if (this.options.startHostProblem && target?.hostKind === "herdr") {
      if (needsStart) {
        this.mutate((next) => {
          const env = next.envs.find((e) => e.machineId === machineId && e.envId === envId);
          if (env) env.hostState = "down";
        });
      }
      throw new HostUnavailableError(hostProblemMessage(this.options.startHostProblem), this.options.startHostProblem.detail);
    }
    if (needsStart) {
      this.mutate((next) => {
        const env = next.envs.find((e) => e.machineId === machineId && e.envId === envId);
        if (env) {
          env.hostState = "ready";
          env.online = true;
        }
      });
    }
  }

  async resumeSession(sessionId: string): Promise<void> {
    const env = sessionEnv(this.state, sessionId);
    if (env) await this.ensureHerdr(env.machineId, env.envId, 500, "连不上 Firelink");
    else {
      await this.pause(500);
      this.failIfAsked("连不上 Firelink");
    }
    this.update(sessionId, (s, _d, next) => {
      s.ended = false;
      s.sleeping = false;
      if (s.trouble?.kind === "interrupted" && s.attention === "waiting") {
        s.attention = "quiet";
      }
      this.clearTrouble(next, s);
      const task = next.tasks.find((t) => (t.leaderSessionId === s.id || t.id === s.taskId) && t.state === "interrupted");
      if (task) {
        task.state = "working";
        task.updatedAt = next.now;
        task.rev += 1;
      }
    });
  }

  async nudgeSession(sessionId: string): Promise<void> {
    await this.pause(300);
    if (!this.state.hub.connected || this.state.hub.role === "readonly") throw new Error("没连上 Firelink");
    if (!this.state.hub.caps.trouble) throw new Error("当前 Firelink 不支持这项操作");
    this.failIfAsked("打断没成功，再试一次");
    this.update(sessionId, (s, detail, next) => {
      this.clearTrouble(next, s);
      s.attention = "working";
      s.working = true;
      s.turnStartedAt = next.now;
      s.updatedAt = next.now;
      detail.turns.push({
        id: this.id("turn"),
        cause: "you",
        prompt: "继续",
        state: "running",
        startedAt: next.now,
        blocks: [{ kind: "thinking", id: this.id("think"), text: "", seconds: 0, streaming: true }],
      });
    });
  }

  async resolveTrouble(sessionId: string, taskState?: "done" | "failed"): Promise<void> {
    await this.pause(250);
    if (!this.state.hub.connected || this.state.hub.role === "readonly") throw new Error("没连上 Firelink");
    if (!this.state.hub.caps.trouble) throw new Error("当前 Firelink 不支持这项操作");
    this.failIfAsked("连不上 Firelink，再试一次");
    this.update(sessionId, (s, _d, next) => {
      this.clearTrouble(next, s);
      if (s.attention === "waiting" && !s.escalation && (s.pendingCards ?? 0) === 0) {
        s.attention = "quiet";
      }
      if (taskState) {
        const task = next.tasks.find((t) => (t.leaderSessionId === s.id || t.id === s.taskId) && t.state === "interrupted");
        if (task) {
          task.state = taskState;
          task.updatedAt = next.now;
          task.rev += 1;
        }
      }
    });
  }

  async moveToHeadless(sessionId: string, options?: MoveToHeadlessOptions): Promise<void> {
    await this.pause(150);
    if (!this.state.hub.connected) throw new Error("连不上 Firelink，再点一次");
    if (this.state.hub.role !== "owner" || !this.state.hub.caps.headlessMove) {
      throw new Error("这台设备不能切到无头");
    }
    this.failIfAsked("连不上 Firelink，再点一次");
    const current = this.session(sessionId);
    if (!current) throw new Error("会话已经不在了");

    if (options?.cancel) {
      if (current.headlessMove?.phase !== "waiting") {
        throw new Error("已经开始切换，现在不能取消");
      }
      this.headlessMoveRuns.set(sessionId, (this.headlessMoveRuns.get(sessionId) ?? 0) + 1);
      const offerMethod = current.headlessMove.offerMethod ?? current.headlessMove.method ?? "resume";
      this.update(sessionId, (s) => {
        s.headlessMove = { targetEnvId: "runtime", offerMethod };
      });
      return;
    }

    if (options?.interrupt && current.headlessMove?.phase === "waiting") {
      const runId = (this.headlessMoveRuns.get(sessionId) ?? 0) + 1;
      this.headlessMoveRuns.set(sessionId, runId);
      const method = current.headlessMove.method ?? current.headlessMove.offerMethod ?? "resume";
      this.update(sessionId, (s, detail, next) => {
        s.working = false;
        s.hostBusy = false;
        if (s.attention === "working") s.attention = "quiet";
        for (const t of detail.turns) {
          if (t.state === "running") {
            t.state = "interrupted";
            t.endedAt = next.now;
          }
        }
        s.headlessMove = {
          ...s.headlessMove,
          phase: "waiting",
          method,
          interrupt: true,
          updatedAtMs: next.now,
        };
      });
      void this.walkHeadlessMove(sessionId, runId, method, true);
      return;
    }

    const targetEnvId = current.headlessMove?.targetEnvId;
    if (!targetEnvId) throw new Error("这个会话现在不能切到无头");
    const method = current.headlessMove?.offerMethod ?? "resume";
    const runId = (this.headlessMoveRuns.get(sessionId) ?? 0) + 1;
    this.headlessMoveRuns.set(sessionId, runId);
    const interrupt = Boolean(options?.interrupt);
    this.update(sessionId, (s, detail, next) => {
      if (interrupt) {
        s.working = false;
        s.hostBusy = false;
        if (s.attention === "working") s.attention = "quiet";
        for (const t of detail.turns) {
          if (t.state === "running") {
            t.state = "interrupted";
            t.endedAt = next.now;
          }
        }
      }
      s.headlessMove = {
        phase: "waiting",
        offerMethod: method,
        method,
        ...(interrupt ? { interrupt: true } : {}),
        startedAtMs: next.now,
        updatedAtMs: next.now,
      };
    });
    void this.walkHeadlessMove(sessionId, runId, method, interrupt);
  }

  private async walkHeadlessMove(
    sessionId: string,
    runId: number,
    method: "resume" | "handoff",
    interrupted: boolean,
  ): Promise<void> {
    const stillActive = () => this.headlessMoveRuns.get(sessionId) === runId;
    const waitMs = interrupted ? 500 : 1200;
    const steps: Array<{ phase: "handoff" | "ending" | "starting"; delay: number }> = [
      ...(method === "handoff" ? [{ phase: "handoff" as const, delay: waitMs }] : []),
      { phase: "ending", delay: method === "handoff" ? 600 : waitMs },
      { phase: "starting", delay: 600 },
    ];
    for (const step of steps) {
      await this.pause(step.delay);
      if (!stillActive()) return;
      this.update(sessionId, (s, _d, next) => {
        if (step.phase === "ending") {
          s.working = false;
          s.hostBusy = false;
          if (s.attention === "working") s.attention = "quiet";
        }
        s.headlessMove = {
          ...s.headlessMove,
          phase: step.phase,
          method,
          updatedAtMs: next.now,
        };
      });
    }
    await this.pause(600);
    if (!stillActive()) return;
    this.mutate((next) => {
      const old = next.sessions.find((s) => s.id === sessionId);
      if (!old) return;
      const tail = old.id.includes("/") ? old.id.slice(old.id.lastIndexOf("/") + 1) : old.id;
      const machineId = old.machineId ?? "m-1";
      const replacementId = `${machineId}/runtime/${tail}-hl-${++this.seq}`;
      const replacement: SessionView = {
        ...structuredClone(old),
        id: replacementId,
        machineId,
        envId: "runtime",
        ended: false,
        working: false,
        hostBusy: false,
        attention: "quiet",
        updatedAt: next.now,
        headlessMove: { movedFrom: old.id },
      };
      old.ended = true;
      old.working = false;
      old.hostBusy = false;
      old.attention = "quiet";
      old.updatedAt = next.now;
      old.headlessMove = {
        ...old.headlessMove,
        phase: "succeeded",
        method,
        replacement: replacementId,
        updatedAtMs: next.now,
      };
      for (const s of next.sessions) {
        if (s.parentId === old.id) s.parentId = replacementId;
      }
      for (const t of next.tasks) {
        if (t.leaderSessionId === old.id) t.leaderSessionId = replacementId;
      }
      next.sessions.push(replacement);
      const detail = next.details[old.id];
      next.details[replacementId] = detail ? structuredClone(detail) : { turns: [], queued: [], background: [] };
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

  async askKeeper(projectId: string, text: string, _machineKey?: string): Promise<string | undefined> {
    await this.pause(200);
    this.failIfAsked("连不上 Firelink，再点一次");
    const inProject = (s: SessionView) => s.projectId === projectId || s.project === projectId;
    let keeper = this.state.sessions.find((s) => inProject(s) && s.role === "keeper" && !s.ended);
    if (!keeper) {
      // Like the hub: a project without a Keeper gets one, where the project last ran.
      const project = this.state.projects.find((p) => p.id === projectId);
      const last = [...this.state.sessions].filter(inProject).sort((a, b) => b.updatedAt - a.updatedAt)[0];
      const machine = last?.machine ?? project?.machines[0] ?? "my-mac";
      const env = this.state.envs.find((e) => e.machineName === machine) ?? this.state.envs[0];
      keeper = this.createSession({ machineId: env?.machineId ?? "m1", envId: env?.envId ?? "native", launcher: "claude", cwd: last?.cwd }, "keeper", {
        title: "Keeper",
        project: project?.name ?? last?.project ?? projectId,
        projectId: project?.id ?? last?.projectId ?? projectId,
        machine,
      });
    }
    this.startTurn(keeper.id, text);
    return keeper.id;
  }

  async startSession(input: StartSessionInput): Promise<SessionView> {
    await this.ensureHerdr(input.machineId, input.envId, 200, "连不上 Firelink，再点一次");
    const tail = input.cwd.replace(/[\\/]+$/u, "").split(/[\\/]/u).at(-1) || "新会话";
    const project = this.state.projects.find((p) => p.id === input.projectId || p.name === tail);
    const title = input.prompt ? firstSentenceTitle(input.prompt, "新会话") : "新会话";
    const wtDir = input.worktree ? worktreePath(input.cwd, input.worktree.branch) : undefined;
    const created = this.createSession(
      { ...input, cwd: wtDir || input.cwd },
      "solo",
      {
        title,
        project: project?.name ?? tail,
        projectId: project?.id ?? "",
        model: input.model,
        effort: input.effort,
        permissionMode: input.permissionMode,
      },
    );
    if (input.prompt || input.attachments?.length) {
      this.beginStartingTurn(created.id, created.agent, input.prompt ?? "", input.worktree, input.cwd, input.attachments);
    }
    return this.session(created.id) ?? created;
  }

  private readonly finishReceipts = new Map<string, string[]>();

  async startLeader(input: StartLeaderInput): Promise<SessionView> {
    if (!this.state.hub.caps.userLeaders || this.state.hub.role !== "owner") {
      throw new Error("这台 Firelink 还不支持直接开 Leader");
    }
    if (input.taskId && !this.state.hub.caps.taskGroups) {
      throw new Error("这台 Firelink 还不支持任务分组");
    }
    await this.ensureHerdr(input.machineId, input.envId, 120, "连不上 Firelink，再点一次");
    const tail = input.cwd.replace(/[\\/]+$/u, "").split(/[\\/]/u).at(-1) || "新任务";
    const project = this.state.projects.find((p) => p.id === input.projectId || p.name === tail);
    const projectId = project?.id ?? input.projectId ?? "";
    const projectName = project?.name ?? tail;
    const keeper = this.state.sessions.find((s) => s.role === "keeper" && !s.ended && (s.projectId === projectId || s.project === projectName));
    const title = input.title || (input.prompt ? firstSentenceTitle(input.prompt, `${projectName} 任务`) : `${projectName} 任务`);
    const wtDir = input.worktree ? worktreePath(input.cwd, input.worktree.branch) : undefined;
    const existingTask = input.taskId ? this.state.tasks.find((t) => t.id === input.taskId) : undefined;
    const taskId = existingTask?.id ?? (this.state.hub.caps.taskGroups ? `task-${this.state.tasks.length + 1}` : undefined);
    const created = this.createSession(
      { ...input, cwd: wtDir || input.cwd },
      "leader",
      {
        title,
        project: projectName,
        projectId,
        parentId: keeper?.id,
        taskId,
        model: input.model,
        effort: input.effort,
        permissionMode: input.permissionMode,
      },
    );
    this.mutate((next) => {
      const target = next.sessions.find((s) => s.id === created.id);
      if (target) {
        target.userDriven = true;
        if (taskId) target.taskId = taskId;
      }
      if (!taskId) return;
      const task = next.tasks.find((t) => t.id === taskId);
      if (task) {
        const ids = task.leaderSessionIds ? [...task.leaderSessionIds] : task.leaderSessionId ? [task.leaderSessionId] : [];
        if (!ids.includes(created.id)) ids.push(created.id);
        task.leaderSessionIds = ids;
        if (!task.leaderSessionId) task.leaderSessionId = created.id;
        task.updatedAt = next.now;
      } else {
        next.tasks.push({
          id: taskId,
          projectId,
          goal: title,
          state: "working",
          leaderSessionId: created.id,
          leaderSessionIds: [created.id],
          dir: wtDir || input.cwd,
          ...(input.worktree?.branch ? { branch: input.worktree.branch } : {}),
          acceptance: { criteria: [], tools: [], evidence: [] },
          createdAt: next.now,
          updatedAt: next.now,
          rev: 1,
          edits: [],
        });
      }
    });
    if (input.prompt || input.attachments?.length) {
      this.beginStartingTurn(created.id, created.agent, input.prompt ?? "", input.worktree, input.cwd, input.attachments);
    }
    return this.session(created.id) ?? created;
  }

  async startWorker(input: StartWorkerInput): Promise<SessionView> {
    if (!this.state.hub.caps.userWorkers || this.state.hub.role !== "owner") {
      throw new Error("这台 Firelink 还不支持直接开 Worker");
    }
    const parent = this.session(input.parentId);
    if (!parent || parent.ended) throw new Error("上级 Leader 已结束");
    const machineId = parent.machineId ?? parent.id.split("/")[0] ?? "m1";
    const envId = parent.envId ?? parent.id.split("/")[1] ?? "native";
    await this.ensureHerdr(machineId, envId, 120, "连不上 Firelink，再点一次");
    const title = input.title || (input.prompt ? firstSentenceTitle(input.prompt, "新 Worker") : "新 Worker");
    const baseCwd = input.cwd || parent.cwd || "/work";
    const wtDir = input.worktree ? worktreePath(baseCwd, input.worktree.branch) : undefined;
    const launcher = input.launcher || parent.launcher || "claude-default";
    const created = this.createSession(
      { machineId, envId, launcher, cwd: wtDir || baseCwd },
      "worker",
      {
        title,
        project: parent.project,
        projectId: parent.projectId ?? "",
        machine: parent.machine,
        parentId: parent.id,
        taskId: parent.taskId,
        model: input.model,
        effort: input.effort,
        permissionMode: input.permissionMode,
      },
    );
    this.update(created.id, (s) => {
      s.userDriven = true;
      if (parent.taskId) s.taskId = parent.taskId;
    });
    if (input.prompt || input.attachments?.length) {
      this.beginStartingTurn(created.id, created.agent, input.prompt ?? "", input.worktree, baseCwd, input.attachments);
    }
    return this.session(created.id) ?? created;
  }

  async finish(input: FinishInput): Promise<string[]> {
    if (!this.state.hub.caps.taskGroups || this.state.hub.role !== "owner") {
      throw new Error("这台 Firelink 还不支持完成任务");
    }
    this.failIfAsked("连不上 Firelink，再点一次");
    const cached = this.finishReceipts.get(input.requestId);
    if (cached) return [...cached];

    const targets = new Set<string>();
    const addWithChildren = (id: string) => {
      targets.add(id);
      for (const s of this.state.sessions) {
        if (s.parentId === id && s.role === "worker") targets.add(s.id);
      }
    };
    if (input.taskId) {
      const task = this.state.tasks.find((t) => t.id === input.taskId);
      for (const lid of task?.leaderSessionIds ?? (task?.leaderSessionId ? [task.leaderSessionId] : [])) {
        addWithChildren(lid);
      }
      for (const s of this.state.sessions) {
        if (s.taskId === input.taskId) addWithChildren(s.id);
      }
    } else if (input.sessionId) {
      addWithChildren(input.sessionId);
    }

    const isRunning = (s: SessionView) => {
      if (s.ended || s.attention === "archived" || s.finishedAt != null) return false;
      if (s.starting || s.attention === "working" || s.attention === "waiting") return true;
      const turns = this.state.details[s.id]?.turns ?? [];
      return turns.some((t) => t.blocks.some((b) => b.kind === "interaction" && b.interaction.state === "pending"));
    };

    const running = [...targets]
      .map((id) => this.session(id))
      .filter((s): s is SessionView => Boolean(s && isRunning(s)))
      .map((s) => s.id);

    if (!input.confirm && running.length > 0) {
      this.finishReceipts.set(input.requestId, running);
      return running;
    }

    const now = this.state.now;
    this.mutate((next) => {
      for (const s of next.sessions) {
        if (!targets.has(s.id)) continue;
        s.ended = true;
        s.starting = false;
        s.waitingForWorkers = false;
        s.attention = "archived";
        s.finishedAt = now;
        s.escalation = undefined;
        s.updatedAt = now;
        const detail = next.details[s.id];
        if (detail) {
          for (const turn of detail.turns) {
            if (turn.state === "running") turn.state = "interrupted";
          }
          detail.queued = [];
        }
      }
      if (input.taskId) {
        const task = next.tasks.find((t) => t.id === input.taskId);
        if (task) {
          task.state = "done";
          task.updatedAt = now;
        }
      } else if (input.sessionId) {
        for (const task of next.tasks) {
          const leaderIds = task.leaderSessionIds?.length ? task.leaderSessionIds : task.leaderSessionId ? [task.leaderSessionId] : [];
          if (!leaderIds.includes(input.sessionId)) continue;
          const anyActive = leaderIds.some((lid) => {
            const ls = next.sessions.find((x) => x.id === lid);
            return ls && !ls.ended && ls.attention !== "archived" && ls.finishedAt == null;
          });
          if (!anyActive) {
            task.state = "done";
            task.updatedAt = now;
          }
        }
      }
    });
    this.finishReceipts.set(input.requestId, []);
    return [];
  }

  async resolveWorktree(sessionId: string, action: "keep" | "delete", force = false): Promise<WorktreeResultView> {
    if (!this.options.instantLaunchers) await this.pause(150);
    if (!this.state.hub.caps.userLeaders || this.state.hub.role !== "owner") {
      throw new Error("这台 Firelink 还不支持处理 worktree");
    }
    this.failIfAsked("连不上 Firelink，再点一次");
    const session = this.session(sessionId);
    if (!session?.worktree) throw new Error("这个会话没有 worktree");
    if (!session.ended) throw new Error("会话还在运行，结束后才能处理 worktree");
    if (action === "keep") {
      this.update(sessionId, (s) => {
        if (s.worktree) s.worktree = { ...s.worktree, state: "kept" };
      });
      return { done: true, uncommittedFiles: 0, unmergedCommits: 0, branchKept: true };
    }
    const cfg = this.options.worktreeDelete?.[sessionId];
    const uncommittedFiles = cfg?.uncommittedFiles ?? 0;
    const unmergedCommits = cfg?.unmergedCommits ?? 0;
    if (!force && (uncommittedFiles > 0 || unmergedCommits > 0)) {
      return { done: false, uncommittedFiles, unmergedCommits, branchKept: false };
    }
    this.update(sessionId, (s) => {
      if (s.worktree) s.worktree = { ...s.worktree, state: "removed" };
    });
    return { done: true, uncommittedFiles: 0, unmergedCommits: 0, branchKept: Boolean(cfg?.branchKept) };
  }

  private beginStartingTurn(
    sessionId: string,
    agent: SessionView["agent"],
    prompt: string,
    worktree?: StartSessionInput["worktree"],
    repoRoot?: string,
    attachments?: UploadedFile[],
  ) {
    const withWorktree = Boolean(worktree);
    const startText = `正在启动 ${agentName(agent)}…`;
    const worktreeText = "正在建 worktree…";
    const firstStep = withWorktree ? worktreeText : startText;
    const files: AttachmentView[] | undefined = attachments?.length
      ? attachments.map(({ blobId, name, mime, size }) => ({
          id: blobId,
          name,
          mime,
          size,
          url: attachmentKind(mime, name) === "image" ? SAMPLE_PNG_WARM : undefined,
        }))
      : undefined;
    this.update(sessionId, (s, d) => {
      s.attention = "working";
      s.starting = true;
      s.activity = firstStep;
      s.worktree = worktree
        ? {
            branch: worktree.branch,
            ...(worktree.base ? { base: worktree.base } : {}),
            dir: s.cwd ?? worktreePath(repoRoot ?? "", worktree.branch),
            ...(repoRoot ? { repoRoot } : {}),
            state: "active",
          }
        : undefined;
      s.turnStartedAt = this.state.now;
      s.updatedAt = this.state.now;
      d.turns.push({
        id: this.id("turn"),
        cause: "you",
        prompt,
        ...(files ? { attachments: files } : {}),
        startedAt: this.state.now,
        state: "running",
        blocks: [],
      });
    });

    if (withWorktree) {
      this.later(900, () => {
        this.update(sessionId, (s) => {
          if (s.attention !== "working") return;
          s.activity = startText;
        });
      });
      this.later(1900, () => this.streamInto(sessionId, REPLY));
    } else {
      this.later(1000, () => this.streamInto(sessionId, REPLY));
    }
  }

  // --- L3 ledger, projects, Fire Keeper & handoffs ----------------------

  watchLedger(_projectId: string): () => void {
    return () => undefined;
  }

  async refreshLedger(projectId: string): Promise<void> {
    await this.pause(120);
    this.failIfAsked("连不上 Firelink，再点一次");
    this.mutate((next) => {
      const cur = next.ledgers[projectId] ?? { entries: [], moreBefore: false, notes: [], loaded: true };
      next.ledgers[projectId] = { ...cur, loaded: true, loading: false, error: undefined, cachedAt: next.now };
    });
  }

  async loadMoreLedger(projectId: string): Promise<void> {
    await this.pause(150);
    this.failIfAsked("连不上 Firelink，再点一次");
    this.mutate((next) => {
      const cur = next.ledgers[projectId];
      if (!cur || !cur.moreBefore) return;
      const existing = new Set(cur.entries.map((e) => e.id));
      const older = OLDER_LEDGER_ENTRIES.filter((e) => e.projectId === projectId && !existing.has(e.id));
      next.ledgers[projectId] = {
        ...cur,
        entries: [...cur.entries, ...older],
        moreBefore: false,
      };
    });
  }

  async addLedgerEntry(projectId: string, text: string): Promise<LedgerEntry> {
    await this.pause(150);
    this.failIfAsked("连不上 Firelink，再点一次");
    const entry: LedgerEntry = {
      id: this.id("le"),
      projectId,
      at: this.state.now,
      source: "user",
      text,
    };
    this.mutate((next) => {
      const cur: ProjectLedgerState = next.ledgers[projectId] ?? { entries: [], moreBefore: false, notes: [], loaded: true };
      next.ledgers[projectId] = {
        ...cur,
        entries: [entry, ...cur.entries],
        loaded: true,
        cachedAt: next.now,
      };
    });
    return entry;
  }

  async saveLedgerNote(projectId: string, note: SaveLedgerNoteInput): Promise<LedgerNote> {
    await this.pause(150);
    this.failIfAsked("连不上 Firelink，再点一次");
    const cur = this.state.ledgers[projectId];
    const existing = note.id ? cur?.notes.find((n) => n.id === note.id) : undefined;
    if (note.id && this.conflictOnce.has(note.id)) {
      this.conflictOnce.delete(note.id);
      // Simulate another device having updated the note to rev + 1.
      this.mutate((next) => {
        const list = next.ledgers[projectId]?.notes;
        const target = list?.find((n) => n.id === note.id);
        if (target) {
          target.rev += 1;
          target.body = `${target.body}\n（别处补充：同时记入 Prometheus 指标）`;
          target.updatedAt = next.now;
        }
      });
      throw new ConflictError("这条沉淀已被修改");
    }
    if (note.id && existing && note.rev !== undefined && existing.rev !== note.rev) {
      throw new ConflictError("版本冲突");
    }
    const saved: LedgerNote = {
      id: note.id || this.id("ln"),
      projectId,
      kind: note.kind ?? existing?.kind ?? "decision",
      title: note.title ?? existing?.title ?? "",
      body: note.body ?? existing?.body ?? "",
      updatedAt: this.state.now,
      reviewed: note.reviewed ?? true,
      rev: existing ? existing.rev + 1 : 1,
      deleted: note.deleted,
    };
    this.mutate((next) => {
      const ledger: ProjectLedgerState = next.ledgers[projectId] ?? { entries: [], moreBefore: false, notes: [], loaded: true };
      const rest = ledger.notes.filter((n) => n.id !== saved.id);
      next.ledgers[projectId] = {
        ...ledger,
        notes: saved.deleted ? rest : [saved, ...rest],
        loaded: true,
        cachedAt: next.now,
      };
    });
    return saved;
  }

  async fetchLedgerNotes(projectId: string): Promise<LedgerNote[]> {
    await this.pause(100);
    this.failIfAsked("连不上 Firelink，再点一次");
    return structuredClone(this.state.ledgers[projectId]?.notes ?? []);
  }

  async renameProject(projectId: string, name: string): Promise<ProjectView> {
    await this.pause(150);
    this.failIfAsked("连不上 Firelink，再点一次");
    let updated: ProjectView | undefined;
    this.mutate((next) => {
      const project = next.projects.find((p) => p.id === projectId);
      if (!project) return;
      project.name = name;
      project.rev += 1;
      updated = structuredClone(project);
      for (const s of next.sessions) {
        if (s.projectId === projectId) s.project = name;
      }
    });
    if (!updated) throw new Error("项目不在了");
    return updated;
  }

  async browseFolders(input: BrowseFoldersInput): Promise<FolderListView> {
    if (!this.options.instantFolders) await this.pause(80);
    if (!this.state.hub.connected) throw new Error(mapBrowseFoldersHubError("disconnected"));
    if (this.state.hub.role !== "owner") throw new Error(mapBrowseFoldersHubError("forbidden"));
    if (!this.state.hub.caps.addProject) throw new Error(mapBrowseFoldersHubError("unsupported"));
    const env = this.state.envs.find((e) => e.machineId === input.machineId && e.envId === input.envId);
    if (!env?.online) throw new Error(mapBrowseFoldersHubError("env_offline"));
    if (!env.caps.includes("folders")) throw new Error(mapBrowseFoldersHubError("unsupported"));

    const data = fakeEnvFolders(input.machineId, input.envId);
    const limit = Math.min(Math.max(input.limit ?? 50, 1), 200);
    const fillProjectId = (entry: FolderEntryView): FolderEntryView => {
      const targetKey = normalizePathKey(entry.path);
      const owner = this.state.projects.find((p) =>
        p.locations.some((l) => l.machineId === input.machineId && l.envId === input.envId && normalizePathKey(l.dir) === targetKey),
      );
      return owner ? { ...entry, projectId: owner.id } : { ...entry, projectId: undefined };
    };

    const rawPath = (input.path ?? "").trim();
    if (!rawPath) {
      const q = (input.query ?? "").trim().toLowerCase();
      const matched = data.suggestions
        .filter((e) => !q || e.path.toLowerCase().includes(q) || e.name.toLowerCase().includes(q))
        .map(fillProjectId);
      return {
        folders: matched.slice(0, limit),
        dir: "",
        home: data.home,
        more: matched.length > limit,
      };
    }

    const expanded = rawPath === "~"
      ? data.home
      : rawPath.startsWith("~/") || rawPath.startsWith("~\\")
        ? `${data.home}${rawPath.slice(1).replace(/\\/gu, "/")}`
        : rawPath.replace(/\\/gu, "/");
    if (expanded.includes("missing") || expanded.includes("not-found")) {
      throw new Error(mapBrowseFoldersHubError("not_found"));
    }
    if (expanded.includes("forbidden") || expanded.includes("restricted")) {
      throw new Error(mapBrowseFoldersHubError("forbidden"));
    }

    const endsWithSep = rawPath.endsWith("/") || rawPath.endsWith("\\");
    const cleanExpanded = expanded.length > 1 ? expanded.replace(/\/+$/u, "") : expanded;
    let dir: string;
    let prefix = "";
    if (endsWithSep || rawPath === "~") {
      dir = cleanExpanded;
    } else {
      const idx = cleanExpanded.lastIndexOf("/");
      dir = idx <= 0 ? "/" : cleanExpanded.slice(0, idx);
      prefix = cleanExpanded.slice(idx + 1);
    }

    const rawChildren = data.children[normalizePathKey(dir)];
    if (!rawChildren) {
      // Fall back to empty if user stepped cleanly into an unknown subfolder only when known root exists; else not_found.
      const knownFolder = Object.values(data.children).flat().some((e) => normalizePathKey(e.path) === normalizePathKey(dir));
      if (!knownFolder && dir !== data.home && dir !== "/") {
        throw new Error(mapBrowseFoldersHubError("not_found"));
      }
      return { folders: [], dir, home: data.home, more: false };
    }

    const showHidden = prefix.startsWith(".");
    const lowPrefix = prefix.toLowerCase();
    const filtered = rawChildren
      .filter((e) => (showHidden || !e.name.startsWith(".")) && (!lowPrefix || e.name.toLowerCase().startsWith(lowPrefix)))
      .map(fillProjectId);
    return {
      folders: filtered.slice(0, limit),
      dir,
      home: data.home,
      more: filtered.length > limit,
    };
  }

  async addProject(input: AddProjectInput): Promise<ProjectView> {
    if (!this.options.instantFolders) await this.pause(120);
    if (this.options.addProjectError === "timeout") {
      throw new MaybeDoneError(ADD_PROJECT_MAYBE);
    }
    if (this.options.addProjectError) {
      throw new Error(mapAddProjectHubError(this.options.addProjectError));
    }
    if (!this.state.hub.connected) throw new Error(mapAddProjectHubError("disconnected"));
    if (!canAddProject(this.state.hub, this.state.envs)) {
      const env = this.state.envs.find((e) => e.machineId === input.machineId && e.envId === input.envId);
      if (this.state.hub.role !== "owner") throw new Error(mapAddProjectHubError("forbidden"));
      if (env && !env.online) throw new Error(mapAddProjectHubError("env_offline"));
      throw new Error(mapAddProjectHubError("unsupported"));
    }
    const env = this.state.envs.find((e) => e.machineId === input.machineId && e.envId === input.envId);
    if (!env?.online) throw new Error(mapAddProjectHubError("env_offline"));
    if (!canAddProjectEnv(env)) throw new Error(mapAddProjectHubError("unsupported"));

    const data = fakeEnvFolders(input.machineId, input.envId);
    const trimmed = input.dir.trim();
    const cleaned = (
      trimmed === "~"
        ? data.home
        : trimmed.startsWith("~/") || trimmed.startsWith("~\\")
          ? `${data.home}${trimmed.slice(1)}`
          : trimmed
    ).replace(/[\\/]+$/u, "") || "/";
    if (cleaned.includes("missing") || cleaned.includes("not-found")) {
      throw new Error(mapAddProjectHubError("not_found"));
    }
    if (cleaned.includes("forbidden") || cleaned.includes("restricted")) {
      throw new Error(mapAddProjectHubError("forbidden"));
    }

    const dirKey = normalizePathKey(cleaned);
    const existing = this.state.projects.find((p) =>
      p.locations.some((l) => l.machineId === input.machineId && l.envId === input.envId && normalizePathKey(l.dir) === dirKey),
    );
    if (existing) return structuredClone(existing);

    const archivedEntry = [...this.archivedProjects.entries()].find(([, entry]) =>
      entry.project.locations.some(
        (l) => l.machineId === input.machineId && l.envId === input.envId && normalizePathKey(l.dir) === dirKey,
      ),
    );
    if (archivedEntry) {
      const [archivedId, archived] = archivedEntry;
      this.archivedProjects.delete(archivedId);
      const restored: ProjectView = {
        ...structuredClone(archived.project),
        rev: archived.project.rev + 1,
      };
      this.mutate((next) => {
        next.projects.push(structuredClone(restored));
        reattributeSessions(next.sessions, next.projects, {
          restoredId: restored.id,
          restoredSessionIds: archived.sessionIds,
        });
      });
      return restored;
    }

    const known = [
      ...data.suggestions,
      ...Object.values(data.children).flat(),
    ].find((e) => normalizePathKey(e.path) === dirKey);
    const name = pathTailName(cleaned);
    const id = `dir:${input.machineId}:${input.envId}:${cleaned}`;
    const remote = known?.remote;
    const created: ProjectView = {
      id,
      name,
      keys: [id],
      ...(remote ? { remote } : {}),
      locations: [{ machineId: input.machineId, machineName: env.machineName, envId: input.envId, dir: cleaned }],
      machines: [env.machineName],
      dirs: [cleaned],
      createdAt: this.state.now,
      rev: 1,
    };

    this.mutate((next) => {
      next.projects.push(structuredClone(created));
      // Mirror Hub re-attaching matching live/ended sessions (deepest remaining project root wins).
      reattributeSessions(next.sessions, next.projects, { onlyMatchingProjectId: id });
    });
    return created;
  }

  async removeProject(projectId: string): Promise<void> {
    if (!this.options.instantFolders) await this.pause(120);
    if (this.options.removeProjectError === "timeout") {
      throw new MaybeDoneError(REMOVE_PROJECT_MAYBE);
    }
    if (this.options.removeProjectError) {
      throw new Error(mapRemoveProjectHubError(this.options.removeProjectError));
    }
    if (!this.state.hub.connected) throw new Error(mapRemoveProjectHubError("disconnected"));
    if (this.state.hub.role !== "owner") throw new Error(mapRemoveProjectHubError("forbidden"));
    if (!canRemoveProject(this.state.hub)) throw new Error(mapRemoveProjectHubError("unsupported"));

    const target = this.state.projects.find((p) => p.id === projectId);
    if (!target) throw new Error(mapRemoveProjectHubError("not_found"));

    const sessionIds = new Set<string>();
    for (const s of this.state.sessions) {
      if (s.projectId === projectId || (!s.projectId && s.project === target.name)) {
        sessionIds.add(s.id);
      }
    }
    this.archivedProjects.set(projectId, { project: structuredClone(target), sessionIds });

    this.mutate((next) => {
      next.projects = next.projects.filter((p) => p.id !== projectId);
      // Mirror Hub protocol §5.9: tasks and ledger remain untouched under archived project id;
      // live and ended sessions re-attribute to deepest remaining project root or become ungrouped (独行).
      reattributeSessions(next.sessions, next.projects, { removedProjectId: projectId, removedProjectName: target.name });
    });
  }

  async mergeProjects(sourceId: string, targetId: string): Promise<ProjectView> {
    await this.pause(200);
    this.failIfAsked("连不上 Firelink，再点一次");
    let updated: ProjectView | undefined;
    this.mutate((next) => {
      const source = next.projects.find((p) => p.id === sourceId);
      const target = next.projects.find((p) => p.id === targetId);
      if (!source || !target) return;
      target.keys = [...new Set([...target.keys, ...source.keys])];
      target.locations = [...target.locations, ...source.locations];
      target.machines = [...new Set([...target.machines, ...source.machines])];
      target.dirs = [...new Set([...target.dirs, ...source.dirs])];
      target.pinned = Boolean(target.pinned || source.pinned);
      target.rev += 1;
      updated = structuredClone(target);
      next.projects = next.projects.filter((p) => p.id !== sourceId);
      for (const s of next.sessions) {
        if (s.projectId === sourceId) {
          s.projectId = targetId;
          s.project = target.name;
        }
      }
      for (const t of next.tasks) {
        if (t.projectId === sourceId) t.projectId = targetId;
      }
      const srcLedger = next.ledgers[sourceId];
      const dstLedger: ProjectLedgerState = next.ledgers[targetId] ?? { entries: [], moreBefore: false, notes: [], loaded: true };
      if (srcLedger) {
        dstLedger.entries = [...dstLedger.entries, ...srcLedger.entries.map((e) => ({ ...e, projectId: targetId }))].sort((a, b) => b.at - a.at);
        dstLedger.notes = [...dstLedger.notes, ...srcLedger.notes.map((n) => ({ ...n, projectId: targetId }))];
        next.ledgers[targetId] = dstLedger;
        next.ledgers[sourceId] = { ...srcLedger, mergedInto: targetId };
      }
    });
    if (!updated) throw new Error("项目不在了");
    return updated;
  }

  setProjectPinned(projectId: string, pinned: boolean): void {
    this.mutate((next) => {
      const project = next.projects.find((p) => p.id === projectId);
      if (project) project.pinned = pinned;
    });
  }

  async listLaunchersInfo(_machineId: string, _envId: string): Promise<LauncherListResult> {
    if (!this.state.hub.caps.fireKeeperSwap && !this.options.instantLaunchers && !this.options.startHostProblem) await this.pause(100);
    if (this.options.failActions) throw new Error("连不上 Firelink，再点一次");
    return {
      launchers: structuredClone(this.options.launchers ?? DEFAULT_LAUNCHERS),
      takesFiles: this.options.takesFiles ?? true,
    };
  }

  async listLaunchers(machineId: string, envId: string): Promise<LauncherOption[]> {
    const info = await this.listLaunchersInfo(machineId, envId);
    return info.launchers;
  }

  async swapFireKeeper(input: import("@/model/types").FireKeeperSwapRequest): Promise<void> {
    const previous = this.state.sessions.find((s) => s.id === input.previous && s.role === "super" && !s.ended);
    if (!previous) throw new ConflictError("Fire Keeper 已经换了");
    this.mutate((next) => { next.fireKeeperSwap = { phase: input.handoff === "skip" ? "ending" : "handoff" }; });
    void this.finishFireKeeperSwap(input, previous);
  }

  private async finishFireKeeperSwap(input: import("@/model/types").FireKeeperSwapRequest, previous: SessionView) {
    await this.pause(350);
    this.mutate((next) => {
      const old = next.sessions.find((s) => s.id === previous.id);
      if (old) old.ended = true;
      next.fireKeeperSwap = { phase: "starting" };
    });
    try {
      const replacement = await this.startFireKeeper(input);
      this.mutate((next) => {
        const nextKeeper = next.sessions.find((s) => s.id === replacement.id);
        if (nextKeeper) {
          nextKeeper.fireKeeperReplaces = previous.id;
          nextKeeper.fireKeeperReplacedAgent = previous.agent;
        }
        next.fireKeeperSwap = { phase: "succeeded", agent: replacement.agent };
      });
    } catch {
      this.mutate((next) => { next.fireKeeperSwap = { phase: "failed", problem: "start_failed" }; });
    }
  }

  async startFireKeeper(input: { machineId: string; envId: string; launcher: string; cwd?: string }): Promise<SessionView> {
    await this.pause(200);
    this.failIfAsked("连不上 Firelink，再点一次");
    const existing = this.state.sessions.find((s) => s.role === "super" && !s.ended && s.attention !== "archived");
    if (existing) throw new ConflictError("Fire Keeper 已经在运行");
    return this.createSession(input, "super", { title: "Fire Keeper", project: "", projectId: "" }, ["这周还有什么没做完？", "帮我整理今天的待办"]);
  }

  /** A new session in the fleet, as the hub's StartSession reply and FleetUpdate would bring it. */
  private createSession(
    input: { machineId: string; envId: string; launcher: string; cwd?: string },
    role: SessionView["role"],
    named: {
      title: string;
      project: string;
      projectId: string;
      machine?: string;
      parentId?: string;
      taskId?: string;
      model?: string;
      effort?: string;
      permissionMode?: string;
    },
    suggestions: string[] = [],
  ): SessionView {
    const env = this.state.envs.find((e) => e.machineId === input.machineId && e.envId === input.envId);
    const machine = named.machine ?? env?.machineName ?? this.state.machines.find((m) => m.id === input.machineId)?.name ?? "my-mac";
    const lowerLauncher = input.launcher.toLowerCase();
    const agent = lowerLauncher.startsWith("codex")
      ? "codex"
      : lowerLauncher.startsWith("pi")
        ? "pi"
        : lowerLauncher.startsWith("agy")
          ? "agy"
          : lowerLauncher.startsWith("grok")
            ? "grok"
            : "claude";
    const id = `${input.machineId}/${input.envId}/${agent}:${role}-${this.state.sessions.length}`;
    const created: SessionView = {
      id,
      title: named.title,
      project: named.project,
      projectId: named.projectId,
      ...(named.parentId ? { parentId: named.parentId } : {}),
      ...(named.taskId ? { taskId: named.taskId } : {}),
      machine,
      machineId: input.machineId,
      envId: input.envId,
      cwd: input.cwd,
      agent,
      launcher: input.launcher,
      role,
      attention: "quiet",
      model: named.model || MODELS[agent].models[0] || "",
      ...(named.effort ? { effort: named.effort } : MODELS[agent].efforts[0] ? { effort: MODELS[agent].efforts[0] } : {}),
      ...(named.permissionMode ? { permissionMode: named.permissionMode } : CAPS[agent].permissionModes[0] ? { permissionMode: CAPS[agent].permissionModes[0] } : {}),
      models: MODELS[agent].models,
      efforts: MODELS[agent].efforts,
      startedAt: this.state.now,
      updatedAt: this.state.now,
      busyDefault: BUSY_DEFAULT,
      caps: CAPS[agent],
      handoffs: [],
    };
    this.mutate((next) => {
      next.sessions.push(structuredClone(created));
      next.details[id] = { turns: [], suggestions, queued: [], background: [] };
    });
    return created;
  }

  async confirmHandoff(handoffId: string): Promise<HandoffView> {
    if (this.options.handoffMaybeDone) {
      await this.pause(150);
      throw new MaybeDoneError("可能已经发出去了，先看看对话里有没有");
    }
    const targetSession = this.state.sessions.find((s) => s.handoffs?.some((h) => h.id === handoffId));
    const current = targetSession?.handoffs?.find((h) => h.id === handoffId);
    if (!targetSession || !current) throw new Error("没找到这条转交记录");
    if (current.state !== "draft") return structuredClone(current);

    // Move to SENDING immediately, then finish as SENT or FAILED.
    this.mutate((next) => {
      const h = next.sessions.find((s) => s.id === targetSession.id)?.handoffs?.find((x) => x.id === handoffId);
      if (h) h.state = "sending";
    });
    await this.pause(250);
    let result: HandoffView = { ...current, state: "sent" };
    this.mutate((next) => {
      const h = next.sessions.find((s) => s.id === targetSession.id)?.handoffs?.find((x) => x.id === handoffId);
      if (!h) return;
      if (this.options.failActions) {
        h.state = "failed";
        h.error = "连不上 Firelink";
      } else {
        const keeper = next.sessions.find((s) => s.role === "keeper" && !s.ended && (s.projectId === h.projectId || s.project === h.projectId));
        h.state = "sent";
        h.error = undefined;
        if (keeper) h.smithId = keeper.id;
      }
      result = structuredClone(h);
    });
    return result;
  }

  async updateMachine(machineId: string): Promise<{ build: number; message: string }> {
    const machine = this.state.machines.find((item) => item.id === machineId);
    if (!machine?.updatesItself || !machine.online || this.state.hub.role !== "owner" || !this.state.hub.connected) throw new Error("这台电脑不能更新");
    this.failIfAsked("Firelink 没有回应");
    if (machine.latestBuild <= machine.build) return { build: 0, message: `up to date (build ${machine.build})` };
    this.later(600, () => this.mutate((next) => {
      const item = next.machines.find((m) => m.id === machineId);
      if (item) Object.assign(item, { build: item.latestBuild, behind: false, canUpdate: false });
    }));
    return { build: machine.latestBuild, message: "正在更新" };
  }

  async moveCard(sessionId: string, columnId: string): Promise<void> {
    const session = this.session(sessionId);
    const board = session && boardForSession(this.state, session);
    if (this.state.hub.role === "readonly" || !this.state.hub.connected || !session || session.boardColumn === columnId ||
      !board?.columns.some((column) => column.id === columnId && column.droppable)) throw new Error("不能移到这一列");
    this.failIfAsked("Firelink 没有回应");
    this.later(350, () => this.update(sessionId, (s) => {
      s.boardColumn = columnId;
      s.updatedAt = Date.now();
    }));
  }

  async saveDraft(sessionId: string, text: string, at: number): Promise<void> {
    if (!this.getSnapshot().hub.connected || this.state.hub.role === "readonly") throw new Error("草稿暂时无法同步");
    if (new TextEncoder().encode(text).length > MAX_DRAFT_BYTES) throw new Error("草稿太长");
    this.failIfAsked("Firelink 没有回应");
    const previous = this.session(sessionId)?.draft;
    if ((previous?.at ?? 0) >= at || (!previous && !text)) return;
    this.update(sessionId, (session) => { session.draft = { text, at, deviceName: "此设备" }; });
  }

  canForwardPorts(session: SessionView): boolean {
    return canForwardPorts(session, this.getSnapshot());
  }

  async setPersona(family: string, blob: Blob): Promise<void> {
    if (!isValidPersonaFamily(family) || blob.size === 0 || blob.size > MAX_AVATAR_BYTES) throw new Error("人设图无效");
    await this.pause(150);
    if (this.state.hub.role !== "owner") throw new Error("只有 owner 设备可以换头像");
    this.failIfAsked("连不上 Firelink，再试一次");
    const url = await blobToDataUrl(blob);
    this.mutate((next) => {
      const persona = {
        family,
        imageId: this.id("persona"),
        url,
        size: blob.size,
        updatedAt: next.now,
      };
      (next.personas ??= {})[family] = persona;
      if (family === FIRE_KEEPER_FAMILY) next.fireKeeperAvatar = persona;
    });
  }

  async deletePersona(family: string): Promise<void> {
    if (!isValidPersonaFamily(family)) throw new Error("人设家族无效");
    await this.pause(150);
    if (this.state.hub.role !== "owner") throw new Error("只有 owner 设备可以换头像");
    this.failIfAsked("连不上 Firelink，再试一次");
    this.mutate((next) => {
      if (next.personas) delete next.personas[family];
      if (family === FIRE_KEEPER_FAMILY) delete next.fireKeeperAvatar;
    });
  }

  uploadFireKeeperAvatar(blob: Blob): Promise<void> {
    return this.setPersona(FIRE_KEEPER_FAMILY, blob);
  }

  deleteFireKeeperAvatar(): Promise<void> {
    return this.deletePersona(FIRE_KEEPER_FAMILY);
  }

  // --- plugins ---------------------------------------------------------

  watchPlugins(): () => void {
    return () => undefined;
  }

  private assertPluginAccess(machineId?: string): PluginMachineStateView | undefined {
    if (this.state.hub.role !== "owner") throw new Error(formatPluginError("forbidden", ""));
    if (!this.state.hub.caps.plugins) throw new Error(formatPluginError("unsupported", ""));
    if (!this.state.hub.connected) throw new Error(formatPluginError("disconnected", ""));
    if (!machineId) return undefined;
    if (isHubPluginTarget(machineId)) {
      if (!this.state.hub.caps.hubPlugins) throw new Error(formatPluginError("unsupported", ""));
      const hubState = this.state.plugins[HUB_PLUGIN_KEY];
      if (!hubState) throw new Error(formatPluginError("not_found", ""));
      return hubState;
    }
    const st = this.state.plugins[machineId];
    if (!st) throw new Error(formatPluginError("not_found", ""));
    if (!st.online) throw new Error(formatPluginError("env_offline", ""));
    if (!st.supported) throw new Error(formatPluginError("unsupported", ""));
    return st;
  }

  private pushAudit(machineId: string, pluginId: string, action: string, result: string) {
    const nextId = (this.pluginAudit[0]?.id ?? 100) + 1;
    this.pluginAudit = [
      {
        id: nextId,
        tsMs: this.state.now,
        deviceId: "owner-web",
        machineId: isHubPluginTarget(machineId) ? "" : machineId,
        pluginId,
        action,
        result,
        ...(isHubPluginTarget(machineId) ? { hub: true } : {}),
      },
      ...this.pluginAudit,
    ];
  }

  async refreshPluginState(machineId: string): Promise<PluginMachineStateView> {
    await this.pause(120);
    this.failIfAsked("连不上 Firelink，再试一次");
    const st = this.assertPluginAccess(machineId)!;
    this.pushAudit(machineId, "", "state", "ok");
    return structuredClone(st);
  }

  async listAvailablePlugins(machineId: string, source: string): Promise<PluginManifestView[]> {
    await this.pause(120);
    this.failIfAsked("连不上 Firelink，再试一次");
    const st = this.assertPluginAccess(machineId)!;
    if (!st.sources.some((s) => s.name === source)) {
      this.pushAudit(machineId, "", "available", "not_found");
      throw new Error(formatPluginError("not_found", ""));
    }
    this.pushAudit(machineId, "", "available", "ok");
    const list = FAKE_AVAILABLE_BY_SOURCE[source] ?? [
      {
        ...SAMPLE_INSTALL_APPROVAL.after,
        source,
      },
    ];
    return structuredClone(list);
  }

  async installPlugin(
    machineId: string,
    pluginId: string,
    source: string,
    confirmationToken = "",
  ): Promise<PluginChangeResult> {
    await this.pause(150);
    this.failIfAsked("连不上 Firelink，再试一次");
    const st = this.assertPluginAccess(machineId)!;

    if (!confirmationToken) {
      const candidates = FAKE_AVAILABLE_BY_SOURCE[source] ?? [SAMPLE_INSTALL_APPROVAL.after];
      const found = candidates.find((c) => c.pluginId === pluginId) ?? { ...SAMPLE_INSTALL_APPROVAL.after, pluginId, source };
      const token = `FAKEPLUGINTOKEN${String(++this.seq).padStart(11, "A")}`;
      const approval: PluginApprovalView = {
        token,
        expiresAtMs: this.state.now + 120_000,
        after: structuredClone({ ...found, source }),
        manifestSha256: SAMPLE_INSTALL_APPROVAL.manifestSha256,
        packageSha256: SAMPLE_INSTALL_APPROVAL.packageSha256,
      };
      this.pluginPending.set(token, { machineId, pluginId, source, mode: "install", approval });
      this.pushAudit(machineId, pluginId, "install", "confirmation_required");
      return { kind: "approval", approval: structuredClone(approval) };
    }

    if (this.pluginExpireOnce) {
      this.pluginExpireOnce = false;
      this.pluginPending.delete(confirmationToken);
      this.pushAudit(machineId, pluginId, "install", "expired");
      throw new PluginApprovalExpiredError("expired", formatPluginError("expired", ""));
    }

    const pending = this.pluginPending.get(confirmationToken);
    if (!pending || pending.mode !== "install" || pending.machineId !== machineId || pending.pluginId !== pluginId) {
      this.pushAudit(machineId, pluginId, "install", "expired");
      throw new PluginApprovalExpiredError("expired", formatPluginError("expired", ""));
    }
    this.pluginPending.delete(confirmationToken);

    this.mutate((next) => {
      const target = next.plugins[machineId];
      if (!target) return;
      target.revision += 1;
      if (!target.installed.some((p) => p.manifest.pluginId === pluginId)) {
        target.installed.push({
          manifest: structuredClone(pending.approval.after),
          config: [{ name: "endpoint", type: "string", description: "服务端点地址", defaultValue: "https://alerts.example.com" }],
          secrets: [{ name: "API_KEY", description: "服务调用密钥", set: false }],
          problems: [],
        });
      }
    });
    if (st) this.pushAudit(machineId, pluginId, "install", "ok");
    return { kind: "done" };
  }

  async upgradePlugin(machineId: string, pluginId: string, confirmationToken = ""): Promise<PluginChangeResult> {
    await this.pause(150);
    this.failIfAsked("连不上 Firelink，再试一次");
    const st = this.assertPluginAccess(machineId)!;
    const current = st.installed.find((p) => p.manifest.pluginId === pluginId);
    if (!current) throw new Error(formatPluginError("not_found", ""));

    // Permission-growing upgrade for work-im requires confirmation; others finish directly.
    if (pluginId === "work-im" && !confirmationToken) {
      const token = `FAKEUPGRADETOKN${String(++this.seq).padStart(11, "A")}`;
      const approval: PluginApprovalView = {
        ...structuredClone(SAMPLE_UPGRADE_APPROVAL),
        token,
        expiresAtMs: this.state.now + 120_000,
        before: structuredClone(current.manifest),
      };
      this.pluginPending.set(token, { machineId, pluginId, source: current.manifest.source, mode: "upgrade", approval });
      this.pushAudit(machineId, pluginId, "upgrade", "confirmation_required");
      return { kind: "approval", approval: structuredClone(approval) };
    }

    if (confirmationToken) {
      if (this.pluginExpireOnce) {
        this.pluginExpireOnce = false;
        this.pluginPending.delete(confirmationToken);
        this.pushAudit(machineId, pluginId, "upgrade", "expired");
        throw new PluginApprovalExpiredError("expired", formatPluginError("expired", ""));
      }
      const pending = this.pluginPending.get(confirmationToken);
      if (!pending || pending.mode !== "upgrade" || pending.machineId !== machineId || pending.pluginId !== pluginId) {
        this.pushAudit(machineId, pluginId, "upgrade", "expired");
        throw new PluginApprovalExpiredError("expired", formatPluginError("expired", ""));
      }
      this.pluginPending.delete(confirmationToken);
      this.mutate((next) => {
        const target = next.plugins[machineId];
        const p = target?.installed.find((x) => x.manifest.pluginId === pluginId);
        if (target && p) {
          target.revision += 1;
          p.manifest = structuredClone(pending.approval.after);
        }
      });
      this.pushAudit(machineId, pluginId, "upgrade", "ok");
      return { kind: "done" };
    }

    // Direct non-permission-growing upgrade
    this.mutate((next) => {
      const target = next.plugins[machineId];
      const p = target?.installed.find((x) => x.manifest.pluginId === pluginId);
      if (target && p) {
        target.revision += 1;
        p.manifest.version = "0.3.2";
      }
    });
    this.pushAudit(machineId, pluginId, "upgrade", "ok");
    return { kind: "done" };
  }

  async removePlugin(machineId: string, pluginId: string, _purge: boolean): Promise<void> {
    await this.pause(150);
    this.failIfAsked("连不上 Firelink，再试一次");
    this.assertPluginAccess(machineId);
    this.mutate((next) => {
      const target = next.plugins[machineId];
      if (!target) return;
      target.revision += 1;
      target.installed = target.installed.filter((p) => p.manifest.pluginId !== pluginId);
    });
    this.pushAudit(machineId, pluginId, "remove", "ok");
  }

  async setPluginConfig(machineId: string, pluginId: string, name: string, value: string): Promise<void> {
    await this.pause(120);
    this.failIfAsked("连不上 Firelink，再试一次");
    this.assertPluginAccess(machineId);
    this.mutate((next) => {
      const target = next.plugins[machineId];
      const p = target?.installed.find((x) => x.manifest.pluginId === pluginId);
      const setting = p?.config.find((c) => c.name === name);
      if (target && setting) {
        target.revision += 1;
        setting.value = value;
      }
    });
    this.pushAudit(machineId, pluginId, "set_config", "ok");
  }

  async setPluginSecret(machineId: string, pluginId: string, name: string, secretBytes: Uint8Array): Promise<boolean> {
    try {
      await this.pause(120);
      this.failIfAsked("连不上 Firelink，再试一次");
      this.assertPluginAccess(machineId);
      if (this.options.pluginSecretTlsError) {
        this.pushAudit(machineId, pluginId, "set_secret", "forbidden");
        throw new Error(formatPluginError("forbidden", "both plugin secret connections must use TLS"));
      }
      if (secretBytes.byteLength === 0) throw new Error("密钥不能为空");
      this.mutate((next) => {
        const target = next.plugins[machineId];
        const p = target?.installed.find((x) => x.manifest.pluginId === pluginId);
        const sec = p?.secrets.find((s) => s.name === name);
        if (target && p && sec) {
          target.revision += 1;
          sec.set = true;
          p.problems = p.problems.filter((msg) => !msg.includes(name));
        }
      });
      this.pushAudit(machineId, pluginId, "set_secret", "ok");
      return true;
    } finally {
      // Never retain or echo secret bytes (ui-guidelines 6.5).
      wipeBytes(secretBytes);
    }
  }

  async addPluginSource(machineId: string, source: PluginSourceView): Promise<void> {
    await this.pause(120);
    this.failIfAsked("连不上 Firelink，再试一次");
    this.assertPluginAccess(machineId);
    this.mutate((next) => {
      const target = next.plugins[machineId];
      if (!target) return;
      target.revision += 1;
      target.sources = [...target.sources.filter((s) => s.name !== source.name), structuredClone(source)];
    });
    this.pushAudit(machineId, "", "add_source", "ok");
  }

  async removePluginSource(machineId: string, source: string): Promise<void> {
    await this.pause(120);
    this.failIfAsked("连不上 Firelink，再试一次");
    this.assertPluginAccess(machineId);
    this.mutate((next) => {
      const target = next.plugins[machineId];
      if (!target) return;
      target.revision += 1;
      target.sources = target.sources.filter((s) => s.name !== source);
    });
    this.pushAudit(machineId, "", "remove_source", "ok");
  }

  async decideHubPlugin(id: string, approve: boolean): Promise<void> {
    await this.pause(80);
    this.failIfAsked("连不上 Firelink，再试一次");
    if (this.state.hub.role !== "owner") throw new Error(formatPluginError("forbidden", ""));
    if (!this.state.hub.caps.hubPlugins) throw new Error(formatPluginError("unsupported", ""));
    const mode = this.options.pluginApprovalDecide ?? "ok";
    if (mode === "in_flight") {
      throw new MaybeDoneError("可能已经处理了，先看这条调用还在不在");
    }
    this.mutate((next) => {
      next.pluginApprovals = (next.pluginApprovals ?? []).filter((item) => item.id !== id);
    });
    if (mode === "lost") {
      throw new HubPluginDecideLostError("已在别的设备上处理");
    }
    if (mode === "timeout") {
      throw new MaybeDoneError("可能已经处理了，先看这条调用还在不在");
    }
    void approve;
  }

  async listPluginAudit(beforeId = 0, limit = 50): Promise<PluginAuditPageView> {
    await this.pause(80);
    this.assertPluginAccess();
    const filtered = beforeId > 0 ? this.pluginAudit.filter((e) => e.id < beforeId) : this.pluginAudit;
    // Cap fixture page size to 5 so gallery & E2E exercise pagination without a giant DOM.
    const pageLimit = Math.min(Math.max(1, limit), 5);
    const entries = filtered.slice(0, pageLimit).map((e) => ({ ...e }));
    const nextBeforeId = filtered.length > pageLimit ? (entries.at(-1)?.id ?? 0) : 0;
    return { entries, nextBeforeId };
  }

  // --- simulation ------------------------------------------------------

  private startTurn(sessionId: string, prompt: string, attachments?: AttachmentView[], clientMsgId?: string) {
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
        ...(clientMsgId ? { clientMsgId } : {}),
        prompt,
        attachments,
        startedAt: this.state.now,
        state: "running",
        blocks: [{ kind: "thinking", id: this.id("th"), text: "想一想怎么回答。", seconds: 1, streaming: true }],
      });
      s.attention = "working";
      s.turnStartedAt = this.state.now;
      s.updatedAt = this.state.now;
    });
    if (role === "super") {
      // 「交给 acme-api：…」: like the Fire Keeper, write a draft HandoffView for the user to confirm (§12.7).
      const handoff = this.handoffFor(prompt);
      this.later(700, () => this.streamInto(sessionId, handoff ? "写好了，你看一下再发：" : SUPER_REPLY, handoff));
    } else this.later(700, () => this.streamInto(sessionId, REPLY));
  }

  private handoffFor(prompt: string): HandoffView | undefined {
    const match = /^交给\s*([^：:\s]+)\s*[：:]\s*([\s\S]+)$/u.exec(prompt);
    if (!match) return undefined;
    const [, projectName = "", words = ""] = match;
    const project = this.state.projects.find((p) => p.name === projectName || p.id === projectName);
    const projectId = project?.id ?? projectName;
    const keeper = this.state.sessions.find((s) => s.role === "keeper" && !s.ended && (s.projectId === projectId || s.project === projectName));
    return {
      id: this.id("handoff"),
      projectId,
      text: words.trim(),
      state: "draft",
      createdAt: this.state.now,
      smithId: keeper?.id,
    };
  }

  /** Plays deltas into the current turn, then finishes it and publishes any handoff. */
  private streamInto(sessionId: string, source: string | readonly StreamChunk[], handoff?: HandoffView) {
    const scripted = typeof source !== "string";
    const chunks: readonly StreamChunk[] = scripted ? source : (source.match(/.{1,6}/gsu) ?? [""]).map(
      (text) => ({ target: "text", afterMs: 60, text }),
    );
    const turnId = this.running(this.state.details[sessionId])?.id;
    if (!turnId) return;
    const startedAt = this.state.now;
    let elapsedMs = 0;
    let previous: StreamChunk | undefined;

    const play = (index: number) => {
      const chunk = chunks[index];
      const delay = chunk?.afterMs ?? 200;
      this.later(delay, () => {
        if (this.running(this.state.details[sessionId])?.id !== turnId) return;
        elapsedMs += delay;
        const now = scripted ? startedAt + elapsedMs : this.state.now;
        if (!chunk) {
          this.finishTurn(sessionId, now, handoff);
          return;
        }

        this.update(sessionId, (s, d, next) => {
          const turn = this.running(d)!;
          if (s.starting) {
            s.starting = false;
            s.activity = undefined;
          }
          next.now = now;
          this.appendStreamChunk(turn, chunk, previous, now, Math.floor(elapsedMs / 1000));
          s.updatedAt = now;
        });
        previous = chunk;
        play(index + 1);
      });
    };
    play(0);
  }

  private appendStreamChunk(turn: TurnView, chunk: StreamChunk, previous: StreamChunk | undefined, now: number, seconds: number) {
    if (chunk.target !== "thinking") {
      for (const block of turn.blocks) {
        if (block.kind !== "thinking" || !block.streaming) continue;
        if (previous?.target === "thinking") block.seconds = seconds;
        block.streaming = false;
      }
    }
    if (previous?.target === "output" && (chunk.target !== "output" || chunk.command !== previous.command)) {
      const call = this.runningCommand(turn, previous.command);
      if (call) {
        call.running = false;
        call.endedAt = now;
      }
    }

    if (chunk.target === "output") {
      const call = this.runningCommand(turn, chunk.command);
      if (call) {
        call.output = (call.output ?? "") + chunk.text;
      } else {
        const started: ToolCall = { id: this.id("run"), kind: "run", summary: chunk.command, output: chunk.text, running: true, startedAt: now };
        const last = turn.blocks.at(-1);
        if (last?.kind === "tools") last.calls.push(started);
        else turn.blocks.push({ kind: "tools", id: this.id("tools"), calls: [started] });
      }
    } else if (chunk.target === "thinking") {
      const thinking = turn.blocks.findLast((block) => block.kind === "thinking" && block.streaming);
      if (thinking?.kind === "thinking") {
        thinking.text += chunk.text;
        thinking.seconds = seconds;
      } else turn.blocks.push({ kind: "thinking", id: this.id("th"), text: chunk.text, seconds, streaming: true });
    } else {
      const last = turn.blocks.at(-1);
      if (last?.kind === "text" && last.streaming) last.text += chunk.text;
      else turn.blocks.push({ kind: "text", id: this.id("t"), text: chunk.text, streaming: true });
    }
  }

  private runningCommand(turn: TurnView, command: string): ToolCall | undefined {
    for (const block of turn.blocks) {
      if (block.kind !== "tools") continue;
      const call = block.calls.find((step) => step.running && step.kind === "run" && step.summary === command);
      if (call) return call;
    }
  }

  private finishTurn(sessionId: string, now: number, handoff?: HandoffView) {
    this.update(sessionId, (s, d, next) => {
      const turn = this.running(d);
      if (!turn) return;
      next.now = now;
      if (handoff) s.handoffs = [...(s.handoffs ?? []), { ...handoff, createdAt: now }];
      turn.state = "done";
      turn.endedAt = now;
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
      const attachments = this.queuedFiles.get(next.id);
      this.queuedFiles.delete(next.id);
      this.later(400, () => this.startTurn(sessionId, next.text, attachments));
    }
  }

  // --- plumbing --------------------------------------------------------

  private session(id: string): SessionView | undefined {
    return this.state.sessions.find((s) => s.id === id);
  }

  private running(detail: SessionDetail | undefined): TurnView | undefined {
    return detail?.turns.findLast((t) => t.state === "running");
  }

  private mutate(change: (next: HubSnapshot) => void) {
    const next = structuredClone(this.state);
    change(next);
    if (next.boards.length) next.boards = boardsOf(next.envs, next.sessions);
    this.state = next;
    this.syncDrafts();
    for (const listener of this.listeners) listener();
  }

  private syncDrafts() {
    this.drafts.updateFleet((id) => this.session(id), this.state.hub.connected && this.state.hub.role !== "readonly");
  }

  /** Copy, change, publish: screens always get a new snapshot. */
  private update(sessionId: string, change: (session: SessionView, detail: SessionDetail, next: HubSnapshot) => void) {
    this.mutate((next) => {
      const session = next.sessions.find((s) => s.id === sessionId);
      const detail = (next.details[sessionId] ??= { turns: [], queued: [], background: [] });
      if (!session) return;
      change(session, detail, next);
    });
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

function deepestProjectForSession(
  projects: readonly ProjectView[],
  session: SessionView,
): ProjectView | undefined {
  if (!session.cwd) return undefined;
  const cwdKey = normalizePathKey(session.cwd);
  // Real / env-prefixed session ids encode `<machineId>/<envId>/<session>` before `:`.
  const slashBeforeColon = (() => {
    const colon = session.id.indexOf(":");
    const head = colon >= 0 ? session.id.slice(0, colon) : session.id;
    const parts = head.split("/");
    return parts.length >= 2 ? { machineId: parts[0], envId: parts[1] } : null;
  })();

  let best: ProjectView | undefined;
  let bestLen = -1;
  for (const project of projects) {
    for (const loc of project.locations) {
      const envMatch = slashBeforeColon
        ? loc.machineId === slashBeforeColon.machineId && loc.envId === slashBeforeColon.envId
        : loc.machineName === session.machine;
      if (!envMatch) continue;
      const rootKey = normalizePathKey(loc.dir);
      if (cwdKey === rootKey || isStrictAncestorPath(loc.dir, session.cwd)) {
        if (rootKey.length > bestLen) {
          best = project;
          bestLen = rootKey.length;
        }
      }
    }
  }
  return best;
}

function reattributeSessions(
  sessions: SessionView[],
  projects: readonly ProjectView[],
  opts: {
    removedProjectId?: string;
    removedProjectName?: string;
    onlyMatchingProjectId?: string;
    restoredId?: string;
    restoredSessionIds?: ReadonlySet<string>;
  },
) {
  for (const s of sessions) {
    if (s.role === "super") continue;
    const deepest = deepestProjectForSession(projects, s);

    if (opts.removedProjectId) {
      const belonged =
        s.projectId === opts.removedProjectId || (!s.projectId && s.project === opts.removedProjectName);
      if (!belonged) continue;
      if (deepest) {
        s.projectId = deepest.id;
        s.project = deepest.name;
      } else {
        s.projectId = undefined;
        s.project = "";
      }
      continue;
    }

    if (opts.onlyMatchingProjectId) {
      if (s.ended || s.role === "worker") continue;
      if (deepest?.id === opts.onlyMatchingProjectId) {
        s.projectId = deepest.id;
        s.project = deepest.name;
      }
      continue;
    }

    if (opts.restoredId) {
      if (deepest) {
        // Respect a deeper nested active project if one exists; otherwise re-attach to restored.
        if (deepest.id === opts.restoredId || opts.restoredSessionIds?.has(s.id)) {
          s.projectId = deepest.id;
          s.project = deepest.name;
        }
      } else if (opts.restoredSessionIds?.has(s.id) && (!s.projectId || s.projectId === opts.restoredId)) {
        const restored = projects.find((p) => p.id === opts.restoredId);
        if (restored) {
          s.projectId = restored.id;
          s.project = restored.name;
        }
      }
    }
  }
}

async function blobToDataUrl(blob: Blob): Promise<string> {
  if (typeof FileReader !== "undefined") {
    try {
      return await new Promise<string>((resolve, reject) => {
        const reader = new FileReader();
        reader.addEventListener("load", () => resolve(typeof reader.result === "string" ? reader.result : SAMPLE_PNG_WARM), { once: true });
        reader.addEventListener("error", () => reject(new Error("read failed")), { once: true });
        reader.readAsDataURL(blob);
      });
    } catch {
      return SAMPLE_PNG_WARM;
    }
  }
  const bytes = new Uint8Array(await blob.arrayBuffer());
  if (bytes.length === 0) return SAMPLE_PNG_WARM;
  let binary = "";
  for (const byte of bytes) binary += String.fromCharCode(byte);
  const mime = blob.type || "image/png";
  return `data:${mime};base64,${btoa(binary)}`;
}
