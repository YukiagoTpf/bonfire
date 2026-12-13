// Command-failure cards shown in the card zone above the composer
// (docs/design-system.md §4.3, §6; shared vectors in testdata/agent-ui/error-card.json).
// Pure derivation so Web and iOS follow the exact same show/hide/preview rules.

import { sessionName } from "./selectors";
import { hasUserTrouble } from "./trouble";
import type { Attention, HubSnapshot, Role, SessionView, ToolKind } from "./types";

/** Maximum number of output lines shown in the error card's preview block. */
export const ERROR_OUTPUT_PREVIEW_LINES = 4;

export interface CommandErrorToolCallInput {
  id: string;
  kind: ToolKind;
  summary: string;
  output?: string;
  failed?: boolean;
  running?: boolean;
}

export interface CommandErrorTurnInput {
  id: string;
  state: "running" | "done" | "interrupted";
  calls: readonly CommandErrorToolCallInput[];
}

export interface CommandErrorSessionInput {
  id: string;
  title: string;
  role: Role;
  parentId?: string;
  attention: Attention;
  updatedAt: number;
  working?: boolean;
  ended?: boolean;
  finished?: boolean;
  paneUnverified?: boolean;
  archived?: boolean;
  hasUserTrouble?: boolean;
  hasPendingInteraction?: boolean;
  turns: readonly CommandErrorTurnInput[];
}

export interface CommandErrorInput {
  sessionId: string;
  sessions: readonly CommandErrorSessionInput[];
  /** Worker currently open in the right panel: Leader collapses that Worker's card to a 1-line pointer. */
  openWorkerId?: string;
  /** Whether the client can send a retry message (false for readonly or disconnected). Default true. */
  canSend?: boolean;
  /** Locally dismissed keys (`${sourceSessionId}:${turnId}:${callId}`) after clicking retry. */
  dismissedKeys?: readonly string[];
}

export interface CommandErrorCardModel {
  /** Stable identity (`${sourceSessionId}:${turnId}:${callId}`). */
  key: string;
  sourceSessionId: string;
  turnId: string;
  callId: string;
  fromWorker: boolean;
  workerTitle: string | null;
  title: string;
  command: string;
  outputPreview: string | null;
  inspectLabel: string;
  retryLabel: string | null;
  retryTargetSessionId: string | null;
  retryReceipt: string | null;
  collapsedToPointer: boolean;
}

/** First N lines of command output with CRLF normalized and surrounding blank lines trimmed. */
export function extractErrorPreview(
  output: string | undefined,
  maxLines = ERROR_OUTPUT_PREVIEW_LINES,
): string | null {
  if (!output) return null;
  const lines = output.replace(/\r\n?/gu, "\n").split("\n");
  let start = 0;
  while (start < lines.length && lines[start]!.trim().length === 0) start += 1;
  let end = lines.length;
  while (end > start && lines[end - 1]!.trim().length === 0) end -= 1;
  if (start >= end) return null;
  const sliced = lines.slice(start, Math.min(end, start + maxLines)).map((line) => line.trimEnd());
  while (sliced.length > 0 && sliced[sliced.length - 1]!.trim().length === 0) sliced.pop();
  return sliced.length > 0 ? sliced.join("\n") : null;
}

function sessionUnavailable(s: CommandErrorSessionInput): boolean {
  return Boolean(s.ended || s.finished || s.paneUnverified || s.archived || s.hasUserTrouble);
}

interface LatestFailure {
  turnId: string;
  callId: string;
  command: string;
  outputPreview: string | null;
}

function latestCommandFailure(s: CommandErrorSessionInput): LatestFailure | null {
  if (sessionUnavailable(s)) return null;
  if (s.hasPendingInteraction) return null;
  if (s.attention === "working" || s.working) return null;
  const lastTurn = s.turns.at(-1);
  if (!lastTurn || lastTurn.state !== "done") return null;
  let lastRun: CommandErrorToolCallInput | undefined;
  for (let i = lastTurn.calls.length - 1; i >= 0; i -= 1) {
    const call = lastTurn.calls[i]!;
    if (call.kind === "run") {
      lastRun = call;
      break;
    }
  }
  if (!lastRun || !lastRun.failed || lastRun.running) return null;
  const command = lastRun.summary.trim();
  if (!command) return null;
  return {
    turnId: lastTurn.id,
    callId: lastRun.id,
    command,
    outputPreview: extractErrorPreview(lastRun.output),
  };
}

function retryRoute(
  current: CommandErrorSessionInput,
  fromWorker: boolean,
  byId: ReadonlyMap<string, CommandErrorSessionInput>,
  canSend: boolean,
): { retryLabel: string | null; retryTargetSessionId: string | null } {
  if (!canSend) return { retryLabel: null, retryTargetSessionId: null };
  if (fromWorker || current.role === "leader") {
    return { retryLabel: "让 Leader 重试", retryTargetSessionId: current.id };
  }
  if (current.role === "worker" && current.parentId) {
    const parent = byId.get(current.parentId);
    if (parent && !parent.ended && !parent.finished && !parent.archived) {
      return { retryLabel: "让 Leader 重试", retryTargetSessionId: parent.id };
    }
  }
  return { retryLabel: "重试命令", retryTargetSessionId: current.id };
}

/**
 * Pure derivation of command-failure cards for the card zone above the composer.
 * Shared across platforms via `testdata/agent-ui/error-card.json`.
 */
export function deriveCommandErrorCards(input: CommandErrorInput): CommandErrorCardModel[] {
  const byId = new Map(input.sessions.map((s) => [s.id, s]));
  const current = byId.get(input.sessionId);
  if (!current || sessionUnavailable(current)) return [];

  const canSend = input.canSend ?? true;
  const dismissed = new Set(input.dismissedKeys ?? []);
  const results: CommandErrorCardModel[] = [];

  const pushCard = (source: CommandErrorSessionInput, fromWorker: boolean) => {
    const failure = latestCommandFailure(source);
    if (!failure) return;
    const key = `${source.id}:${failure.turnId}:${failure.callId}`;
    if (dismissed.has(key)) return;
    const { retryLabel, retryTargetSessionId } = retryRoute(current, fromWorker, byId, canSend);
    const workerTitle = fromWorker ? source.title.trim() || source.id : null;
    results.push({
      key,
      sourceSessionId: source.id,
      turnId: failure.turnId,
      callId: failure.callId,
      fromWorker,
      workerTitle,
      title: fromWorker ? `「${workerTitle}」运行出错` : "运行出错",
      command: failure.command,
      outputPreview: failure.outputPreview,
      inspectLabel: "看报错",
      retryLabel,
      retryTargetSessionId,
      retryReceipt: retryLabel ? `已${retryLabel}：${failure.command}` : null,
      collapsedToPointer: Boolean(fromWorker && input.openWorkerId && input.openWorkerId === source.id),
    });
  };

  pushCard(current, false);

  if (current.role === "leader") {
    const workers = input.sessions
      .filter((s) => s.role === "worker" && s.parentId === current.id)
      .sort((a, b) => b.updatedAt - a.updatedAt || a.id.localeCompare(b.id));
    for (const worker of workers) pushCard(worker, true);
  }

  return results;
}

/** Message sent when the user clicks 「让 Leader 重试」 or 「重试命令」 on a command error card. */
export function retryCommandPrompt(card: CommandErrorCardModel): string {
  if (card.fromWorker && card.workerTitle) {
    return `「${card.workerTitle}」运行 \`${card.command}\` 出错了，看下报错并重试。`;
  }
  if (card.retryTargetSessionId && card.retryTargetSessionId !== card.sourceSessionId) {
    return `运行 \`${card.command}\` 出错了，看下报错并重试。`;
  }
  return `重新运行 \`${card.command}\` 并看下报错。`;
}

function hasPendingInteractionInHub(hub: HubSnapshot, sessionId: string): boolean {
  const detail = hub.details[sessionId];
  if (!detail) return false;
  for (const turn of detail.turns) {
    for (const block of turn.blocks) {
      if (block.kind === "interaction" && block.interaction.state === "pending") return true;
    }
  }
  return false;
}

function toSessionInput(hub: HubSnapshot, s: SessionView): CommandErrorSessionInput {
  const turns = (hub.details[s.id]?.turns ?? []).map<CommandErrorTurnInput>((t) => ({
    id: t.id,
    state: t.state,
    calls: t.blocks.flatMap<CommandErrorToolCallInput>((b) =>
      b.kind === "tools"
        ? b.calls.map((c) => ({
            id: c.id,
            kind: c.kind,
            summary: c.summary,
            ...(c.output !== undefined ? { output: c.output } : {}),
            ...(c.failed ? { failed: true } : {}),
            ...(c.running ? { running: true } : {}),
          }))
        : [],
    ),
  }));
  return {
    id: s.id,
    title: sessionName(s),
    role: s.role,
    ...(s.parentId ? { parentId: s.parentId } : {}),
    attention: s.attention,
    updatedAt: s.updatedAt,
    ...(s.working ? { working: true } : {}),
    ...(s.ended ? { ended: true } : {}),
    ...(s.finishedAt || s.doneAt ? { finished: true } : {}),
    ...(s.paneUnverified ? { paneUnverified: true } : {}),
    ...(s.archived ? { archived: true } : {}),
    ...(hasUserTrouble(hub, s) ? { hasUserTrouble: true } : {}),
    ...(hasPendingInteractionInHub(hub, s.id) ? { hasPendingInteraction: true } : {}),
    turns,
  };
}

/** HubSnapshot adapter feeding `deriveCommandErrorCards` for the card zone (`PinnedAsk`). */
export function hubCommandErrorCards(
  hub: HubSnapshot,
  session: SessionView,
  opts?: { openWorkerId?: string; canSend?: boolean; dismissedKeys?: ReadonlySet<string> | readonly string[] },
): CommandErrorCardModel[] {
  const relevant: SessionView[] = [session];
  if (session.role === "leader") {
    for (const s of hub.sessions) {
      if (s.role === "worker" && s.parentId === session.id) relevant.push(s);
    }
  } else if (session.role === "worker" && session.parentId) {
    const parent = hub.sessions.find((s) => s.id === session.parentId);
    if (parent) relevant.push(parent);
  }
  const dismissedKeys = opts?.dismissedKeys ? [...opts.dismissedKeys] : undefined;
  return deriveCommandErrorCards({
    sessionId: session.id,
    sessions: relevant.map((s) => toSessionInput(hub, s)),
    openWorkerId: opts?.openWorkerId,
    canSend: opts?.canSend ?? (hub.hub.connected && hub.hub.role !== "readonly"),
    dismissedKeys,
  });
}
