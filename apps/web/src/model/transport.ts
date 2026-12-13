import type { QuestionAnswer } from "./choices";
import type { SessionDraftStore } from "./sessionDrafts";
import type { ReturnedToComputer, TerminalAccess, TerminalConnection, TerminalListener } from "./terminal";
import type {
  AcceptEditsMode,
  AttentionRulesView,
  Delivery,
  FolderListView,
  HandoffView,
  HubSnapshot,
  InviteTarget,
  InviteView,
  LedgerEntry,
  LedgerNote,
  LedgerNoteKind,
  PairRequestView,
  PermissionScope,
  PluginApprovalView,
  PluginAuditPageView,
  PluginMachineStateView,
  PluginManifestView,
  PluginSourceView,
  ProjectView,
  SessionView,
} from "./types";

/** How the user resolved a card (proto Resolution, simplified for now). */
export type Resolution =
  | { kind: "permission"; allow: boolean; scope?: PermissionScope; message?: string }
  /** `text` as the card says it; `answers`, one per question, when the card has the parts (the real hub keys answers by question). */
  | { kind: "answer"; text: string; answers?: QuestionAnswer[] }
  /** Approved: how the agent goes on, `default` (asks each step) unless said; never left to the agent (it may take auto). */
  | { kind: "plan"; approve: boolean; mode?: AcceptEditsMode | "default"; feedback?: string }
  | { kind: "dialog"; key: string }
  | { kind: "form"; action: "accept" | "decline" | "cancel"; contentJson?: string }
  /** Returns a non-runtime card to the computer (proto Resolution.hand_back). */
  | { kind: "handBack" };

export type SessionOption = "model" | "effort" | "permissionMode";

/** Metadata returned once an upload has reached the session's machine. */
export interface UploadedFile {
  blobId: string;
  name: string;
  mime: string;
  size: number;
}

/** One model the agent offers a session (protocol ModelOption, §8.3). */
export interface ModelOption {
  /** The agent's own id/label sent back in SetSessionOptions or StartSession. */
  value: string;
  /** Secondary description from the agent, when given. */
  description?: string;
  /** Marked current by the agent. */
  current?: boolean;
  /** Not in the live picker: switching ends and resumes the session with this model. */
  relaunch?: boolean;
  /** Supported effort levels reported by the agent for new sessions. */
  efforts?: string[];
  /** Whether the model accepts image attachments. */
  supportsImage?: boolean;
  /** Context window size in tokens when reported by the agent. */
  contextWindow?: number;
}

/** One launcher configured on a machine environment (protocol Launcher). */
export interface LauncherOption {
  name: string;
  agent: string;
  description?: string;
}

/** Launcher list plus whether the machine accepts first-message attachments (protocol LauncherList). */
export interface LauncherListResult {
  launchers: LauncherOption[];
  takesFiles: boolean;
}

/** Result of ResolveWorktree (docs/protocol.md §5.12). */
export interface WorktreeResultView {
  done: boolean;
  uncommittedFiles: number;
  unmergedCommits: number;
  branchKept: boolean;
}

/** Result of a plugin install or upgrade request: either completed directly or awaiting approval. */
export type PluginChangeResult = { kind: "done" } | { kind: "approval"; approval: PluginApprovalView };

/** Input to create, update, confirm or soft-delete a project ledger note (SaveLedgerNote). */
export interface SaveLedgerNoteInput {
  /** Empty / omitted to create a new note. */
  id?: string;
  kind: LedgerNoteKind;
  title: string;
  body: string;
  reviewed: boolean;
  /** Current revision when updating or deleting; ignored on create. */
  rev?: number;
  deleted?: boolean;
}

/** Input for querying suggested or child folders on an environment (BrowseFolders). */
export interface BrowseFoldersInput {
  machineId: string;
  envId: string;
  path?: string;
  query?: string;
  limit?: number;
}

/** Input for creating or opening a project from an environment folder (AddProject). */
export interface AddProjectInput {
  machineId: string;
  envId: string;
  dir: string;
}

/** Optional git worktree setup chosen on the start page (proto WorktreeRequest, §5.12). */
export interface StartWorktreeInput {
  branch: string;
  base?: string;
}

/** Input to start a plain session (StartSession without a role). */
export interface StartSessionInput {
  /** Supply the original id to retry the same launch. */
  requestId?: string;
  machineId: string;
  envId: string;
  launcher: string;
  cwd: string;
  projectId?: string;
  prompt?: string;
  model?: string;
  effort?: string;
  permissionMode?: string;
  sandboxMode?: string;
  attachments?: UploadedFile[];
  worktree?: StartWorktreeInput;
}

/** Input to start a user-driven Leader under a project's Keeper (proto StartSession.role = LEADER). */
export interface StartLeaderInput extends StartSessionInput {
  taskId?: string;
  title?: string;
}

/** Retry with the same ID. Confirmation is a separate command. */
export type FinishInput = { requestId: string; confirm?: boolean } & (
  | { taskId: string; sessionId?: never }
  | { sessionId: string; taskId?: never }
);

/** A new Worker shares its Leader's machine and environment. */
export interface StartWorkerInput extends Omit<StartLeaderInput, "taskId" | "machineId" | "envId" | "projectId" | "cwd" | "launcher"> {
  parentId: string;
  cwd?: string;
  launcher?: string;
}

export interface SendOptions {
  /** Message ID of the original attempt when retrying an unsure send. */
  retryOf?: string;
  /** User chose 「仍然发送」 after a `dialog_open` + `screen_unrecognized` refusal. */
  sendAnyway?: boolean;
}

export interface MoveToHeadlessOptions {
  interrupt?: boolean;
  cancel?: boolean;
}

/**
 * The connection to a Firelink, as the screens see it. The real one
 * (src/net/HubTransport.ts) speaks the protocol over a WebSocket; FakeTransport (src/dev/) plays
 * fixtures for the gallery, the demo and the tests. Both implement this,
 * so the screens cannot tell them apart.
 *
 * One-off actions (respond, interrupt, stop) are never queued or retried
 * on a dropped connection: they reject, and the card goes back to how it
 * was (ui-guidelines 5.7).
 */
export interface Transport {
  getSnapshot(): HubSnapshot;
  getPairRequest(id: string): Promise<PairRequestView>;
  answerPairRequest(id: string, approve: boolean, limited: boolean): Promise<void>;
  createInvite(kind: InviteTarget, name: string, limited: boolean): Promise<InviteView>;
  getAttentionRules(): Promise<AttentionRulesView>;
  setAttentionRules(rules: AttentionRulesView): Promise<void>;
  subscribe(listener: () => void): () => void;
  /**
   * A page shows this session: its turns come and stay current until the
   * returned function is called (docs/protocol.md §6.2). Sessions nobody
   * watches have their summary and cards, but no turns.
   */
  watch(sessionId: string): () => void;
  /** Pages older turns and their items on demand (protocol §6.3). */
  loadEarlier(sessionId: string): Promise<void>;
  /** 「重新连接 Firelink」: dial now rather than wait out the backoff. */
  reconnect(): void;
  terminalAccess(sessionId: string): TerminalAccess;
  openTerminal(sessionId: string, listener: TerminalListener): TerminalConnection;
  returnToComputer(sessionId: string): Promise<ReturnedToComputer>;
  updateMachine(machineId: string): Promise<{ build: number; message: string }>;
  moveCard(sessionId: string, columnId: string): Promise<void>;
  /** Shared composer state; UI uses this to edit and defer sync during composition. */
  readonly drafts?: SessionDraftStore;
  saveDraft(sessionId: string, text: string, at: number): Promise<void>;
  /** The role and environment permit forwarding. A platform opener is also required. */
  canForwardPorts(session: SessionView): boolean;
  /**
   * While the agent works, `delivery` picks how it lands, among those its caps allow; default: the session's.
   * `messageId`: the draft's (model/messageId.ts), reused when its text and attachments are retried.
   */
  send(sessionId: string, text: string, delivery?: Delivery, messageId?: string, attachments?: UploadedFile[], options?: SendOptions): Promise<void>;
  canUpload(sessionId: string): boolean;
  upload(sessionId: string, file: Blob, name: string, signal?: AbortSignal): Promise<UploadedFile>;
  /** Whether files can be uploaded for a new session on this machine environment (POST /v1/uploads?env=...). */
  canUploadForEnv?(machineId: string, envId: string): boolean;
  /** Uploads a file before StartSession using POST /v1/uploads?env=<machine>/<env>&name=<name>. */
  uploadForEnv?(machineId: string, envId: string, file: Blob, name: string, signal?: AbortSignal): Promise<UploadedFile>;
  interrupt(sessionId: string): Promise<void>;
  respond(sessionId: string, interactionId: string, resolution: Resolution): Promise<void>;
  /**
   * The session's full model list (protocol §8.3). Call only when the user
   * opens the model menu: on a computer it drives the agent's own picker,
   * never on session open.
   */
  listModels(sessionId: string): Promise<ModelOption[]>;
  /** Models a new session with this launcher can start with (ListModels{machine_id, env_id, launcher}). */
  listStartModels?(machineId: string, envId: string, launcher: string): Promise<ModelOption[]>;
  setOption(sessionId: string, option: SessionOption, value: string, options?: { relaunch?: boolean }): Promise<void>;
  /** Withdraws a queued message and returns its full text so the composer can restore it (protocol §6.5). */
  withdrawQueued(sessionId: string, queuedId: string): Promise<string>;
  sendQueuedNow(sessionId: string, queuedId: string): Promise<void>;
  stopTask(sessionId: string, taskId: string): Promise<void>;
  /** Takes a worker over from its leader (TakeOver, CapTeams): its cards come to the user and the leader is told. */
  takeOver(sessionId: string): Promise<void>;
  endSession(sessionId: string): Promise<void>;
  setSessionTitle(sessionId: string, title: string): Promise<void>;
  setSessionMuted(sessionId: string, muted: boolean): Promise<void>;
  archiveSession(sessionId: string, archived: boolean): Promise<void>;
  compactSession(sessionId: string): Promise<void>;
  resumeSession(sessionId: string): Promise<void>;
  /** Interrupts a stalled session and asks it to continue (NudgeSession). */
  nudgeSession(sessionId: string): Promise<void>;
  /** Dismisses a session's trouble, optionally settling an interrupted Leader task (ResolveTrouble). */
  resolveTrouble(sessionId: string, taskState?: "done" | "failed"): Promise<void>;
  /** Moves a running terminal session to the headless runtime (MoveToHeadless, protocol §5.11). */
  moveToHeadless(sessionId: string, options?: MoveToHeadlessOptions): Promise<void>;
  markSeen(sessionId: string): void;
  /**
   * Tells a project's Keeper; the hub starts one when the project has none (docs/protocol.md §5.7).
   * Resolves with the Keeper's session id when the hub says which (KeeperReply.keeper).
   */
  askKeeper(projectId: string, text: string, machineKey?: string, requestId?: string): Promise<string | undefined>;
  /** Subscribes to ledger/<projectId> and loads initial entries (20) and notes (docs/layout.md 12.7). */
  watchLedger(projectId: string): () => void;
  /** Refetches initial ledger page and notes (retry after failure or manual reload). */
  refreshLedger(projectId: string): Promise<void>;
  /** Pages older ledger entries before the oldest currently loaded entry. */
  loadMoreLedger(projectId: string): Promise<void>;
  /** Appends a manual user ledger entry (AddLedgerEntry). */
  addLedgerEntry(projectId: string, text: string): Promise<LedgerEntry>;
  /** Creates, updates, confirms, or deletes a ledger note (SaveLedgerNote). Throws ConflictError on rev mismatch. */
  saveLedgerNote(projectId: string, note: SaveLedgerNoteInput): Promise<LedgerNote>;
  /** Fetches the latest notes directly (used on version conflict before re-saving, ui-guidelines 5.12). */
  fetchLedgerNotes(projectId: string): Promise<LedgerNote[]>;
  /** Renames a canonical project (owner only, RenameProject). */
  renameProject(projectId: string, name: string): Promise<ProjectView>;
  /** Browses suggested or child folders on an environment (owner only, BrowseFolders). */
  browseFolders(input: BrowseFoldersInput): Promise<FolderListView>;
  /** Adds a folder on an environment as a project (owner only, AddProject). Throws MaybeDoneError on timeout/in-flight. */
  addProject(input: AddProjectInput): Promise<ProjectView>;
  /** Archives a canonical project off the fleet (owner only, RemoveProject). Throws MaybeDoneError on timeout/in-flight. */
  removeProject(projectId: string): Promise<void>;
  /** Merges source project into target project (owner only, MergeProjects). */
  mergeProjects(sourceId: string, targetId: string): Promise<ProjectView>;
  /** Toggles pinned state for a project locally (honoring hub Project.pinned as initial value). */
  setProjectPinned(projectId: string, pinned: boolean): void;
  /** Lists launchers configured on an environment (ListLaunchers). */
  listLaunchers(machineId: string, envId: string): Promise<LauncherOption[]>;
  /** Lists launchers plus takes_files for the start page (ListLaunchers). */
  listLaunchersInfo?(machineId: string, envId: string): Promise<LauncherListResult>;
  /** Starts a plain session (owner only, StartSession without a role): 「新建会话」. Throws MaybeDoneError when the reply was lost. */
  startSession(input: StartSessionInput): Promise<SessionView>;
  /** Starts a user-driven Leader under a project's Keeper (owner + user_leaders, StartSession{role: LEADER}). */
  startLeader?(input: StartLeaderInput): Promise<SessionView>;
  finish?(input: FinishInput): Promise<string[]>;
  startWorker?(input: StartWorkerInput): Promise<SessionView>;
  /** Keeps or removes a session's worktree after it ended (owner + user_leaders, ResolveWorktree §5.12). */
  resolveWorktree?(sessionId: string, action: "keep" | "delete", force?: boolean): Promise<WorktreeResultView>;
  /** Starts the hub's Fire Keeper session (owner only, StartSession{role: FIRE_KEEPER}). Throws ConflictError if already running/starting. */
  startFireKeeper(input: { machineId: string; envId: string; launcher: string; cwd?: string }): Promise<SessionView>;
  swapFireKeeper(input: import("./types").FireKeeperSwapRequest): Promise<void>;
  /** Confirms a draft Fire Keeper handoff (owner only, ConfirmHandoff). Throws MaybeDoneError if in-flight on drop/timeout. */
  confirmHandoff(handoffId: string): Promise<HandoffView>;
  setPersona(family: string, blob: Blob): Promise<void>;
  deletePersona(family: string): Promise<void>;
  /** Uploads a custom Fire Keeper avatar (owner only, PUT /v1/personas/fire_keeper). */
  uploadFireKeeperAvatar(blob: Blob): Promise<void>;
  /** Restores the default Fire Keeper avatar (owner only, DELETE /v1/personas/fire_keeper). */
  deleteFireKeeperAvatar(): Promise<void>;
  /** True when connected to a cross-origin extra space (no cookies; media loads via Authorization). */
  readonly crossOrigin?: boolean;
  /**
   * Resolves a hub-relative media path (`/v1/blobs/...` or `/v1/personas/...`)
   * into a browser-loadable URL. Cross-origin spaces fetch with Authorization
   * and return a cached local `blob:` URL; same-origin spaces omit this.
   */
  resolveMediaUrl?(path: string, signal?: AbortSignal): Promise<string | undefined>;
  /** Subscribes to the owner-only `plugins` catalog topic while the Plugins page is open (protocol §11.13). */
  watchPlugins(): () => void;
  /** Queries a machine's current plugin catalog on demand (PluginRequest.state). */
  refreshPluginState(machineId: string): Promise<PluginMachineStateView>;
  /** Lists plugins available in one configured source on a machine (PluginRequest.available). */
  listAvailablePlugins(machineId: string, source: string): Promise<PluginManifestView[]>;
  /** Installs a plugin (preview first when confirmationToken is omitted; commits when token is provided). */
  installPlugin(machineId: string, pluginId: string, source: string, confirmationToken?: string): Promise<PluginChangeResult>;
  /** Upgrades a plugin (completes directly if permissions do not grow; returns approval otherwise). */
  upgradePlugin(machineId: string, pluginId: string, confirmationToken?: string): Promise<PluginChangeResult>;
  /** Removes an installed plugin; purge=true also deletes its config, secrets, and data. */
  removePlugin(machineId: string, pluginId: string, purge: boolean): Promise<void>;
  /** Sets one typed configuration entry for an installed plugin. */
  setPluginConfig(machineId: string, pluginId: string, name: string, value: string): Promise<void>;
  /** Sets a write-only secret for an installed plugin. Transport wipes secretBytes in finally and never logs it. */
  setPluginSecret(machineId: string, pluginId: string, name: string, secretBytes: Uint8Array): Promise<boolean>;
  /** Adds a git or dir plugin source on a machine. */
  addPluginSource(machineId: string, source: PluginSourceView): Promise<void>;
  /** Removes a configured plugin source from a machine. */
  removePluginSource(machineId: string, source: string): Promise<void>;
  /** Pages owner-only plugin audit entries in descending ID order (beforeId=0 starts at newest). */
  listPluginAudit(beforeId?: number, limit?: number): Promise<PluginAuditPageView>;
  /**
   * Answers a pending Firelink plugin tool call (HubPluginDecide).
   * Throws HubPluginDecideLostError when another owner already answered;
   * throws MaybeDoneError when the reply is in-flight or timed out.
   */
  decideHubPlugin(id: string, approve: boolean): Promise<void>;
}

/**
 * Thrown when a plugin install/upgrade confirmation token expired, was already
 * used, or no longer matches the source/manifest (protocol `expired` / `prompt_changed`).
 */
export class PluginApprovalExpiredError extends Error {
  override name = "PluginApprovalExpiredError";
  readonly reason: "expired" | "changed";

  constructor(reason: "expired" | "changed", message: string, options?: ErrorOptions) {
    super(message, options);
    this.reason = reason;
  }
}

/**
 * This device's HubPluginDecide lost the race: another owner answered first,
 * or the call already expired (protocol §11.14).
 */
export class HubPluginDecideLostError extends Error {
  override name = "HubPluginDecideLostError";
}

/**
 * Thrown when the hub rejects an optimistic-concurrency write (SaveLedgerNote
 * rev mismatch, ui-guidelines 5.12) or a concurrent StartSession for Fire Keeper.
 */
export class ConflictError extends Error {
  override name = "ConflictError";
}

/**
 * A request that went out and got no answer (the connection dropped, the
 * Firelink took too long): it may have taken effect. Its message says so
 * whole, and what to look at; never 「没…成」 before it nor 「再点一次」 after,
 * or a retry does it twice (ui-guidelines 5.4, 5.7).
 */
export type SendUnconfirmedReason = "not_submitted" | "not_confirmed";

export class MaybeDoneError extends Error {
  override name = "MaybeDoneError";
}

/**
 * Send failed after an ambiguous or interrupted submit where the prompt may
 * not have reached the agent input box (`NOT_SUBMITTED` / `NOT_CONFIRMED`).
 */
export class SendUnconfirmedError extends MaybeDoneError {
  override name = "SendUnconfirmedError";
  readonly reason: SendUnconfirmedReason;
  readonly draft?: string;

  constructor(message: string, reason: SendUnconfirmedReason, draft?: string, options?: ErrorOptions) {
    super(message, options);
    this.reason = reason;
    if (draft) this.draft = draft;
  }
}

export const SCREEN_UNRECOGNIZED_MESSAGE = "没发出去：认不出终端现在的画面，可能有菜单或对话框开着";

/**
 * Send was refused with `REFUSAL_DIALOG_OPEN` and `screen_unrecognized=true`
 * (delivery NONE, nothing typed; docs/protocol.md §8.1). The composer restores
 * the draft and offers 「看终端」 (when available) and 「仍然发送」.
 */
export class ScreenUnrecognizedError extends Error {
  override name = "ScreenUnrecognizedError";
}

/**
 * Answering a question card failed with `Refusal.NOT_CONFIRMED` (docs/protocol.md §7.4):
 * the screen did not confirm the keystrokes, so the card stays answerable and shows
 * a terminal shortcut at the top (ui-guidelines 8.17).
 */
export class InteractionUnconfirmedError extends Error {
  override name = "InteractionUnconfirmedError";
}

export type HostProblemCode = "missing" | "too_old" | "start_failed" | "autostart_off" | "unknown";

export interface HostProblemInput {
  kind: HostProblemCode;
  version?: string;
  minVersion?: string;
  detail?: string;
}

export const HOST_UNAVAILABLE_FALLBACK = "herdr 没在运行，在电脑上打开 herdr 后再试";

/** Formats a `host_unavailable` error into one plain sentence (what + next step, ui-guidelines 5.4, 11.4). */
export function hostProblemMessage(problem?: HostProblemInput): string {
  if (!problem) return HOST_UNAVAILABLE_FALLBACK;
  const minVersion = problem.minVersion?.trim() ?? "";
  const version = problem.version?.trim() ?? "";
  switch (problem.kind) {
    case "missing":
      return minVersion
        ? `这台电脑没装 herdr。装好 herdr ${minVersion} 或更新的版本后再试`
        : "这台电脑没装 herdr。装好 herdr 后再试";
    case "too_old":
      if (version) {
        return minVersion
          ? `这台电脑的 herdr ${version} 太旧，需要 ${minVersion} 或更新。在电脑上运行 herdr update 后再试`
          : `这台电脑的 herdr ${version} 太旧。在电脑上运行 herdr update 后再试`;
      }
      return minVersion
        ? `这台电脑的 herdr 版本读不出来，需要 ${minVersion} 或更新。在电脑上运行 herdr update 后再试`
        : "这台电脑的 herdr 版本读不出来。在电脑上运行 herdr update 后再试";
    case "start_failed":
      return "herdr 没能启动。在电脑上运行 herdr 看看报错，或查看 Bonfire 目录里的 herdr-server.log";
    case "autostart_off":
      return "herdr 没在运行，这台电脑关了自动启动。在电脑上打开 herdr 后再试";
    case "unknown":
      return HOST_UNAVAILABLE_FALLBACK;
  }
}

/**
 * Thrown when the daemon could not start herdr (`host_unavailable`).
 * Its message is already one complete sentence (what + next step, ui-guidelines 5.4, 11.4),
 * so `failureText` returns it directly without 「没…成：」 or 「再点一次」.
 * `detail` holds optional technical output kept out of the main line.
 */
export class HostUnavailableError extends Error {
  override name = "HostUnavailableError";
  readonly detail?: string;

  constructor(message: string, detail?: string, options?: ErrorOptions) {
    super(message, options);
    this.detail = detail?.trim() || undefined;
  }
}

/** What to say under an action that failed: 「没发出去：<why>」, or a self-contained error's own words. */
export function failureText(what: string, e: unknown, after = ""): string {
  if (
    e instanceof MaybeDoneError ||
    e instanceof HostUnavailableError ||
    e instanceof InteractionUnconfirmedError ||
    e instanceof ScreenUnrecognizedError
  ) {
    return e.message;
  }
  return `${what}：${e instanceof Error ? e.message : String(e)}${after}`;
}

/** Formats an interrupt failure without doubling a pre-prefixed 「没中断成」 error. */
export function interruptFailureText(e: unknown): string {
  if (!(e instanceof MaybeDoneError) && e instanceof Error && e.message.startsWith("没中断成")) return e.message;
  return failureText("没中断成", e);
}

/**
 * After a failed send: put the words back in the box only when they surely
 * did not go. Ones that may have reached the agent (MaybeDoneError) are
 * not offered for sending again (ui-guidelines 5.7).
 */
export function putBack(e: unknown): boolean {
  return !(e instanceof MaybeDoneError);
}

/**
 * Restores a withdrawn queued message into the composer without clobbering
 * an unsaved draft already typed there (follows iOS SessionView.queue).
 */
export function appendWithdrawn(draft: string, taken: string): string {
  if (!taken) return draft;
  return draft.length === 0 ? taken : `${draft}\n${taken}`;
}
