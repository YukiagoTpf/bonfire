import { useEffect, useRef, useState, type ReactNode } from "react";

import { useHub, useTransport, useWatch } from "@/model/hub";
import { modelName } from "@/model/format";
import { leaderStatus } from "@/model/leaderStatus";
import { projectById, sessionProjectKey, smithMachine, workersOf } from "@/model/selectors";
import type { SessionView as Session, TurnView } from "@/model/types";
import { agentName } from "@/model/words";
import { NAMES } from "@/model/names";
import { failureText, putBack } from "@/model/transport";
import { SessionAvatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { usePaneVisible } from "@/ui/paneVisible";
import { cn } from "@/ui/cn";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { EmptyState } from "@/ui/EmptyState";
import { CloseIcon, ComputerIcon, DisbandIcon, EndSessionIcon, ExpandIcon, ForwardIcon, InterjectIcon, MoreIcon, ProjectIcon, ReadOnlyIcon, StopIcon, TerminalIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { LineInput } from "@/ui/LineInput";
import { Menu, MenuItem } from "@/ui/Menu";
import { Notice, type NoticeTone } from "@/ui/Notice";

import { CardTimeText } from "../../cards/StateText";
import { EarlierTurns, ScrollToBottomButton, useSessionScroll } from "../../session/EarlierTurns";
import { useSessionAttachments } from "../../session/SessionAttachments";
import { BackgroundTasks, QueuedList } from "../../session/SessionParts";
import { SessionView } from "../../session/SessionView";
import { Timeline } from "../../session/Timeline";
import { TerminalDock, useTerminalActions } from "../../terminal/TerminalOverlay";
import { nameOf } from "../layoutH/names";
import { useScrollEdgeKey } from "../layoutH/useScrollEdge";
import { LeaderBoard } from "./LeaderBoard";
import { sessionState, type Repo } from "./model";
import { PinnedAsk } from "./PinnedAsk";
import { SendBox, type SendBoxHandle } from "./SendBox";
import { StateMark, STATE_WORDS } from "./StateMark";
import type { IAskControls } from "./useIAsks";

/** Turns without the cards that wait on the user: those are pinned above the input instead (0.4). */
function withoutPending(turns: TurnView[]): TurnView[] {
  return turns.map((t) => ({ ...t, blocks: t.blocks.filter((b) => !(b.kind === "interaction" && b.interaction.state === "pending")) }));
}

/** Seen once it shows (新进展 → quiet), as SessionView does. */
function useMarkSeen(session: Session | undefined) {
  const transport = useTransport();
  const visible = usePaneVisible();
  useEffect(() => {
    if (visible && session?.attention === "new") transport.markSeen(session.id);
  }, [visible, session?.attention, session?.id, transport]);
}

/** One part of a pane's header line: 「· 」 and its words, which shorten with an ellipsis; the dot never stays alone. */
function HeaderPart({ className, children }: { className: string; children: ReactNode }) {
  return (
    <span className={cn("flex items-center gap-1.5", className)}>
      <span aria-hidden className="shrink-0">
        ·
      </span>
      <span className="min-w-0 truncate">{children}</span>
    </span>
  );
}

function StateWords({ session }: { session: Session }) {
  const hub = useHub();
  const state = sessionState(hub, session, true);
  const status = leaderStatus(session, hub.now);
  return (
    <span className="inline-flex min-w-0 items-center gap-1.5">
      <StateMark state={state} slot={false} />
      <span className="shrink-0">{STATE_WORDS[state]}</span>
      {session.ended ? null : (
        <span className="shrink-0 tabular-nums">
          · <CardTimeText time={status.time} />
        </span>
      )}
    </span>
  );
}

/**
 * A Leader's tab, or a solo session's (docs/layout.md 12.5): a 44 px
 * header (title · agent · model · state · time, 插话, 中断), the Worker
 * strip, the conversation at most 720 wide in the middle, the question
 * pinned above the input. A Worker opens beside it, read only.
 */
export function SessionPane({
  session,
  worker,
  workerFocused,
  folded,
  onFold,
  onWorker,
  onWorkerFocus,
  onOpen,
  onOpenProject,
}: {
  session: Session;
  /** The Worker open beside it. */
  worker?: string;
  workerFocused: boolean;
  folded: boolean;
  onFold: (folded: boolean) => void;
  onWorker: (id: string | undefined) => void;
  onWorkerFocus: (inWorker: boolean) => void;
  onOpen: (id: string) => void;
  onOpenProject?: (projectId: string) => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const detail = hub.details[session.id];
  const name = nameOf(session);
  const [steer, setSteer] = useState(false);
  const [stopping, setStopping] = useState(false);
  const [confirmEnd, setConfirmEnd] = useState(false);
  const [notice, setNotice] = useState<{ tone: NoticeTone; text: string } | null>(null);
  const [terminalNotice, setTerminalNotice] = useState<{ tone: NoticeTone; text: string }>();
  const terminal = useTerminalActions(session, (tone, text) => setTerminalNotice({ tone, text }));
  const box = useRef<SendBoxHandle>(null);
  const files = useSessionAttachments(session.id, session, hub.hub.role !== "readonly", box, setNotice);
  const { scroller, onScroll, beginHold, endHold, atBottom, scrollToBottom } = useSessionScroll(session.id);
  const { edge, onScrollCapture } = useScrollEdgeKey(session.id);
  useMarkSeen(session);
  useWatch(session.id);
  const workers = session.role === "leader" ? workersOf(hub, session.id) : [];
  const shownWorker = workers.find((w) => w.id === worker);
  const working = session.attention === "working";
  const isLeader = session.role === "leader";
  const projectKey = sessionProjectKey(hub, session);
  const canOpenProject = Boolean(onOpenProject && projectKey && projectById(hub, projectKey));
  const fail = (e: unknown) => setNotice({ tone: "error", text: e instanceof Error ? e.message : String(e) });
  const failText = (text: string) => setNotice({ tone: "error", text });

  if (!detail) return <EmptyState title="会话不在了" detail="它可能已经被删除，或者在没连上的 Firelink 上。" />;

  return (
    <div data-own-scroll-header="" className="@container relative flex h-full min-h-0">
      <div
        {...files.dropHandlers}
        className={cn(
          "@container/talk relative flex min-w-0 flex-1 flex-col",
          shownWorker && !workerFocused && "ring-1 ring-inset ring-focus/40",
        )}
        onFocusCapture={() => onWorkerFocus(false)}
        onPointerDownCapture={() => onWorkerFocus(false)}
      >
        <header
          className={cn(
            "flex h-11 shrink-0 items-center gap-2 border-b bg-bg pr-2 pl-3 transition-colors duration-fast ease-out",
            !workers.length && edge ? "border-border" : "border-transparent",
          )}
        >
          <div className="flex min-w-0 flex-1 items-center gap-3">
            <SessionAvatar
              project={session.project}
              projectId={session.projectId}
              agent={session.agent}
              model={session.model}
              emoji={session.emoji}
              repoAvatar={session.repoAvatar}
              size="sm"
            />
            <h2 className="flex min-w-0 flex-1 items-center gap-1.5 overflow-hidden text-sm text-secondary">
              <span className="min-w-0 truncate text-base font-medium text-text">{name}</span>
              {/* A narrow pane keeps the name and the state; the role, agent and model give way first. */}
              {/* Each part carries its own 「·」, so a part that gives way or is empty leaves none behind (ui-guidelines 11.1). */}
              <HeaderPart className="shrink-0 @max-xl/talk:hidden">{isLeader ? "Leader" : "独行"}</HeaderPart>
              <HeaderPart className="shrink-0 @max-2xl/talk:hidden">{agentName(session.agent)}</HeaderPart>
              {/* A new session, or a plugin's agent, may not have said its model yet. */}
              {session.model ? <HeaderPart className="max-w-40 min-w-0 shrink @max-2xl/talk:hidden">{modelName(session.model)}</HeaderPart> : null}
              <HeaderPart className="shrink-0">
                <StateWords session={session} />
              </HeaderPart>
            </h2>
          </div>
          {session.ended ? null : (
            <>
              {session.caps.steer ? (
                <Button
                  size="sm"
                  variant="ghost"
                  aria-pressed={steer}
                  disabled={!working}
                  onClick={() => {
                    setSteer((v) => !v);
                    box.current?.focus();
                  }}
                >
                  <InterjectIcon aria-hidden />
                  插话
                </Button>
              ) : null}
              {session.caps.interrupt ? (
                <Button
                  size="sm"
                  variant="ghost"
                  disabled={!working}
                  busy={stopping}
                  onClick={() => {
                    setStopping(true);
                    transport
                      .interrupt(session.id)
                      .catch(fail)
                      .finally(() => setStopping(false));
                  }}
                >
                  <StopIcon aria-hidden />中断
                </Button>
              ) : null}
            </>
          )}
          {terminal.open ? <IconButton icon={TerminalIcon} label="打开终端" size="sm" variant="ghost" onClick={terminal.open} /> : null}
          <Menu trigger={<IconButton icon={MoreIcon} size="sm" variant="ghost" label={`${name}的更多操作`} noTooltip />}>
            {canOpenProject && projectKey ? (
              <MenuItem icon={ProjectIcon} onSelect={() => onOpenProject?.(projectKey)}>
                打开项目
              </MenuItem>
            ) : null}
            {terminal.focus ? <MenuItem icon={ComputerIcon} disabled={terminal.busy} onSelect={terminal.focus}>回到电脑</MenuItem> : null}
            {!session.ended ? (
              <MenuItem icon={isLeader ? DisbandIcon : EndSessionIcon} danger onSelect={() => setConfirmEnd(true)}>
                {isLeader ? "解散队伍" : "结束会话"}
              </MenuItem>
            ) : (
              <MenuItem disabled>已结束</MenuItem>
            )}
          </Menu>
        </header>
        {workers.length ? <WorkerStrip workers={workers} open={worker} folded={folded} onFold={onFold} onOpen={(id) => onWorker(id === worker ? undefined : id)} /> : null}
        <div ref={scroller} onScroll={onScroll} onScrollCapture={onScrollCapture} data-session-scroller="" className="min-h-0 flex-1 overflow-y-auto">
          <div className="mx-auto flex max-w-180 flex-col gap-3 px-4 py-4">
            <BriefHead session={session} />
            <EarlierTurns key={session.id} sessionId={session.id} hasEarlier={detail.hasEarlier} onBeforeLoad={beginHold} onAfterLoad={endHold} />
            <Timeline
              turns={withoutPending(detail.turns)}
              role={session.role}
              live={working}
              now={hub.now}
              onOpenSession={(id) => (workers.some((w) => w.id === id) ? onWorker(id) : onOpen(id))}
              onRespond={(interactionId, resolution) => transport.respond(session.id, interactionId, resolution)}
            />
            <BackgroundTasks session={session} tasks={detail.background} onError={failText} />
            <QueuedList
              session={session}
              queued={detail.queued}
              onWithdrawn={(taken) => {
                box.current?.appendDraft(taken);
                setNotice({ tone: "done", text: "已撤回，放回输入框了" });
              }}
              onError={failText}
            />
          </div>
        </div>
        <div className="relative shrink-0 bg-bg">
          <div aria-hidden className="pointer-events-none absolute inset-x-0 bottom-full z-10 h-6 bg-linear-to-t from-bg to-transparent" />
          <ScrollToBottomButton visible={!atBottom} onClick={scrollToBottom} />
          <div className="mx-auto flex max-w-180 flex-col gap-2 px-4 pt-2 pb-3">
            {terminalNotice ? <Notice tone={terminalNotice.tone} onDismiss={() => setTerminalNotice(undefined)}>{terminalNotice.text}</Notice> : null}
            {notice ? (
              <Notice tone={notice.tone} onDismiss={() => setNotice(null)}>
                {notice.text}
              </Notice>
            ) : null}
            <PinnedAsk session={session} onOpenWorker={(id) => onWorker(id)} />
            {session.ended ? <EndedBar session={session} /> : <SendBox ref={box} session={session} name={name} steer={steer && working} onSteerOff={() => setSteer(false)} files={files} />}
          </div>
        </div>
        {files.overlay}
      </div>
      {shownWorker ? (
        // Beside the conversation; in a narrow pane over it, closed with its 「×」.
        <div
          className={cn(
            "motion-fade flex shrink-0 flex-col border-l border-border bg-bg @max-2xl:absolute @max-2xl:inset-0 @max-2xl:z-10 @max-2xl:border-l-0 @2xl:w-2/5 @2xl:max-w-120",
            workerFocused && "ring-1 ring-inset ring-focus/40",
          )}
          onFocusCapture={() => onWorkerFocus(true)}
          onPointerDownCapture={() => onWorkerFocus(true)}
        >
          <TerminalDock key={shownWorker.id} sessionId={shownWorker.id}>
            <WorkerPane worker={shownWorker} onClose={() => onWorker(undefined)} />
          </TerminalDock>
        </div>
      ) : null}
      <ConfirmDialog
        open={confirmEnd}
        onOpenChange={setConfirmEnd}
        title={isLeader ? `解散「${name}」的队伍？` : `结束「${name}」？`}
        description={isLeader ? "Leader 和它的 Worker 都会停下。对话记录还在，能恢复。" : "agent 会停下。对话记录还在，之后能恢复会话。"}
        confirmLabel={isLeader ? "解散" : "结束"}
        onConfirm={() => transport.endSession(session.id).catch(fail)}
      />
    </div>
  );
}

/** The brief on top of the conversation: goal, now, outcome. What it asks is pinned above the input, not here again (0.4). */
function BriefHead({ session }: { session: Session }) {
  const brief = session.brief;
  if (!brief) return null;
  return (
    <section aria-label="简报" className="flex flex-col gap-1 pb-2">
      <p className="text-base font-medium text-text">{brief.goal}</p>
      {brief.now ? <p className="text-sm text-secondary">{brief.now}</p> : null}
      {brief.outcome ? <p className="text-sm text-text">结果：{brief.outcome}</p> : null}
    </section>
  );
}

/** An ended session's foot: 恢复, a spinner while it goes (1.8); a failure stays under it, not retried (5.7, 5.10). */
function EndedBar({ session }: { session: Session }) {
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  if (!session.caps.resume) return <Notice tone="info">已结束</Notice>;
  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center gap-2">
        <span className="min-w-0 flex-1 text-sm text-secondary">已结束。对话记录还在。</span>
        <Button
          size="sm"
          busy={busy}
          onClick={() => {
            setBusy(true);
            setError(null);
            transport
              .resumeSession(session.id)
              .catch((e: unknown) => setError(resumeFailed(e)))
              .finally(() => setBusy(false));
          }}
        >
          恢复
        </Button>
      </div>
      {error ? (
        <Notice tone="error" onDismiss={() => setError(null)}>
          {error}
        </Notice>
      ) : null}
    </div>
  );
}

/** What a failed 恢复 says: what did not happen, then why (5.4). */
function resumeFailed(e: unknown): string {
  return failureText("没恢复成", e, "，再点一次");
}

/**
 * The Workers under a Leader's header, 28 px, foldable (docs/layout.md 12.5):
 * each a state mark and its name; a click opens it beside the
 * conversation, again closes it. Workers have no tabs of their own.
 */
function WorkerStrip({ workers, open, folded, onFold, onOpen }: { workers: Session[]; open?: string; folded: boolean; onFold: (folded: boolean) => void; onOpen: (id: string) => void }) {
  const hub = useHub();
  return (
    <div className="flex h-7 shrink-0 items-center gap-1.5 border-b border-border bg-bg pr-2 pl-3 text-xs">
      <span className="shrink-0 text-secondary tabular-nums">Worker {workers.length}</span>
      {folded ? (
        <span className="flex min-w-0 flex-1 items-center gap-1.5" aria-hidden>
          {workers.map((w) => (
            <StateMark key={w.id} state={sessionState(hub, w)} slot={false} />
          ))}
        </span>
      ) : (
        <ul aria-label="Worker" className="flex min-w-0 flex-1 items-center gap-1 overflow-x-auto">
          {workers.map((w) => {
            const state = sessionState(hub, w);
            return (
              <li key={w.id} className="shrink-0">
                <button
                  type="button"
                  data-worker={w.id}
                  aria-pressed={open === w.id}
                  aria-label={`Worker ${nameOf(w)}，${STATE_WORDS[state]}`}
                  onClick={() => onOpen(w.id)}
                  className={cn(
                    "inline-flex h-ctl-xs max-w-44 cursor-pointer items-center gap-1.5 rounded-md px-2 text-xs text-text outline-none select-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus",
                    open === w.id ? "bg-selected" : "hover:bg-hover active:bg-selected",
                  )}
                >
                  <StateMark state={state} slot={false} />
                  <span className={cn("truncate", state === "unseen" && "font-medium")}>{nameOf(w)}</span>
                </button>
              </li>
            );
          })}
        </ul>
      )}
      <IconButton icon={folded ? ForwardIcon : ExpandIcon} size="compact" variant="ghost" label={folded ? "展开 Worker" : "收起 Worker"} aria-expanded={!folded} onClick={() => onFold(!folded)} />
    </div>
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
            <span className="flex min-w-0 items-center gap-1 text-xs text-secondary">
              <ReadOnlyIcon aria-hidden className="size-3.5 shrink-0" />
              <span className="shrink-0">Worker · 只读 ·</span>
              <StateWords session={worker} />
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

/**
 * The Smith's tab (docs/layout.md 12.5): the Smith's conversation on
 * the left, to dispatch; the repo's Leaders on the right. Narrow, the
 * Leaders go on top.
 */
export function SmithPane({
  repo,
  smith,
  asks,
  onOpen,
  onOpenWorker,
  onOpenProject,
}: {
  repo: Repo;
  smith?: Session;
  asks: IAskControls;
  onOpen: (id: string) => void;
  onOpenWorker: (leaderId: string, workerId: string) => void;
  onOpenProject?: (projectId: string) => void;
}) {
  const activeSmith = smith ?? repo.smith;
  return (
    <div className="@container flex h-full min-h-0">
      <div className="flex h-full min-h-0 w-full flex-col-reverse @3xl:flex-row">
        <div className="min-h-0 min-w-0 flex-1">
          {activeSmith ? (
            <TerminalDock key={activeSmith.id} sessionId={activeSmith.id}>
              <SessionView
                sessionId={activeSmith.id}
                header={false}
                showConnection={false}
                teamTab={false}
                compactControls="auto"
                onOpenSession={onOpen}
                onOpenProject={onOpenProject}
              />
            </TerminalDock>
          ) : (
            <NoSmith project={repo.project} projectId={repo.projectId ?? repo.project} />
          )}
        </div>
        <div className="max-h-1/2 min-h-0 shrink-0 border-b border-border bg-bg @3xl:max-h-none @3xl:w-2/5 @3xl:max-w-120 @3xl:border-b-0 @3xl:border-l">
          <LeaderBoard repo={repo} asks={asks} onOpen={onOpen} onOpenWorker={onOpenWorker} />
        </div>
      </div>
    </div>
  );
}

/**
 * The Smith tab of a project with no Smith ever (docs/layout.md 12.5):
 * one line to dispatch, and the hub starts the Smith with it (AskKeeper);
 * once it runs, the tab turns into its conversation. Starting can take up
 * to a minute; a lost answer may have started it (5.7).
 */
function NoSmith({ project, projectId }: { project: string; projectId: string }) {
  const hub = useHub();
  const transport = useTransport();
  const [draft, setDraft] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const name = NAMES.keeper(project);
  const machine = smithMachine(hub, projectId);
  return (
    <div className="flex h-full items-center justify-center p-6">
      <div className="flex w-full max-w-md flex-col gap-3">
        <EmptyState title={`${project} 还没有 ${NAMES.keeperWord}`} detail={`派活给它，会在 ${machine ?? "这个项目的电脑"} 上开一个 ${name}，它拆成任务、开 Leader。`} />
        <LineInput
          value={draft}
          onChange={setDraft}
          busy={busy}
          placeholder={`派活给 ${name}`}
          sendLabel={`发给 ${name}，开一个 ${NAMES.keeperWord}`}
          onSend={(text) => {
            setBusy(true);
            setError("");
            transport
              .askKeeper(projectId, text)
              .catch((e: unknown) => {
                if (putBack(e)) setDraft(text);
                setError(failureText("没开成", e));
              })
              .finally(() => setBusy(false));
          }}
        />
        {busy ? <Notice tone="info">{`正在开 ${name}，可能要一分钟`}</Notice> : null}
        {error ? (
          <Notice tone="error" onDismiss={() => setError("")}>
            {error}
          </Notice>
        ) : null}
      </div>
    </div>
  );
}

/** A pane's own 28 px title when the main area is split: what it shows, and closing the pane (the session keeps running). */
export function PaneTitle({ title, state, onClose, children }: { title: string; state?: Parameters<typeof StateMark>[0]["state"]; onClose?: () => void; children?: ReactNode }) {
  return (
    <div className="flex h-7 shrink-0 items-center gap-1.5 border-b border-border bg-surface-sunken pr-1 pl-3 text-xs text-secondary">
      {state ? <StateMark state={state} /> : null}
      <span className="min-w-0 flex-1 truncate">{title}</span>
      {children}
      {onClose ? <IconButton icon={CloseIcon} size="compact" variant="ghost" label={`关掉这一格：${title}`} onClick={onClose} /> : null}
    </div>
  );
}
