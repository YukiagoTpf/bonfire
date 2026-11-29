import { useEffect, useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { leaderStatus } from "@/model/leaderStatus";
import { lastWords } from "@/model/selectors";
import type { SessionView as Session } from "@/model/types";
import { agentName } from "@/model/words";
import { failureText } from "@/model/transport";
import { SessionAvatar } from "@/ui/Avatar";
import { cn } from "@/ui/cn";
import { InterjectIcon, StopIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Notice } from "@/ui/Notice";
import { Reveal } from "@/ui/Reveal";

import { CardTimeText } from "../../cards/StateText";
import { AskPanel } from "../layoutH/AskPanel";
import { nameOf } from "../layoutH/names";
import { ANSWERED_MS, askLine, askSpoken } from "../layoutH/useAsks";
import { sessionState, type Repo } from "./model";
import { SendBox, SENT_WORDS, type Sent } from "./SendBox";
import { StateMark, STATE_WORDS } from "./StateMark";
import type { IAskControls } from "./useIAsks";

/**
 * The Smith tab's right side (docs/layout.md 12.5): the repo's Leaders,
 * one row each with its state, title and last line; 插话 and 中断 on the
 * row. A row with a red dot opens its question right under it (a
 * Worker's comes up through its Leader, named); otherwise the row opens
 * the Leader's tab, reopening a closed one. Then the ended Leaders and
 * the repo's solo sessions, the same rows.
 */
export function LeaderBoard({ repo, asks, onOpen, onOpenWorker }: { repo: Repo; asks: IAskControls; onOpen: (id: string) => void; onOpenWorker: (leaderId: string, workerId: string) => void }) {
  const [talking, setTalking] = useState<string | null>(null);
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
    <section aria-label={`${repo.project} 的 Leader`} className="flex h-full min-h-0 flex-col">
      <h2 className="flex h-8 shrink-0 items-center gap-2 border-b border-border px-3 text-xs text-secondary">
        <span className="min-w-0 flex-1 truncate">Leader</span>
        <span className="tabular-nums">{live.length}</span>
      </h2>
      <div className="min-h-0 flex-1 overflow-y-auto">
        {live.length ? <ul className="divide-y divide-border">{live.map(row)}</ul> : <p className="px-3 py-3 text-sm text-secondary">{repo.smith ? "没有在跑的 Leader。在左边跟 Smith 说要做什么，它会开 Leader。" : "没有在跑的 Leader。"}</p>}
        {ended.length ? (
          <>
            <h3 className="border-y border-border px-3 py-1.5 text-xs text-secondary">做完的</h3>
            <ul className="divide-y divide-border">{ended.map(row)}</ul>
          </>
        ) : null}
        {solo.length ? (
          <>
            <h3 className="border-y border-border px-3 py-1.5 text-xs text-secondary">独行</h3>
            <ul className="divide-y divide-border">{solo.map(row)}</ul>
          </>
        ) : null}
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
      <div className={cn("relative flex min-h-12 items-center gap-3 py-1.5 pr-1 pl-3 transition-colors duration-fast", open ? "bg-selected" : "hover:bg-hover")}>
        <button
          type="button"
          aria-label={spoken}
          aria-expanded={ask ? open : undefined}
          onClick={() => (ask ? asks.toggle(session.id) : onOpen(session.id))}
          className="absolute inset-0 cursor-pointer outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
        />
        <span className="pointer-events-none shrink-0">
          <SessionAvatar
            project={session.project}
            projectId={session.projectId}
            agent={session.agent}
            model={session.model}
            emoji={session.emoji}
            repoAvatar={session.repoAvatar}
            size="sm"
          />
        </span>
        <span aria-hidden className="pointer-events-none flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="flex min-w-0 items-center gap-1.5">
            <StateMark state={state} slot={false} />
            <span className={cn("min-w-0 truncate text-sm text-text", state === "unseen" && "font-medium")}>{name}</span>
            <span className="shrink-0 text-xs text-secondary">
              {agentName(session.agent)} · <CardTimeText time={ask ? { since: session.escalation?.at ?? session.updatedAt, now: hub.now, style: "ago" } : status.time} />
            </span>
          </span>
          <span className="truncate text-xs text-secondary">{line}</span>
        </span>
        {session.ended ? null : (
          <span className="relative z-10 flex shrink-0 items-center">
            <IconButton icon={InterjectIcon} size="sm" label={`插话给「${name}」`} aria-expanded={talking} variant={talking ? "secondary" : "ghost"} onClick={() => onTalk(!talking)} />
            {/* 中断 only while it works; the place stays so the rows line up (7.10). */}
            {session.caps.interrupt && working ? (
              <IconButton
                icon={StopIcon}
                size="sm"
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
              <span aria-hidden className="size-7" />
            )}
          </span>
        )}
      </div>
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
        <div className="flex flex-col gap-2 px-3 pb-2">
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
