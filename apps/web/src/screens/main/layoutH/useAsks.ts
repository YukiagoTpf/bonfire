import { useEffect, useRef, useState } from "react";

import { escalationCard, waitingCard, type AnswerPick, type WaitingCardData } from "@/model/cards";
import { useHub } from "@/model/hub";
import { keeperWhere } from "@/model/selectors";
import type { HubSnapshot, InteractionView, SessionView as Session } from "@/model/types";
import { NAMES } from "@/model/names";
import { useAnnounce } from "@/ui/LiveRegion";

import { useAnswer } from "../../session/useAnswer";
import { nameOf } from "./names";

/** An answer stays on its row, saying how it went, about this long before the row closes (5.11). */
export const ANSWERED_MS = 2000;

export type PendingPermission = Extract<InteractionView, { kind: "permission" }>;

/** What a row has to ask the user, worked out for layout H's in-place answer. */
export interface Ask {
  session: Session;
  data: WaitingCardData;
  /** The pending permission, when that is what it asks. */
  permission?: PendingPermission;
  /** A permission that cannot be undone: never one click from a row (6.4); the row opens the session. */
  destructive: boolean;
  onAnswer: (pick: AnswerPick) => Promise<void>;
}

/** Waiting on the user, as layout H marks it: a red dot on the Smith's or the Leader's row (Workers ask through their Leader). */
export function asksUser(s: Session): boolean {
  return s.attention === "waiting" && s.role !== "worker" && s.role !== "super" && !s.ended;
}

/** Every session the user has something to answer for, the longest waiting first. */
export function asking(hub: HubSnapshot): Session[] {
  return hub.sessions.filter(asksUser).sort((a, b) => (a.escalation?.at ?? a.updatedAt) - (b.escalation?.at ?? b.updatedAt));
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

/**
 * Layout H's answers in place: which row is open (one at a time), what
 * each waiting row asks, and an answer kept on its row while it is sent
 * and for 2 s after, saying how it went (5.11), then the row closes.
 * `announce`: read a new question out once (10.5); one place per screen
 * does, so it is not read twice.
 */
export function useAsks({ announce: speaks }: { announce: boolean }) {
  const hub = useHub();
  const answerFor = useAnswer();
  const announce = useAnnounce();
  const [expanded, setExpanded] = useState<string | null>(null);
  const [answering, setAnswering] = useState<ReadonlyMap<string, WaitingCardData>>(new Map());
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

  const askOf = (s: Session): Ask | undefined => {
    const held = answering.get(s.id);
    if (!held && !asksUser(s)) return undefined;
    const data = held ?? askData(hub, s);
    const permission = pendingPermission(hub, s);
    return {
      session: s,
      data,
      permission,
      destructive: Boolean(permission?.destructive),
      onAnswer: (pick) => {
        setAnswering((now) => new Map(now).set(s.id, data));
        return answerFor(s)(pick).then(
          () => {
            const timer = setTimeout(() => {
              timers.current.delete(timer);
              release(s.id);
              setExpanded((open) => (open === s.id ? null : open));
            }, ANSWERED_MS);
            timers.current.add(timer);
          },
          (e: unknown) => {
            release(s.id);
            throw e;
          },
        );
      },
    };
  };

  // A row whose question went away by other means (answered on another device) closes.
  const open = expanded && sessionAsks(hub, expanded, answering) ? expanded : null;

  return {
    askOf,
    expanded: open,
    toggle: (id: string) => setExpanded((now) => (now === id ? null : id)),
    collapse: () => setExpanded(null),
  };
}

function sessionAsks(hub: HubSnapshot, id: string, answering: ReadonlyMap<string, WaitingCardData>): boolean {
  if (answering.has(id)) return true;
  const s = hub.sessions.find((x) => x.id === id);
  return Boolean(s && asksUser(s));
}
