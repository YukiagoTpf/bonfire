import { useEffect, useRef, useState, type RefObject } from "react";

import { useSteadyList } from "@/app/useSteadyList";
import { waitingCard, type AnswerPick, type WaitingCardData } from "@/model/cards";
import { useHub } from "@/model/hub";
import { keeperHome, sessionName } from "@/model/selectors";
import type { SessionView } from "@/model/types";
import { useAnnounce } from "@/ui/LiveRegion";

import { useAnswer } from "../../session/useAnswer";

/** An answered item stays, saying so, about this long before it leaves 等你 (ui-guidelines 5.11, 5.10). */
export const ANSWERED_MS = 2000;

export interface WaitingQueue {
  /** 等你, in steady order (7.10), answered items kept for ANSWERED_MS. */
  waiting: SessionView[];
  /** The card's data, frozen from the press on so it keeps saying what was answered. */
  dataFor: (s: SessionView) => WaitingCardData;
  /** Answers; on success the item leaves after ANSWERED_MS, moving the focus on (8.11). Rejects as the transport does (5.7). */
  answerOn: (s: SessionView, data: WaitingCardData) => (pick: AnswerPick) => Promise<void>;
}

/**
 * 等你 for one page of layout F, shared by its three forms: the list,
 * answering in place (5.11), and a new item read out once (10.5, 5.9).
 * Items carry `data-waiting="<id>"` and their answer button `data-answer`
 * so the focus can move to the next one when one leaves.
 */
export function useWaitingQueue({ held, root }: { held: boolean; root: RefObject<HTMLElement | null> }): WaitingQueue {
  const hub = useHub();
  const answerFor = useAnswer();
  const announce = useAnnounce();
  const home = keeperHome(hub);
  const [answering, setAnswering] = useState<ReadonlyMap<string, { session: SessionView; data: WaitingCardData }>>(new Map());
  const timers = useRef(new Set<ReturnType<typeof setTimeout>>());
  useEffect(() => {
    const pending = timers.current;
    return () => pending.forEach(clearTimeout);
  }, []);
  const waiting = useSteadyList(home.waiting, (s) => s.id, held, new Map([...answering].map(([id, a]) => [id, a.session])));

  // A new 等你 is read out once; those there when the page opened are not.
  const known = useRef<Set<string> | null>(null);
  useEffect(() => {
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

  /** If the focus was on the item that leaves, it goes to the next item's answer (8.11). */
  const leave = (id: string) => {
    const container = root.current;
    const item = container?.querySelector<HTMLElement>(`[data-waiting="${CSS.escape(id)}"]`);
    if (container && item?.contains(document.activeElement)) {
      const items = [...container.querySelectorAll<HTMLElement>("[data-waiting]")];
      const at = items.indexOf(item);
      const next = [...items.slice(at + 1), ...items.slice(0, at)][0];
      next?.querySelector<HTMLElement>("[data-answer]")?.focus();
    }
    release(id);
  };

  return {
    waiting,
    dataFor: (s) => answering.get(s.id)?.data ?? waitingCard(hub, s, "home"),
    answerOn: (s, data) => (pick) => {
      setAnswering((now) => new Map(now).set(s.id, { session: s, data }));
      return answerFor(s)(pick).then(
        () => {
          const timer = setTimeout(() => {
            timers.current.delete(timer);
            leave(s.id);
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
}
