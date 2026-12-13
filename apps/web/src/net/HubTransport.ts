// The real Transport: the screens' actions as protocol requests, and the
// hub's fleet and sessions as the snapshot they draw (docs/web-ui.md 5,
// docs/protocol.md §3–8). The connection itself is link.ts; turning the
// hub's messages into view data is mapping.ts.

import { create } from "@bufbuild/protobuf";

import {
  ADD_PROJECT_MAYBE,
  mapAddProjectHubError,
  mapBrowseFoldersHubError,
} from "@/model/addProject";
import { RUNTIME_DISABLED_MESSAGE, isWslHostEnvId, machineScopeKey, runtimeForScope } from "@/model/machine";
import { mapRemoveProjectHubError, REMOVE_PROJECT_MAYBE } from "@/model/removeProject";
import { FIRE_KEEPER_FAMILY, MAX_AVATAR_BYTES } from "@/model/avatarImage";
import { canEditAttentionRules, validAttentionRules } from "@/model/attentionRules";
import { clearDraftFiles } from "@/model/draftFiles";
import { clearOutgoingMessages } from "@/model/outgoingMessages";
import { canInvite, validInviteName } from "@/model/invites";
import { isValidPersonaFamily, personaImageUrl } from "@/model/personas";
import { canForwardPorts } from "@/model/ports";
import { cleanSessionTitle, sessionActions } from "@/model/sessionActions";
import { SessionDraftStore } from "@/model/sessionDrafts";
import {
  ConflictError,
  HOST_UNAVAILABLE_FALLBACK,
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
  type HostProblemCode,
  type HostProblemInput,
  type LauncherListResult,
  type LauncherOption,
  type ModelOption,
  type MoveToHeadlessOptions,
  type PluginChangeResult,
  type Resolution,
  type SaveLedgerNoteInput,
  type SendOptions,
  type SessionOption,
  type FinishInput,
  type StartLeaderInput,
  type StartSessionInput,
  type StartWorkerInput,
  type Transport,
  type UploadedFile,
  type WorktreeResultView,
} from "@/model/transport";
import { NO_TERMINAL, type TerminalAccess, type TerminalListener } from "@/model/terminal";
import type {
  AttentionRulesView,
  Delivery,
  DeviceRole as ViewDeviceRole,
  FireKeeperSwapRequest,
  FireKeeperSwapView,
  FirelinkUpdateView,
  FolderListView,
  HandoffView,
  HubCapabilities,
  HubPluginToolApprovalView,
  HubSnapshot,
  InviteTarget,
  InviteView,
  LedgerEntry,
  LedgerNote,
  PairRequestView,
  PluginAuditPageView,
  PluginMachineStateView,
  PluginManifestView,
  PluginSourceView,
  ProjectLedgerState,
  ProjectView,
  SessionView,
} from "@/model/types";
import {
  ArchiveSessionSchema,
  AskKeeperSchema,
  AttentionRulesSchema,
  ClientStateSchema,
  CompactSchema,
  CreateInviteSchema,
  DeviceRole,
  InviteKind,
  EndSessionSchema,
  FinishSchema,
  GetAttentionRulesSchema,
  InterruptSchema,
  ItemsRequestSchema,
  ListLaunchersSchema,
  ListModelsSchema,
  MarkSeenSchema,
  MoveCardSchema,
  MoveToHeadlessSchema,
  NudgeSessionSchema,
  PersonaSchema,
  QueueActionKind,
  QueueActionSchema,
  ResolveInteractionSchema,
  ResolveTroubleSchema,
  ResolveWorktreeSchema,
  ReturnToComputerSchema,
  SaveDraftSchema,
  SendMessageSchema,
  SetSessionMutedSchema,
  SetSessionOptionsSchema,
  SetSessionTitleSchema,
  StartSessionSchema,
  StopBackgroundTaskSchema,
  StopTeamSchema,
  TakeOverSchema,
  SubscribeSchema,
  TurnsPageRequestSchema,
  UnsubscribeSchema,
  UpdateMachineSchema,
  WorktreeAction,
  WorktreeRequestSchema,
  type HubUpdate,
  type ModelOption as PModelOption,
} from "@/protocol/bonfire/v1/client_pb";
import type { Envelope } from "@/protocol/bonfire/v1/envelope_pb";
import {
  AddLedgerEntrySchema,
  AddProjectSchema,
  BrowseFoldersSchema,
  ConfirmHandoffSchema,
  FireKeeperSwapHandoff,
  FireKeeperSwapPhase,
  LedgerNoteSchema,
  LedgerNotesSchema,
  LedgerPageSchema,
  MergeProjectsSchema,
  RemoveProjectSchema,
  RenameProjectSchema,
  SaveLedgerNoteSchema,
  SwapFireKeeperSchema,
} from "@/protocol/bonfire/v1/ledger_pb";
import { TaskState as PTaskState } from "@/protocol/bonfire/v1/ledger_pb";
import {
  PluginAddSourceSchema,
  PluginAuditSchema,
  PluginGetStateSchema,
  PluginInstallSchema,
  PluginListAvailableSchema,
  PluginRemoveSchema,
  PluginRemoveSourceSchema,
  PluginRequestSchema,
  PluginSetConfigSchema,
  PluginSetSecretSchema,
  PluginUpgradeSchema,
  type PluginRequest,
} from "@/protocol/bonfire/v1/plugins_pb";
import { HubPluginApprovalsSchema, HubPluginDecideSchema } from "@/protocol/bonfire/v1/hub_plugins_pb";
import { AttachmentSchema, Delivery as PDelivery, HostProblemKind, HostStatus, Refusal, SessionRole, SessionState, SessionRefSchema, type Interaction, type SessionSummary } from "@/protocol/bonfire/v1/types_pb";

import { applyFleet, EMPTY_FLEET, followsFleet, refParts, sessionKey, type Fleet } from "./fleet";
import type { Body } from "./envelope";
import { HubTerminal } from "./HubTerminal";
import {
  applyAddedEntry,
  applyLedgerNotes,
  applyLedgerPage,
  applyLedgerUpdate,
  applySavedNote,
  EMPTY_LEDGER,
  mapLedgerEntry,
  mapLedgerNote,
  PROTO_NOTE_KIND,
} from "./ledgerData";
import { CLOSE, HubError, HubLink, TicketRejectedError, type LinkStatus, type SocketLike } from "./link";
import { requestWsTicket, TicketAuthError, wsUrlForOrigin } from "./pairing";
import { draftView, folderListView, handoffView, parseQueuedId, projectOf, projectView, sessionView, toSnapshot } from "./mapping";
import {
  applyHubPluginToolApproval,
  mapHubPluginToolApproval,
  removeHubPluginApproval,
  replaceHubPluginApprovals,
} from "./hubPluginData";
import {
  applyPluginState,
  formatPluginError,
  mapPluginApproval,
  mapPluginAuditPage,
  mapPluginManifest,
  mapPluginState,
  PLUGIN_AUDIT_PAGE_LIMIT,
  pluginRequestTarget,
  toProtoPluginSource,
  wipeBytes,
} from "./pluginData";
import { resolutionOf } from "./resolution";
import { addItems, applyItems, applyLive, applySnapshot, applyTurns, applyTurnsPage, EMPTY_SESSION, missingItems, resumePoint, setItemsCapped, type SessionData } from "./sessionData";

import { AnswerPairRequestSchema, GetPairRequestSchema, PairRequestOrigin, type PairRequest } from "@/protocol/bonfire/v1/pair_requests_pb";

/** What the page reports itself as (docs/protocol.md §3.1). */
export const PLATFORM = "web";

/**
 * What it can take (docs/protocol.md §2.4): `runtime`, for the agents'
 * structured capabilities and the whole queue, `terminal` streams, and
 * `ledger` for projects, tasks, ledger and Fire Keeper.
 */
export const CAPABILITIES = [
  "runtime",
  "terminal",
  "ledger",
  "plugins",
  "hub_plugins",
  "fire_keeper_swap",
  "hub_update",
  "add_project",
  "remove_project",
  "trouble",
  "headless_move",
  "user_leaders",
  "user_workers",
  "task_groups",
  "fleet_resume",
];

const SWAP_PHASES: Partial<Record<FireKeeperSwapPhase, FireKeeperSwapView["phase"]>> = {
  [FireKeeperSwapPhase.WAITING]: "waiting",
  [FireKeeperSwapPhase.HANDOFF]: "handoff",
  [FireKeeperSwapPhase.ENDING]: "ending",
  [FireKeeperSwapPhase.STARTING]: "starting",
  [FireKeeperSwapPhase.SUCCEEDED]: "succeeded",
  [FireKeeperSwapPhase.FAILED]: "failed",
  [FireKeeperSwapPhase.UNKNOWN]: "unknown",
};

const LEDGER_PAGE_LIMIT = 20;
/** Hub forwards plugin requests to daemons with a 55 s timeout (protocol §11.13). */
const PLUGIN_TIMEOUT = 60_000;
const PINNED_STORAGE_KEY = "bonfire.pinnedProjects.v1";
const MAX_MEDIA_CACHE = 128;

function personaFamilyFromPath(path: string): string | undefined {
  if (!path.startsWith("/v1/personas/")) return undefined;
  const rest = path.slice("/v1/personas/".length);
  const q = rest.indexOf("?");
  return q >= 0 ? rest.slice(0, q) : rest;
}

function blobSessionFromPath(path: string): string | undefined {
  if (!path.startsWith("/v1/blobs/")) return undefined;
  const q = path.indexOf("?");
  if (q < 0) return undefined;
  return new URLSearchParams(path.slice(q + 1)).get("session") ?? undefined;
}

export function pinnedStorageKeyForSpace(spaceId?: string): string {
  return spaceId && spaceId !== "serving" ? `${PINNED_STORAGE_KEY}.${spaceId}` : PINNED_STORAGE_KEY;
}

function loadPinnedOverrides(storageKey: string): Map<string, boolean> {
  try {
    const raw = typeof window !== "undefined" ? window.localStorage.getItem(storageKey) : null;
    if (!raw) return new Map();
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object") return new Map();
    const out = new Map<string, boolean>();
    for (const [k, v] of Object.entries(parsed)) {
      if (typeof v === "boolean") out.set(k, v);
    }
    return out;
  } catch {
    return new Map();
  }
}

function savePinnedOverrides(storageKey: string, map: ReadonlyMap<string, boolean>): void {
  try {
    if (typeof window === "undefined") return;
    window.localStorage.setItem(storageKey, JSON.stringify(Object.fromEntries(map)));
  } catch {
    // Ignore storage quota / private mode failures.
  }
}

/** Older turns' items fetched per pass, at most this many pages of 500. */
const ITEM_PAGES = 6;
/** Older turns fetched per loadEarlier call (protocol §6.3, iOS SessionModel). */
const TURNS_PAGE_LIMIT = 20;
/** How long a subscription may go without its snapshot before it is made again (iOS SessionModel). */
const SNAPSHOT_WAIT = 5_000;
/** The hub may start a Keeper before it passes the words on: as long as iOS waits. */
const KEEPER_TIMEOUT = 60_000;
/** A start with a worktree: the hub waits up to 120 s for the checkout (protocol §11.10); wait a little longer. */
const WORKTREE_START_TIMEOUT = 130_000;
/** RemoveWorktree: the hub waits up to 60 s for the machine (protocol §11.10). */
const WORKTREE_RESOLVE_TIMEOUT = 70_000;
/** The clock on the screens moves on by itself this often (their own timers do seconds). */
const TICK = 30_000;

export interface HubTransportOptions {
  /** wss://<host>/v1/client. */
  url: string;
  deviceId: string;
  /** Until the hub says its own in Welcome. */
  hubName: string;
  appVersion: string;
  /** Space identifier used to isolate per-space localStorage overrides (pinned projects). */
  spaceId?: string;
  /** Normalized HTTPS origin for a cross-origin extra space (e.g. https://work.example.com:8443). */
  baseUrl?: string;
  /** Cross-origin web device token (used with Authorization header for /v1/ws-ticket and media GETs; never placed in URLs). */
  authToken?: string;
  platform?: string;
  /** Opt in to owner sign-in approvals (docs/protocol.md §9.8). */
  announcePairRequests?: boolean;
  expectedHubId?: string;
  /** The hub turned this device away for good (docs/protocol.md §3.3). */
  onRejected?: (code: number) => void;
  /** Tests. */
  socket?: (url: string) => SocketLike;
  fetch?: typeof fetch;
  uploader?: (query: URLSearchParams, file: Blob, name: string, signal?: AbortSignal) => Promise<Response>;
  personaWriter?: (family: string, method: "PUT" | "DELETE", body?: Blob) => Promise<Response>;
  random?: () => number;
  /** The page's visibility; document's by default. */
  visible?: () => boolean;
  onVisibility?: (listener: () => void) => () => void;
}

interface Follow {
  /** Pages that show it. */
  count: number;
  /** Snapshots taken in, so a subscription can tell whether its came. */
  snapshots: number;
}

const refOf = (key: string) => create(SessionRefSchema, refParts(key));

type SessionEdit = { kind: "title"; value: string } | { kind: "muted" | "archived"; value: boolean };
type PendingSessionEdit = { edit: SessionEdit; acknowledgedUntil?: number };

function confirmedSessionEdit(sum: SessionSummary, edit: SessionEdit) {
  switch (edit.kind) {
    case "title": return edit.value ? sum.titleByUser && sum.title === edit.value : !sum.titleByUser;
    case "muted": return sum.muted === edit.value;
    case "archived": return (sum.archivedAtMs > 0n) === edit.value;
  }
}

/**
 * What may already have happened when a written request got no answer
 * (the connection dropped, the hub took too long): said instead of
 * 「再点一次」, so the user looks before doing it twice (docs/protocol.md §3.2).
 */
const MAYBE = {
  done: "可能已经生效了，先看看会话里的情况",
  sent: "可能已经发出去了，先看看对话里有没有，再决定要不要重发",
  handoff: "可能已经发出去了，先看看对话里有没有",
  keeper: "可能已经交给 Keeper 了，先看看它的会话，再决定要不要重说",
  resume: "可能已经在恢复了，等一会儿看看会话",
  plugin: "可能已经生效了，先看插件列表或审计记录",
  pluginApproval: "可能已经处理了，先看这条调用还在不在",
} as const;

const HOST_PROBLEM_KIND: Partial<Record<HostProblemKind, HostProblemCode>> = {
  [HostProblemKind.MISSING]: "missing",
  [HostProblemKind.TOO_OLD]: "too_old",
  [HostProblemKind.START_FAILED]: "start_failed",
  [HostProblemKind.AUTOSTART_OFF]: "autostart_off",
};

function hostProblemOf(e: HubError): HostProblemInput | undefined {
  const problem = e.detail?.detail.case === "hostProblem" ? e.detail.detail.value : undefined;
  if (!problem) return undefined;
  return {
    kind: HOST_PROBLEM_KIND[problem.kind] ?? "unknown",
    version: problem.version,
    minVersion: problem.minVersion,
    detail: problem.detail,
  };
}

function reasonOf(e: unknown, maybe: string = MAYBE.done): string {
  if (!(e instanceof HubError)) return e instanceof Error ? e.message : String(e);
  const refusal = e.detail?.detail.case === "refusal" ? e.detail.detail.value : undefined;
  if (refusal) {
    if (refusal.delivery === PDelivery.UNKNOWN) return MAYBE.sent;
    return REFUSAL[refusal.refusal] ?? "没发出去";
  }
  if (e.code === "already_resolved") {
    const who = e.detail?.detail.case === "alreadyResolved" ? e.detail.detail.value.resolvedBy?.deviceName : "";
    return who ? `已经在 ${who} 上答过了` : "别处已经答过了";
  }
  if (e.inFlight) return maybe;
  if (e.code === "host_unavailable") return hostProblemMessage(hostProblemOf(e));
  return CODE[e.code] ?? (e.message || e.code);
}

function errorOf(e: unknown): Error {
  if (e instanceof HubError && e.code === "host_unavailable") {
    const problem = hostProblemOf(e);
    return new HostUnavailableError(hostProblemMessage(problem), problem?.detail, { cause: e });
  }
  return new Error(reasonOf(e), { cause: e });
}

const REFUSAL: Partial<Record<Refusal, string>> = {
  [Refusal.DIALOG_OPEN]: "终端里有对话框挡着，先处理它",
  [Refusal.INPUT_DRAFT]: "电脑上的输入框里有没发出去的字",
  [Refusal.PANE_UNVERIFIED]: "暂时无法确认窗格。修改 thread-id 设置后，请重启已打开的 Codex。",
  [Refusal.PANE_CHANGED]: "那个窗格里已经换成别的程序或会话了",
  [Refusal.SESSION_OFFLINE]: "agent 没在运行，恢复会话再发",
  [Refusal.ENV_OFFLINE]: "那台电脑离线了",
  [Refusal.BUSY]: "Agent 正在工作，等这一轮做完",
  [Refusal.NOT_CONFIRMED]: "没改成，去终端看看",
  [Refusal.PINNED]: "电脑上用环境变量定了强度，在这里改不了",
  [Refusal.OPEN_ELSEWHERE]: "这个会话已经在电脑上的窗格里开着",
};

const CODE: Record<string, string> = {
  disconnected: "连不上 Firelink，再点一次",
  timeout: "Firelink 没有回应，再点一次",
  forbidden: "这台设备不能做这件事",
  unsupported: "这个 agent 还不能在这里做这件事",
  invalid: "这个会话没有这个选项",
  not_found: "已经不在了",
  conflict: "内容已被别处修改",
  env_offline: "那台电脑离线了",
  host_unavailable: HOST_UNAVAILABLE_FALLBACK,
  expired: "这件事已经不在等了",
  prompt_changed: "电脑上的对话框变了，看看新的",
  too_large: "内容太大，发不出去",
  internal: "Firelink 出错了，再试一次",
};

function personaHttpError(status: number): string {
  switch (status) {
    case 401:
      return "登录已失效，重新配对后再试";
    case 403:
      return "只有 owner 设备可以换头像";
    case 413:
      return "图片太大，不能超过 512 KB";
    case 415:
      return "只支持 PNG、JPEG 或 WebP 图片";
    default:
      return `Firelink 出错了（${status}），再试一次`;
  }
}

function uploadHttpError(status: number): string {
  switch (status) {
    case 401:
      return "登录已失效，重新配对后再试";
    case 403:
      return "这台设备没有上传权限";
    case 404:
      return "会话或文件区不可用";
    case 413:
      return "文件太大";
    case 502:
      return "文件没传到那台电脑，再试一次";
    case 503:
      return "那台电脑离线了";
    case 507:
      return "Firelink 的文件区满了";
    default:
      return `Firelink 出错了（${status}），再试一次`;
  }
}

/** Rejects with the reason in the user's words (ui-guidelines 5.4, 11.4). */
async function plain<T>(p: Promise<T>, maybe?: string): Promise<T> {
  try {
    return await p;
  } catch (e) {
    if (
      e instanceof SendUnconfirmedError ||
      e instanceof InteractionUnconfirmedError ||
      e instanceof ScreenUnrecognizedError
    ) {
      throw e;
    }
    const said = reasonOf(e, maybe);
    // Typed halfway (a refusal with delivery unknown) is a maybe too: the words may be in the agent's box.
    const typedHalfway = e instanceof HubError && e.detail?.detail.case === "refusal" && e.detail.detail.value.delivery === PDelivery.UNKNOWN;
    if (typedHalfway || (e instanceof HubError && e.inFlight && e.detail?.detail.case !== "refusal")) throw new MaybeDoneError(said, { cause: e });
    throw errorOf(e);
  }
}

export class HubTransport implements Transport {
  readonly crossOrigin: boolean;
  readonly drafts: SessionDraftStore;
  private readonly link: HubLink;
  private readonly opts: HubTransportOptions;
  private readonly personaWriteAvailable: boolean;
  private readonly pinnedKey: string;
  private readonly mediaUrls = new Map<string, string>();
  private readonly mediaInFlight = new Map<string, Promise<string | undefined>>();
  private mediaAbort = new AbortController();
  private stopped = false;
  private fleet: Fleet = EMPTY_FLEET;
  private fleetResume = false;
  private repairingFleet = false;
  private readonly data = new Map<string, SessionData>();
  private readonly follows = new Map<string, Follow>();
  private readonly loadingEarlier = new Map<string, Promise<void>>();
  private readonly ledgers = new Map<string, ProjectLedgerState>();
  private readonly ledgerFollows = new Map<string, number>();
  private readonly loadingMoreLedger = new Map<string, Promise<void>>();
  private readonly pinnedOverrides: Map<string, boolean>;
  private pluginStates: Record<string, PluginMachineStateView> = {};
  private pluginWatchCount = 0;
  private pluginApprovals: HubPluginToolApprovalView[] = [];
  private pluginApprovalSubscribed = false;
  private readonly placed = new Map<string, string>();
  private hubName: string;
  private connected: boolean;
  /** When the hub last said something: what the screens show is from then (ui-guidelines 5.2). */
  private heardAt: number | undefined;
  private snapshot: HubSnapshot;
  private readonly listeners = new Set<() => void>();
  private dirty = false;
  private ticker: ReturnType<typeof setInterval> | undefined;
  private readonly offs: Array<() => void> = [];
  private terminal?: HubTerminal;
  private caps: HubCapabilities = { ledger: false, teams: false, runtime: false, terminal: false, plugins: false, hubPlugins: false, trouble: false, headlessMove: false, userLeaders: false, userWorkers: false, taskGroups: false };
  private readonly startingSessions = new Set<string>();
  private role: ViewDeviceRole = "readonly";
  private serverVersion?: string;
  private firelinkUpdate?: FirelinkUpdateView;
  private draftsUnsupported = false;
  private fireKeeperSwap?: FireKeeperSwapView;
  private pairRequests: PairRequestView[] = [];
  private readonly sessionEdits = new Map<string, Map<SessionEdit["kind"], PendingSessionEdit>>();

  constructor(opts: HubTransportOptions) {
    this.opts = opts;
    const draftScope = JSON.stringify([opts.baseUrl ?? opts.url, opts.spaceId ?? "", opts.deviceId]);
    this.drafts = new SessionDraftStore((id, text, at) => this.saveDraft(id, text, at), `bonfire.sessionDrafts.v1:${draftScope}`);
    this.crossOrigin = Boolean(opts.baseUrl && opts.authToken);
    this.personaWriteAvailable = Boolean(opts.personaWriter) ||
      (!this.crossOrigin && opts.platform !== "android" && opts.platform !== "desktop");
    this.pinnedKey = pinnedStorageKeyForSpace(opts.spaceId);
    this.pinnedOverrides = loadPinnedOverrides(this.pinnedKey);
    this.hubName = opts.hubName;
    // Extra spaces start disconnected until their first ticket + WebSocket Welcome succeeds,
    // so unreachable spaces never flash as reachable in the switcher.
    this.connected = !this.crossOrigin;
    const baseUrl = opts.baseUrl;
    const authToken = opts.authToken;
    const approvalCapabilities = opts.announcePairRequests ? ["pair_requests"] : [];
    this.link = new HubLink({
      url: opts.url,
      resolveUrl:
        baseUrl && authToken
          ? async () => {
              const http = this.opts.fetch ?? globalThis.fetch;
              try {
                const { ticket } = await requestWsTicket(baseUrl, authToken, http);
                return `${wsUrlForOrigin(baseUrl)}?ticket=${encodeURIComponent(ticket)}`;
              } catch (e) {
                if (e instanceof TicketAuthError) throw new TicketRejectedError(CLOSE.auth, e.message);
                throw e;
              }
            }
          : undefined,
      expectedHubId: opts.expectedHubId,
      socket: opts.socket,
      random: opts.random,
      foreground: () => this.visible(),
      hello: () => ({ appVersion: opts.appVersion, platform: opts.platform ?? PLATFORM, deviceId: opts.deviceId,
        capabilities: opts.platform === "desktop" ? [...CAPABILITIES, "spaces", "desktop_notify", ...approvalCapabilities]
          : opts.platform === "android" ? [...CAPABILITIES, "spaces", ...approvalCapabilities]
          : [...CAPABILITIES, ...approvalCapabilities] }),
    });
    this.snapshot = this.build();
    this.offs.push(
      this.link.onEvent((env) => this.event(env)),
      this.link.onStatus((status) => this.status(status)),
      this.link.onOnline((welcome) => {
        this.caps = {
          ledger: welcome.capabilities.includes("ledger"),
          teams: welcome.capabilities.includes("teams"),
          runtime: welcome.capabilities.includes("runtime"),
          terminal: welcome.capabilities.includes("terminal"),
          plugins: welcome.capabilities.includes("plugins"),
          hubPlugins: welcome.capabilities.includes("hub_plugins"),
          addProject: welcome.capabilities.includes("add_project"),
          removeProject: welcome.capabilities.includes("remove_project"),
          fireKeeperSwap: welcome.capabilities.includes("fire_keeper_swap"),
          pairRequests: Boolean(opts.announcePairRequests && welcome.role === DeviceRole.OWNER && welcome.capabilities.includes("pair_requests")),
          invites: welcome.capabilities.includes("invites"),
          titles: welcome.capabilities.includes("titles"),
          briefs: welcome.capabilities.includes("briefs"),
          trouble: welcome.capabilities.includes("trouble"),
          headlessMove: welcome.capabilities.includes("headless_move"),
          userLeaders: welcome.capabilities.includes("user_leaders"),
          userWorkers: welcome.capabilities.includes("user_workers"),
          taskGroups: welcome.capabilities.includes("task_groups"),
        };
        this.role =
          welcome.role === DeviceRole.OWNER
            ? "owner"
            : welcome.role === DeviceRole.LIMITED
              ? "limited"
              : "readonly";
        if (welcome.hubName) this.hubName = welcome.hubName;
        this.serverVersion = welcome.serverVersion || undefined;
        this.setFirelinkUpdate(welcome.update);
        this.draftsUnsupported = false;
        this.link.notify({ case: "clientState", value: create(ClientStateSchema, { foreground: this.visible() }) });
        this.fleetResume = welcome.capabilities.includes("fleet_resume");
        this.repairingFleet = false;
        void this.subscribeFleet((opts.platform === "desktop" || opts.platform === "android") && welcome.capabilities.includes("spaces"));
        if (this.role === "owner" && this.caps.fireKeeperSwap) {
          void this.link.call({ case: "subscribe", value: create(SubscribeSchema, { topic: "fire_keeper_swap" }) }).catch(() => undefined);
        } else {
          this.fireKeeperSwap = undefined;
        }
        for (const key of this.follows.keys()) void this.subscribeSession(key);
        if (this.caps.ledger) {
          for (const projectId of this.ledgerFollows.keys()) void this.subscribeAndFetchLedger(projectId);
        }
        if (this.caps.plugins && this.role === "owner" && this.pluginWatchCount > 0) {
          void this.subscribePlugins();
        }
        void this.syncPluginApprovals();
        this.changed();
      }),
    );
  }

  /** Dials, and keeps the page's clock and visibility in step. */
  start(): void {
    this.stopped = false;
    this.mediaAbort = new AbortController();
    this.link.start();
    this.ticker = setInterval(() => this.changed(), TICK);
    const onVisibility = () => {
      const visible = this.visible();
      this.link.notify({ case: "clientState", value: create(ClientStateSchema, { foreground: visible }) });
      // Back to the page: the connection may have died while it was away (docs/protocol.md §3.2).
      if (visible) {
        this.link.kick();
        void this.syncPluginApprovals();
      } else {
        this.unsubscribePluginApprovals();
      }
    };
    if (this.opts.onVisibility) {
      this.offs.push(this.opts.onVisibility(onVisibility));
    } else if (typeof document !== "undefined") {
      document.addEventListener("visibilitychange", onVisibility);
      this.offs.push(() => document.removeEventListener("visibilitychange", onVisibility));
    }
  }

  /** For good: signed out, or turned away. */
  stop(): void {
    this.stopped = true;
    this.drafts.dispose();
    clearDraftFiles(this);
    clearOutgoingMessages(this);
    this.mediaAbort.abort();
    void this.terminal?.close();
    clearInterval(this.ticker);
    for (const off of this.offs) off();
    this.offs.length = 0;
    for (const objectUrl of this.mediaUrls.values()) {
      URL.revokeObjectURL(objectUrl);
    }
    this.mediaUrls.clear();
    this.mediaInFlight.clear();
    this.link.stop();
  }

  /**
   * Fetches a cross-origin blob or persona image using Authorization and caches
   * its local `blob:` object URL until evicted, replaced, or this transport stops.
   * Shared in-flight requests follow the transport's lifecycle rather than any
   * single caller's unmount so one unmounting component never aborts another.
   */
  resolveMediaUrl(path: string, _signal?: AbortSignal): Promise<string | undefined> {
    if (!this.crossOrigin || !this.opts.baseUrl || !this.opts.authToken) {
      return Promise.resolve(path);
    }
    if (this.stopped) return Promise.resolve(undefined);
    if (!path.startsWith("/v1/blobs/") && !path.startsWith("/v1/personas/")) {
      return Promise.resolve(undefined);
    }
    const cached = this.mediaUrls.get(path);
    if (cached) {
      // Refresh LRU position.
      this.mediaUrls.delete(path);
      this.mediaUrls.set(path, cached);
      return Promise.resolve(cached);
    }
    const existing = this.mediaInFlight.get(path);
    if (existing) return existing;
    const baseUrl = this.opts.baseUrl;
    const authToken = this.opts.authToken;
    const http = this.opts.fetch ?? globalThis.fetch;
    const pending: Promise<string | undefined> = http(`${baseUrl}${path}`, {
      method: "GET",
      credentials: "omit",
      headers: { Authorization: `Bonfire ${authToken}` },
      signal: this.mediaAbort.signal,
    })
      .then(async (res) => {
        if (!res.ok || this.stopped || this.mediaInFlight.get(path) !== pending) return undefined;
        const blob = await res.blob();
        if (this.stopped || this.mediaInFlight.get(path) !== pending) return undefined;
        const objectUrl = URL.createObjectURL(blob);
        if (this.mediaUrls.size >= MAX_MEDIA_CACHE) {
          const oldest = this.mediaUrls.keys().next().value;
          if (oldest !== undefined) {
            const oldUrl = this.mediaUrls.get(oldest);
            if (oldUrl) URL.revokeObjectURL(oldUrl);
            this.mediaUrls.delete(oldest);
          }
        }
        this.mediaUrls.set(path, objectUrl);
        return objectUrl;
      })
      .catch(() => undefined)
      .finally(() => {
        if (this.mediaInFlight.get(path) === pending) this.mediaInFlight.delete(path);
      });
    this.mediaInFlight.set(path, pending);
    return pending;
  }

  /** Revokes and drops cached or in-flight persona object URLs that no longer match the hub's current imageId. */
  private prunePersonaMediaCache(families: ReadonlySet<string>): void {
    for (const [key, objectUrl] of this.mediaUrls) {
      const fam = personaFamilyFromPath(key);
      if (!fam || !families.has(fam)) continue;
      const current = this.fleet.personas.get(fam);
      const expected = current?.imageId ? personaImageUrl(fam, current.imageId) : undefined;
      if (key !== expected) {
        URL.revokeObjectURL(objectUrl);
        this.mediaUrls.delete(key);
      }
    }
    for (const key of this.mediaInFlight.keys()) {
      const fam = personaFamilyFromPath(key);
      if (!fam || !families.has(fam)) continue;
      const current = this.fleet.personas.get(fam);
      const expected = current?.imageId ? personaImageUrl(fam, current.imageId) : undefined;
      if (key !== expected) {
        this.mediaInFlight.delete(key);
      }
    }
  }

  /** Revokes and drops cached or in-flight blob object URLs belonging to removed sessions. */
  private pruneSessionMediaCache(sessionKeys: ReadonlySet<string>): void {
    for (const [key, objectUrl] of this.mediaUrls) {
      const session = blobSessionFromPath(key);
      if (!session || !sessionKeys.has(session)) continue;
      URL.revokeObjectURL(objectUrl);
      this.mediaUrls.delete(key);
    }
    for (const key of this.mediaInFlight.keys()) {
      const session = blobSessionFromPath(key);
      if (!session || !sessionKeys.has(session)) continue;
      this.mediaInFlight.delete(key);
    }
  }

  getStatus(): LinkStatus {
    return this.link.getStatus();
  }

  // --- Transport: state ------------------------------------------------------

  getSnapshot = (): HubSnapshot => this.snapshot;

  private checkPairRequestAccess(): void {
    if (this.link.getStatus().kind !== "online") throw new Error("没连上 Firelink，连上后再试");
    if (this.role !== "owner") throw new Error("只有 owner 设备能批准登录");
    if (!this.caps.pairRequests) throw new Error("这个 Firelink 还不支持登录请求");
  }

  async getPairRequest(id: string): Promise<PairRequestView> {
    this.checkPairRequestAccess();
    try {
      const reply = await this.link.callOnline({ case: "getPairRequest", value: create(GetPairRequestSchema, { requestId: id }) });
      if (reply.body.case !== "pairRequest" || reply.body.value.requestId !== id) throw new Error("Firelink 没返回请求详情");
      return mapPairRequest(reply.body.value);
    } catch (error) {
      if (!(error instanceof HubError)) throw error;
      throw new Error(error.code === "not_found" ? "这个登录请求已经过期或已被处理" : reasonOf(error, "Firelink 没回应，再试一次"), { cause: error });
    }
  }

  async answerPairRequest(id: string, approve: boolean, limited: boolean): Promise<void> {
    this.checkPairRequestAccess();
    try {
      const reply = await this.link.callOnline({ case: "answerPairRequest", value: create(AnswerPairRequestSchema, { requestId: id, approve, limited }) });
      if (reply.body.case !== "ok") throw new MaybeDoneError("可能已经处理了，看电脑和待批列表确认");
    } catch (error) {
      if (!(error instanceof HubError)) throw error;
      if (error.inFlight) throw new MaybeDoneError("可能已经处理了，看电脑和待批列表确认", { cause: error });
      if (error.code !== "not_found") throw new Error(reasonOf(error), { cause: error });
      this.removePairRequest(id);
      throw new Error("这个登录请求已经过期或已被处理", { cause: error });
    }
    this.removePairRequest(id);
  }

  private removePairRequest(id: string) {
    this.pairRequests = this.pairRequests.filter((request) => request.requestId !== id);
    this.changed();
  }

  async createInvite(kind: InviteTarget, name: string, limited: boolean): Promise<InviteView> {
    if (!canInvite(this.snapshot.hub)) throw new Error("只有支持邀请的 Firelink 上的 owner 设备能生成配对码");
    if (!validInviteName(name)) throw new Error("名字不能空着或包含控制字符，最长 64 个字节");
    try {
      const reply = await this.link.callOnline({ case: "createInvite", value: create(CreateInviteSchema, {
        kind: kind === "machine" ? InviteKind.MACHINE : InviteKind.DEVICE,
        name: name.trim(), limited: kind === "device" && limited,
      }) });
      if (reply.body.case !== "invite" || !reply.body.value.code) throw new Error("Firelink 没给配对码");
      const { code, expiresAtMs, link, installSh, installPs1, cli } = reply.body.value;
      return { code, expiresAtMs: Number(expiresAtMs), link, installSh, installPs1, cli };
    } catch (error) {
      if (!(error instanceof HubError)) throw error;
      if (error.inFlight) throw new MaybeDoneError("配对码可能已经生成了，Firelink 没把码发回来", { cause: error });
      const messages: Record<string, string> = {
        invalid: "名字不能空着或包含控制字符，最长 64 个字节",
        rate_limited: "10 分钟里建的太多了，过一会儿再试",
        unsupported: "Firelink 的配置里没写 url，在 Firelink 上运行 firelink kindle",
      };
      throw new Error(Object.hasOwn(messages, error.code) ? messages[error.code] : reasonOf(error), { cause: error });
    }
  }

  async getAttentionRules(): Promise<AttentionRulesView> {
    this.checkAttentionRulesAccess();
    try {
      const reply = await this.link.callOnline({ case: "getAttentionRules", value: create(GetAttentionRulesSchema) });
      if (reply.body.case !== "attentionRules") throw new Error("Firelink 没返回规则");
      const { archiveIdleHours, archiveTests, escalateAfterMinutes } = reply.body.value;
      return { archiveIdleHours, archiveTests, escalateAfterMinutes };
    } catch (error) {
      if (!(error instanceof HubError)) throw error;
      throw new Error(reasonOf(error, "Firelink 没回应，再试一次"), { cause: error });
    }
  }

  async setAttentionRules(rules: AttentionRulesView): Promise<void> {
    this.checkAttentionRulesAccess();
    if (!validAttentionRules(rules)) throw new Error("归档时限最多一年，转交时限最多一周");
    await this.sessionActionCall({ case: "attentionRules", value: create(AttentionRulesSchema, rules) }, "规则可能已经生效了，先重新读取确认");
  }

  private checkAttentionRulesAccess() {
    if (!canEditAttentionRules(this.snapshot.hub)) throw new Error("这个 Firelink 上的 owner 设备才能管理 Agents 规则");
    if (this.link.getStatus().kind !== "online") throw new Error("没连上 Firelink，连上后再试");
  }

  async setSessionTitle(id: string, input: string): Promise<void> {
    if (!this.actionsForSession(id).rename) throw new Error("这个 Firelink 上不能改会话名字");
    const title = cleanSessionTitle(input);
    if ([...title].length > 100) throw new Error("名字最长 100 个字");
    await this.editSession(id, { kind: "title", value: title }, { case: "setSessionTitle", value: create(SetSessionTitleSchema, { session: refOf(id), title }) });
  }

  async setSessionMuted(id: string, muted: boolean): Promise<void> {
    if (!this.actionsForSession(id).organize) throw new Error("这个会话不能更改静音设置");
    await this.editSession(id, { kind: "muted", value: muted }, { case: "setSessionMuted", value: create(SetSessionMutedSchema, { session: refOf(id), muted }) });
  }

  async archiveSession(id: string, archived: boolean): Promise<void> {
    if (!this.actionsForSession(id).organize) throw new Error("这个会话不能更改归档设置");
    await this.editSession(id, { kind: "archived", value: archived }, { case: "archiveSession", value: create(ArchiveSessionSchema, { session: refOf(id), archived }) });
  }

  async compactSession(id: string): Promise<void> {
    const actions = this.actionsForSession(id);
    if (!actions.compact) throw new Error("这个会话不能压缩上下文");
    if (actions.compactBusy) throw new Error("Agent 正在工作，等这一轮做完");
    try {
      await this.sessionActionCall({ case: "compact", value: create(CompactSchema, { session: refOf(id) }) });
    } catch (error) {
      const cause = error instanceof Error ? error.cause : undefined;
      // Legacy Firelinks encode a daemon reply timeout as a generic internal error.
      if (cause instanceof HubError && cause.code === "internal" &&
        (cause.message === "internal error" || cause.message === "操作超时，请稍后重试")) {
        throw new MaybeDoneError(MAYBE.done, { cause });
      }
      throw error;
    }
  }

  private actionsForSession(id: string) {
    if (this.link.getStatus().kind !== "online") throw new Error("没连上 Firelink，连上后再试");
    const sum = this.summary(id);
    if (!sum) throw new Error("会话已经不在了");
    return sessionActions(this.snapshot.hub, sessionView(sum, this.fleet, this.snapshot.now, this.caps.ledger));
  }

  private async sessionActionCall(body: Body, maybe: string = MAYBE.done) {
    try {
      const reply = await this.link.callOnline(body);
      if (reply.body.case !== "ok") throw new MaybeDoneError(maybe);
    } catch (error) {
      if (!(error instanceof HubError)) throw error;
      if (error.inFlight) throw new MaybeDoneError(maybe, { cause: error });
      throw new Error(reasonOf(error), { cause: error });
    }
  }

  private async editSession(id: string, edit: SessionEdit, body: Body) {
    const edits = this.sessionEdits.get(id) ?? new Map<SessionEdit["kind"], PendingSessionEdit>();
    const previous = edits.get(edit.kind);
    if (previous && previous.acknowledgedUntil === undefined) throw new Error("正在保存上一项更改");
    const pending: PendingSessionEdit = { edit };
    edits.set(edit.kind, pending);
    this.sessionEdits.set(id, edits);
    this.changed();
    try {
      await this.sessionActionCall(body);
      if (edits.get(edit.kind) === pending) {
        const sum = this.summary(id);
        if (!sum || confirmedSessionEdit(sum, edit)) edits.delete(edit.kind);
        else pending.acknowledgedUntil = Date.now() + 10_000;
      }
    } catch (error) {
      if (edits.get(edit.kind) === pending) {
        edits.delete(edit.kind);
      }
      throw error;
    } finally {
      this.changed();
    }
  }

  private reconcileSessionEdits(previous: Fleet) {
    for (const [id, edits] of this.sessionEdits) {
      const sum = this.summary(id);
      if (!sum) {
        this.sessionEdits.delete(id);
        continue;
      }
      if (sum === previous.sessions.get(id)) continue;
      for (const [kind, pending] of edits) {
        if (pending.acknowledgedUntil !== undefined || confirmedSessionEdit(sum, pending.edit)) edits.delete(kind);
      }
    }
  }

  private applySessionEdits(snapshot: HubSnapshot): HubSnapshot {
    if (!this.sessionEdits.size) return snapshot;
    for (const session of snapshot.sessions) {
      const edits = this.sessionEdits.get(session.id);
      if (!edits) continue;
      for (const [kind, pending] of edits) {
        if (pending.acknowledgedUntil !== undefined && pending.acknowledgedUntil <= snapshot.now) {
          edits.delete(kind);
          continue;
        }
        const edit = pending.edit;
        if (edit.kind === "title") {
          session.titleByUser = Boolean(edit.value);
          session.title = edit.value || session.agentTitle || session.project;
        } else session[edit.kind] = edit.value;
      }
      if (!edits.size) this.sessionEdits.delete(session.id);
    }
    return snapshot;
  }

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  };

  watch(sessionId: string): () => void {
    const follow = this.follows.get(sessionId) ?? { count: 0, snapshots: 0 };
    follow.count++;
    this.follows.set(sessionId, follow);
    if (follow.count === 1) {
      if (this.link.getStatus().kind === "online") void this.subscribeSession(sessionId);
      this.changed();
    }
    let done = false;
    return () => {
      if (done) return;
      done = true;
      follow.count--;
      if (follow.count > 0) return;
      this.follows.delete(sessionId);
      // Keep what came, to pick up from there when opened again (§6.2), but stop
      // drawing it: nothing updates it now, and a running turn would stay running.
      const data = this.data.get(sessionId);
      if (data) this.data.set(sessionId, { ...data, live: undefined, stale: true });
      this.link.notify({ case: "unsubscribe", value: create(UnsubscribeSchema, { topic: `session/${sessionId}` }) });
      this.changed();
    };
  }

  /**
   * Pages older turns and/or remaining older turns' items on demand
   * (protocol §6.3). Concurrent calls for the same session share one pass.
   */
  loadEarlier(sessionId: string): Promise<void> {
    const running = this.loadingEarlier.get(sessionId);
    if (running) return running;
    const task = this.loadEarlierOnce(sessionId).finally(() => {
      this.loadingEarlier.delete(sessionId);
    });
    this.loadingEarlier.set(sessionId, task);
    return task;
  }

  private async loadEarlierOnce(sessionId: string): Promise<void> {
    const data = this.data.get(sessionId);
    if (!data?.loaded) return;
    if (data.hasEarlier && data.turns.length > 0) {
      const oldest = data.turns[0]!;
      let reply: Envelope;
      try {
        reply = await this.link.call({
          case: "turnsPageRequest",
          value: create(TurnsPageRequestSchema, { session: refOf(sessionId), beforeTurnId: oldest.turnId, limit: TURNS_PAGE_LIMIT }),
        });
      } catch (e) {
        if (e instanceof HubError && e.inFlight) throw new Error(CODE[e.code] ?? reasonOf(e), { cause: e });
        throw new Error(reasonOf(e), { cause: e });
      }
      if (!this.follows.has(sessionId)) return;
      if (reply.body.case === "turnsPage") {
        this.data.set(sessionId, applyTurnsPage(this.data.get(sessionId) ?? EMPTY_SESSION, reply.body.value));
        this.changed();
      }
    }
    await this.fetchItems(sessionId, ITEM_PAGES, true);
  }

  reconnect(): void {
    this.link.kick();
  }

  terminalAccess(sessionId: string): TerminalAccess {
    const session = this.fleet.sessions.get(sessionId);
    const ref = session?.ref;
    if (!ref || session.hostStatus === HostStatus.NOT_RUNNING) return NO_TERMINAL;
    const env = this.fleet.envs.get(`${ref.machineId}/${ref.envId}`);
    const herdr = env?.hostKind ? env.hostKind === "herdr" : ref.envId === "native" || isWslHostEnvId(ref.envId);
    if (!herdr || ref.envId === "runtime") return NO_TERMINAL;
    const owner = this.role === "owner";
    return { mirror: this.caps.terminal, control: this.caps.terminal && owner, focus: owner };
  }

  openTerminal(sessionId: string, listener: TerminalListener) {
    if (!this.terminalAccess(sessionId).mirror) throw new Error("这个会话没有可打开的终端");
    const previous = this.terminal?.close();
    this.terminal = new HubTerminal(this.link, refOf(sessionId), listener, previous);
    return this.terminal;
  }

  async returnToComputer(sessionId: string) {
    if (!this.terminalAccess(sessionId).focus) throw new Error("这个会话不能从网页切回电脑");
    const reply = await plain(
      this.link.callOnline({ case: "returnToComputer", value: create(ReturnToComputerSchema, { session: refOf(sessionId), focus: true }) }),
      "可能已经切过去了，先看看电脑上的会话",
    );
    if (reply.body.case !== "returnedToComputer") throw new Error("Firelink 没有返回切换结果");
    return reply.body.value;
  }

  // --- Transport: actions ------------------------------------------------------

  /**
   * `messageId` identifies the draft across retries (docs/protocol.md §8.1).
   * Callers sending a one-off message can let the transport generate it.
   */
  async send(sessionId: string, text: string, delivery?: Delivery, messageId?: string, attachments: UploadedFile[] = [], options?: SendOptions): Promise<void> {
    const s = this.summary(sessionId);
    const busy = s?.state === SessionState.WORKING;
    const call = this.link
      .call({
        case: "sendMessage",
        value: create(SendMessageSchema, {
          session: refOf(sessionId),
          text,
          attachments: attachments.map((file) => create(AttachmentSchema, { ...file, size: BigInt(file.size) })),
          clientMsgId: messageId ?? crypto.randomUUID(),
          delivery: busy && delivery ? delivery : "",
          retryOf: options?.retryOf ?? "",
          sendAnyway: Boolean(options?.sendAnyway),
        }),
      })
      .catch((e: unknown) => {
        if (e instanceof HubError && e.detail?.detail.case === "refusal") {
          const refusal = e.detail.detail.value;
          const unconfirmed = refusal.refusal === Refusal.NOT_SUBMITTED || refusal.refusal === Refusal.NOT_CONFIRMED;
          if (unconfirmed && (refusal.delivery === PDelivery.UNKNOWN || e.inFlight)) {
            throw new SendUnconfirmedError(
              "可能没发出去",
              refusal.refusal === Refusal.NOT_SUBMITTED ? "not_submitted" : "not_confirmed",
              refusal.draft || undefined,
              { cause: e },
            );
          }
          if (
            refusal.refusal === Refusal.DIALOG_OPEN &&
            refusal.screenUnrecognized &&
            refusal.delivery !== PDelivery.UNKNOWN &&
            !e.inFlight
          ) {
            throw new ScreenUnrecognizedError(SCREEN_UNRECOGNIZED_MESSAGE, { cause: e });
          }
        }
        throw e;
      });
    const reply = await plain(call, MAYBE.sent);
    if (reply.body.case === "sendResult" && reply.body.value.delivery === PDelivery.UNKNOWN) {
      throw new MaybeDoneError(MAYBE.sent);
    }
    // Nothing was typed: not a success (no 「已回答」), and safe to send again.
    if (reply.body.case === "sendResult" && reply.body.value.delivery === PDelivery.NONE) throw new Error("什么都没打进去");
  }

  canUpload(_sessionId: string): boolean {
    return !this.crossOrigin;
  }

  canUploadForEnv(_machineId: string, _envId: string): boolean {
    return !this.crossOrigin && this.role === "owner";
  }

  async upload(sessionId: string, file: Blob, name: string, signal?: AbortSignal): Promise<UploadedFile> {
    if (!this.canUpload(sessionId)) throw new Error("请从该空间自己的网页地址打开后再上传文件");
    return this.uploadQuery(new URLSearchParams({ session: sessionId, name }), file, name, signal);
  }

  async uploadForEnv(machineId: string, envId: string, file: Blob, name: string, signal?: AbortSignal): Promise<UploadedFile> {
    if (!this.canUploadForEnv(machineId, envId)) {
      throw new Error(this.crossOrigin ? "请从该空间自己的网页地址打开后再上传文件" : "只有 owner 设备可以上传文件");
    }
    return this.uploadQuery(new URLSearchParams({ env: `${machineId}/${envId}`, name }), file, name, signal);
  }

  private async uploadQuery(query: URLSearchParams, file: Blob, name: string, signal?: AbortSignal): Promise<UploadedFile> {
    let res: Response;
    try {
      if (this.opts.uploader) {
        res = await this.opts.uploader(query, file, name, signal);
      } else {
        const http = this.opts.fetch ?? globalThis.fetch;
        const desktop = typeof window !== "undefined" && Boolean(window.bonfireDesktop);
        // Stream through Electron's protocol handler so it can bound the body as it reads.
        const payload: RequestInit & { duplex?: "half" } = desktop
          ? { body: file.stream(), duplex: "half" }
          : { body: file };
        res = await http(`/v1/uploads?${query}`, {
          method: "POST",
          credentials: "same-origin",
          headers: { "Content-Type": file.type || "application/octet-stream" },
          ...payload,
          signal,
        });
      }
    } catch (e) {
      signal?.throwIfAborted();
      throw new Error("连不上 Firelink，再试一次", { cause: e });
    }
    if (!res.ok) throw new Error(uploadHttpError(res.status));

    const body = (await res.json().catch(() => null)) as { blob_id?: unknown; name?: unknown; mime?: unknown; size?: unknown } | null;
    if (
      typeof body?.blob_id !== "string" || !/^[0-9a-f]{32}$/u.test(body.blob_id) ||
      typeof body.name !== "string" || typeof body.mime !== "string" ||
      typeof body.size !== "number" || !Number.isSafeInteger(body.size) || body.size < 0
    ) throw new Error("Firelink 没有返回文件信息，再试一次");
    return { blobId: body.blob_id, name: body.name, mime: body.mime, size: body.size };
  }

  async interrupt(sessionId: string): Promise<void> {
    await plain(this.link.call({ case: "interrupt", value: create(InterruptSchema, { session: refOf(sessionId) }) }));
  }

  async respond(_sessionId: string, interactionId: string, resolution: Resolution): Promise<void> {
    const ix: Interaction | undefined = this.fleet.interactions.get(interactionId);
    if (!ix) throw new Error("已经不在了");
    await plain(
      this.link
        .call({
          case: "resolveInteraction",
          value: create(ResolveInteractionSchema, { interactionId, resolution: resolutionOf(ix, resolution), requestId: crypto.randomUUID() }),
        })
        .catch((e: unknown) => {
          if (
            resolution.kind === "answer" &&
            e instanceof HubError &&
            e.detail?.detail.case === "refusal" &&
            e.detail.detail.value.refusal === Refusal.NOT_CONFIRMED
          ) {
            throw new InteractionUnconfirmedError("没答上，去终端看看", { cause: e });
          }
          throw e;
        }),
    );
  }

  /**
   * Reads the session's full model list on demand (protocol §8.3). Never
   * called on session open: on a computer this opens the agent's picker.
   * Read-only, so a lost reply stays retryable (plain Error, not MaybeDoneError).
   */
  private mapModelOption(m: PModelOption): ModelOption {
    return {
      value: m.label,
      ...(m.description ? { description: m.description } : {}),
      ...(m.current ? { current: true } : {}),
      ...(m.relaunch ? { relaunch: true } : {}),
      ...(m.efforts.length > 0 ? { efforts: [...m.efforts] } : {}),
      ...(m.supportsImage ? { supportsImage: true } : {}),
      ...(m.contextWindow > 0n ? { contextWindow: Number(m.contextWindow) } : {}),
    };
  }

  async listModels(sessionId: string): Promise<ModelOption[]> {
    let reply: Envelope;
    try {
      reply = await this.link.call({ case: "listModels", value: create(ListModelsSchema, { session: refOf(sessionId) }) });
    } catch (e) {
      if (e instanceof HubError && e.inFlight) throw new Error(CODE[e.code] ?? reasonOf(e), { cause: e });
      throw errorOf(e);
    }
    if (reply.body.case !== "modelList") return [];
    return reply.body.value.models.map((m) => this.mapModelOption(m));
  }

  /** Models a new session with this launcher can start with (ListModels{machine_id, env_id, launcher}). */
  async listStartModels(machineId: string, envId: string, launcher: string): Promise<ModelOption[]> {
    let reply: Envelope;
    try {
      reply = await this.link.call({
        case: "listModels",
        value: create(ListModelsSchema, { machineId, envId, launcher }),
      });
    } catch (e) {
      if (e instanceof HubError && e.inFlight) throw new Error(CODE[e.code] ?? reasonOf(e), { cause: e });
      throw errorOf(e);
    }
    if (reply.body.case !== "modelList") return [];
    return reply.body.value.models.map((m) => this.mapModelOption(m));
  }

  async setOption(sessionId: string, option: SessionOption, value: string, options?: { relaunch?: boolean }): Promise<void> {
    if (option === "model" && options?.relaunch) {
      const s = this.summary(sessionId);
      if (!s?.ref) throw new Error("已经不在了");
      await plain(this.link.call({ case: "endSession", value: create(EndSessionSchema, { session: refOf(sessionId), closePane: true }) }));
      await plain(
        this.link.call({
          case: "startSession",
          value: create(StartSessionSchema, {
            requestId: crypto.randomUUID(),
            machineId: s.ref.machineId,
            envId: s.ref.envId,
            cwd: s.cwd,
            launcher: s.launcher,
            workspace: s.workspaceName,
            resumeAgentSessionId: s.ref.sessionId,
            model: value,
            permissionMode: s.permissionMode,
          }),
        }),
        MAYBE.resume,
      );
      return;
    }
    const field = option === "permissionMode" ? { permissionMode: value } : option === "model" ? { model: value } : { effort: value };
    await plain(this.link.call({ case: "setSessionOptions", value: create(SetSessionOptionsSchema, { session: refOf(sessionId), ...field }) }));
  }

  async withdrawQueued(sessionId: string, queuedId: string): Promise<string> {
    const reply = await this.queue(sessionId, queuedId, QueueActionKind.WITHDRAW);
    if (reply.body.case === "queueActionResult" && reply.body.value.text) return reply.body.value.text;
    return parseQueuedId(queuedId).text;
  }

  async sendQueuedNow(sessionId: string, queuedId: string): Promise<void> {
    await this.queue(sessionId, queuedId, QueueActionKind.SEND_NOW);
  }

  private async queue(sessionId: string, queuedId: string, action: QueueActionKind): Promise<Envelope> {
    const { index, text } = parseQueuedId(queuedId);
    try {
      return await this.link.call({ case: "queueAction", value: create(QueueActionSchema, { session: refOf(sessionId), action, index, text }) });
    } catch (e) {
      if (e instanceof HubError && e.code === "not_found") throw new Error("那条已经不在排队了", { cause: e });
      if (e instanceof HubError && e.code === "invalid" && action === QueueActionKind.WITHDRAW) {
        throw new Error("排队里还有电脑上打的消息，没法只撤这一条", { cause: e });
      }
      if (e instanceof HubError && e.inFlight) throw new MaybeDoneError(reasonOf(e), { cause: e });
      throw new Error(reasonOf(e), { cause: e });
    }
  }

  async stopTask(sessionId: string, taskId: string): Promise<void> {
    try {
      await this.link.call({ case: "stopBackgroundTask", value: create(StopBackgroundTaskSchema, { session: refOf(sessionId), toolUseId: taskId }) });
    } catch (e) {
      if (e instanceof HubError && e.code === "not_found") throw new Error("后台任务已结束", { cause: e });
      throw new Error(reasonOf(e), { cause: e });
    }
  }

  /** Takes a worker over from its leader (TakeOver, CapTeams): its cards come to the user and the leader is told. */
  async takeOver(sessionId: string): Promise<void> {
    if (!this.caps.teams) throw new Error("这个 Firelink 不支持接管 Worker");
    await plain(this.link.call({ case: "takeOver", value: create(TakeOverSchema, { session: refOf(sessionId) }) }));
  }

  /** A Leader ends with its team (解散队伍, docs/protocol.md §5.7); any other session by itself. */
  async endSession(sessionId: string): Promise<void> {
    const s = this.summary(sessionId);
    if (s?.role === SessionRole.LEADER) {
      await plain(this.link.call({ case: "stopTeam", value: create(StopTeamSchema, { leader: refOf(sessionId) }) }));
      return;
    }
    await plain(this.link.call({ case: "endSession", value: create(EndSessionSchema, { session: refOf(sessionId) }) }));
  }

  /** Same conversation in a new pane, under the same key (docs/protocol.md §8.3). */
  async resumeSession(sessionId: string): Promise<void> {
    const s = this.summary(sessionId);
    if (!s?.ref) throw new Error("已经不在了");
    await plain(
      this.link.call({
        case: "startSession",
        value: create(StartSessionSchema, {
          requestId: crypto.randomUUID(),
          machineId: s.ref.machineId,
          envId: s.ref.envId,
          cwd: s.cwd,
          launcher: s.launcher,
          workspace: s.workspaceName,
          resumeAgentSessionId: s.ref.sessionId,
        }),
      }),
      MAYBE.resume,
    );
  }

  /** Interrupts a stalled session and asks it to continue (NudgeSession). */
  async nudgeSession(sessionId: string): Promise<void> {
    await this.sessionActionCall({ case: "nudgeSession", value: create(NudgeSessionSchema, { session: refOf(sessionId) }) });
  }

  /** Clears a session's trouble, optionally setting its interrupted Leader task to done/failed (ResolveTrouble). */
  async resolveTrouble(sessionId: string, taskState?: "done" | "failed"): Promise<void> {
    const mapped = taskState === "done" ? PTaskState.DONE : taskState === "failed" ? PTaskState.FAILED : PTaskState.UNSPECIFIED;
    await this.sessionActionCall({
      case: "resolveTrouble",
      value: create(ResolveTroubleSchema, { session: refOf(sessionId), taskState: mapped }),
    });
  }

  /** Moves a running terminal session to the headless runtime (MoveToHeadless, protocol §5.11). */
  async moveToHeadless(sessionId: string, options?: MoveToHeadlessOptions): Promise<void> {
    const maybe = "可能已经开始切到无头了，先看看会话状态";
    try {
      const reply = await this.link.callOnline({
        case: "moveToHeadless",
        value: create(MoveToHeadlessSchema, {
          session: refOf(sessionId),
          interrupt: Boolean(options?.interrupt),
          cancel: Boolean(options?.cancel),
        }),
      });
      if (reply.body.case !== "ok") throw new MaybeDoneError(maybe);
    } catch (error) {
      if (!(error instanceof HubError)) throw error;
      if (error.inFlight) throw new MaybeDoneError(maybe, { cause: error });
      if (error.code === "disconnected" || error.code === "timeout") {
        throw new Error(reasonOf(error), { cause: error });
      }
      if (error.message.trim()) throw new Error(error.message.trim(), { cause: error });
      throw new Error(reasonOf(error), { cause: error });
    }
  }

  markSeen(sessionId: string): void {
    this.link.call({ case: "markSeen", value: create(MarkSeenSchema, { session: refOf(sessionId) }) }).catch(() => undefined);
  }

  /**
   * Tells a project's Keeper; the hub starts one when it has none
   * (docs/protocol.md §5.7). Always on a computer, as the apps do: the
   * Keeper's, else where the project last ran (docs/layout.md 11.2).
   */
  async askKeeper(projectId: string, text: string, machineKey?: string, requestId: string = crypto.randomUUID()): Promise<string | undefined> {
    const project = this.fleet.projects.get(projectId);
    const canonicalProjectId = this.caps.ledger && project ? project.id : undefined;
    const inProject = [...this.fleet.sessions.values()].filter((s) =>
      this.caps.ledger
        ? canonicalProjectId
          ? s.projectId === canonicalProjectId
          : s.projectId === projectId || projectOf(s) === projectId
        : projectOf(s) === projectId,
    );
    const keeper = inProject.find((s) => s.role === SessionRole.KEEPER && s.hostStatus !== HostStatus.NOT_RUNNING);
    const last = [...inProject].sort((a, b) => Number(b.updatedAtMs - a.updatedAtMs))[0];
    const where = keeper ?? last;
    const view = this.snapshot.projects.find((p) => p.id === projectId);
    const locations = view?.locations ?? [];
    const key = machineKey?.startsWith("machine:") ? machineKey.slice("machine:".length) : machineKey;
    const loc = key
      ? locations.find((location) => machineScopeKey(location.machineId, location.envId) === key)
      : locations[0];
    const scopeKey = loc
      ? machineScopeKey(loc.machineId, loc.envId)
      : key ?? (where?.ref ? machineScopeKey(where.ref.machineId, where.ref.envId) : undefined);
    const slash = scopeKey?.indexOf("/") ?? -1;
    const scope = scopeKey && slash > 0 ? { key: scopeKey, machineId: scopeKey.slice(0, slash) } : undefined;
    const runtime = scope ? runtimeForScope(this.snapshot.envs, scope) : undefined;
    if (!keeper && !runtime) throw new Error(RUNTIME_DISABLED_MESSAGE);
    const reply = await plain(
      this.link.call({
        case: "askKeeper",
        value: create(AskKeeperSchema, {
          requestId,
          project: where?.workspaceName || project?.name || projectId,
          ...(canonicalProjectId ? { projectId: canonicalProjectId } : {}),
          machineId: runtime?.machineId ?? "",
          envId: runtime?.envId ?? "",
          cwd: keeper ? "" : (loc?.dir ?? last?.cwd ?? ""),
          text,
        }),
      }, KEEPER_TIMEOUT),
      MAYBE.keeper,
    );
    // The Keeper it went to, a new one too: kept until the fleet says so, so it can be opened right away.
    return reply.body.case === "keeperReply" && reply.body.value.keeper ? this.remember(reply.body.value.keeper) : undefined;
  }

  // --- Transport: ledger, projects and Fire Keeper (L3) ----------------------

  watchLedger(projectId: string): () => void {
    const count = (this.ledgerFollows.get(projectId) ?? 0) + 1;
    this.ledgerFollows.set(projectId, count);
    if (count === 1) {
      if (this.link.getStatus().kind === "online" && this.caps.ledger) {
        void this.subscribeAndFetchLedger(projectId);
      }
      this.changed();
    }
    let done = false;
    return () => {
      if (done) return;
      done = true;
      const cur = this.ledgerFollows.get(projectId) ?? 0;
      if (cur > 1) {
        this.ledgerFollows.set(projectId, cur - 1);
        return;
      }
      this.ledgerFollows.delete(projectId);
      if (this.caps.ledger) {
        this.link.notify({ case: "unsubscribe", value: create(UnsubscribeSchema, { topic: `ledger/${projectId}` }) });
      }
    };
  }

  async refreshLedger(projectId: string): Promise<void> {
    if (!this.caps.ledger) return;
    await this.subscribeAndFetchLedger(projectId);
  }

  loadMoreLedger(projectId: string): Promise<void> {
    const running = this.loadingMoreLedger.get(projectId);
    if (running) return running;
    const task = this.loadMoreLedgerOnce(projectId).finally(() => {
      this.loadingMoreLedger.delete(projectId);
    });
    this.loadingMoreLedger.set(projectId, task);
    return task;
  }

  private async loadMoreLedgerOnce(projectId: string): Promise<void> {
    const cur = this.ledgers.get(projectId);
    const oldest = cur?.entries.at(-1);
    if (!cur?.moreBefore || !oldest) return;
    let reply: Envelope;
    try {
      reply = await this.link.call({
        case: "ledgerPage",
        value: create(LedgerPageSchema, { projectId, beforeId: oldest.id, limit: LEDGER_PAGE_LIMIT }),
      });
    } catch (e) {
      if (e instanceof HubError && e.inFlight) throw new Error(CODE[e.code] ?? reasonOf(e), { cause: e });
      throw errorOf(e);
    }
    if (reply.body.case === "ledgerPageReply") {
      this.ledgers.set(projectId, applyLedgerPage(this.ledgers.get(projectId) ?? EMPTY_LEDGER, reply.body.value, true, Date.now()));
      this.changed();
    }
  }

  async addLedgerEntry(projectId: string, text: string): Promise<LedgerEntry> {
    const reply = await plain(
      this.link.call({ case: "addLedgerEntry", value: create(AddLedgerEntrySchema, { projectId, text }) }),
      MAYBE.done,
    );
    if (reply.body.case !== "ledgerEntry") throw new Error("Firelink 没有返回这条流水");
    const entry = reply.body.value;
    this.ledgers.set(projectId, applyAddedEntry(this.ledgers.get(projectId) ?? EMPTY_LEDGER, entry, Date.now()));
    this.changed();
    return mapLedgerEntry(entry);
  }

  async saveLedgerNote(projectId: string, note: SaveLedgerNoteInput): Promise<LedgerNote> {
    let reply: Envelope;
    try {
      reply = await this.link.call({
        case: "saveLedgerNote",
        value: create(SaveLedgerNoteSchema, {
          projectId,
          note: create(LedgerNoteSchema, {
            id: note.id ?? "",
            projectId,
            kind: PROTO_NOTE_KIND[note.kind],
            title: note.title,
            body: note.body,
            reviewed: note.reviewed,
            rev: BigInt(note.rev ?? 0),
            deleted: Boolean(note.deleted),
          }),
        }),
      });
    } catch (e) {
      if (e instanceof HubError && e.code === "conflict") throw new ConflictError("这条沉淀刚被别处改过", { cause: e });
      if (e instanceof HubError && e.inFlight) throw new MaybeDoneError(MAYBE.done, { cause: e });
      throw new Error(reasonOf(e), { cause: e });
    }
    if (reply.body.case !== "ledgerNote") throw new Error("Firelink 没有返回这条沉淀");
    const saved = reply.body.value;
    this.ledgers.set(projectId, applySavedNote(this.ledgers.get(projectId) ?? EMPTY_LEDGER, saved, Date.now()));
    this.changed();
    return mapLedgerNote(saved);
  }

  async fetchLedgerNotes(projectId: string): Promise<LedgerNote[]> {
    let reply: Envelope;
    try {
      reply = await this.link.call({ case: "ledgerNotes", value: create(LedgerNotesSchema, { projectId }) });
    } catch (e) {
      if (e instanceof HubError && e.inFlight) throw new Error(CODE[e.code] ?? reasonOf(e), { cause: e });
      throw errorOf(e);
    }
    if (reply.body.case !== "ledgerNotesReply") return [];
    const next = applyLedgerNotes(this.ledgers.get(projectId) ?? EMPTY_LEDGER, reply.body.value, Date.now());
    this.ledgers.set(projectId, next);
    this.changed();
    return next.notes;
  }

  async renameProject(projectId: string, name: string): Promise<ProjectView> {
    const reply = await plain(
      this.link.call({ case: "renameProject", value: create(RenameProjectSchema, { projectId, name }) }),
      MAYBE.done,
    );
    if (reply.body.case !== "project") throw new Error("Firelink 没有返回改名结果");
    const projects = new Map(this.fleet.projects);
    projects.set(reply.body.value.id, reply.body.value);
    this.fleet = { ...this.fleet, projects };
    this.changed();
    return projectView(reply.body.value, this.fleet, this.pinnedOverrides.get(reply.body.value.id));
  }

  async browseFolders(input: BrowseFoldersInput): Promise<FolderListView> {
    if (this.link.getStatus().kind !== "online") throw new Error(mapBrowseFoldersHubError("disconnected"));
    if (!this.caps.addProject || this.role !== "owner") throw new Error(mapBrowseFoldersHubError("unsupported"));
    try {
      const reply = await this.link.callOnline({
        case: "browseFolders",
        value: create(BrowseFoldersSchema, {
          machineId: input.machineId,
          envId: input.envId,
          path: input.path ?? "",
          query: input.query ?? "",
          limit: input.limit ?? 50,
        }),
      });
      if (reply.body.case !== "folderList") throw new Error(mapBrowseFoldersHubError("internal"));
      return folderListView(reply.body.value);
    } catch (error) {
      if (error instanceof HubError) {
        throw new Error(mapBrowseFoldersHubError(error.code, error.message), { cause: error });
      }
      throw error instanceof Error ? error : new Error(mapBrowseFoldersHubError("internal", String(error)));
    }
  }

  async addProject(input: AddProjectInput): Promise<ProjectView> {
    if (this.link.getStatus().kind !== "online") throw new Error(mapAddProjectHubError("disconnected"));
    if (!this.caps.addProject || this.role !== "owner") throw new Error(mapAddProjectHubError("unsupported"));
    let reply: Envelope;
    try {
      reply = await this.link.callOnline({
        case: "addProject",
        value: create(AddProjectSchema, {
          machineId: input.machineId,
          envId: input.envId,
          dir: input.dir,
        }),
      });
    } catch (error) {
      if (error instanceof HubError) {
        if (error.inFlight || error.code === "timeout") {
          throw new MaybeDoneError(ADD_PROJECT_MAYBE, { cause: error });
        }
        throw new Error(mapAddProjectHubError(error.code, error.message), { cause: error });
      }
      throw error;
    }
    if (reply.body.case !== "project") throw new MaybeDoneError(ADD_PROJECT_MAYBE);
    const projects = new Map(this.fleet.projects);
    projects.set(reply.body.value.id, reply.body.value);
    this.fleet = { ...this.fleet, projects };
    // Publish immediately so opening the added project's Keeper view finds it in snapshot right away.
    this.flushSnapshot();
    return projectView(reply.body.value, this.fleet, this.pinnedOverrides.get(reply.body.value.id));
  }

  async removeProject(projectId: string): Promise<void> {
    if (this.link.getStatus().kind !== "online") throw new Error(mapRemoveProjectHubError("disconnected"));
    if (this.role !== "owner") throw new Error(mapRemoveProjectHubError("forbidden"));
    if (!this.caps.ledger || !this.caps.removeProject) throw new Error(mapRemoveProjectHubError("unsupported"));
    let reply: Envelope;
    try {
      reply = await this.link.callOnline({
        case: "removeProject",
        value: create(RemoveProjectSchema, { projectId }),
      });
    } catch (error) {
      if (error instanceof HubError) {
        if (error.inFlight || error.code === "timeout") {
          throw new MaybeDoneError(REMOVE_PROJECT_MAYBE, { cause: error });
        }
        throw new Error(mapRemoveProjectHubError(error.code, error.message), { cause: error });
      }
      throw error;
    }
    if (reply.body.case !== "ok") throw new MaybeDoneError(REMOVE_PROJECT_MAYBE);
    if (!this.fleet.projects.has(projectId)) return;
    const projects = new Map(this.fleet.projects);
    projects.delete(projectId);
    this.fleet = { ...this.fleet, projects };
    this.pinnedOverrides.delete(projectId);
    this.flushSnapshot();
  }

  async mergeProjects(sourceId: string, targetId: string): Promise<ProjectView> {
    const reply = await plain(
      this.link.call({ case: "mergeProjects", value: create(MergeProjectsSchema, { sourceId, targetId }) }),
      MAYBE.done,
    );
    if (reply.body.case !== "project") throw new Error("Firelink 没有返回合并结果");
    const projects = new Map(this.fleet.projects);
    projects.delete(sourceId);
    projects.set(reply.body.value.id, reply.body.value);
    this.fleet = { ...this.fleet, projects };
    this.changed();
    return projectView(reply.body.value, this.fleet, this.pinnedOverrides.get(reply.body.value.id));
  }

  setProjectPinned(projectId: string, pinned: boolean): void {
    this.pinnedOverrides.set(projectId, pinned);
    savePinnedOverrides(this.pinnedKey, this.pinnedOverrides);
    this.changed();
  }

  async listLaunchersInfo(machineId: string, envId: string): Promise<LauncherListResult> {
    let reply: Envelope;
    try {
      reply = await this.link.call({ case: "listLaunchers", value: create(ListLaunchersSchema, { machineId, envId }) });
    } catch (e) {
      if (e instanceof HubError && e.inFlight) throw new Error(CODE[e.code] ?? reasonOf(e), { cause: e });
      throw errorOf(e);
    }
    if (reply.body.case !== "launcherList") return { launchers: [], takesFiles: false };
    return {
      launchers: reply.body.value.launchers.map((l) => ({
        name: l.name,
        agent: l.agent,
        ...(l.description ? { description: l.description } : {}),
      })),
      takesFiles: reply.body.value.takesFiles,
    };
  }

  async listLaunchers(machineId: string, envId: string): Promise<LauncherOption[]> {
    const info = await this.listLaunchersInfo(machineId, envId);
    return info.launchers;
  }

  startFireKeeper(input: { machineId: string; envId: string; launcher: string; cwd?: string }): Promise<SessionView> {
    return this.launchSession(input, SessionRole.FIRE_KEEPER);
  }

  async swapFireKeeper(input: FireKeeperSwapRequest): Promise<void> {
    const { previous, handoff, ...target } = input;
    await plain(this.link.call({
      case: "swapFireKeeper",
      value: create(SwapFireKeeperSchema, {
        ...target,
        previous: create(SessionRefSchema, refParts(previous)),
        handoff: {
          wait: FireKeeperSwapHandoff.WAIT,
          interrupt: FireKeeperSwapHandoff.INTERRUPT,
          skip: FireKeeperSwapHandoff.SKIP,
        }[handoff],
      }),
    }), "可能已经开始换 agent，请查看当前进度");
  }

  startSession(input: StartSessionInput): Promise<SessionView> {
    return this.launchSession(input, SessionRole.UNSPECIFIED);
  }

  startLeader(input: StartLeaderInput): Promise<SessionView> {
    if (this.role !== "owner" || !this.caps.userLeaders) {
      return Promise.reject(new Error("这台 Firelink 还不支持直接开 Leader"));
    }
    if (input.taskId && !this.caps.taskGroups) return Promise.reject(new Error("task_groups"));
    return this.launchSession(input, SessionRole.LEADER);
  }

  async finish(input: FinishInput): Promise<string[]> {
    if (this.role !== "owner" || !this.caps.taskGroups) throw new Error("这台 Firelink 还不支持完成任务");
    const maybe = "可能已经完成了，先看看任务状态";
    const reply = await plain(
      this.link.call({
        case: "finish",
        value: create(FinishSchema, {
          requestId: input.requestId,
          session: input.sessionId ? refOf(input.sessionId) : undefined,
          taskId: input.taskId ?? "",
          confirm: input.confirm ?? false,
        }),
      }, KEEPER_TIMEOUT),
      maybe,
    );
    if (reply.body.case !== "finishResult") throw new MaybeDoneError(maybe);
    return reply.body.value.running.map((ref) => sessionKey(ref));
  }

  async startWorker(input: StartWorkerInput): Promise<SessionView> {
    if (this.role !== "owner" || !this.caps.userWorkers) throw new Error("这台 Firelink 还不支持直接开 Worker");
    const { machineId, envId, sessionId } = refParts(input.parentId);
    if (!machineId || !envId || !sessionId) throw new Error("选择上级 Leader");
    return this.launchSession({ ...input, machineId, envId, launcher: input.launcher ?? "" }, SessionRole.WORKER, sessionId);
  }

  async resolveWorktree(sessionId: string, action: "keep" | "delete", force = false): Promise<WorktreeResultView> {
    if (this.role !== "owner" || !this.caps.userLeaders) {
      throw new Error("这台 Firelink 还不支持处理 worktree");
    }
    const maybe = "可能已经处理了，稍等看看 worktree 状态";
    try {
      const reply = await this.link.callOnline({
        case: "resolveWorktree",
        value: create(ResolveWorktreeSchema, {
          session: refOf(sessionId),
          action: action === "delete" ? WorktreeAction.DELETE : WorktreeAction.KEEP,
          force,
        }),
      }, WORKTREE_RESOLVE_TIMEOUT);
      if (reply.body.case !== "worktreeResult") throw new MaybeDoneError(maybe);
      const r = reply.body.value;
      return {
        done: r.done,
        uncommittedFiles: r.uncommittedFiles,
        unmergedCommits: r.unmergedCommits,
        branchKept: r.branchKept,
      };
    } catch (error) {
      if (error instanceof MaybeDoneError) throw error;
      if (!(error instanceof HubError)) throw error;
      if (error.inFlight) throw new MaybeDoneError(maybe, { cause: error });
      if (error.code === "busy") throw new Error("会话还在运行，结束后才能处理 worktree", { cause: error });
      if (error.code === "env_offline") throw new Error("那台电脑离线了", { cause: error });
      if (error.code === "disconnected" || error.code === "timeout") {
        throw new Error(reasonOf(error), { cause: error });
      }
      if (error.message.trim()) throw new Error(error.message.trim(), { cause: error });
      throw new Error(reasonOf(error), { cause: error });
    }
  }

  private envSupportsWorktrees(machineId: string, envId: string): boolean {
    const direct = this.fleet.envs.get(`${machineId}/${envId}`);
    if (direct) return direct.caps.includes("worktrees");
    // When fleet lists envs on this machine, also check the scope's runtime env.
    const scope = machineScopeKey(machineId, envId);
    for (const env of this.fleet.envs.values()) {
      if (env.machineId === machineId && env.hostKind === "runtime" && machineScopeKey(env.machineId, env.envId) === scope) {
        return env.caps.includes("worktrees");
      }
    }
    return false;
  }

  private async launchSession(
    input: Partial<StartLeaderInput> & { machineId: string; envId: string; launcher: string; cwd?: string },
    role: SessionRole,
    parentSessionId = "",
  ): Promise<SessionView> {
    if (input.worktree) {
      if (this.role !== "owner" || !this.caps.userLeaders) {
        throw new Error("这台 Firelink 还不支持新开 worktree");
      }
      if (!this.envSupportsWorktrees(input.machineId, input.envId)) {
        throw new Error("这个运行时环境还不支持新开 worktree");
      }
    }
    let reply: Envelope;
    try {
      reply = await this.link.call(
        {
          case: "startSession",
          value: create(StartSessionSchema, {
            requestId: input.requestId ?? crypto.randomUUID(),
            machineId: input.machineId,
            envId: input.envId,
            launcher: input.launcher,
            cwd: input.cwd ?? "",
            role,
            prompt: input.prompt ?? "",
            model: input.model ?? "",
            effort: input.effort ?? "",
            permissionMode: input.permissionMode ?? "",
            sandboxMode: input.sandboxMode ?? "",
            parentSessionId,
            taskId: role === SessionRole.LEADER ? input.taskId ?? "" : "",
            taskTitle: role === SessionRole.LEADER || role === SessionRole.WORKER ? (input.title ?? "") : "",
            attachments: (input.attachments ?? []).map((file) =>
              create(AttachmentSchema, {
                blobId: file.blobId,
                name: file.name,
                mime: file.mime,
                size: BigInt(file.size),
              }),
            ),
            worktree: input.worktree
              ? create(WorktreeRequestSchema, {
                  branch: input.worktree.branch,
                  base: input.worktree.base ?? "",
                })
              : undefined,
          }),
        },
        input.worktree ? WORKTREE_START_TIMEOUT : KEEPER_TIMEOUT,
      );
    } catch (e) {
      if (role === SessionRole.FIRE_KEEPER && e instanceof HubError && e.code === "conflict") throw new ConflictError("Fire Keeper 已经在运行了", { cause: e });
      if (e instanceof HubError && e.inFlight) throw new MaybeDoneError("可能已经在开启了，稍等看看对话", { cause: e });
      if (e instanceof HubError && (e.code === "invalid" || e.code === "unsupported" || e.code === "forbidden") && e.message.trim()) {
        throw new Error(e.message.trim(), { cause: e });
      }
      throw errorOf(e);
    }
    if (reply.body.case !== "sessionSummary") throw new Error("Firelink 没有返回开启结果");
    const sum = reply.body.value;
    const key = sessionKey(sum.ref);
    if (key && role !== SessionRole.FIRE_KEEPER) {
      this.startingSessions.add(key);
    }
    this.remember(sum);
    const view = sessionView(sum, this.fleet, Date.now(), this.caps.ledger);
    if (key && this.startingSessions.has(key) && !view.ended && !sum.lastText.trim()) {
      return { ...view, starting: true };
    }
    return view;
  }

  /** A session the hub just answered with, put in the fleet before its FleetUpdate arrives; its key. */
  private remember(sum: SessionSummary): string | undefined {
    const key = sessionKey(sum.ref);
    if (!key) return undefined;
    if (!this.fleet.sessions.has(key)) {
      const sessions = new Map(this.fleet.sessions);
      sessions.set(key, sum);
      this.fleet = { ...this.fleet, sessions };
      this.changed();
    }
    return key;
  }

  async confirmHandoff(handoffId: string): Promise<HandoffView> {
    const reply = await plain(
      this.link.call({ case: "confirmHandoff", value: create(ConfirmHandoffSchema, { handoffId }) }, KEEPER_TIMEOUT),
      MAYBE.handoff,
    );
    if (reply.body.case !== "handoff") throw new Error("Firelink 没有返回转交结果");
    const updated = reply.body.value;
    // Reflect the updated handoff immediately on the Fire Keeper summary until FleetUpdate arrives.
    const sessions = new Map(this.fleet.sessions);
    let touched = false;
    for (const [key, sum] of sessions) {
      const idx = sum.handoffs.findIndex((h) => h.id === updated.id);
      if (idx >= 0) {
        const nextHandoffs = sum.handoffs.map((h, i) => (i === idx ? updated : h));
        sessions.set(key, { ...sum, handoffs: nextHandoffs });
        touched = true;
        break;
      }
    }
    if (touched) {
      this.fleet = { ...this.fleet, sessions };
      this.changed();
    }
    return handoffView(updated);
  }

  async updateMachine(machineId: string): Promise<{ build: number; message: string }> {
    if (this.role !== "owner") throw new Error("只有 owner 设备可以更新电脑");
    const maybe = "可能已开始更新，先看看电脑的版本";
    const reply = await plain(this.link.callOnline({ case: "updateMachine", value: create(UpdateMachineSchema, { machineId }) }), maybe);
    if (reply.body.case !== "updateStarted") throw new MaybeDoneError(maybe);
    return { build: Number(reply.body.value.build), message: reply.body.value.message };
  }

  async moveCard(sessionId: string, columnId: string): Promise<void> {
    if (this.role === "readonly") throw new Error("这台设备不能移卡片");
    const session = this.summary(sessionId);
    if (!session) throw new Error("会话已经不在了");
    const { machineId, envId } = refParts(sessionId);
    const env = this.fleet.envs.get(`${machineId}/${envId}`);
    if (!columnId || !env?.caps.includes("board") || session.boardColumn === columnId ||
      !env.board?.columns.some((column) => column.id === columnId && column.droppable)) throw new Error("不能移到这一列");
    await this.sessionActionCall(
      { case: "moveCard", value: create(MoveCardSchema, { session: refOf(sessionId), column: columnId }) },
      "可能已经移过去了，先看看看板",
    );
  }

  async saveDraft(sessionId: string, text: string, at: number): Promise<void> {
    if (this.role === "readonly" || this.draftsUnsupported) throw new Error("这台设备不能同步草稿");
    try {
      const reply = await this.link.callOnline({
        case: "saveDraft", value: create(SaveDraftSchema, { session: refOf(sessionId), text, editedAtMs: BigInt(at) }),
      });
      if (reply.body.case !== "ok") throw new Error("Firelink 没有确认草稿");
    } catch (error) {
      // SaveDraft is a baseline request with no Welcome capability. An older hub can explicitly decline it.
      if (error instanceof HubError && error.code === "unsupported") {
        this.draftsUnsupported = true;
        this.drafts.pause();
      }
      throw error;
    }
  }

  canForwardPorts(session: SessionView): boolean {
    return canForwardPorts(session, this.snapshot);
  }

  private async writePersona(family: string, method: "PUT" | "DELETE", body?: Blob): Promise<Response> {
    if (this.role !== "owner") throw new Error(personaHttpError(403));
    if (!isValidPersonaFamily(family)) throw new Error("人设家族无效");
    const writer = this.opts.personaWriter;
    if (!this.personaWriteAvailable) throw new Error("请从该空间自己的网页地址打开后再更换头像");
    const http = this.opts.fetch ?? globalThis.fetch;
    try {
      if (writer) return await (body ? writer(family, method, body) : writer(family, method));
      return await http(`/v1/personas/${family}`, {
        method,
        credentials: "same-origin",
        ...(body ? { headers: { "Content-Type": body.type || "image/jpeg" }, body } : {}),
      });
    } catch (error) {
      throw new Error("连不上 Firelink，再试一次", { cause: error });
    }
  }

  async setPersona(family: string, blob: Blob): Promise<void> {
    if (blob.size > MAX_AVATAR_BYTES) throw new Error(personaHttpError(413));
    if (blob.size === 0) throw new Error("图片没有内容");
    const before = this.fleet.personas.get(family);
    const res = await this.writePersona(family, "PUT", blob);
    if (!res.ok) throw new Error(personaHttpError(res.status));
    let body: { image_id?: string; mime?: string; size?: number; updated_at_ms?: number } | null = null;
    try {
      body = (await res.json()) as { image_id?: string; mime?: string; size?: number; updated_at_ms?: number };
    } catch {
      body = null;
    }
    if (typeof body?.image_id === "string" && body.image_id && !this.stopped && this.fleet.personas.get(family) === before) {
      const personas = new Map(this.fleet.personas);
      personas.set(
        family,
        create(PersonaSchema, {
          family,
          imageId: body.image_id,
          mime: typeof body.mime === "string" ? body.mime : blob.type || "image/jpeg",
          size: BigInt(typeof body.size === "number" && Number.isSafeInteger(body.size) ? body.size : blob.size),
          updatedAtMs: BigInt(typeof body.updated_at_ms === "number" && Number.isSafeInteger(body.updated_at_ms) ? body.updated_at_ms : Date.now()),
        }),
      );
      this.fleet = { ...this.fleet, personas };
      this.prunePersonaMediaCache(new Set([family]));
      this.changed();
    }
  }

  async deletePersona(family: string): Promise<void> {
    const before = this.fleet.personas.get(family);
    const res = await this.writePersona(family, "DELETE");
    if (!res.ok && res.status !== 404) throw new Error(personaHttpError(res.status));
    if (before && !this.stopped && this.fleet.personas.get(family) === before) {
      const personas = new Map(this.fleet.personas);
      personas.delete(family);
      this.fleet = { ...this.fleet, personas };
      this.prunePersonaMediaCache(new Set([family]));
      this.changed();
    }
  }

  uploadFireKeeperAvatar(blob: Blob): Promise<void> {
    return this.setPersona(FIRE_KEEPER_FAMILY, blob);
  }

  deleteFireKeeperAvatar(): Promise<void> {
    return this.deletePersona(FIRE_KEEPER_FAMILY);
  }

  // --- Transport: machine plugins (docs/protocol.md §11.13, docs/layout.md §12.8) ---

  watchPlugins(): () => void {
    this.pluginWatchCount++;
    if (this.pluginWatchCount === 1 && this.link.getStatus().kind === "online" && this.caps.plugins && this.role === "owner") {
      void this.subscribePlugins();
    }
    let done = false;
    return () => {
      if (done) return;
      done = true;
      this.pluginWatchCount = Math.max(0, this.pluginWatchCount - 1);
      if (this.pluginWatchCount === 0) {
        this.link.notify({ case: "unsubscribe", value: create(UnsubscribeSchema, { topic: "plugins" }) });
      }
    };
  }

  async refreshPluginState(machineId: string): Promise<PluginMachineStateView> {
    const reply = await this.pluginCall(
      create(PluginRequestSchema, { ...pluginRequestTarget(machineId), action: { case: "state", value: create(PluginGetStateSchema) } }),
      false,
    );
    if (reply.body.case !== "pluginState") throw new Error("Firelink 返回的数据格式不对");
    const mapped = mapPluginState(reply.body.value);
    this.pluginStates = applyPluginState(this.pluginStates, mapped);
    this.changed();
    return this.pluginStates[mapped.machineId] ?? mapped;
  }

  async listAvailablePlugins(machineId: string, source: string): Promise<PluginManifestView[]> {
    const reply = await this.pluginCall(
      create(PluginRequestSchema, { ...pluginRequestTarget(machineId), action: { case: "available", value: create(PluginListAvailableSchema, { source }) } }),
      false,
    );
    if (reply.body.case !== "pluginReply" || reply.body.value.result.case !== "available") {
      throw new Error("Firelink 返回的数据格式不对");
    }
    return reply.body.value.result.value.plugins.map(mapPluginManifest);
  }

  async installPlugin(
    machineId: string,
    pluginId: string,
    source: string,
    confirmationToken = "",
  ): Promise<PluginChangeResult> {
    const reply = await this.pluginCall(
      create(PluginRequestSchema, {
        ...pluginRequestTarget(machineId),
        action: { case: "install", value: create(PluginInstallSchema, { pluginId, source, confirmationToken }) },
      }),
      confirmationToken !== "",
    );
    if (reply.body.case !== "pluginReply") throw new Error("Firelink 返回的数据格式不对");
    if (reply.body.value.result.case === "approval") {
      return { kind: "approval", approval: mapPluginApproval(reply.body.value.result.value) };
    }
    return { kind: "done" };
  }

  async upgradePlugin(machineId: string, pluginId: string, confirmationToken = ""): Promise<PluginChangeResult> {
    const reply = await this.pluginCall(
      create(PluginRequestSchema, {
        ...pluginRequestTarget(machineId),
        action: { case: "upgrade", value: create(PluginUpgradeSchema, { pluginId, confirmationToken }) },
      }),
      true,
    );
    if (reply.body.case !== "pluginReply") throw new Error("Firelink 返回的数据格式不对");
    if (reply.body.value.result.case === "approval") {
      return { kind: "approval", approval: mapPluginApproval(reply.body.value.result.value) };
    }
    return { kind: "done" };
  }

  async removePlugin(machineId: string, pluginId: string, purge: boolean): Promise<void> {
    await this.pluginCall(
      create(PluginRequestSchema, { ...pluginRequestTarget(machineId), action: { case: "remove", value: create(PluginRemoveSchema, { pluginId, purge }) } }),
      true,
    );
  }

  async setPluginConfig(machineId: string, pluginId: string, name: string, value: string): Promise<void> {
    await this.pluginCall(
      create(PluginRequestSchema, {
        ...pluginRequestTarget(machineId),
        action: { case: "setConfig", value: create(PluginSetConfigSchema, { pluginId, name, value }) },
      }),
      true,
    );
  }

  async setPluginSecret(machineId: string, pluginId: string, name: string, secretBytes: Uint8Array): Promise<boolean> {
    const copy = new Uint8Array(secretBytes);
    try {
      const reply = await this.pluginCall(
        create(PluginRequestSchema, {
          ...pluginRequestTarget(machineId),
          action: { case: "setSecret", value: create(PluginSetSecretSchema, { pluginId, name, value: copy }) },
        }),
        true,
      );
      if (reply.body.case === "pluginReply" && reply.body.value.result.case === "secretStatus") {
        return reply.body.value.result.value.set;
      }
      return true;
    } finally {
      // Clear both caller's buffer and the copy in memory immediately (ui-guidelines 6.5).
      wipeBytes(copy);
      wipeBytes(secretBytes);
    }
  }

  async addPluginSource(machineId: string, source: PluginSourceView): Promise<void> {
    await this.pluginCall(
      create(PluginRequestSchema, {
        ...pluginRequestTarget(machineId),
        action: { case: "addSource", value: create(PluginAddSourceSchema, { source: toProtoPluginSource(source) }) },
      }),
      true,
    );
  }

  async removePluginSource(machineId: string, source: string): Promise<void> {
    await this.pluginCall(
      create(PluginRequestSchema, {
        ...pluginRequestTarget(machineId),
        action: { case: "removeSource", value: create(PluginRemoveSourceSchema, { source }) },
      }),
      true,
    );
  }

  async decideHubPlugin(id: string, approve: boolean): Promise<void> {
    try {
      await this.link.call({ case: "hubPluginDecide", value: create(HubPluginDecideSchema, { id, approve }) }, PLUGIN_TIMEOUT);
      this.pluginApprovals = removeHubPluginApproval(this.pluginApprovals, id);
      this.changed();
    } catch (e) {
      if (e instanceof HubError) {
        if (e.code === "expired") {
          this.pluginApprovals = removeHubPluginApproval(this.pluginApprovals, id);
          this.changed();
          throw new HubPluginDecideLostError("已在别的设备上处理", { cause: e });
        }
        if (e.inFlight || e.code === "timeout") {
          throw new MaybeDoneError(MAYBE.pluginApproval, { cause: e });
        }
        throw new Error(formatPluginError(e.code, e.message), { cause: e });
      }
      throw e instanceof Error ? e : new Error(String(e));
    }
  }

  async listPluginAudit(beforeId = 0, limit = PLUGIN_AUDIT_PAGE_LIMIT): Promise<PluginAuditPageView> {
    try {
      const reply = await this.link.call(
        { case: "pluginAudit", value: create(PluginAuditSchema, { beforeId: BigInt(beforeId), limit }) },
        PLUGIN_TIMEOUT,
      );
      if (reply.body.case !== "pluginAuditPage") throw new Error("Firelink 返回的数据格式不对");
      return mapPluginAuditPage(reply.body.value);
    } catch (e) {
      if (e instanceof HubError) throw new Error(formatPluginError(e.code, e.message), { cause: e });
      throw e instanceof Error ? e : new Error(String(e));
    }
  }

  private async pluginCall(request: PluginRequest, mutates: boolean): Promise<Envelope> {
    try {
      return await this.link.call({ case: "pluginRequest", value: request }, PLUGIN_TIMEOUT);
    } catch (e) {
      if (e instanceof HubError) {
        if (e.code === "expired") {
          throw new PluginApprovalExpiredError("expired", formatPluginError(e.code, e.message), { cause: e });
        }
        if (e.code === "prompt_changed") {
          throw new PluginApprovalExpiredError("changed", formatPluginError(e.code, e.message), { cause: e });
        }
        if (mutates && (e.inFlight || e.code === "timeout")) {
          throw new MaybeDoneError(MAYBE.plugin, { cause: e });
        }
        throw new Error(formatPluginError(e.code, e.message), { cause: e });
      }
      throw e instanceof Error ? e : new Error(String(e));
    }
  }

  private async subscribePlugins(): Promise<void> {
    try {
      await this.link.call({ case: "subscribe", value: create(SubscribeSchema, { topic: "plugins" }) });
    } catch {
      // The next connection subscribes again when the Plugins page stays open.
    }
  }

  private async syncPluginApprovals(): Promise<void> {
    if (this.role !== "owner" || !this.caps.hubPlugins || !this.visible()) return;
    if (this.link.getStatus().kind !== "online") return;
    try {
      await this.link.call({ case: "subscribe", value: create(SubscribeSchema, { topic: "plugin_approvals" }) });
      this.pluginApprovalSubscribed = true;
      const reply = await this.link.call({ case: "hubPluginApprovals", value: create(HubPluginApprovalsSchema) });
      if (reply.body.case === "hubPluginApprovalPage") {
        this.pluginApprovals = replaceHubPluginApprovals(reply.body.value.approvals.map(mapHubPluginToolApproval));
        this.changed();
      }
    } catch {
      // The next connection or visibility return fetches again.
    }
  }

  private unsubscribePluginApprovals(): void {
    if (!this.pluginApprovalSubscribed) return;
    this.pluginApprovalSubscribed = false;
    this.link.notify({ case: "unsubscribe", value: create(UnsubscribeSchema, { topic: "plugin_approvals" }) });
  }

  // --- the hub's side ------------------------------------------------------------

  private summary(key: string): SessionSummary | undefined {
    return this.fleet.sessions.get(key);
  }

  private visible(): boolean {
    if (this.opts.visible) return this.opts.visible();
    return typeof document === "undefined" || document.visibilityState === "visible";
  }

  private status(status: LinkStatus) {
    if (status.kind !== "online") this.drafts.pause();
    if (status.kind !== "online" && (this.caps.pairRequests || this.pairRequests.length)) {
      this.caps = { ...this.caps, pairRequests: undefined };
      this.pairRequests = [];
      this.changed();
    }
    // Under 5 s the link says connecting, and the screens keep quiet (docs/protocol.md §3.2).
    const connected = status.kind === "online" || status.kind === "connecting";
    if (status.kind === "rejected") this.opts.onRejected?.(status.code);
    if (connected !== this.connected) {
      this.connected = connected;
      this.changed();
    }
  }

  private async subscribeFleet(refreshSpaces: boolean) {
    const status = this.link.getStatus();
    if (status.kind !== "online") return;
    // Only legacy connections need a full snapshot to refresh relay state.
    const since = this.fleetResume || refreshSpaces ? 0n : this.fleet.rev;
    const fleetCursor = this.fleetResume ? this.fleet.cursor : undefined;
    try {
      const reply = await this.link.callOnline({ case: "subscribe", value: create(SubscribeSchema, { topic: "fleet", since, fleetCursor }) });
      if (this.link.getStatus() === status && reply.body.case === "fleetUpdate") this.applyFleet(reply.body.value);
    } catch {
      if (this.fleetResume && this.link.getStatus() === status) {
        setTimeout(() => {
          if (this.link.getStatus() === status) void this.subscribeFleet(refreshSpaces);
        }, 1_000);
      }
    }
  }

  private applyFleet(u: Parameters<typeof applyFleet>[1]) {
    if (this.fleetResume && !followsFleet(this.fleet, u)) {
      if (!this.repairingFleet) {
        this.repairingFleet = true;
        this.drafts.pause();
        void this.subscribeFleet(false);
      }
      return;
    }
    this.repairingFleet = false;
    const previous = this.fleet;
    const prevPersonas = this.fleet.personas;
    this.fleet = applyFleet(this.fleet, u);
    this.drafts.updateFleet((id) => {
      const session = this.summary(id);
      return session ? { draft: draftView(session.draft) } : undefined;
    }, this.link.getStatus().kind === "online" && this.role !== "readonly" && !this.draftsUnsupported);
    this.reconcileSessionEdits(previous);
    const touchedPersonas = new Set<string>();
    const deletedSessions = new Set<string>();
    if (u.full) {
      for (const fam of prevPersonas.keys()) touchedPersonas.add(fam);
      for (const key of previous.sessions.keys()) if (!this.fleet.sessions.has(key)) deletedSessions.add(key);
      for (const key of previous.projects.keys()) if (!this.fleet.projects.has(key)) this.ledgerFollows.delete(key);
    }
    for (const batch of [...u.replay, u]) {
      for (const p of batch.personas) touchedPersonas.add(p.family);
      for (const d of batch.deleted) {
        if (d.kind === "session" && !this.fleet.sessions.has(d.key)) deletedSessions.add(d.key);
        if (d.kind === "project" && !this.fleet.projects.has(d.key)) this.ledgerFollows.delete(d.key);
        if (d.kind === "persona") touchedPersonas.add(d.key);
      }
    }
    for (const key of deletedSessions) this.data.delete(key);
    if (touchedPersonas.size > 0) this.prunePersonaMediaCache(touchedPersonas);
    if (deletedSessions.size > 0) this.pruneSessionMediaCache(deletedSessions);
    this.changed();
  }

  /** Subscribes to ledger/<projectId> first, then fetches initial page (20) and notes (docs/layout.md 12.7). */
  private async subscribeAndFetchLedger(projectId: string): Promise<void> {
    const prev = this.ledgers.get(projectId) ?? EMPTY_LEDGER;
    this.ledgers.set(projectId, { ...prev, loading: true, error: undefined });
    this.changed();
    try {
      await this.link.call({ case: "subscribe", value: create(SubscribeSchema, { topic: `ledger/${projectId}` }) });
      if (!this.ledgerFollows.has(projectId)) return;
      await this.fetchLedgerInitial(projectId);
    } catch (e) {
      if (!this.ledgerFollows.has(projectId)) return;
      const cur = this.ledgers.get(projectId) ?? EMPTY_LEDGER;
      this.ledgers.set(projectId, { ...cur, loading: false, error: reasonOf(e) });
      this.changed();
    }
  }

  /** Refetches initial page (20) and notes without dropping cached items or open note editor drafts. */
  private async fetchLedgerInitial(projectId: string): Promise<void> {
    const [pageReply, notesReply] = await Promise.all([
      this.link.call({ case: "ledgerPage", value: create(LedgerPageSchema, { projectId, limit: LEDGER_PAGE_LIMIT }) }),
      this.link.call({ case: "ledgerNotes", value: create(LedgerNotesSchema, { projectId }) }),
    ]);
    if (!this.ledgerFollows.has(projectId)) return;
    const now = Date.now();
    let cur = this.ledgers.get(projectId) ?? EMPTY_LEDGER;
    if (pageReply.body.case === "ledgerPageReply") cur = applyLedgerPage(cur, pageReply.body.value, false, now);
    if (notesReply.body.case === "ledgerNotesReply") cur = applyLedgerNotes(cur, notesReply.body.value, now);
    this.ledgers.set(projectId, cur);
    this.changed();
  }

  /** Subscribes, from where the page is; a session just started may not be at the hub yet (iOS SessionModel). */
  private async subscribeSession(key: string) {
    for (let attempt = 0; attempt < 20; attempt++) {
      const follow = this.follows.get(key);
      if (!follow) return;
      try {
        for (let tries = 0; tries < 2; tries++) {
          const before = follow.snapshots;
          const from = resumePoint(this.data.get(key) ?? EMPTY_SESSION);
          await this.link.call({
            case: "subscribe",
            value: create(SubscribeSchema, { topic: `session/${key}`, lazyImages: true, since: from?.since ?? 0n, history: from?.history ?? "" }),
          });
          if (await this.snapshotCame(key, before)) {
            void this.fetchItems(key);
            return;
          }
        }
        return;
      } catch (e) {
        if (e instanceof HubError && e.code === "not_found" && attempt < 19) {
          await new Promise((resolve) => setTimeout(resolve, 1_000));
          continue;
        }
        return;
      }
    }
  }

  private async snapshotCame(key: string, before: number): Promise<boolean> {
    const deadline = Date.now() + SNAPSHOT_WAIT;
    while (Date.now() < deadline) {
      const follow = this.follows.get(key);
      if (!follow) return false;
      if (follow.snapshots > before) return true;
      await new Promise((resolve) => setTimeout(resolve, 100));
    }
    return false;
  }

  /**
   * The items of the turns shown, for their steps' details: the newest turns
   * first (those are on screen), up to `maxPages` pages per pass. When more
   * ranges remain after the budget is spent, `itemsCapped` stays true so
   * `loadEarlier` can page the rest on demand.
   */
  private async fetchItems(key: string, maxPages = ITEM_PAGES, throwOnError = false) {
    let pages = maxPages;
    const ranges = missingItems(this.data.get(key) ?? EMPTY_SESSION);
    let capped = false;
    for (let i = 0; i < ranges.length; i++) {
      const range = ranges[i]!;
      let from = range.from;
      while (from <= range.to) {
        if (pages <= 0) {
          capped = true;
          break;
        }
        pages--;
        let reply: Envelope;
        try {
          reply = await this.link.call({
            case: "itemsRequest",
            value: create(ItemsRequestSchema, { session: refOf(key), seqFrom: BigInt(from), seqTo: BigInt(range.to), lazyImages: true }),
          });
        } catch (e) {
          const cur = this.data.get(key);
          if (cur && this.follows.has(key)) {
            this.data.set(key, setItemsCapped(cur, true));
            this.changed();
          }
          if (throwOnError) {
            if (e instanceof HubError && e.inFlight) throw new Error(CODE[e.code] ?? reasonOf(e), { cause: e });
            throw new Error(reasonOf(e), { cause: e });
          }
          return;
        }
        if (reply.body.case !== "itemsPage" || !this.follows.has(key)) return;
        const items = reply.body.value.items;
        const last = items.at(-1);
        if (!last) break;
        this.data.set(key, addItems(this.data.get(key) ?? EMPTY_SESSION, items, false));
        this.changed();
        if (!reply.body.value.moreAfter) break;
        from = Number(last.seq) + 1;
        if (pages <= 0 && from <= range.to) {
          capped = true;
          break;
        }
      }
      if (capped) break;
      if (pages <= 0 && i < ranges.length - 1) {
        capped = true;
        break;
      }
    }
    const cur = this.data.get(key);
    if (cur && this.follows.has(key)) {
      const next = setItemsCapped(cur, capped);
      if (next !== cur) {
        this.data.set(key, next);
        this.changed();
      }
    }
  }

  /** Fills a hole in the items: everything after `after` (§6.2, §6.3). */
  private async fillGap(key: string, after: number) {
    try {
      const reply = await this.link.call({
        case: "itemsRequest",
        value: create(ItemsRequestSchema, { session: refOf(key), afterSeq: BigInt(after), limit: 500, lazyImages: true }),
      });
      if (reply.body.case !== "itemsPage") return;
      const page = reply.body.value;
      this.data.set(key, addItems(this.data.get(key) ?? EMPTY_SESSION, page.items));
      this.changed();
      const last = page.items.at(-1);
      if (page.moreAfter && last) void this.fillGap(key, Number(last.seq));
    } catch {
      // The next subscription picks up from the turns.
    }
  }

  private setFirelinkUpdate(update: HubUpdate | undefined) {
    this.firelinkUpdate = this.role === "owner" && update && update.build > 0n
      ? { build: Number(update.build), version: update.version }
      : undefined;
  }

  private event(env: Envelope) {
    this.heardAt = Date.now();
    const b = env.body;
    switch (b.case) {
      case "hubUpdate":
        this.setFirelinkUpdate(b.value);
        this.changed();
        return;
      case "pairRequestsUpdate": {
        if (!this.caps.pairRequests || this.role !== "owner") return;
        const pending = new Map<string, PairRequestView>();
        for (const request of b.value.pending) {
          if (request.requestId.trim() && !pending.has(request.requestId)) pending.set(request.requestId, mapPairRequest(request));
        }
        this.pairRequests = [...pending.values()];
        this.changed();
        return;
      }
      case "fireKeeperSwapStatus": {
        if (!this.caps.fireKeeperSwap || this.role !== "owner") return;
        const phase = SWAP_PHASES[b.value.phase];
        this.fireKeeperSwap = phase ? {
          phase,
          agent: (b.value.agent || undefined) as FireKeeperSwapView["agent"],
          handoffUnconfirmed: b.value.handoffUnconfirmed,
          problem: b.value.problem,
        } : undefined;
        this.changed();
        return;
      }
      case "fleetUpdate":
        this.applyFleet(b.value);
        return;
      case "sessionSnapshot": {
        const key = sessionKey(b.value.session);
        const follow = this.follows.get(key);
        if (!follow) return;
        // A rewritten transcript has new turns: its cards find their place again.
        if (b.value.rewritten) for (const ix of this.fleet.interactions.values()) if (sessionKey(ix.session) === key) this.placed.delete(ix.id);
        this.data.set(key, applySnapshot(this.data.get(key) ?? EMPTY_SESSION, b.value));
        follow.snapshots++;
        this.changed();
        return;
      }
      case "sessionItems": {
        const key = sessionKey(b.value.session);
        if (!this.follows.has(key)) return;
        const { data, gapAfter } = applyItems(this.data.get(key) ?? EMPTY_SESSION, b.value);
        this.data.set(key, data);
        if (gapAfter !== undefined) void this.fillGap(key, gapAfter);
        this.changed();
        return;
      }
      case "turnUpdate": {
        const key = sessionKey(b.value.session);
        if (!this.follows.has(key)) return;
        this.data.set(key, applyTurns(this.data.get(key) ?? EMPTY_SESSION, b.value.turns));
        this.changed();
        return;
      }
      case "liveTail": {
        const key = sessionKey(b.value.session);
        if (!this.follows.has(key)) return;
        this.data.set(key, applyLive(this.data.get(key) ?? EMPTY_SESSION, b.value));
        this.changed();
        return;
      }
      case "ledgerUpdate": {
        const u = b.value;
        const { state, needRefetch, mergedInto } = applyLedgerUpdate(this.ledgers.get(u.projectId) ?? EMPTY_LEDGER, u, Date.now());
        this.ledgers.set(u.projectId, state);
        if (mergedInto) {
          this.ledgerFollows.delete(u.projectId);
        } else if (needRefetch && this.ledgerFollows.has(u.projectId)) {
          void this.fetchLedgerInitial(u.projectId).catch(() => undefined);
        }
        this.changed();
        return;
      }
      case "pluginState": {
        const next = applyPluginState(this.pluginStates, mapPluginState(b.value));
        if (next !== this.pluginStates) {
          this.pluginStates = next;
          this.changed();
        }
        return;
      }
      case "hubPluginToolApproval": {
        this.pluginApprovals = applyHubPluginToolApproval(this.pluginApprovals, mapHubPluginToolApproval(b.value));
        this.changed();
        return;
      }
      default:
        return; // handled separately (terminal), or not shown here yet
    }
  }

  // --- the snapshot ------------------------------------------------------------------

  private build(): HubSnapshot {
    for (const id of this.startingSessions) {
      const sum = this.fleet.sessions.get(id);
      if (!sum || sum.hostStatus === HostStatus.NOT_RUNNING || sum.doneAtMs > 0n || sum.lastText.trim()) {
        this.startingSessions.delete(id);
      } else {
        const data = this.data.get(id);
        if (data?.turns.some((t) => t.steps.length > 0 || t.answer.trim().length > 0)) {
          this.startingSessions.delete(id);
        }
      }
    }
    return this.applySessionEdits({ ...toSnapshot({
      fleet: this.fleet,
      sessions: this.data,
      open: new Set(this.follows.keys()),
      placed: this.placed,
      startingSessions: this.startingSessions,
      hubName: this.hubName,
      connected: this.connected,
      cachedAt: this.heardAt,
      now: Date.now(),
      role: this.role,
      serverVersion: this.serverVersion,
      firelinkUpdate: this.firelinkUpdate,
      personaWriteAvailable: this.personaWriteAvailable,
      caps: this.caps,
      ledgers: this.ledgers,
      pinnedOverrides: this.pinnedOverrides,
      plugins: this.pluginStates,
      pluginApprovals: this.pluginApprovals,
    }), fireKeeperSwap: this.fireKeeperSwap, pairRequests: this.pairRequests });
  }

  /** Syncs snapshot immediately (used after addProject so opening the new project finds it at once). */
  private flushSnapshot() {
    this.dirty = false;
    this.snapshot = this.build();
    for (const listener of this.listeners) listener();
  }

  /** A burst of frames makes one new snapshot. */
  private changed() {
    if (this.dirty) return;
    this.dirty = true;
    queueMicrotask(() => {
      this.dirty = false;
      this.snapshot = this.build();
      for (const listener of this.listeners) listener();
    });
  }
}

function mapPairRequest(request: PairRequest): PairRequestView {
  return {
    requestId: request.requestId,
    name: request.name.trim() || "桌面端",
    platform: request.platform.trim(),
    os: request.os.trim(),
    fromMachine: request.origin === PairRequestOrigin.MACHINE,
    machineName: request.machineName.trim() || request.machineId.trim(),
    remoteIp: request.remoteIp.trim(),
    matchCode: request.matchCode,
    expiresAtMs: Number(request.expiresAtMs),
  };
}
