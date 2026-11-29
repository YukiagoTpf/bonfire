import { useEffect, useRef, useState } from "react";

import { escalationCard, waitingCard, type AnswerPick, type WaitingCardData } from "@/model/cards";
import { useHub, useTransport } from "@/model/hub";
import { keeperWhere } from "@/model/selectors";
import type { HubSnapshot, InteractionView, SessionView as Session } from "@/model/types";
import { NAMES } from "@/model/names";
import { useAnnounce } from "@/ui/LiveRegion";

import { useAnswer } from "../../session/useAnswer";
import { askTarget } from "../layoutI/model";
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
  data: WaitingCardData;
  /** The pending permission, when that is what it asks. */
  permission?: PendingPermission;
  /** A permission that cannot be undone: never one click from a row (6.4); the row opens the session. */
  destructive: boolean;
  onAnswer: (pick: AnswerPick) => Promise<void>;
  /**
   * A question asked in words (repliesInWords): the user's own words, sent
   * as a message to the session that asked, with the draft's message id
   * (messageId.ts). Absent for a card.
   */
  reply?: (text: string, messageId: string) => Promise<void>;
}

/**
 * A question asked in words, with no card: a Leader or a Smith asking in
 * its reply, or the row's escalation without an interaction. Its row
 * answers with a line of text, sent as a message (docs/web-ui.md 9), as
 * layout I's pinned question does (PinnedAsk). A Worker's card passed up
 * through its Leader is a card.
 */
export function repliesInWords(s: Session): boolean {
  return s.attention === "waiting" && !s.escalation?.card && Boolean(s.escalation?.text || s.brief?.ask);
}

/**
 * Waiting on the user, as layouts H and I mark it: a red dot on the
 * Smith's, the Leader's or the solo session's row. A Worker asks through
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
    .sort((a, b) => (a.escalation?.at ?? a.updatedAt) - (b.escalation?.at ?? b.updatedAt));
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
  const permission = pendingPermission(hub, s);
  // On the Leader's own row 「Leader 求助：」 says what the row already says (0.4).
  const ask = permission ? data.ask : (s.escalation?.text ?? s.brief?.ask ?? data.ask);
  return permission?.destructive ? { ...data, title, ask, answer: { kind: "open", label: "打开会话" } } : { ...data, title, ask };
}

/** What a row says it asks, in one line: the question, or 「要运行 npm test」. */
export function askLine(data: WaitingCardData): string {
  return data.code ? `${data.ask} ${data.code}` : data.ask;
}

/** What a red dot says to screen readers (docs/layout.md 12.3): 「acme-api Smith，有 1 件要你回答」. */
export function askSpoken(count = 1): string {
  return `有 ${count} 件要你回答`;
}

export interface AskOptions {
  /** Read a new question out once (10.5); one place per screen does, so it is not read twice. */
  announce: boolean;
  /** The button of a permission that cannot be undone, which only opens (6.4). */
  openLabel?: string;
}

/**
 * Answers in place on layouts H and I: which row is open (one at a time),
 * what each waiting row asks (askTarget: a Worker's card on its Leader's
 * row), and an answer kept on its row while it is sent and for 2 s after,
 * saying how it went (5.11), then the row closes.
 */
export function useAsks({ announce: speaks, openLabel }: AskOptions) {
  const hub = useHub();
  const answerFor = useAnswer();
  const transport = useTransport();
  const announce = useAnnounce();
  const [expanded, setExpanded] = useState<string | null>(null);
  const [answering, setAnswering] = useState<ReadonlyMap<string, { data: WaitingCardData; worker?: Session; words: boolean }>>(new Map());
  const timers = useRef(new Set<ReturnType<typeof setTimeout>>());
  useEffect(() => {
    const pending = timers.current;
    return () => pending.forEach(clearTimeout);
  }, []);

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

  const release = (id: string) =>
    setAnswering((now) => {
      const next = new Map(now);
      next.delete(id);
      return next;
    });

  // The row keeps what it showed while the answer is sent and for 2 s after it went through (5.11); a failure lets it go at once.
  const hold = (id: string, kept: { data: WaitingCardData; worker?: Session; words: boolean }, sending: Promise<void>) => {
    setAnswering((now) => new Map(now).set(id, kept));
    return sending.then(
      () => {
        const timer = setTimeout(() => {
          timers.current.delete(timer);
          release(id);
          setExpanded((open) => (open === id ? null : open));
        }, ANSWERED_MS);
        timers.current.add(timer);
      },
      (e: unknown) => {
        release(id);
        throw e;
      },
    );
  };

  const askOf = (s: Session): Ask | undefined => {
    const held = answering.get(s.id);
    const target = askTarget(hub, s);
    if (!held && !target) return undefined;
    const session = target?.session ?? s;
    const permission = target ? pendingPermission(hub, session) : undefined;
    const fresh = askData(hub, session);
    // One that cannot be undone is never one click from a row (6.4): it only opens where the whole card is.
    const data = held?.data ?? (permission?.destructive && openLabel ? { ...fresh, answer: { kind: "open" as const, label: openLabel } } : fresh);
    const worker = held?.worker ?? target?.worker;
    const words = held?.words ?? (!permission && repliesInWords(session));
    const kept = { data, worker, words };
    return {
      session,
      worker,
      data,
      permission,
      destructive: Boolean(permission?.destructive),
      onAnswer: (pick) => hold(s.id, kept, answerFor(session)(pick)),
      reply: words ? (text, messageId) => hold(s.id, kept, transport.send(session.id, text, undefined, messageId)) : undefined,
    };
  };

  // A row whose question went away by other means (answered on another device) closes.
  const open = expanded && stillAsks(hub, expanded, answering) ? expanded : null;

  return {
    askOf,
    held: (id: string) => answering.has(id),
    expanded: open,
    toggle: (id: string) => setExpanded((now) => (now === id ? null : id)),
    collapse: () => setExpanded(null),
  };
}

function stillAsks(hub: HubSnapshot, id: string, answering: ReadonlyMap<string, unknown>): boolean {
  if (answering.has(id)) return true;
  const s = hub.sessions.find((x) => x.id === id);
  return Boolean(s && asksUser(hub, s));
}
