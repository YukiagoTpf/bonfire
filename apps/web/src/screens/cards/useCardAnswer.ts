import { useState } from "react";

import { answeredWords, failedWords, type AnswerPick, type WaitingCardData } from "@/model/cards";
import { InteractionUnconfirmedError, MaybeDoneError } from "@/model/transport";
import { useAnnounce } from "@/ui/LiveRegion";

export type CardAnswerState =
  | { kind: "idle" }
  | { kind: "busy" }
  /** Went through: the button's word and the line that replaces the question. */
  | { kind: "done"; word: string; line: string }
  | { kind: "failed"; text: string };

/**
 * Answering on a card, with the feedback right there (ui-guidelines
 * 5.11): turning while it is sent; when it went through, a check and
 * 「已允许这一次：npm test」, read out once; when it did not, the card as it
 * was and why, under it. Nothing is resent (5.7). The page decides when
 * the card leaves (after about 2 s).
 */
export function useCardAnswer(data: Pick<WaitingCardData, "answer" | "subject" | "card">, onAnswer: (pick: AnswerPick) => Promise<void>) {
  const [state, setState] = useState<CardAnswerState>({ kind: "idle" });
  const announce = useAnnounce();
  const send = async (pick: AnswerPick) => {
    setState({ kind: "busy" });
    try {
      await onAnswer(pick);
      const words = answeredWords(data, pick);
      setState({ kind: "done", ...words });
      announce(words.line);
    } catch (e) {
      setState({
        kind: "failed",
        text: e instanceof MaybeDoneError || e instanceof InteractionUnconfirmedError ? e.message : failedWords(data, pick, e instanceof Error ? e.message : String(e)),
      });
    }
  };
  return { state, send, dismiss: () => setState({ kind: "idle" }) };
}
