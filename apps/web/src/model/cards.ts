// What the home page's cards show, worked out from the hub's state, so the
// cards themselves (src/screens/cards/) only draw what they are given and
// can be reused anywhere: the home page, a Keeper's conversation, the
// gallery. Pure functions; tests in cards.test.ts.

import type { StateTone } from "@/ui/StatusDot";

import { failedLine, resolutionLine } from "./answered";
import { choicesOf, questionHasPreviews } from "./choices";
import { middleTruncate, rowTime, stalledProgressText } from "./format";
import { NAMES } from "./names";
import { keeperState, keeperWhere, lastWords, leadersOf, sessionById, sessionName } from "./selectors";
import { hasParentToldTrouble, hasUserTrouble, parentToldLabel, stalledParentToldText } from "./trouble";
import type { Resolution, Transport } from "./transport";
import type { AgentKind, HubSnapshot, InteractionView, SessionView } from "./types";
import { ATTENTION_TONE, ATTENTION_WORD, pendingWord, permissionToolWords } from "./words";

/** A time on a card: never cut (ui-guidelines 7.8); one that runs goes by the minute. */
export type CardTime = { text: string } | { since: number; now: number; style: "for" | "ago" };

/**
 * A card's state line (ui-guidelines 4.3): a dot and words, or just words
 * where a title says the state. `detail` is what gets cut first when the
 * line is too long; the words and the time are not.
 */
export interface CardState {
  tone?: StateTone;
  text: string;
  detail?: string;
  detailTone?: "warning";
  time?: CardTime;
}

export interface FileData {
  name: string;
  kind: "image" | "file";
}

export interface FaceData {
  id: string;
  project: string;
  agent: AgentKind;
  emoji?: string;
}

export interface KeeperRowData {
  project: string;
  /** 「acme-api Keeper」. */
  name: string;
  /** Where it runs when its project has several: never cut (7.7). */
  where?: string;
  state: CardState;
  /** Third line: its question while it waits, else what it is on (brief.now, its latest words). */
  words: string;
  files: FileData[];
  /** The Leaders at work, three at most, and how many more. */
  faces: FaceData[];
  moreFaces: number;
}

export interface LeaderCardData {
  emoji?: string;
  title: string;
  /** Always a line, so cards stay the same height (docs/layout.md 11.2). */
  now: string;
  state: CardState;
}

/** A quick answer; the recommended one comes first, marked 「推荐」 (ui-polish U4). */
export interface QuickChoice {
  label: string;
  recommended?: boolean;
}

/** How a waiting card can be answered right there (docs/layout.md 11.2). */
export type AnswerData =
  /** A permission: allowed once. */
  | { kind: "allow" }
  /** A few quick answers; the menu ends with 「打开会话」. */
  | { kind: "choose"; choices: QuickChoice[] }
  /** Too long to answer on a card (a plan, several questions): open the conversation. */
  | { kind: "open"; label: string };

export type AnswerPick = { kind: "allow" } | { kind: "choose"; index: number };

export interface WaitingCardData {
  emoji?: string;
  title: string;
  /** What it asks: 「Leader 求助：…」, or for a permission 「要运行」 with the command in `code`. */
  ask: string;
  /** A permission's command or file, in monospace on one line; a path keeps its end. */
  code?: string;
  /** What a permission lets through (the command, the file), for 「已允许这一次：…」. */
  subject?: string;
  /** The kind of card it answers; none: a question with no card, answered by a message. */
  card?: InteractionView["kind"];
  /** Third line. */
  meta: CardState;
  files: FileData[];
  answer: AnswerData;
}

const filesOf = (session: SessionView): FileData[] => session.escalation?.files ?? [];

export function keeperRow(snapshot: HubSnapshot, keeper: SessionView): KeeperRowData {
  const working = leadersOf(snapshot, keeper.id).filter((l) => l.attention === "working");
  const from = keeper.attention === "waiting" ? sessionById(snapshot, keeper.escalation?.fromId) : undefined;
  return {
    project: keeper.project,
    name: NAMES.keeper(keeper.project),
    where: keeperWhere(snapshot, keeper),
    state: { ...keeperState(snapshot, keeper), detail: from ? `来自 Leader ${sessionName(from)}` : undefined },
    words: keeper.attention === "waiting" && keeper.escalation ? keeper.escalation.text : keeper.brief?.now || lastWords(snapshot, keeper.id),
    files: filesOf(keeper),
    faces: working.slice(0, 3).map((l) => ({ id: l.id, project: l.project, agent: l.agent, emoji: l.emoji })),
    moreFaces: Math.max(0, working.length - 3),
  };
}

/**
 * The state line of a brief: 「● 工作中 · 25 分钟」. Workers are not
 * counted: the user leaves them to their Leader, and when one's trouble
 * matters the Leader says so in its brief or asks.
 */
function briefState(snapshot: HubSnapshot, session: SessionView, now: number): CardState {
  if (hasParentToldTrouble(snapshot, session) && session.trouble) {
    return {
      tone: "working",
      text: ATTENTION_WORD.working,
      detail: stalledParentToldText(Math.max(0, now - session.trouble.sinceMs), parentToldLabel(snapshot, session)),
      detailTone: "warning",
    };
  }
  const time: CardTime =
    session.attention === "working"
      ? { since: session.turnStartedAt ?? session.updatedAt, now, style: "for" }
      : session.attention === "waiting"
        ? { since: session.escalation?.at ?? session.updatedAt, now, style: "ago" }
        : { text: rowTime(session.updatedAt, now) };
  return { tone: session.ended ? "offline" : ATTENTION_TONE[session.attention], text: session.ended ? "熄火" : ATTENTION_WORD[session.attention], time };
}

/**
 * A Leader's brief in three lines (docs/layout.md 11.2): goal; what it is
 * on (when it is out, 「结果：…」); state and time.
 */
export function leaderCard(snapshot: HubSnapshot, leader: SessionView): LeaderCardData {
  const now = leader.ended && leader.brief?.outcome ? `结果：${leader.brief.outcome}` : leader.brief?.now || lastWords(snapshot, leader.id);
  return {
    emoji: leader.emoji,
    title: sessionName(leader),
    now: now || "\u00a0",
    state: briefState(snapshot, leader, snapshot.now),
  };
}

/** The card an escalation answers, wherever it lives (a Worker's stays in the Worker). */
export function escalationCard(snapshot: HubSnapshot, session: SessionView): InteractionView | undefined {
  const card = session.escalation?.card;
  if (!card) return undefined;
  for (const turn of snapshot.details[card.sessionId]?.turns ?? []) {
    for (const block of turn.blocks) {
      if (block.kind === "interaction" && block.interaction.id === card.interactionId) return block.interaction;
    }
  }
  return undefined;
}

const quick = (options: ReadonlyArray<{ label: string; description?: string; recommended?: boolean }>): QuickChoice[] =>
  choicesOf(options).map((c) => (c.recommended ? { label: c.label, recommended: true } : { label: c.label }));

function canAllowFromRow(permission: Extract<InteractionView, { kind: "permission" }>): boolean {
  return permission.state === "pending" && !permission.destructive && permission.scopes.includes("once") && Boolean(permission.summary.trim());
}

export function answerData(snapshot: HubSnapshot, session: SessionView): AnswerData {
  const escalation = session.escalation;
  const interaction = escalationCard(snapshot, session);
  if (interaction?.state === "pending") {
    // One that cannot be undone is never allowed from a card away from it (ui-guidelines 6.4): it opens the session.
    // The row's 「允许」 is this once: a card that cannot (a runtime agent's) or must not be (6.4) opens the session.
    if (interaction.kind === "permission") return canAllowFromRow(interaction) ? { kind: "allow" } : { kind: "open", label: "打开会话" };
    if (interaction.kind === "dialog") return { kind: "choose", choices: interaction.options.map((o) => ({ label: o.label })) };
    if (interaction.kind === "plan") return { kind: "open", label: "看计划" };
    if (interaction.kind === "form") return { kind: "open", label: "填写表单" };
    const only = interaction.questions.length === 1 ? interaction.questions[0] : undefined;
    if (only && !only.multiSelect && !questionHasPreviews(only.options)) return { kind: "choose", choices: quick(only.options) };
  }
  if (!escalation?.card && escalation?.options?.length) return { kind: "choose", choices: quick(escalation.options.map((label) => ({ label }))) };
  return { kind: "open", label: "回答" };
}

/**
 * A session waiting on the user. `home`: in a list of those that ask, whose title already
 * says the state, so the third line says where it is (ui-guidelines 0.4).
 * `beside`: anywhere else (a Keeper's conversation, its Leaders' column),
 * with the state's dot and words. A Worker is never named.
 */
export function waitingCard(snapshot: HubSnapshot, session: SessionView, place: "home" | "beside"): WaitingCardData {
  const trouble = hasUserTrouble(snapshot, session) ? session.trouble : undefined;
  const isKeeper = session.role === "keeper";
  const where = keeperWhere(snapshot, session);
  const title = isKeeper ? `${NAMES.keeper(session.project)}${where ? ` · ${where}` : ""}` : sessionName(session);
  if (trouble) {
    const detail = [session.role === "solo" ? "其他会话" : null].filter(Boolean).join(" · ") || undefined;
    const troubleTime: CardTime | undefined = trouble.kind === "interrupted" ? { since: trouble.sinceMs, now: snapshot.now, style: "ago" } : undefined;
    return {
      emoji: session.emoji,
      title,
      ask: trouble.kind === "stalled" ? stalledProgressText(Math.max(0, snapshot.now - trouble.sinceMs)) : "已中断",
      meta:
        place === "home"
          ? { text: session.project || sessionName(session), detail, ...(troubleTime ? { time: troubleTime } : {}) }
          : { tone: "waiting", text: "待处理", ...(troubleTime ? { time: troubleTime } : {}) },
      files: [],
      answer: { kind: "open", label: "打开会话" },
    };
  }
  const at = session.escalation?.at ?? session.updatedAt;
  const from = sessionById(snapshot, session.escalation?.fromId);
  const detail = [isKeeper && from ? `来自 Leader ${sessionName(from)}` : null, session.role === "solo" ? "其他会话" : null].filter(Boolean).join(" · ") || undefined;
  const card = escalationCard(snapshot, session);
  const permission = card?.kind === "permission" && card.state === "pending" ? card : undefined;
  return {
    emoji: session.emoji,
    subject: permission?.summary,
    card: card?.state === "pending" ? card.kind : undefined,
    title,
    // A permission says what it would run, in monospace (Android 11.7); a path keeps its end.
    ask: permission ? permissionToolWords(permission.tool).shortTitle : `${session.role === "leader" ? "Leader 求助：" : ""}${session.escalation?.text ?? session.brief?.ask ?? ""}`,
    code: permission ? (permission.tool === "edit" ? middleTruncate(permission.summary, 40) : permission.summary) : undefined,
    meta:
      place === "home"
        ? { text: session.project || sessionName(session), detail, time: { since: at, now: snapshot.now, style: "ago" } }
        : { tone: "waiting", text: pendingWord(card?.state === "pending" ? card.kind : "question"), time: { since: at, now: snapshot.now, style: "ago" } },
    files: filesOf(session),
    answer: answerData(snapshot, session),
  };
}

/** A pick on a home card as the card and the answer it makes, so its words come from model/answered.ts like the session page's. */
function picked(data: Pick<WaitingCardData, "answer" | "subject" | "card">, pick: AnswerPick): { interaction: InteractionView; resolution: Resolution } {
  if (pick.kind === "allow") {
    return {
      interaction: { kind: "permission", id: "", tool: "shell", summary: data.subject ?? "", scopes: ["once"], state: "pending" },
      resolution: { kind: "permission", allow: true, scope: "once" },
    };
  }
  const label = data.answer.kind === "choose" ? (data.answer.choices[pick.index]?.label ?? "") : "";
  if (data.card === "dialog") {
    return { interaction: { kind: "dialog", id: "", title: "", options: [{ key: label, label }], state: "pending" }, resolution: { kind: "dialog", key: label } };
  }
  return { interaction: { kind: "question", id: "", questions: [], state: "pending" }, resolution: { kind: "answer", text: label } };
}

const DONE_WORD: Record<Resolution["kind"], string> = { permission: "已允许", answer: "已回答", dialog: "已选", plan: "已批准", form: "已提交", handBack: "已交回" };

/** What a card says once its answer went through (ui-guidelines 5.11): the button's word and the line, as on the session page. */
export function answeredWords(data: Pick<WaitingCardData, "answer" | "subject" | "card">, pick: AnswerPick): { word: string; line: string } {
  const { interaction, resolution } = picked(data, pick);
  return { word: DONE_WORD[resolution.kind], line: resolutionLine(interaction, resolution) };
}

/** What a card says under itself when its answer did not go through: what failed, then the reason (5.4). */
export function failedWords(data: Pick<WaitingCardData, "answer" | "subject" | "card">, pick: AnswerPick, reason: string): string {
  return failedLine(picked(data, pick).resolution, reason);
}

/** Why answer() refuses to allow from a row: a permission that cannot be undone is answered on the session page's whole card (6.4). */
export const DESTRUCTIVE_FROM_ROW = "改不回来，要在会话里的权限卡上答";

/**
 * Sends what was picked on a waiting card: allows the card once, answers
 * it, or, for a question with no card, sends the answer as a message.
 * Rejects as the transport does; nothing is retried (ui-guidelines 5.7).
 * Never allows a permission that cannot be undone (6.4), whatever the
 * row shows: the session page's permission card answers those itself
 * (transport.respond), not through here.
 */
export function answer(transport: Transport, snapshot: HubSnapshot, session: SessionView, pick: AnswerPick): Promise<void> {
  const card = session.escalation?.card;
  const interaction = escalationCard(snapshot, session);
  const respond = (resolution: Resolution) => transport.respond(card?.sessionId ?? session.id, card?.interactionId ?? "", resolution);
  if (pick.kind === "allow") {
    if (interaction?.kind === "permission" && interaction.destructive) return Promise.reject(new Error(DESTRUCTIVE_FROM_ROW));
    if (interaction?.kind !== "permission" || !canAllowFromRow(interaction)) return Promise.reject(new Error("请打开会话确认这一步"));
    return respond({ kind: "permission", allow: true, scope: "once" });
  }
  const choice = answerData(snapshot, session);
  const text = choice.kind === "choose" ? choice.choices[pick.index]?.label : undefined;
  if (text === undefined) return Promise.reject(new Error("没有这个选项"));
  if (interaction?.kind === "dialog") {
    const option = interaction.options.find((o) => o.label === text);
    return option ? respond({ kind: "dialog", key: option.key }) : Promise.reject(new Error("没有这个选项"));
  }
  if (interaction?.kind === "question") return respond({ kind: "answer", text });
  return transport.send(session.id, text);
}
