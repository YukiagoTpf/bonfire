import { useEffect, useState } from "react";

import { leaderCard, waitingCard, type WaitingCardData } from "@/model/cards";
import { useHub } from "@/model/hub";
import { sessionById } from "@/model/selectors";
import type { SessionView } from "@/model/types";

import { LeaderCard } from "../cards/LeaderCard";
import { WaitingCard } from "../cards/WaitingCard";
import { useAnswer } from "./useAnswer";

/** An answered card says so this long before it turns back into a brief (ui-guidelines 5.11). */
const ANSWERED_MS = 2000;

/**
 * A Leader in a list or a conversation: waiting with its answer, else its
 * brief. Answered, its card stays for about 2 s saying 「已允许这一次：…」; a
 * failure shows under the card.
 */
export function LeaderEntry({ leader, selected = false, onOpen }: { leader: SessionView; selected?: boolean; onOpen: (id: string) => void }) {
  const hub = useHub();
  const answerFor = useAnswer();
  const [answered, setAnswered] = useState<WaitingCardData | null>(null);
  useEffect(() => {
    if (!answered) return;
    const timer = setTimeout(() => setAnswered(null), ANSWERED_MS);
    return () => clearTimeout(timer);
  }, [answered]);
  if (answered || leader.attention === "waiting") {
    const data = answered ?? waitingCard(hub, leader, "beside");
    return (
      <WaitingCard
        data={data}
        selected={selected}
        onOpen={() => onOpen(leader.id)}
        onAnswer={(pick) => answerFor(leader)(pick).then(() => setAnswered(data))}
      />
    );
  }
  return <LeaderCard data={leaderCard(hub, leader)} selected={selected} onOpen={() => onOpen(leader.id)} />;
}

/** A Leader the Keeper opened, where it happened in the conversation (docs/layout.md 11.3). */
export function InlineLeader({ sessionId, onOpen }: { sessionId: string; onOpen?: (id: string) => void }) {
  const hub = useHub();
  const leader = sessionById(hub, sessionId);
  if (!leader) return null;
  return <LeaderEntry leader={leader} onOpen={(id) => onOpen?.(id)} />;
}
