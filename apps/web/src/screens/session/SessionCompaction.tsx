import { useEffect, useId, useRef, useState } from "react";

import { compactedText } from "@/model/format";
import { useTransport } from "@/model/hub";
import { sessionActions } from "@/model/sessionActions";
import { failureText, MaybeDoneError, type Transport } from "@/model/transport";
import type { HubSnapshot, SessionView, TurnView } from "@/model/types";
import { Button } from "@/ui/Button";

export const COMPACTION_CAP_MS = 60_000;
const PROGRESS = "正在压缩上下文…";
const TIMEOUT = "压缩可能还在进行，稍后看上下文用量";
const EMPTY_TURNS: TurnView[] = [];
const isCompactTurn = (turn: TurnView) => /^\/compact(?:\s|$)/u.test(turn.prompt);

type Status =
  | { kind: "progress" | "timeout" }
  | { kind: "done"; before?: number; after?: number }
  | { kind: "error"; text: string };

interface Attempt {
  sessionId: string;
  transport: Transport;
  before?: number;
  afterSeq: number;
}

interface Tracked {
  attempt: Attempt;
  status: Status;
  sawCompacting?: boolean;
  noticeSeq?: number;
  noticeTurnId?: string;
}

function reconcileCompaction(tracked: Tracked, turns: TurnView[], used?: number, compacting?: boolean): Tracked {
  const { attempt, status } = tracked;
  const dropped = used && attempt.before && used < attempt.before ? used : undefined;
  if (tracked.noticeSeq !== undefined) {
    return status.kind === "done" && !status.after && dropped && turns.at(-1)?.id === tracked.noticeTurnId
      ? { ...tracked, status: { ...status, after: dropped } }
      : tracked;
  }
  // A receipt can follow the fleet patch or the RPC reply. The transcript
  // sequence keeps older turns and item/step replacements from matching.
  const fresh = turns.filter((turn) => (turn.seqTo ?? 0) > attempt.afterSeq);
  for (const turn of fresh.toReversed()) {
    const notice = turn.blocks.findLast((block) => block.kind === "notice" && block.compaction &&
      block.compaction.seq > attempt.afterSeq && (block.compaction.manual !== false || isCompactTurn(turn)));
    if (notice?.kind !== "notice" || !notice.compaction) continue;
    const { seq, before, after, error } = notice.compaction;
    return {
      ...tracked,
      noticeSeq: seq,
      noticeTurnId: turn.id,
      status: error ? { kind: "error", text: notice.text } : {
        kind: "done",
        before: before ?? attempt.before,
        after: after ?? (status.kind === "done" ? status.after : undefined) ?? dropped,
      },
    };
  }
  if (status.kind === "error") return tracked;
  if (status.kind === "done") {
    return !status.after && dropped ? { ...tracked, status: { ...status, after: dropped } } : tracked;
  }
  const turn = fresh.findLast(isCompactTurn);
  if (dropped || (turn && turn.state !== "running") || (tracked.sawCompacting && compacting === false)) {
    const error = turn?.blocks.findLast((block) => block.kind === "notice" && block.tone === "error");
    const outcome: Status = error?.kind === "notice" ? { kind: "error", text: error.text }
      : turn?.state === "interrupted" ? { kind: "error", text: "上下文压缩已中断" }
        : { kind: "done", before: attempt.before, after: dropped };
    return { ...tracked, status: outcome };
  }
  return compacting && !tracked.sawCompacting ? { ...tracked, sawCompacting: true } : tracked;
}

export function useSessionCompact(
  hub: HubSnapshot["hub"],
  session: SessionView | undefined,
  turns = EMPTY_TURNS,
) {
  const transport = useTransport();
  const [tracked, setTracked] = useState<Tracked>();
  const pending = useRef<Attempt | undefined>(undefined);
  const context = session?.context;
  const used = context?.used;
  const previous = tracked?.attempt.transport === transport && tracked.attempt.sessionId === session?.id ? tracked : undefined;
  const here = previous && reconcileCompaction(previous, turns, used, session?.compacting);
  if (here !== previous) setTracked(here);
  const attempt = here?.attempt;
  const actions = session && sessionActions(hub, session);
  const compacting = here?.status.kind === "progress";
  const working = session?.working ?? (session?.attention === "working");
  const blocked = !actions?.compact || !hub.connected || actions.compactBusy || compacting || here?.status.kind === "timeout";

  useEffect(() => {
    if (!compacting || !attempt) return;
    const timer = setTimeout(() => {
      setTracked((current) => current?.attempt === attempt && current.status.kind === "progress"
        ? { ...current, status: { kind: "timeout" } }
        : current);
    }, COMPACTION_CAP_MS);
    return () => clearTimeout(timer);
  }, [attempt, compacting]);

  useEffect(() => {
    if (!compacting && attempt && pending.current === attempt) pending.current = undefined;
  }, [attempt, compacting]);

  const start = () => {
    if (!session || blocked || (pending.current?.transport === transport && pending.current.sessionId === session.id)) return;
    const next: Attempt = { sessionId: session.id, transport, before: used || undefined, afterSeq: turns.at(-1)?.seqTo ?? 0 };
    pending.current = next;
    setTracked({ attempt: next, status: { kind: "progress" } });
    void transport.compactSession(session.id).catch((error: unknown) => {
      // A request written but unanswered may still be running.
      if (error instanceof MaybeDoneError) return;
      setTracked((current) => current?.attempt === next && current.noticeSeq === undefined
        ? { ...current, status: { kind: "error", text: failureText("上下文没压缩", error) } }
        : current);
    });
  };

  const visibleTurns = here?.noticeSeq === undefined ? turns : turns.map((turn) => turn.id === here.noticeTurnId
    ? { ...turn, blocks: turn.blocks.filter((block) => block.kind !== "notice" || block.compaction?.seq !== here.noticeSeq) }
    : turn);
  // Some agents report the new count in the notice before (or without)
  // refreshing their fleet summary. Use it while the summary still has the old one.
  const after = here?.status.kind === "done" && here.noticeTurnId === turns.at(-1)?.id && (used || undefined) === attempt?.before
    ? here.status.after
    : undefined;

  return {
    compacting,
    turns: visibleTurns,
    ring: session?.caps.contextWindow && context ? {
      used: after ?? context.used,
      window: context.window,
      canCompact: actions?.compact ?? false,
      compactDisabled: blocked,
      compactDisabledReason: compacting || session.compacting ? PROGRESS
        : working ? "这轮做完才能压缩"
          : here?.status.kind === "timeout" ? TIMEOUT
            : !hub.connected ? "连上 Firelink 后再试" : undefined,
      compacting,
      onCompact: start,
    } : undefined,
    status: here?.status,
    retry: here?.status.kind === "error" ? start : undefined,
    retryDisabled: blocked,
  };
}

export function CompactionStatus({
  status,
  onRetry,
  retryDisabled,
}: {
  status?: Status;
  onRetry?: () => void;
  retryDisabled?: boolean;
}) {
  const messageId = useId();
  const text = status?.kind === "progress" ? PROGRESS
    : status?.kind === "timeout" ? TIMEOUT
      : status?.kind === "done" ? compactedText(status.before, status.after)
        : status?.kind === "error" ? status.text : "";
  return (
    <div data-compaction-status={status?.kind} className={status ? "flex items-center gap-2 text-sm" : "contents"}>
      <output id={messageId} className={!status ? "sr-only" : status.kind === "error" ? "text-danger" : "text-secondary"}>{text}</output>
      {onRetry ? (
        <Button size="sm" variant="ghost" aria-label="重试压缩上下文" aria-describedby={messageId} disabled={retryDisabled} onClick={onRetry}>
          重试
        </Button>
      ) : null}
    </div>
  );
}
