import type { AnswerPick, WaitingCardData } from "@/model/cards";
import { pendingWord } from "@/model/words";
import { Card } from "@/ui/Card";
import { Notice } from "@/ui/Notice";
import { StatusDot } from "@/ui/StatusDot";

import { AnsweredLine } from "./AnsweredLine";
import { AnswerButtons } from "./AnswerButtons";
import { FilesRow } from "./FilesRow";
import { StateText } from "./StateText";
import { useCardAnswer } from "./useCardAnswer";

/**
 * Something waiting on the user: a Keeper's or a Leader's question (or a
 * Worker's, passed up by its Leader), or a solo session's. Three lines and
 * the red bar; the answer right on it (docs/layout.md 11.2). The answer's
 * outcome shows on the card itself (ui-guidelines 5.11): 「已允许这一次：…」 in
 * place of the question, or why it failed, under the card.
 */
export function WaitingCard({
  data,
  selected = false,
  onOpen,
  onAnswer,
}: {
  data: WaitingCardData;
  selected?: boolean;
  onOpen: () => void;
  /** Rejects with the reason when it did not go through. */
  onAnswer: (pick: AnswerPick) => Promise<void>;
}) {
  const { state, send, dismiss } = useCardAnswer(data, onAnswer);
  const status = data.card ? pendingWord(data.card) : "待处理";
  return (
    <Card
      selected={selected}
      onOpen={onOpen}
      label={`${data.title}，${state.kind === "done" ? state.line : `${status}，${data.ask}${data.code ? ` ${data.code}` : ""}`}`}
      trailing={<AnswerButtons answer={data.answer} state={state} onAnswer={(pick) => void send(pick)} onOpen={onOpen} />}
      footer={
        state.kind === "failed" ? (
          <Notice tone="error" onDismiss={dismiss}>
            {state.text}
          </Notice>
        ) : undefined
      }
    >
      <div className="flex flex-col gap-1">
        <p className="flex min-w-0 items-center gap-2 text-base font-medium text-text">
          {state.kind !== "done" && data.meta.tone !== "waiting" ? <StatusDot tone="waiting" /> : null}
          {data.emoji ? (
            <span aria-hidden className="shrink-0">
              {data.emoji}
            </span>
          ) : null}
          <span className="truncate @max-3xs:line-clamp-2 @max-3xs:whitespace-normal">{data.title}</span>
        </p>
        {state.kind === "done" ? (
          <AnsweredLine size="sm" text={state.line} />
        ) : (
          <p className="truncate text-sm text-secondary @max-3xs:line-clamp-2 @max-3xs:whitespace-normal">
            {data.ask}
            {/* A permission's command: monospace, one line (Android 11.7). */}
            {data.code ? <> <span className="font-mono text-text">{data.code}</span></> : null}
          </p>
        )}
        <StateText state={data.meta} />
        {data.files.length ? (
          <div className="pt-1">
            <FilesRow files={data.files} />
          </div>
        ) : null}
      </div>
    </Card>
  );
}
