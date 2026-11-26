import { useState } from "react";

import type { SuperAgentCardData } from "@/model/cards";
import { SuperAgentAvatar } from "@/ui/Avatar";
import { Card } from "@/ui/Card";
import { LineInput } from "@/ui/LineInput";
import { Notice } from "@/ui/Notice";
import { Spinner } from "@/ui/Spinner";

/**
 * The SuperAgent at the top of the home page (docs/redesign.md section 8):
 * its latest words, and one line to jot something down (an idea, a link,
 * a picture) without opening the conversation. The card itself opens it.
 *
 * A note shows at once as 「你：…」 with a spinner while it answers, then
 * its answer takes the line; no 「已记下」, the change says it (ui-guidelines
 * 11.5). One that did not go through says so under the line, with the
 * words put back (5.11). No state dot: it is not a task (docs/layout.md
 * 11.2).
 */
export function SuperAgentCard({
  data,
  selected = false,
  onOpen,
  onNote,
  onAttach,
}: {
  data: SuperAgentCardData;
  selected?: boolean;
  onOpen: () => void;
  /** Rejects with the reason when it did not go through. */
  onNote: (text: string) => Promise<void>;
  /** Add a picture or a file to the note; none, no button. */
  onAttach?: () => void;
}) {
  const [draft, setDraft] = useState("");
  // A note just sent, until the Firelink shows it (or already has its answer).
  const [sent, setSent] = useState<{ text: string; words: string } | null>(null);
  const [error, setError] = useState<string | null>(null);
  if (sent && (data.yours === sent.text || data.words !== sent.words)) setSent(null);
  const yours = data.yours ?? sent?.text;
  const note = (text: string) => {
    setError(null);
    setSent({ text, words: data.words });
    onNote(text).catch((e: unknown) => {
      setSent(null);
      setDraft((now) => now || text);
      setError(`没记下：${e instanceof Error ? e.message : String(e)}`);
    });
  };
  return (
    <Card
      selected={selected}
      onOpen={onOpen}
      label={`${data.name}，${yours ? `你：${yours}` : data.words}`}
      footer={
        <div className="flex flex-col gap-2">
          <LineInput value={draft} onChange={setDraft} placeholder="随手记一句…" sendLabel={`记给 ${data.name}`} onSend={note} onAttach={onAttach} />
          {error ? (
            <Notice tone="error" onDismiss={() => setError(null)}>
              {error}
            </Notice>
          ) : null}
        </div>
      }
    >
      <div className="flex items-center gap-3">
        <SuperAgentAvatar />
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <p className="flex items-center gap-2 @max-3xs:flex-col @max-3xs:items-start @max-3xs:gap-0">
            <span className="min-w-0 flex-1 truncate text-base font-medium text-text">{data.name}</span>
            <span className="shrink-0 text-xs text-secondary tabular-nums">{data.time}</span>
          </p>
          {yours ? (
            <p className="flex min-w-0 items-start gap-2 text-sm text-secondary">
              <span className="line-clamp-2 min-w-0">你：{yours}</span>
              <span className="mt-1 shrink-0">
                <Spinner size="sm" label="在回你" />
              </span>
            </p>
          ) : (
            <p className="line-clamp-2 text-sm text-secondary">{data.words}</p>
          )}
        </div>
      </div>
    </Card>
  );
}
