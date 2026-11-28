import { useEffect, useState } from "react";

import { clock } from "@/model/format";
import { useHub, useTransport } from "@/model/hub";
import { useNames } from "@/model/names";
import type { Block } from "@/model/types";
import { failureText } from "@/model/transport";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { ForwardIcon } from "@/ui/icons";
import { useAnnounce } from "@/ui/LiveRegion";
import { Notice } from "@/ui/Notice";

import { FilesRow } from "../cards/FilesRow";

export type HandoffBlock = Extract<Block, { kind: "handoff" }>;

/**
 * When each card was sent from this page, by the card's identity: it
 * outlives the component, so a remount (the window crossing 1100 px,
 * another repo and back) shows the sent line, not the button again. The
 * protocol has no handoff yet to say it; until then this is the record.
 */
const sentHandoffs = new Map<string, number>();
const handoffKey = (block: HandoffBlock) => `${block.project}:${block.id}`;

/** When the card was sent: from the block, else from this page. */
export function handoffSentAt(block: HandoffBlock): number | undefined {
  return block.sentAt ?? sentHandoffs.get(handoffKey(block));
}

export function rememberHandoffSent(block: HandoffBlock, at: number) {
  sentHandoffs.set(handoffKey(block), at);
}

/** A sent card says 「已发出」 this long before it folds into its one line (ui-guidelines 1.12, 5.11). */
const SENT_MS = 2000;
/** Longer words than this fold behind 「显示全部」 (3.8: about six lines). */
const FOLD_CHARS = 160;
const FOLD_LINES = 6;

/**
 * The Fire Keeper's words for a project's Smith, as their own card, never
 * inside a bubble (docs/layout.md 12.4): where they go, the words,
 * what goes with them, and one light button to send them (1.6). It never
 * sends by itself. Pressed: a spinner (1.8), then 「已发出」 (1.12), then
 * about 2 s later the card folds into 「已交给 acme-api Smith · 14:32 ›」,
 * which opens that Smith. A failure keeps the card, says so under it and
 * is not retried (5.7, 5.10).
 */
export function HandoffCard({ block, onOpenSession }: { block: HandoffBlock; onOpenSession?: (id: string) => void }) {
  const hub = useHub();
  const transport = useTransport();
  const names = useNames();
  const announce = useAnnounce();
  const [state, setState] = useState<{ kind: "idle" } | { kind: "busy" } | { kind: "done"; at: number } | { kind: "failed"; text: string }>({ kind: "idle" });
  const [sentAt, setSentAt] = useState(() => handoffSentAt(block));
  const [all, setAll] = useState(false);
  useEffect(() => {
    if (state.kind !== "done") return;
    const timer = setTimeout(() => setSentAt(state.at), SENT_MS);
    return () => clearTimeout(timer);
  }, [state]);

  const smith = names.keeper(block.project);
  const keeper = hub.sessions.find((s) => s.id === block.keeperId);

  if (sentAt !== undefined) {
    const line = `已交给 ${smith} · ${clock(sentAt)}`;
    return keeper && onOpenSession ? (
      <button
        type="button"
        onClick={() => onOpenSession(keeper.id)}
        className="flex min-h-9 w-full cursor-pointer items-center gap-1 rounded-md px-1 text-left text-xs text-secondary outline-none hover:text-text focus-visible:outline-2 focus-visible:outline-focus pointer-coarse:min-h-11"
      >
        <span className="min-w-0 flex-1 tabular-nums">{line}</span>
        <ForwardIcon aria-hidden className="size-3.5 shrink-0" />
      </button>
    ) : (
      <p className="px-1 text-xs text-secondary tabular-nums">{line}</p>
    );
  }

  const long = block.text.length > FOLD_CHARS || block.text.split("\n").length > FOLD_LINES;
  const send = () => {
    setState({ kind: "busy" });
    // The handoff's id: tapped again after a failure, its words are not typed twice (docs/protocol.md §8.1).
    const sent = block.keeperId ? transport.send(block.keeperId, block.text, undefined, block.id) : transport.askKeeper(block.project, block.text);
    sent.then(
      () => {
        setState({ kind: "done", at: hub.now });
        rememberHandoffSent(block, hub.now);
        announce(`已交给 ${smith}`);
      },
      (e: unknown) => setState({ kind: "failed", text: failureText("没发出去", e, "，再点一次") }),
    );
  };

  return (
    <div className="flex flex-col gap-2">
      <Card padding="sm" elevated>
        <section aria-label={`交给 ${smith}`} className="flex flex-col gap-2">
          {/* Where it goes is never cut (7.7): it wraps. */}
          <p className="flex flex-wrap items-baseline gap-x-1.5 text-sm text-text">
            <span>{block.keeperId ? `交给 ${smith}` : `交给 ${block.project}`}</span>
            <span className="text-xs text-secondary">{block.keeperId ? `· ${block.machine}` : `（会在 ${block.machine} 上开一个 ${names.keeperWord}）`}</span>
          </p>
          <p className={long && !all ? "line-clamp-6 text-sm whitespace-pre-wrap text-text select-text" : "text-sm whitespace-pre-wrap text-text select-text"}>{block.text}</p>
          {long ? (
            <span className="self-start">
              <Button size="sm" variant="ghost" onClick={() => setAll((v) => !v)}>
                {all ? "收起" : "显示全部"}
              </Button>
            </span>
          ) : null}
          {block.files?.length ? <FilesRow files={block.files} /> : null}
          <p className="text-xs text-secondary">出处：这段对话</p>
          <span className="self-start">
            <Button size="sm" busy={state.kind === "busy"} done={state.kind === "done" ? "已发出" : undefined} onClick={send}>
              {`发给 ${smith}`}
            </Button>
          </span>
        </section>
      </Card>
      {state.kind === "failed" ? (
        <Notice tone="error" onDismiss={() => setState({ kind: "idle" })}>
          {state.text}
        </Notice>
      ) : null}
    </div>
  );
}
