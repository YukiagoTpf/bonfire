import { useEffect, useRef, useState } from "react";

import { useSteadyList } from "@/app/useSteadyList";
import { escalationCard, waitingCard, type AnswerData, type AnswerPick, type WaitingCardData } from "@/model/cards";
import { useHub } from "@/model/hub";
import { sessionName } from "@/model/selectors";
import type { HubSnapshot, SessionView as Session } from "@/model/types";
import { useAnnounce } from "@/ui/LiveRegion";

import { useAnswer } from "../../session/useAnswer";

/** An answered card stays, saying so, about this long before it leaves 等你 (ui-guidelines 5.11, 5.10). */
const ANSWERED_MS = 2000;

/**
 * A waiting card's data for layout G. A permission that cannot be undone
 * is never allowed in one click from a list (ui-guidelines 6.4, 8.11): its
 * button opens it instead, where the scope and the command show in full.
 */
export function waitingData(snapshot: HubSnapshot, session: Session, place: "repo" | "queue"): WaitingCardData {
  const data = waitingCard(snapshot, session, "home");
  // On a repo's page the project goes without saying (0.4): the third line says who asks.
  const meta = place === "repo" ? { ...data.meta, text: data.meta.detail ?? ROLE_WORD[session.role], detail: undefined } : data.meta;
  if (isDestructive(snapshot, session)) {
    const open: AnswerData = { kind: "open", label: "看命令" };
    return { ...data, meta, answer: open };
  }
  return { ...data, meta };
}

const ROLE_WORD: Record<Session["role"], string> = { keeper: "Keeper", leader: "Leader", worker: "Worker", solo: "独行", super: "SuperAgent" };

/** Its pending card is a permission that cannot be undone. */
export function isDestructive(snapshot: HubSnapshot, session: Session): boolean {
  const card = escalationCard(snapshot, session);
  return card?.kind === "permission" && card.state === "pending" && card.destructive === true;
}

/**
 * Where a waiting card opens: the session itself, except for a permission
 * that cannot be undone, which opens where its card is, to be read in
 * full with its scope and 「拒绝」 (6.4).
 */
export function openTarget(snapshot: HubSnapshot, session: Session): string {
  return isDestructive(snapshot, session) ? (session.escalation?.card?.sessionId ?? session.id) : session.id;
}

/**
 * The cards waiting on the user in `list`, as LayoutD's home keeps them:
 * a card being answered stays while it is sent and for 2 s after, saying
 * how it went (5.11); rows keep their places under the hand (7.10); a
 * new one is read out once (10.5), where `speak` (one list per screen
 * speaks, or each would say it). `leave` runs when an answered card
 * goes, so the page can move the focus on (8.11).
 */
export function useWaiting(list: readonly Session[], held: boolean, place: "repo" | "queue", leave?: (id: string) => void, speak = true) {
  const hub = useHub();
  const answerFor = useAnswer();
  const announce = useAnnounce();
  const [answering, setAnswering] = useState<ReadonlyMap<string, { session: Session; data: WaitingCardData }>>(new Map());
  const timers = useRef(new Set<ReturnType<typeof setTimeout>>());
  useEffect(() => {
    const pending = timers.current;
    return () => pending.forEach(clearTimeout);
  }, []);
  const shown = useSteadyList(list, (s) => s.id, held, new Map([...answering].map(([id, a]) => [id, a.session])));

  const known = useRef<Set<string> | null>(null);
  useEffect(() => {
    const keys = list.map((s) => `${s.id}@${s.escalation?.at ?? s.updatedAt}`);
    if (known.current === null) {
      known.current = new Set(keys);
      return;
    }
    list.forEach((s, i) => {
      const key = keys[i] ?? s.id;
      if (known.current?.has(key)) return;
      known.current?.add(key);
      if (speak) announce(`${s.project || sessionName(s)}：${waitingCard(hub, s, "home").ask}`);
    });
  });

  const release = (id: string) =>
    setAnswering((now) => {
      const next = new Map(now);
      next.delete(id);
      return next;
    });

  const dataFor = (s: Session) => answering.get(s.id)?.data ?? waitingData(hub, s, place);

  const answerOn = (session: Session, data: WaitingCardData) => (pick: AnswerPick) => {
    setAnswering((now) => new Map(now).set(session.id, { session, data }));
    return answerFor(session)(pick).then(
      () => {
        const timer = setTimeout(() => {
          timers.current.delete(timer);
          leave?.(session.id);
          release(session.id);
        }, ANSWERED_MS);
        timers.current.add(timer);
      },
      (e: unknown) => {
        release(session.id);
        throw e;
      },
    );
  };

  return { shown, dataFor, answerOn };
}

/** When an answered card leaves with the focus in it, the focus goes to the next card's answer, else the next heading (8.11). */
export function moveFocusOn(root: HTMLElement | null, id: string) {
  const card = root?.querySelector<HTMLElement>(`[data-waiting="${CSS.escape(id)}"]`);
  if (!root || !card?.contains(document.activeElement)) return;
  const cards = [...root.querySelectorAll<HTMLElement>("[data-waiting]")];
  const at = cards.indexOf(card);
  const next = [...cards.slice(at + 1), ...cards.slice(0, at)][0];
  const target = next?.querySelector<HTMLElement>("[data-answer]") ?? root.querySelector<HTMLElement>("[data-after-waiting] h2");
  target?.focus();
}
