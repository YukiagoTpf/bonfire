import { useEffect, useRef, useState, type RefObject } from "react";

import { useSteadyList } from "@/app/useSteadyList";
import { waitingCard, type AnswerPick, type WaitingCardData } from "@/model/cards";
import { useHub } from "@/model/hub";
import { keeperHome, sessionName } from "@/model/selectors";
import type { SessionView } from "@/model/types";
import { useAnnounce } from "@/ui/LiveRegion";

import { useAnswer } from "../../session/useAnswer";

/** An answered card stays, saying so, about this long before it leaves 等你 (ui-guidelines 5.11, 5.10). */
export const ANSWERED_MS = 2000;

/**
 * 等你 as layout E shows it in every form (the phone's strip, the Fold's
 * and the desktop's tree, the desktop's band): the list from
 * keeperHome, held still under the user's hand (7.10), an answered card
 * kept for ANSWERED_MS saying how it went (5.11), then gone, the focus
 * moved to the next card's answer (8.11). `announce`: read a new one out
 * once (10.5); only one place on a page does, so it is not read twice.
 * Cards carry `data-waiting={id}` inside `root`.
 */
export function useWaiting({ held, root, announce: speaks }: { held: boolean; root: RefObject<HTMLElement | null>; announce: boolean }) {
  const hub = useHub();
  const home = keeperHome(hub);
  const answerFor = useAnswer();
  const announce = useAnnounce();
  const [answering, setAnswering] = useState<ReadonlyMap<string, { session: SessionView; data: WaitingCardData }>>(new Map());
  const timers = useRef(new Set<ReturnType<typeof setTimeout>>());
  useEffect(() => {
    const pending = timers.current;
    return () => pending.forEach(clearTimeout);
  }, []);
  const waiting = useSteadyList(home.waiting, (s) => s.id, held, new Map([...answering].map(([id, a]) => [id, a.session])));

  const known = useRef<Set<string> | null>(null);
  useEffect(() => {
    if (!speaks) return;
    const keys = home.waiting.map((s) => `${s.id}@${s.escalation?.at ?? s.updatedAt}`);
    if (known.current === null) {
      known.current = new Set(keys);
      return;
    }
    home.waiting.forEach((s, i) => {
      const key = keys[i] ?? s.id;
      if (known.current?.has(key)) return;
      known.current?.add(key);
      announce(`${s.project || sessionName(s)}：${waitingCard(hub, s, "home").ask}`);
    });
  });

  const release = (id: string) =>
    setAnswering((now) => {
      const next = new Map(now);
      next.delete(id);
      return next;
    });
  const leave = (id: string) => {
    const element = root.current;
    const card = element?.querySelector<HTMLElement>(`[data-waiting="${CSS.escape(id)}"]`);
    if (element && card?.contains(document.activeElement)) {
      const cards = [...element.querySelectorAll<HTMLElement>("[data-waiting]")];
      const at = cards.indexOf(card);
      const next = [...cards.slice(at + 1), ...cards.slice(0, at)][0];
      next?.querySelector<HTMLElement>("[data-answer]")?.focus();
    }
    release(id);
  };

  return {
    waiting,
    /** The card as drawn: as it was when pressed while it is answered. */
    dataFor: (s: SessionView): WaitingCardData => answering.get(s.id)?.data ?? waitingCard(hub, s, "home"),
    /** Held from the press, so the card cannot leave before it says how it went. */
    answerOn: (session: SessionView, data: WaitingCardData) => (pick: AnswerPick) => {
      setAnswering((now) => new Map(now).set(session.id, { session, data }));
      return answerFor(session)(pick).then(
        () => {
          const timer = setTimeout(() => {
            timers.current.delete(timer);
            leave(session.id);
          }, ANSWERED_MS);
          timers.current.add(timer);
        },
        (e: unknown) => {
          release(session.id);
          throw e;
        },
      );
    },
  };
}
