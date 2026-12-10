import { useEffect, useState } from "react";

import { hasHeadlessMoveOffer } from "@/model/headlessMove";
import { useHub, useTransport, useWatch } from "@/model/hub";
import { leaderStatus } from "@/model/leaderStatus";
import { projectById, sessionById, sessionProjectKey } from "@/model/selectors";
import { hasParentToldTrouble, hasUserTrouble } from "@/model/trouble";
import type { SessionView as Session } from "@/model/types";
import { failureText, interruptFailureText } from "@/model/transport";
import { SessionAvatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { EmptyState } from "@/ui/EmptyState";
import { BackIcon, CloseIcon, ComputerIcon, MoreIcon, MoveToHeadlessIcon, ReadOnlyIcon, StopIcon, TerminalIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Menu, MenuItem, MenuSeparator } from "@/ui/Menu";
import { Notice, type NoticeTone } from "@/ui/Notice";
import { usePaneVisible } from "@/ui/paneVisible";

import "../main/layoutH/safeArea.css";

import { CardTimeText } from "../cards/StateText";
import { nameOf } from "../main/layoutH/names";
import { useScrollEdgeKey } from "../main/layoutH/useScrollEdge";
import { sessionState } from "../main/layoutI/model";
import { STATE_WORDS, StateMark } from "../main/layoutI/StateMark";
import { useTerminalActions } from "../terminal/TerminalOverlay";
import { EarlierTurns, ScrollToBottomButton, useSessionScroll } from "./EarlierTurns";
import { HeadlessMoveNotice, MovedFromLine, useHeadlessMoveController } from "./HeadlessMoveNotice";
import { Timeline } from "./Timeline";
import { ParentToldNote, SessionTroubleNotice } from "./TroubleNotice";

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
  if (session.starting && !session.ended) {
    return (
      <span className="inline-flex min-w-0 max-w-full items-center gap-1.5 overflow-hidden">
        <StateMark state="working" slot={false} />
        <span className="shrink-0">启动中</span>
      </span>
    );
  }
  const state = sessionState(hub, session, true);
  const status = leaderStatus(session, hub.now);
  const parentTold = hasParentToldTrouble(hub, session);
  return (
    <span className="inline-flex min-w-0 max-w-full items-center gap-1.5 overflow-hidden">
      <StateMark state={state} slot={false} />
      {state === "idle" ? null : <span className="shrink-0">{STATE_WORDS[state]}</span>}
      {parentTold ? (
        <span className="min-w-0 truncate tabular-nums">
          · <ParentToldNote session={session} />
        </span>
      ) : session.ended ? null : (
        <span className="min-w-0 truncate tabular-nums">
          {state === "idle" ? <CardTimeText time={status.time} /> : <>· <CardTimeText time={status.time} /></>}
        </span>
      )}
    </span>
  );
}

/** Sub-bar shown under a taken-over Worker's full SessionView header (no read-only icon or wording). */
export function WorkerTakenOverBar({ leaderName }: { leaderName?: string }) {
  return (
    <div data-worker-subbar="taken-over" className="shrink-0 border-b-hairline border-border bg-bg px-4 py-1.5 sm:px-6">
      <div className="mx-auto flex w-full max-w-chat items-center gap-2 text-xs text-secondary">
        <span className="min-w-0 flex-1 truncate">
          {leaderName ? `${leaderName} 的 Worker · 已接管` : "Worker · 已接管"}
        </span>
      </div>
    </div>
  );
}

/** A Worker beside its Leader or pushed read-only: no input, its cards answerable where they are, 中断 for its turn (ui-guidelines 11.8). */
export function WorkerPane({
  worker,
  onClose,
  onBack,
  backLabel,
  onOpenLeader,
  onOpenSession,
  onReplaceSession,
  safeTop = false,
  safeBottom = false,
}: {
  worker: Session;
  onClose?: () => void;
  onBack?: () => void;
  backLabel?: string;
  onOpenLeader?: () => void;
  onOpenSession?: (id: string) => void;
  onReplaceSession?: (id: string) => void;
  safeTop?: boolean;
  safeBottom?: boolean;
}) {
  const hub = useHub();
  const transport = useTransport();
  const detail = hub.details[worker.id];
  const [stopping, setStopping] = useState(false);
  const [confirmTakeOver, setConfirmTakeOver] = useState(false);
  const [takingOver, setTakingOver] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [terminalNotice, setTerminalNotice] = useState<{ tone: NoticeTone; text: string }>();
  const terminal = useTerminalActions(worker, (tone, text) => setTerminalNotice({ tone, text }));
  const headlessMove = useHeadlessMoveController(worker);
  const { scroller, onScroll, beginHold, endHold, atBottom, scrollToBottom } = useSessionScroll(worker.id);
  const { edge, onScrollCapture } = useScrollEdgeKey(worker.id);
  useMarkSeen(worker);
  useWatch(worker.id);
  const working = worker.attention === "working";
  const name = nameOf(worker);
  const parentLeader = worker.parentId ? sessionById(hub, worker.parentId) : undefined;
  const leaderName = parentLeader ? nameOf(parentLeader) : undefined;
  const projectKey = sessionProjectKey(hub, worker);
  const projectName = (projectKey ? projectById(hub, projectKey)?.name : undefined) ?? worker.project;
  const canHeadlessMove = hasHeadlessMoveOffer(hub.hub, worker);
  const takenOver = Boolean(worker.takenOver);
  const canTakeOver = !worker.ended && !takenOver && hub.hub.role !== "readonly" && hub.hub.caps.teams;
  const isPhoneBar = Boolean(onBack);
  const hasDesktopMenu = Boolean(onOpenLeader || terminal.focus || canHeadlessMove);
  const hasPhoneMenu = Boolean(onOpenLeader || terminal.open || terminal.focus || canHeadlessMove || (worker.caps.interrupt && !worker.ended));
  const stopTurn = () => {
    setStopping(true);
    setError(null);
    transport
      .interrupt(worker.id)
      .catch((e: unknown) => setError(interruptFailureText(e)))
      .finally(() => setStopping(false));
  };
  return (
    <section
      data-own-scroll-header=""
      aria-label={takenOver ? `Worker ${name}，已接管` : `Worker ${name}，只读`}
      className="flex h-full min-h-0 flex-col bg-bg"
    >
      <header
        data-safe-top={safeTop ? "" : undefined}
        className={cn(
          "shrink-0 border-b-hairline bg-surface transition-colors duration-fast ease-out",
          isPhoneBar || edge ? "border-border" : "border-transparent",
        )}
      >
        {isPhoneBar && onBack ? (
          <div className="flex h-11 items-center gap-1.5 px-2">
            <IconButton
              icon={BackIcon}
              size="sm"
              variant="ghost"
              label={backLabel ? `回到列表（${backLabel}）` : "返回"}
              onClick={onBack}
            />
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
              <h1 className="truncate text-base font-medium text-text">{name}</h1>
              <p className="truncate text-xs text-secondary">
                {[projectName, "Worker"].filter(Boolean).join(" · ")}
              </p>
            </div>
            {hasPhoneMenu ? (
              <Menu trigger={<IconButton icon={MoreIcon} size="sm" variant="ghost" label={`${name}的更多操作`} noTooltip />}>
                {onOpenLeader ? (
                  <MenuItem icon={BackIcon} onSelect={onOpenLeader}>
                    回到所属 Leader
                  </MenuItem>
                ) : null}
                {terminal.open ? (
                  <MenuItem icon={TerminalIcon} onSelect={terminal.open}>
                    终端
                  </MenuItem>
                ) : null}
                {canHeadlessMove ? (
                  <MenuItem icon={MoveToHeadlessIcon} disabled={!hub.hub.connected} onSelect={headlessMove.openConfirm}>
                    切到无头
                  </MenuItem>
                ) : null}
                {terminal.focus ? (
                  <MenuItem icon={ComputerIcon} disabled={terminal.busy} onSelect={terminal.focus}>
                    回到电脑
                  </MenuItem>
                ) : null}
                {worker.caps.interrupt && !worker.ended ? (
                  <>
                    <MenuSeparator />
                    <MenuItem icon={StopIcon} disabled={!working || stopping} onSelect={stopTurn}>
                      中断这一轮
                    </MenuItem>
                  </>
                ) : null}
              </Menu>
            ) : null}
          </div>
        ) : (
          <div className="flex min-h-11 items-center gap-2 py-1 pr-2 pl-3">
            <div className="flex min-w-0 flex-1 items-center gap-2">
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
                onClick={stopTurn}
              >
                <StopIcon aria-hidden />中断
              </Button>
            ) : null}
            {terminal.open ? <IconButton icon={TerminalIcon} label="打开终端" size="sm" variant="ghost" onClick={terminal.open} /> : null}
            {hasDesktopMenu ? (
              <Menu trigger={<IconButton icon={MoreIcon} size="sm" variant="ghost" label={`${name}的更多操作`} noTooltip />}>
                {onOpenLeader ? (
                  <MenuItem icon={BackIcon} onSelect={onOpenLeader}>
                    回到所属 Leader
                  </MenuItem>
                ) : null}
                {canHeadlessMove ? (
                  <MenuItem icon={MoveToHeadlessIcon} disabled={!hub.hub.connected} onSelect={headlessMove.openConfirm}>
                    切到无头
                  </MenuItem>
                ) : null}
                {terminal.focus ? (
                  <MenuItem icon={ComputerIcon} disabled={terminal.busy} onSelect={terminal.focus}>
                    回到电脑
                  </MenuItem>
                ) : null}
              </Menu>
            ) : null}
            {onClose ? <IconButton icon={CloseIcon} size="sm" variant="ghost" label={`关掉 Worker ${name}`} onClick={onClose} /> : null}
          </div>
        )}
      </header>
      <div data-worker-subbar={takenOver ? "taken-over" : "readonly"} className="shrink-0 border-b-hairline border-border bg-bg px-4 py-1.5 sm:px-6">
        <div className="mx-auto flex w-full max-w-chat items-center gap-2 text-xs text-secondary">
          {!takenOver ? <ReadOnlyIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" /> : null}
          <span className="min-w-0 flex-1 truncate">
            {takenOver
              ? `${leaderName ? `${leaderName} 的 Worker` : "Worker"} · 已接管`
              : `${leaderName ? `${leaderName} 的 Worker` : "Worker"} · 只读`}
          </span>
          {canTakeOver ? (
            <Button size="sm" variant="outline" busy={takingOver} onClick={() => setConfirmTakeOver(true)}>
              接管
            </Button>
          ) : null}
        </div>
      </div>
      <ConfirmDialog
        open={confirmTakeOver}
        onOpenChange={setConfirmTakeOver}
        title={`接管「${name}」？`}
        description="接管后，这个 Worker 的提问和权限卡会直接发给你，同时通知它的 Leader。"
        confirmLabel="接管"
        onConfirm={() => {
          setTakingOver(true);
          setError(null);
          void transport
            .takeOver(worker.id)
            .catch((e: unknown) => setError(failureText("没接管成", e)))
            .finally(() => setTakingOver(false));
        }}
      />
      <HeadlessMoveNotice
        session={worker}
        controller={headlessMove}
        onOpenSession={onOpenSession}
        onReplaceSession={onReplaceSession ?? onOpenSession}
      />
      {terminalNotice ? <div className="px-3 pt-2"><Notice tone={terminalNotice.tone} onDismiss={() => setTerminalNotice(undefined)}>{terminalNotice.text}</Notice></div> : null}
      {error ? (
        <div className="px-3 pt-2">
          <Notice tone="error" onDismiss={() => setError(null)}>
            {error}
          </Notice>
        </div>
      ) : null}
      <div ref={scroller} onScroll={onScroll} onScrollCapture={onScrollCapture} className="min-h-0 flex-1 overflow-y-auto">
        <div data-safe-bottom={safeBottom ? "" : undefined} className="mx-auto flex w-full max-w-chat flex-col gap-3 px-4 py-3 sm:px-6">
          {detail ? (
            <>
              <MovedFromLine session={worker} onOpenSession={onOpenSession} />
              <EarlierTurns key={worker.id} sessionId={worker.id} hasEarlier={detail.hasEarlier} onBeforeLoad={beginHold} onAfterLoad={endHold} />
              <Timeline turns={detail.turns} session={worker} cwd={worker.cwd} live={working} now={hub.now} onOpenTerminal={terminal.open} onRespond={(id, r) => transport.respond(worker.id, id, r)} />
            </>
          ) : (
            <EmptyState title="Worker 不在了" detail="它可能已经结束。" />
          )}
        </div>
      </div>
      <div className="relative shrink-0">
        <div aria-hidden className="pointer-events-none absolute inset-x-0 bottom-full z-10 h-6 bg-linear-to-t from-bg to-transparent" />
        <ScrollToBottomButton visible={!atBottom} onClick={scrollToBottom} />
        {hasUserTrouble(hub, worker) ? (
          <div
            data-safe-composer={safeBottom ? "" : undefined}
            className={safeBottom ? "mx-auto flex w-full max-w-chat flex-col gap-2 px-4 pt-2 sm:px-6" : "mx-auto flex w-full max-w-chat flex-col gap-2 px-4 pt-2 pb-3 sm:px-6"}
          >
            <SessionTroubleNotice session={worker} />
          </div>
        ) : null}
      </div>
    </section>
  );
}
