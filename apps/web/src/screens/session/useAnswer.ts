import { answer, type AnswerPick } from "@/model/cards";
import { useHub, useTransport } from "@/model/hub";
import type { SessionView } from "@/model/types";

/**
 * Answers from a waiting card. Rejects as the transport does: the card
 * says so under itself; nothing is resent (ui-guidelines 5.7, 5.11).
 */
export function useAnswer(): (session: SessionView) => (pick: AnswerPick) => Promise<void> {
  const hub = useHub();
  const transport = useTransport();
  return (session) => (pick) => answer(transport, hub, session, pick);
}
