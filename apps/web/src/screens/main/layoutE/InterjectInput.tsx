import { useEffect, useRef, useState } from "react";

import { useTransport } from "@/model/hub";
import { sessionName } from "@/model/selectors";
import type { Delivery, SessionView as Session } from "@/model/types";
import { SEND_WHILE_WORKING } from "@/model/words";
import { enterAction } from "@/ui/enterToSend";
import { SendIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Notice } from "@/ui/Notice";

/** How a line from the table went in: queued for the turn's end, steered into it, or a plain message to an idle Leader. */
export type Interjected = Delivery | "idle";

export const INTERJECTED_WORDS: Record<Interjected, string> = {
  after_turn: "已排队，等这轮结束再发",
  steer: "已插进这一轮",
  idle: "已发出",
};

/**
 * 插话 from a row of the desktop's Leader table (19-agy P1): one line, right
 * under the row. While the Leader works, Enter waits for the turn to end
 * and ⌥Enter sends now, when the agent can take it now (8.13); the keys
 * are only in the send button's hover label (8.11). Not while the input
 * method composes (3.6). Esc folds it away. The field stays enabled while
 * sending (8.6); a failure keeps the words and says why, right here.
 */
export function InterjectInput({ session, onSent, onCancel }: { session: Session; onSent: (how: Interjected) => void; onCancel: () => void }) {
  const transport = useTransport();
  const [value, setValue] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const field = useRef<HTMLInputElement>(null);
  const composing = useRef(false);
  const compositionEndedAt = useRef(0);
  useEffect(() => field.current?.focus(), []);
  const working = session.attention === "working";
  const both = working && session.caps.steer;
  const name = sessionName(session);

  const send = (other: boolean) => {
    const text = value.trim();
    if (!text || busy) return;
    const way: Delivery = other ? "steer" : "after_turn";
    setBusy(true);
    setError(null);
    transport
      .send(session.id, text, working ? way : undefined)
      .then(
        () => {
          setValue("");
          onSent(working ? way : "idle");
        },
        (e: unknown) => setError(`没发出去：${e instanceof Error ? e.message : String(e)}`),
      )
      .finally(() => setBusy(false));
  };

  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center gap-1 rounded-lg border border-border bg-surface-sunken pl-3 focus-within:border-border-strong">
        <input
          ref={field}
          type="text"
          value={value}
          aria-label={`插话给「${name}」`}
          placeholder={working ? `插话：${SEND_WHILE_WORKING.after_turn}` : `发给「${name}」`}
          onChange={(e) => setValue(e.target.value)}
          onCompositionStart={() => {
            composing.current = true;
          }}
          onCompositionEnd={() => {
            composing.current = false;
            compositionEndedAt.current = performance.now();
          }}
          onKeyDown={(event) => {
            const native = event.nativeEvent;
            if (event.key === "Escape" && !native.isComposing && !composing.current) {
              event.preventDefault();
              onCancel();
              return;
            }
            const action = enterAction(
              {
                key: event.key,
                shiftKey: event.shiftKey,
                altKey: event.altKey,
                isComposing: native.isComposing,
                keyCode: event.keyCode,
                composing: composing.current,
                msSinceCompositionEnd: performance.now() - compositionEndedAt.current,
              },
              both,
            );
            if (!action) return;
            event.preventDefault();
            send(action === "send-other");
          }}
          className="h-9 min-w-0 flex-1 bg-transparent text-sm text-text outline-none placeholder:text-tertiary"
        />
        <IconButton
          icon={SendIcon}
          busy={busy}
          label={working ? SEND_WHILE_WORKING.after_turn : `发给「${name}」`}
          hint={both ? `⌥Enter ${SEND_WHILE_WORKING.steer}` : undefined}
          onClick={() => send(false)}
        />
      </div>
      {error ? (
        <Notice tone="error" onDismiss={() => setError(null)}>
          {error}
        </Notice>
      ) : null}
    </div>
  );
}
