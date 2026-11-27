import { useEffect, useRef, useState } from "react";

import { escalationCard, type WaitingCardData } from "@/model/cards";
import { useHub } from "@/model/hub";
import type { HubSnapshot, SessionView as Session } from "@/model/types";

import { useAnswer } from "../../session/useAnswer";
import { askData, ANSWERED_MS, type Ask, type PendingPermission } from "../layoutH/useAsks";
import { workerAsks } from "./model";

/** What a row asks in layout I: layout H's ask, plus the Worker it comes from when a Leader passes one up. */
export interface IAsk extends Ask {
  worker?: Session;
}

export interface IAskControls {
  askOf: (s: Session) => IAsk | undefined;
  expanded: string | null;
  toggle: (id: string) => void;
  collapse: () => void;
}

/**
 * The session to answer for `s`, as the waiting card reads it: `s` when it
 * asks itself; for a Leader that does not but whose Worker does, the
 * Leader with that Worker's card as its escalation, so the answer goes to
 * the card where it lives (model/cards answer()).
 */
export function askTarget(hub: HubSnapshot, s: Session): { session: Session; worker?: Session } | undefined {
  if (s.ended || s.role === "super" || s.role === "worker") return undefined;
  if (s.attention === "waiting") {
    const from = s.escalation?.card ? hub.sessions.find((x) => x.id === s.escalation?.card?.sessionId && x.role === "worker") : undefined;
    return { session: s, worker: from };
  }
  const first = workerAsks(hub, s)[0];
  if (!first) return undefined;
  const { worker, interaction } = first;
  const text = interaction.kind === "permission" ? (worker.brief?.ask ?? "要你允许") : (worker.brief?.ask ?? worker.brief?.now ?? "要你回答");
  return {
    session: { ...s, attention: "waiting", escalation: { text, card: { sessionId: worker.id, interactionId: interaction.id }, at: worker.updatedAt } },
    worker,
  };
}

function pendingPermission(hub: HubSnapshot, s: Session): PendingPermission | undefined {
  const card = escalationCard(hub, s);
  return card?.kind === "permission" && card.state === "pending" ? card : undefined;
}

/**
 * Answers in place on layout I's rows, as layout H's useAsks (one row
 * open at a time; an answer stays on its row for 2 s saying how it went,
 * 5.11), with a Worker's card counted on its Leader's row.
 */
export function useIAsks(): IAskControls {
  const hub = useHub();
  const answerFor = useAnswer();
  const [expanded, setExpanded] = useState<string | null>(null);
  const [answering, setAnswering] = useState<ReadonlyMap<string, { data: WaitingCardData; worker?: Session }>>(new Map());
  const timers = useRef(new Set<ReturnType<typeof setTimeout>>());
  useEffect(() => {
    const pending = timers.current;
    return () => pending.forEach(clearTimeout);
  }, []);

  const release = (id: string) =>
    setAnswering((now) => {
      const next = new Map(now);
      next.delete(id);
      return next;
    });

  const askOf = (s: Session): IAsk | undefined => {
    const held = answering.get(s.id);
    const target = askTarget(hub, s);
    if (!held && !target) return undefined;
    const session = target?.session ?? s;
    const permission = target ? pendingPermission(hub, session) : undefined;
    // One that cannot be undone is never one click from a row (6.4): it only opens where the whole card is.
    const fresh = askData(hub, session);
    const data = held?.data ?? (permission?.destructive ? { ...fresh, answer: { kind: "open" as const, label: "进去看" } } : fresh);
    return {
      session,
      worker: held?.worker ?? target?.worker,
      data,
      permission,
      destructive: Boolean(permission?.destructive),
      onAnswer: (pick) => {
        setAnswering((now) => new Map(now).set(s.id, { data, worker: target?.worker }));
        return answerFor(session)(pick).then(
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

  const stillOpen = (id: string) => {
    if (answering.has(id)) return true;
    const s = hub.sessions.find((x) => x.id === id);
    return Boolean(s && askTarget(hub, s));
  };
  const open = expanded && stillOpen(expanded) ? expanded : null;

  return {
    askOf,
    expanded: open,
    toggle: (id) => setExpanded((now) => (now === id ? null : id)),
    collapse: () => setExpanded(null),
  };
}
