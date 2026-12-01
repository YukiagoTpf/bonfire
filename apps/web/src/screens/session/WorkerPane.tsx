import { useEffect, useState } from "react";

import { useHub, useTransport, useWatch } from "@/model/hub";
import { leaderStatus } from "@/model/leaderStatus";
import type { SessionView as Session } from "@/model/types";
import { failureText } from "@/model/transport";
import { SessionAvatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { EmptyState } from "@/ui/EmptyState";
import { CloseIcon, ComputerIcon, ReadOnlyIcon, StopIcon, TerminalIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Notice, type NoticeTone } from "@/ui/Notice";
import { usePaneVisible } from "@/ui/paneVisible";

import { CardTimeText } from "../cards/StateText";
import { nameOf } from "../main/layoutH/names";
import { useScrollEdgeKey } from "../main/layoutH/useScrollEdge";
import { sessionState } from "../main/layoutI/model";
import { STATE_WORDS, StateMark } from "../main/layoutI/StateMark";
import { useTerminalActions } from "../terminal/TerminalOverlay";
import { EarlierTurns, ScrollToBottomButton, useSessionScroll } from "./EarlierTurns";
import { Timeline } from "./Timeline";

/** Seen once it shows (新进展 → quiet). */
export function useMarkSeen(session: Session | undefined) {
  const transport = useTransport();
  const visible = usePaneVisible();
  useEffect(() => {
    if (visible && session?.attention === "new") transport.markSeen(session.id);
  }, [visible, session?.attention, session?.id, transport]);
}

export function SessionStateWords({ session }: { session: Session }) {
  const hub = useHub();
  const state = sessionState(hub, session, true);
  const status = leaderStatus(session, hub.now);
  return (
    <span className="inline-flex min-w-0 max-w-full items-center gap-1.5 overflow-hidden">
      <StateMark state={state} slot={false} />
      <span className="shrink-0">{STATE_WORDS[state]}</span>
      {session.ended ? null : (
        <span className="min-w-0 truncate tabular-nums">
          · <CardTimeText time={status.time} />
        </span>
      )}
    </span>
  );
}

/** A Worker beside its Leader: read only (no input), its cards answerable where they are, 中断 for its turn (ui-guidelines 11.8). */
export function WorkerPane({ worker, onClose }: { worker: Session; onClose: () => void }) {
  const hub = useHub();
  const transport = useTransport();
  const detail = hub.details[worker.id];
  const [stopping, setStopping] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [terminalNotice, setTerminalNotice] = useState<{ tone: NoticeTone; text: string }>();
  const terminal = useTerminalActions(worker, (tone, text) => setTerminalNotice({ tone, text }));
  const { scroller, onScroll, beginHold, endHold, atBottom, scrollToBottom } = useSessionScroll(worker.id);
  const { edge, onScrollCapture } = useScrollEdgeKey(worker.id);
  useMarkSeen(worker);
  useWatch(worker.id);
  const working = worker.attention === "working";
  const name = nameOf(worker);
  return (
    <section data-own-scroll-header="" aria-label={`Worker ${name}，只读`} className="flex h-full min-h-0 flex-col bg-bg">
      <header
        className={cn(
          "flex h-11 shrink-0 items-center gap-2 border-b bg-bg pr-2 pl-3 transition-colors duration-fast ease-out",
          edge ? "border-border" : "border-transparent",
        )}
      >
        <div className="flex min-w-0 flex-1 items-center gap-3">
          <SessionAvatar
            project={worker.project}
            projectId={worker.projectId}
            agent={worker.agent}
            model={worker.model}
            emoji={worker.emoji}
            repoAvatar={worker.repoAvatar}
            size="sm"
          />
          <div className="flex min-w-0 flex-1 flex-col">
            <h3 className="truncate text-sm font-medium text-text">{name}</h3>
            <span className="flex min-w-0 items-center gap-1 overflow-hidden text-xs text-secondary">
              <ReadOnlyIcon aria-hidden className="size-3.5 shrink-0" />
              <span className="shrink-0 whitespace-nowrap">Worker · 只读</span>
              <span aria-hidden className="shrink-0">·</span>
              <SessionStateWords session={worker} />
            </span>
          </div>
        </div>
        {worker.caps.interrupt && !worker.ended ? (
          <Button
            size="sm"
            variant="ghost"
            disabled={!working}
            busy={stopping}
            onClick={() => {
              setStopping(true);
              setError(null);
              transport
                .interrupt(worker.id)
                .catch((e: unknown) => setError(failureText("没中断成", e)))
                .finally(() => setStopping(false));
            }}
          >
            <StopIcon aria-hidden />中断
          </Button>
        ) : null}
        {terminal.open ? <IconButton icon={TerminalIcon} label="打开终端" size="sm" variant="ghost" onClick={terminal.open} /> : null}
        {terminal.focus ? <IconButton icon={ComputerIcon} label="回到电脑" size="sm" variant="ghost" disabled={terminal.busy} onClick={terminal.focus} /> : null}
        <IconButton icon={CloseIcon} size="sm" variant="ghost" label={`关掉 Worker ${name}`} onClick={onClose} />
      </header>
      {terminalNotice ? <div className="px-3 pt-2"><Notice tone={terminalNotice.tone} onDismiss={() => setTerminalNotice(undefined)}>{terminalNotice.text}</Notice></div> : null}
      {error ? (
        <div className="px-3 pt-2">
          <Notice tone="error" onDismiss={() => setError(null)}>
            {error}
          </Notice>
        </div>
      ) : null}
      <div ref={scroller} onScroll={onScroll} onScrollCapture={onScrollCapture} className="min-h-0 flex-1 overflow-y-auto">
        <div className="flex flex-col gap-3 px-3 py-3">
          {detail ? (
            <>
              <EarlierTurns key={worker.id} sessionId={worker.id} hasEarlier={detail.hasEarlier} onBeforeLoad={beginHold} onAfterLoad={endHold} />
              <Timeline turns={detail.turns} role={worker.role} live={working} now={hub.now} onRespond={(id, r) => transport.respond(worker.id, id, r)} />
            </>
          ) : (
            <EmptyState title="Worker 不在了" detail="它可能已经结束。" />
          )}
        </div>
      </div>
      <div className="relative shrink-0">
        <div aria-hidden className="pointer-events-none absolute inset-x-0 bottom-full z-10 h-6 bg-linear-to-t from-bg to-transparent" />
        <ScrollToBottomButton visible={!atBottom} onClick={scrollToBottom} />
      </div>
    </section>
  );
}
