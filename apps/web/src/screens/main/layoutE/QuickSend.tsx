import { useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { keeperName, sessionById } from "@/model/selectors";
import type { SessionView as Session } from "@/model/types";
import { CloseIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { LineInput } from "@/ui/LineInput";
import { Notice } from "@/ui/Notice";

/** What happened to the last line sent from the box, said for 2 s where the box was (5.10). */
export interface Sent {
  keeperId: string;
  text: string;
}

/**
 * 「派活」 on layout E's phone (19-agy M1): a one-line box at the foot of
 * 「现在」, right where the user is, for one Keeper. It says where the
 * Keeper runs; Enter sends (not while the input method composes, 3.6);
 * the box closes and a line says it went, with the way to look. Nothing
 * is sent twice; a failure keeps the words and says why.
 */
export function QuickSend({ keeper, onClose, onSent }: { keeper: Session; onClose: () => void; onSent: (sent: Sent) => void }) {
  const hub = useHub();
  const transport = useTransport();
  const [draft, setDraft] = useState("");
  const [error, setError] = useState<string | null>(null);
  const name = keeperName(hub, keeper);
  const live = sessionById(hub, keeper.id) ?? keeper;
  const where = `${live.machine} 上的 Keeper · ${live.attention === "working" ? "工作中，等这轮结束再发" : live.attention === "waiting" ? "等你" : "空闲"}`;
  return (
    <section aria-label={`跟 ${name} 说`} className="border-t border-border bg-surface px-3 pt-2 pb-3">
      <div className="flex items-center gap-2 pb-1.5 pl-1">
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="truncate text-sm text-text">跟 {name} 说</span>
          <span className="truncate text-xs text-secondary">{where}</span>
        </span>
        <IconButton icon={CloseIcon} label="收起派活框" onClick={onClose} />
      </div>
      <LineInput
        value={draft}
        onChange={setDraft}
        focusOnMount
        placeholder={`跟 ${keeper.project} Keeper 说一件事`}
        sendLabel={`发给 ${name}`}
        onSend={(text) => {
          setError(null);
          transport.send(keeper.id, text).then(
            () => onSent({ keeperId: keeper.id, text }),
            (e: unknown) => {
              setDraft(text);
              setError(`没发出去：${e instanceof Error ? e.message : String(e)}`);
            },
          );
        }}
      />
      {error ? (
        <div className="pt-2">
          <Notice tone="error" onDismiss={() => setError(null)}>
            {error}
          </Notice>
        </div>
      ) : null}
    </section>
  );
}
