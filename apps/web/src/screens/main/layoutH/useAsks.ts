import { useEffect, useRef, useState } from "react";

import { homeSessions } from "@/model/boards";
import { escalationCard, waitingCard, type AnswerPick, type WaitingCardData } from "@/model/cards";
import { useHub, useTransport } from "@/model/hub";
import { DraftId } from "@/model/messageId";
import { keeperWhere, projectById, sessionById, sessionProjectKey } from "@/model/selectors";
import { MaybeDoneError } from "@/model/transport";
import { hasUserTrouble, interruptedBatchKey, troubleLineText } from "@/model/trouble";
import type { HubSnapshot, InteractionView, SessionView as Session, TroubleView } from "@/model/types";
import { hasWorktreeAsk, WORKTREE_ASK_QUESTION } from "@/model/worktree";
import { NAMES } from "@/model/names";
import { useAnnounce } from "@/ui/LiveRegion";

import { useAnswer } from "../../session/useAnswer";
import { askTarget, pendingOf, workerAsks } from "../layoutI/model";
import { nameOf } from "./names";

/** An answer stays on its row, saying how it went, about this long before the row closes (5.11). */
export const ANSWERED_MS = 2000;

export type PendingPermission = Extract<InteractionView, { kind: "permission" }>;

/** What a row has to ask the user, worked out for layout H's in-place answer. */
export interface Ask {
  /** The session the answer goes to: the row's, or for a Leader whose Worker asks, the Leader with that Worker's card (askTarget). */
  session: Session;
  /** The Worker it comes from, when a Leader passes one up. */
  worker?: Session;
  /** Tells this question from the next (its time and words): a panel keyed by it starts afresh on a new one. */
  question: string;
  data: WaitingCardData;
  /** The pending permission, when that is what it asks. */
  permission?: PendingPermission;
  /** A permission that cannot be undone: never one click from a row (6.4); the row opens the session. */
  destructive: boolean;
  /** Stall or interruption attached to `session` when `hub.caps.trouble` is active. */
  trouble?: TroubleView;
  onAnswer: (pick: AnswerPick) => Promise<void>;
  /** An answer that may have gone through (MaybeDoneError) keeps the row until its notice is closed (5.7): close it. */
  letGo: () => void;
  /** A question asked in words (repliesInWords): the line under it. Absent for a card. */
  reply?: ReplyControls;
}

/**
 * The line that answers a question asked in words. Its draft lives with
 * the row, not the panel (a card that comes and goes does not lose it),
 * under the question it answers: a new question starts empty.
 */
export interface ReplyControls {
  text: string;
  onText: (text: string) => void;
  onFocus: (focused: boolean) => void;
  /** On its way: the send button turns, the quick answers wait (1.8). */
  sending: boolean;
  /** The words that went through, while the row says so (5.11). */
  sent?: string;
  /** Sends the words as a message to the session that asked, one message id per draft (messageId.ts). */
  send: (text: string) => Promise<void>;
}

/** Why words are not sent: a card came up meanwhile, and words would land in its menu. */
export const CARD_NOW = "它现在在等你答一张卡，打开会话看看";

/** A card waits on it: one placed in its turns, or one the Firelink counts that is not here yet or that its Leader handles. */
function hasCard(hub: HubSnapshot, s: Session): boolean {
  return (s.pendingCards ?? 0) > 0 || pendingOf(hub, s.id).length > 0;
}

/**
 * A question asked in words, with no card: a Leader or a Keeper asking in
 * its reply, or the row's escalation without an interaction. Its row
 * answers with a line of text, sent as a message (docs/web-ui.md 9). Never
 * while any card waits on that session, placed here or not: words typed
 * into an agent showing a menu would land in the menu.
 */
export function repliesInWords(hub: HubSnapshot, s: Session): boolean {
  if (hasUserTrouble(hub, s) || hasWorktreeAsk(hub, s)) return false;
  return s.attention === "waiting" && !s.escalation?.card && Boolean(s.escalation?.text || s.brief?.ask) && !hasCard(hub, s);
}

/** Tells one question from the next: its time and words. A new one starts with an empty line; one answered stays answered while the Firelink still shows it. */
function questionKey(s: Session): string {
  if (s.trouble && !s.trouble.parentTold) {
    return `trouble:${s.trouble.kind}:${s.trouble.sinceMs}:${s.trouble.step}:${s.trouble.nudgedAtMs ?? 0}:${s.trouble.batchId ?? ""}:${s.trouble.batchSize ?? 0}`;
  }
  if (s.ended && s.worktree?.state === "ask") {
    return `worktree:${s.worktree.branch}:${s.worktree.dir}`;
  }
  return `${s.escalation?.at ?? ""}|${s.escalation?.text ?? s.brief?.ask ?? ""}`;
}

/** The question the row of `id` asks now (askTarget), as questionKey tells it; none when it asks nothing. */
export function askKey(hub: HubSnapshot, id: string): string | undefined {
  const s = sessionById(hub, id);
  const target = s && askTarget(hub, s);
  return target ? questionKey(target.session) : undefined;
}

/**
 * Waiting on the user, as layouts H and I mark it: a red dot on the
 * Keeper's, the Leader's or the solo session's row. A Worker asks through
 * its Leader's row, whether or not the Leader itself waits (askTarget).
 */
export function asksUser(hub: HubSnapshot, s: Session): boolean {
  return askTarget(hub, s) !== undefined;
}

/** Every row the user has something to answer on, as the answer reads it (askTarget), the longest waiting first. */
export function asking(hub: HubSnapshot): Session[] {
  return hub.sessions
    .flatMap((s) => {
      const target = askTarget(hub, s);
      return target ? [target.session] : [];
    })
    .sort((a, b) => (a.trouble?.sinceMs ?? a.escalation?.at ?? a.updatedAt) - (b.trouble?.sinceMs ?? b.escalation?.at ?? b.updatedAt));
}

function pendingPermission(hub: HubSnapshot, s: Session): PendingPermission | undefined {
  const card = escalationCard(hub, s);
  return card?.kind === "permission" && card.state === "pending" ? card : undefined;
}

/** The waiting card's data with layout H's names; a destructive permission only opens. */
export function askData(hub: HubSnapshot, s: Session): WaitingCardData {
  const data = waitingCard(hub, s, "beside");
  const where = s.role === "keeper" ? keeperWhere(hub, s) : undefined;
  const title = s.role === "keeper" ? `${NAMES.keeper(s.project)}${where ? ` · ${where}` : ""}` : nameOf(s);
  if (hasUserTrouble(hub, s)) return { ...data, title };
  if (hasWorktreeAsk(hub, s)) {
    return { ...data, title, ask: WORKTREE_ASK_QUESTION, answer: { kind: "open", label: "打开会话" } };
  }
  const permission = pendingPermission(hub, s);
  // On the Leader's own row 「Leader 求助：」 says what the row already says (0.4).
  const ask = permission ? data.ask : (s.escalation?.text ?? s.brief?.ask ?? data.ask);
  return permission?.destructive ? { ...data, title, ask, answer: { kind: "open", label: "打开会话" } } : { ...data, title, ask };
}

/** What a row says it asks, in one line: the question, or 「要运行 npm test」. */
export function askLine(data: WaitingCardData): string {
  return data.code ? `${data.ask} ${data.code}` : data.ask;
}

/** An item in the IA-1 「需要你 N」 section: one entry per conversation waiting for the user. */
export interface NeedYouItem {
  session: Session;
  worker?: Session;
  title: string;
  where: string;
  question: string;
  trouble?: TroubleView;
}

/** Several sessions interrupted together (`batch_size > 1`), rendered as one grouped notice. */
export interface BatchInterruptedGroup {
  key: string;
  count: number;
  items: NeedYouItem[];
}

export type NeedYouEntry =
  | { kind: "item"; item: NeedYouItem }
  | { kind: "batch"; group: BatchInterruptedGroup };

/** Collects all pending cards belonging to `targetSession` (its escalation, own pending cards, and for Leaders its Workers' pending cards). */
function pendingCardsFor(hub: HubSnapshot, targetSession: Session): InteractionView[] {
  const seen = new Set<string>();
  const cards: InteractionView[] = [];
  const add = (card: InteractionView | undefined) => {
    if (!card || card.state !== "pending" || seen.has(card.id)) return;
    seen.add(card.id);
    cards.push(card);
  };
  add(escalationCard(hub, targetSession));
  for (const card of pendingOf(hub, targetSession.id)) add(card);
  if (targetSession.role === "leader") {
    for (const ask of workerAsks(hub, targetSession)) add(ask.interaction);
  }
  return cards;
}

/** Priority tier matching buildHomeModel (design-system 4.3): error & destructive first (highest tier across all pending cards), then approvals/questions, then escalations/worktree. */
function needItemPriority(hub: HubSnapshot, targetSession: Session, trouble: TroubleView | undefined, worktreeAsk: boolean): number {
  if (trouble) return 0;
  const cards = pendingCardsFor(hub, targetSession);
  if (cards.some((card) => card.kind === "permission" && card.destructive)) return 0;
  if (cards.length > 0) return 1;
  if (worktreeAsk) return 2;
  if (targetSession.escalation && !targetSession.escalation.card) return 2;
  return 1;
}

/** Every conversation waiting on the user (Smiths, Leaders including Worker asks, detached Workers, solo sessions, and user-facing trouble). */
export function needYouItems(hub: HubSnapshot): NeedYouItem[] {
  const out: Array<{ item: NeedYouItem; priority: number; since: number }> = [];
  for (const s of homeSessions(hub)) {
    const target = askTarget(hub, s);
    if (!target) continue;
    const trouble = hasUserTrouble(hub, target.session) ? target.session.trouble : undefined;
    const worktreeAsk = !trouble && hasWorktreeAsk(hub, target.session);
    const parent = s.role === "worker" && s.parentId ? sessionById(hub, s.parentId) : undefined;
    const projectKey = sessionProjectKey(hub, s) || (parent ? sessionProjectKey(hub, parent) : "");
    const hasProject = Boolean(projectKey && projectById(hub, projectKey));
    const projectName = (projectKey ? projectById(hub, projectKey)?.name : undefined) ?? (s.project || parent?.project || "");
    const raw = askLine(askData(hub, target.session)).trim();
    const question = trouble
      ? troubleLineText(trouble, hub.now)
      : worktreeAsk
        ? WORKTREE_ASK_QUESTION
        : !raw || raw.endsWith("：")
          ? (target.session.brief?.now || s.brief?.now || "等你确认")
          : raw;
    const where =
      s.role === "super"
        ? ""
        : s.role === "worker"
          ? projectName
            ? `${projectName} · Worker`
            : "Worker"
          : s.role === "solo" || (hub.hub.caps.ledger && !hasProject)
            ? "独行"
            : projectName || "独行";
    const priority = needItemPriority(hub, target.session, trouble, worktreeAsk);
    const since = target.session.trouble?.sinceMs ?? target.session.escalation?.at ?? target.session.updatedAt;
    out.push({
      item: {
        session: s,
        worker: target.worker,
        title: nameOf(s),
        where,
        question,
        ...(trouble ? { trouble } : {}),
      },
      priority,
      since,
    });
  }
  return out
    .sort((a, b) => a.priority - b.priority || a.since - b.since)
    .map((entry) => entry.item);
}

/**
 * Collapses multiple interrupted sessions sharing a batch (more than one still
 * waiting and listed) into a single grouped entry counted by listed members;
 * when only one remains, keeps it as a normal interrupted ask.
 */
export function partitionNeedYou(items: readonly NeedYouItem[], hub: Pick<HubSnapshot, "hub">): NeedYouEntry[] {
  if (!hub.hub.caps.trouble) return items.map((item) => ({ kind: "item", item }));
  const grouped = new Map<string, NeedYouItem[]>();
  for (const item of items) {
    const key = interruptedBatchKey(item.trouble);
    if (!key) continue;
    grouped.set(key, [...(grouped.get(key) ?? []), item]);
  }
  const emitted = new Set<string>();
  const out: NeedYouEntry[] = [];
  for (const item of items) {
    const key = interruptedBatchKey(item.trouble);
    const members = key ? grouped.get(key) : undefined;
    if (!key || !members || members.length <= 1) {
      out.push({ kind: "item", item });
      continue;
    }
    if (emitted.has(key)) continue;
    emitted.add(key);
    out.push({
      kind: "batch",
      group: {
        key,
        count: members.length,
        items: members,
      },
    });
  }
  return out;
}

/** What a red dot says to screen readers (docs/layout.md 12.3): 「acme-api Keeper，有 1 件要你回答」. */
export function askSpoken(count = 1): string {
  return `有 ${count} 件要你回答`;
}

export interface AskOptions {
  /** Read a new question out once (10.5); one place per screen does, so it is not read twice. */
  announce: boolean;
  /** The button of a permission that cannot be undone, which only opens (6.4). */
  openLabel?: string;
  /**
   * Answer a question asked in words with a line on the row. Layout I
   * does not: the session's tab pins the question above its own input
   * (PinnedAsk), and one draft in two places would be two messages.
   */
  replyInPlace?: boolean;
}

/** What a row showed when the user began on it: kept while the answer is sent or the line is written in. */
interface Kept {
  session: Session;
  worker?: Session;
  data: WaitingCardData;
  permission?: PendingPermission;
  trouble?: TroubleView;
  words: boolean;
  key: string;
}

/** An answer on its way, gone through (said for 2 s), or that may have gone through (said until closed). */
interface Answering extends Kept {
  phase: "sending" | "done" | "failed";
  /** The words, for an answer in words. */
  text?: string;
}

interface Draft {
  key: string;
  text: string;
  focused: boolean;
  ids: DraftId;
}

/** At most this long a row answered in words goes without its red dot while the Firelink still shows the question (layout.md 12.3). */
export const ANSWERED_HOLD_MS = 60_000;

/** A row answered in words, by the question answered and when (hub time). */
interface AnsweredMark {
  key: string;
  at: number;
}

/** Still answered: the same question shows, for at most a minute; a Firelink that never clears it gets its red dot back. */
export function stillAnswered(mark: AnsweredMark | undefined, liveKey: string | undefined, now: number): boolean {
  return mark !== undefined && liveKey === mark.key && now - mark.at < ANSWERED_HOLD_MS;
}

/**
 * The user is on the row's line (words in it, or the focus) for the
 * question shown now. A draft for a question that is gone keeps its words
 * (it comes back if that question does) but holds nothing: no red dot,
 * nothing to send to a session that no longer asks.
 */
export function writingOn(d: Pick<Draft, "key" | "text" | "focused"> | undefined, liveKey: string | undefined): boolean {
  return Boolean(d && liveKey === d.key && (d.text !== "" || d.focused));
}

/**
 * Answers that may have gone through (MaybeDoneError) hold their row only
 * while it stays open on that question, for the notice to be read: let go
 * once another row (or none) is open, or a new question shows. One whose
 * question just went stays while open.
 */
export function failedToRelease(entries: ReadonlyArray<{ id: string; key: string; phase: Answering["phase"] }>, expanded: string | null, keyOf: (id: string) => string | undefined): string[] {
  return entries
    .filter((e) => {
      if (e.phase !== "failed") return false;
      const live = keyOf(e.id);
      return expanded !== e.id || (live !== undefined && live !== e.key);
    })
    .map((e) => e.id);
}

function without<V>(map: ReadonlyMap<string, V>, ids: readonly string[]): ReadonlyMap<string, V> {
  const next = new Map(map);
  for (const id of ids) next.delete(id);
  return next;
}

/**
 * Answers in place on layouts H and I: which row is open (one at a time),
 * what each waiting row asks (askTarget: a Worker's card on its Leader's
 * row), and an answer kept on its row while it is sent and for 2 s after,
 * saying how it went (5.11), then the row closes. A row stays while the
 * user writes in its line; one answered in words stays answered while the
 * Firelink is slow to say so.
 */
export function useAsks({ announce: speaks, openLabel, replyInPlace = true }: AskOptions) {
  const hub = useHub();
  const answerFor = useAnswer();
  const transport = useTransport();
  const announce = useAnnounce();
  const [expanded, setExpanded] = useState<string | null>(null);
  const [answering, setAnswering] = useState<ReadonlyMap<string, Answering>>(new Map());
  const [drafts, setDrafts] = useState<ReadonlyMap<string, Draft>>(new Map());
  // Rows answered in words, by the question answered: no red dot while the Firelink still shows it.
  const [answered, setAnswered] = useState<ReadonlyMap<string, AnsweredMark>>(new Map());
  const timers = useRef(new Set<ReturnType<typeof setTimeout>>());
  useEffect(() => {
    const pending = timers.current;
    return () => pending.forEach(clearTimeout);
  }, []);

  // Once the question changed or went, the answered mark goes; so does a line written for a question in words that another one replaced.
  const staleAnswered = [...answered].filter(([id, mark]) => !stillAnswered(mark, askKey(hub, id), hub.now)).map(([id]) => id);
  if (staleAnswered.length) setAnswered((now) => without(now, staleAnswered));
  const staleFailed = failedToRelease(
    [...answering].map(([id, a]) => ({ id, key: a.key, phase: a.phase })),
    expanded,
    (id) => askKey(hub, id),
  );
  if (staleFailed.length) setAnswering((now) => without(now, staleFailed));
  const staleDrafts = [...drafts]
    .filter(([id, d]) => {
      const s = sessionById(hub, id);
      const target = s && askTarget(hub, s);
      return target !== undefined && repliesInWords(hub, target.session) && questionKey(target.session) !== d.key;
    })
    .map(([id]) => id);
  if (staleDrafts.length) setDrafts((now) => without(now, staleDrafts));

  const list = asking(hub);
  const known = useRef<Set<string> | null>(null);
  useEffect(() => {
    if (!speaks) return;
    const keys = list.map((s) => `${s.id}@${s.escalation?.at ?? s.updatedAt}`);
    if (known.current === null) {
      known.current = new Set(keys);
      return;
    }
    list.forEach((s, i) => {
      const key = keys[i] ?? s.id;
      if (known.current?.has(key)) return;
      known.current?.add(key);
      announce(`${nameOf(s)}：${askData(hub, s).ask}`);
    });
  });

  const release = (id: string) => setAnswering((now) => without(now, [id]));
  const phase = (id: string, next: Answering["phase"]) =>
    setAnswering((now) => {
      const at = now.get(id);
      return at ? new Map(now).set(id, { ...at, phase: next }) : now;
    });

  // The row keeps what it showed while the answer is sent and for 2 s after it went through (5.11). A failure lets it
  // go at once; one that may have gone through keeps it until its notice is closed (5.7).
  const hold = (id: string, kept: Kept, sending: Promise<void>, text?: string) => {
    setAnswering((now) => new Map(now).set(id, { ...kept, phase: "sending", text }));
    return sending.then(
      () => {
        phase(id, "done");
        const timer = setTimeout(() => {
          timers.current.delete(timer);
          // Words are taken up by the agent's next turn, which the Firelink may show late: until then, at most a minute,
          // the row stays answered. Only words that went in (delivery yes; none rejects in the transport).
          if (text !== undefined) {
            const mark = { key: kept.key, at: Date.now() };
            setAnswered((now) => new Map(now).set(id, mark));
            const expire = setTimeout(() => {
              timers.current.delete(expire);
              setAnswered((now) => (now.get(id) === mark ? without(now, [id]) : now));
            }, ANSWERED_HOLD_MS);
            timers.current.add(expire);
          }
          release(id);
          setExpanded((open) => (open === id ? null : open));
        }, ANSWERED_MS);
        timers.current.add(timer);
      },
      (e: unknown) => {
        if (e instanceof MaybeDoneError) phase(id, "failed");
        else release(id);
        throw e;
      },
    );
  };

  const draftChange = (id: string, kept: Kept, change: Partial<Pick<Draft, "text" | "focused">>) =>
    setDrafts((now) => {
      const at = now.get(id);
      const draft = at && at.key === kept.key ? at : { key: kept.key, text: "", focused: false, ids: new DraftId() };
      return new Map(now).set(id, { ...draft, ...change });
    });

  const replyFor = (id: string, kept: Kept, held: Answering | undefined): ReplyControls => {
    const at = drafts.get(id);
    const draft = at && at.key === kept.key ? at : undefined;
    return {
      text: draft?.text ?? "",
      onText: (text) => draftChange(id, kept, { text }),
      onFocus: (focused) => draftChange(id, kept, { focused }),
      sending: held?.phase === "sending" && held.text !== undefined,
      sent: held?.phase === "done" ? held.text : undefined,
      send: (text) => {
        const live = sessionById(hub, kept.session.id);
        if (live && hasCard(hub, live)) return Promise.reject(new Error(CARD_NOW));
        const ids = draft?.ids ?? new DraftId();
        return hold(id, kept, transport.send(kept.session.id, text, undefined, ids.for(text)), text).then(() => ids.sent());
      },
    };
  };

  const build = (id: string, kept: Kept, held?: Answering): Ask => ({
    session: kept.session,
    worker: kept.worker,
    question: kept.key,
    data: kept.data,
    permission: kept.permission,
    destructive: Boolean(kept.permission?.destructive),
    ...(kept.trouble ? { trouble: kept.trouble } : {}),
    onAnswer: (pick) => hold(id, kept, answerFor(kept.session)(pick)),
    letGo: () => release(id),
    reply: kept.words ? replyFor(id, kept, held) : undefined,
  });

  const fresh = (target: { session: Session; worker?: Session }): Kept => {
    const session = target.session;
    const trouble = hasUserTrouble(hub, session) ? session.trouble : undefined;
    const permission = trouble ? undefined : pendingPermission(hub, session);
    const data = askData(hub, session);
    return {
      session,
      worker: target.worker,
      // One that cannot be undone is never one click from a row (6.4): it only opens where the whole card is.
      data: permission?.destructive && openLabel ? { ...data, answer: { kind: "open" as const, label: openLabel } } : data,
      permission,
      trouble,
      words: replyInPlace && !permission && repliesInWords(hub, session),
      key: questionKey(session),
    };
  };

  const askOf = (s: Session): Ask | undefined => {
    const held = answering.get(s.id);
    if (held) return build(s.id, held, held);
    const target = askTarget(hub, s);
    if (target) {
      const kept = fresh(target);
      return stillAnswered(answered.get(s.id), kept.key, hub.now) ? undefined : build(s.id, kept);
    }
    // The question went (answered elsewhere): no red dot, nothing to send; a draft keeps its words for when it comes back.
    return undefined;
  };

  const held = (id: string) => answering.has(id) || writingOn(drafts.get(id), askKey(hub, id));
  // askOf's rule, without building the answers: has the row something to answer (or is the user on it)?
  const asksNow = (s: Session): boolean => {
    if (held(s.id)) return true;
    const target = askTarget(hub, s);
    return target !== undefined && !stillAnswered(answered.get(s.id), questionKey(target.session), hub.now);
  };
  // A row whose question went away by other means (answered on another device) closes, unless the user is on it.
  const openRow = expanded ? sessionById(hub, expanded) : undefined;
  const open = expanded && (held(expanded) || (openRow && asksNow(openRow))) ? expanded : null;

  return {
    askOf,
    held,
    answered: (id: string) => !answering.has(id) && stillAnswered(answered.get(id), askKey(hub, id), hub.now),
    /** Something to answer anywhere, for the bar's red dot: not a question just answered in words. */
    anyAsks: list.some(asksNow),
    expanded: open,
    // Moving away from a row lets go of an answer there that may have gone through (failedToRelease): its notice was seen.
    toggle: (id: string) => setExpanded((now) => (now === id ? null : id)),
    collapse: () => setExpanded(null),
  };
}
