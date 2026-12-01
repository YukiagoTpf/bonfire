import { useEffect, useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { leaderStatus } from "@/model/leaderStatus";
import { lastWords } from "@/model/selectors";
import type { SessionView as Session } from "@/model/types";
import { agentName } from "@/model/words";
import { failureText } from "@/model/transport";
import { SessionAvatar } from "@/ui/Avatar";
import { cn } from "@/ui/cn";
import { EmptyState } from "@/ui/EmptyState";
import { InterjectIcon, StopIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { ListRow } from "@/ui/ListRow";
import { Notice } from "@/ui/Notice";
import { Reveal } from "@/ui/Reveal";
import { ScrollArea } from "@/ui/ScrollArea";
import { SectionHeader } from "@/ui/SectionHeader";

import { CardTimeText } from "../../cards/StateText";
import { AskPanel } from "../layoutH/AskPanel";
import { nameOf } from "../layoutH/names";
import { ANSWERED_MS, askLine, askSpoken } from "../layoutH/useAsks";
import { useScrollEdgeKey } from "../layoutH/useScrollEdge";
import { sessionState, type Repo } from "./model";
import { SendBox, SENT_WORDS, type Sent } from "./SendBox";
import { StateMark, STATE_WORDS } from "./StateMark";
import type { IAskControls } from "./useIAsks";

/**
 * The Smith tab's right side (docs/layout.md 12.5): the repo's Leaders,
 * one row each with its state, title and last line; 插话 and 中断 appear
 * on hover/focus. A row with a red dot opens its question right under it
 * (a Worker's comes up through its Leader, named); otherwise the row opens
 * the Leader's tab, reopening a closed one. Then the ended Leaders and
 * the repo's solo sessions, the same rows.
 */
export function LeaderBoard({ repo, asks, onOpen, onOpenWorker }: { repo: Repo; asks: IAskControls; onOpen: (id: string) => void; onOpenWorker: (leaderId: string, workerId: string) => void }) {
  const [talking, setTalking] = useState<string | null>(null);
  const { edge, onScrollCapture } = useScrollEdgeKey(repo.key);
  const live = repo.leaders.filter((l) => !l.ended);
  const ended = repo.leaders.filter((l) => l.ended);
  const solo = repo.solo.filter((s) => !s.ended);
  const row = (s: Session) => (
    <BoardRow
      key={s.id}
      session={s}
      asks={asks}
      talking={talking === s.id}
      onTalk={(on) => setTalking(on ? s.id : null)}
      onOpen={onOpen}
      onOpenWorker={onOpenWorker}
    />
  );
  return (
    <section data-own-scroll-header="" aria-label={`${repo.project} 的 Leader`} className="flex h-full min-h-0 flex-col bg-bg">
      <div
        className={cn(
          "flex h-11 shrink-0 items-center justify-between border-b px-4 transition-colors duration-fast ease-out",
          edge ? "border-border" : "border-transparent",
        )}
      >
        <h2 className="min-w-0 truncate text-xs font-medium text-secondary">Leader</h2>
        <span className="text-xs text-tertiary tabular-nums">{live.length}</span>
      </div>
      <div className="flex min-h-0 flex-1 flex-col" onScrollCapture={onScrollCapture}>
        <ScrollArea aria-label={`${repo.project} 的 Leader 列表`} className="min-h-0 flex-1" edgeFade fadeFrom="bg">
        <div className="pb-4">
          {live.length ? (
            <ul className="divide-y divide-border">{live.map(row)}</ul>
          ) : (
            <EmptyState
              title="没有在跑的 Leader"
              detail={repo.smith ? "在左边跟 Smith 说要做什么，它会开 Leader。" : undefined}
            />
          )}
          {ended.length ? (
            <section aria-label="做完的">
              <SectionHeader title="做完的" count={ended.length} />
              <ul className="divide-y divide-border">{ended.map(row)}</ul>
            </section>
          ) : null}
          {solo.length ? (
            <section aria-label="独行">
              <SectionHeader title="独行" count={solo.length} />
              <ul className="divide-y divide-border">{solo.map(row)}</ul>
            </section>
          ) : null}
        </div>
      </ScrollArea>
      </div>
    </section>
  );
}

function BoardRow({
  session,
  asks,
  talking,
  onTalk,
  onOpen,
  onOpenWorker,
}: {
  session: Session;
  asks: IAskControls;
  talking: boolean;
  onTalk: (on: boolean) => void;
  onOpen: (id: string) => void;
  onOpenWorker: (leaderId: string, workerId: string) => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const [stopping, setStopping] = useState(false);
  const [said, setSaid] = useState<Sent | "stopped" | null>(null);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    if (!said) return;
    const timer = setTimeout(() => setSaid(null), ANSWERED_MS);
    return () => clearTimeout(timer);
  }, [said]);
  const state = sessionState(hub, session);
  const ask = asks.askOf(session);
  const open = Boolean(ask) && asks.expanded === session.id;
  const name = nameOf(session);
  const status = leaderStatus(session, hub.now);
  const working = session.attention === "working";
  const line = ask ? `${ask.worker ? `${nameOf(ask.worker)}（Worker）：` : ""}${askLine(ask.data)}` : working ? status.doing : lastWords(hub, session.id) || session.brief?.now || status.doing;
  const spoken = [name, ask ? askSpoken() : state === "idle" ? "" : STATE_WORDS[state], line].filter(Boolean).join("，");
  return (
    <li data-board-row={session.id}>
      <ListRow
        size="lg"
        look="bleed"
        selected={open}
        expanded={ask ? open : undefined}
        label={spoken}
        onOpen={() => (ask ? asks.toggle(session.id) : onOpen(session.id))}
        avatar={
          <SessionAvatar
            project={session.project}
            projectId={session.projectId}
            agent={session.agent}
            model={session.model}
            emoji={session.emoji}
            repoAvatar={session.repoAvatar}
            size="sm"
          />
        }
        title={
          <span className="inline-flex min-w-0 items-center gap-1.5">
            <StateMark state={state} slot={false} />
            <span className={cn("min-w-0 truncate", state === "unseen" && "font-medium")}>{name}</span>
          </span>
        }
        meta={
          <span className="text-xs text-secondary tabular-nums">
            {agentName(session.agent)} · <CardTimeText time={ask ? { since: session.escalation?.at ?? session.updatedAt, now: hub.now, style: "ago" } : status.time} />
          </span>
        }
        detail={<span className="block truncate text-sm text-secondary">{line}</span>}
        trailing={
          session.ended ? null : (
            <span
              className={cn(
                "flex items-center gap-0.5 transition-opacity duration-fast focus-within:opacity-100 group-hover:opacity-100 pointer-coarse:opacity-100",
                talking || stopping ? "opacity-100" : "opacity-0",
              )}
            >
              <IconButton icon={InterjectIcon} size="sm" variant={talking ? "secondary" : "ghost"} label={`插话给「${name}」`} aria-expanded={talking} onClick={() => onTalk(!talking)} />
              {/* 中断 only while it works; the place stays so the rows line up (7.10). */}
              {session.caps.interrupt && working ? (
                <IconButton
                  icon={StopIcon}
                  size="sm"
                  variant="ghost"
                  label={`中断「${name}」这一轮`}
                  busy={stopping}
                  onClick={() => {
                    setStopping(true);
                    setError(null);
                    transport
                      .interrupt(session.id)
                      .then(() => setSaid("stopped"))
                      .catch((e: unknown) => setError(failureText("没中断成", e)))
                      .finally(() => setStopping(false));
                  }}
                />
              ) : (
                <span aria-hidden className="size-ctl-sm" />
              )}
            </span>
          )
        }
      />
      <Reveal open={open}>
        {open && ask ? (
          <AskPanel
            key={ask.question}
            ask={ask}
            onOpen={() => (ask.worker ? onOpenWorker(session.id, ask.worker.id) : onOpen(session.id))}
            onClose={asks.collapse}
          />
        ) : null}
      </Reveal>
      {talking || said || error ? (
        <div className="flex flex-col gap-2 px-4 pb-3">
          {talking ? (
            <SendBox
              session={session}
              name={name}
              line
              focusOnMount
              onCancel={() => onTalk(false)}
              onSent={(how) => {
                onTalk(false);
                setSaid(how);
              }}
            />
          ) : null}
          {said && !talking ? <Notice tone="done">{said === "stopped" ? `已中断「${name}」这一轮` : `${SENT_WORDS[said]}：${name}`}</Notice> : null}
          {error ? (
            <Notice tone="error" onDismiss={() => setError(null)}>
              {error}
            </Notice>
          ) : null}
        </div>
      ) : null}
    </li>
  );
}
