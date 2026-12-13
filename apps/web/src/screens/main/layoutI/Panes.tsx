import { useRef, useState, type ReactNode } from "react";

import { sessionHasBackgroundTasks } from "@/model/backgroundTasks";
import { useHub, useTransport, useWatch } from "@/model/hub";
import { agoFor, duration, modelName } from "@/model/format";
import { leaderStatus } from "@/model/leaderStatus";
import { runsOnMachine, useLocalMachine } from "@/model/localMachine";
import { retryOutgoingMessage, useOutgoingMessages } from "@/model/outgoingMessages";
import { projectById, sessionById, sessionEnv, sessionProjectKey, workersOf } from "@/model/selectors";
import { hasParentToldTrouble, hasUserTrouble } from "@/model/trouble";
import type { HubSnapshot, SessionView as Session, TurnView } from "@/model/types";
import { agentName } from "@/model/words";
import { NAMES } from "@/model/names";
import { ScreenUnrecognizedError, failureText, putBack, type WorktreeResultView } from "@/model/transport";
import { useSessionDraft } from "@/model/useSessionDraft";
import { MachineChip } from "@/ui/agent";
import { ProjectAvatar, SessionAvatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { EmptyState } from "@/ui/EmptyState";
import { BackIcon, CloseIcon, ComputerIcon, DisbandIcon, EndSessionIcon, InspectorIcon, MoreIcon, ProjectIcon, TerminalIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Menu, MenuItem } from "@/ui/Menu";
import { Notice, type NoticeTone } from "@/ui/Notice";
import { Tooltip } from "@/ui/Tooltip";

import { EarlierTurns, ScrollToBottomButton, useSessionScroll } from "../../session/EarlierTurns";
import { HeadlessMoveNotice, MovedFromLine, useHeadlessMoveController } from "../../session/HeadlessMoveNotice";
import { useSessionMenuActions } from "../../session/SessionActions";
import { useSessionAttachments } from "../../session/SessionAttachments";
import { CompactionStatus, useSessionCompact } from "../../session/SessionCompaction";
import { BackgroundTasks, QueuedList, WorktreeContextLine } from "../../session/SessionParts";
import { SessionView } from "../../session/SessionView";
import { Timeline } from "../../session/Timeline";
import { SessionCwdProvider } from "../../session/ToolCalls";
import { ParentToldNote, SessionTroubleNotice } from "../../session/TroubleNotice";
import { WorkerDisclosure } from "../../session/WorkerDisclosure";
import { SessionStateWords, useMarkSeen, WorkerPane, WorkerTakenOverBar } from "../../session/WorkerPane";
import { WorktreeAskCard } from "../../session/WorktreeCard";
import { TerminalDock, useTerminalActions } from "../../terminal/TerminalOverlay";
import { nameOf } from "../layoutH/names";
import { useScrollEdgeKey } from "../layoutH/useScrollEdge";
import { NoSmith, StartSmithComposer } from "../StartSmithComposer";
import { MOD } from "./keys";
import { sessionState, type Repo } from "./model";
import { PinnedAsk, pinnedItems } from "./PinnedAsk";
import { SendBox, type SendBoxHandle } from "./SendBox";
import { STATE_WORDS } from "./StateMark";

export { WorkerPane };

/** Turns without the cards that wait on the user: those are pinned above the input instead (0.4). */
function withoutPending(turns: TurnView[]): TurnView[] {
  return turns.map((t) => ({ ...t, blocks: t.blocks.filter((b) => !(b.kind === "interaction" && b.interaction.state === "pending")) }));
}

/** One part of a pane's sub-line: 「· 」 and its words, which shorten with an ellipsis; the dot never stays alone. */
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

/**
 * A Leader's or solo session's main pane (ia-common rules 2, 5; IA-1):
 * breadcrumb header (acme-api › title, computer, agent, state, controls, inspector toggle),
 * folded Worker disclosure under the header, full-width reading column, pinned question above
 * the composer, and optional Worker side split.
 */
export function SessionPane(props: {
  session: Session;
  /** The Worker open beside it. */
  worker?: string;
  workerFocused?: boolean;
  inspector?: boolean;
  onInspector?: () => void;
  onWorker: (id: string | undefined) => void;
  onWorkerFocus?: (inWorker: boolean) => void;
  onOpen: (id: string) => void;
  /** Replace the current route in-place when a headless move succeeds. */
  onReplaceSession?: (id: string) => void;
  /** Clicking the project crumb in a Leader header opens its Keeper chat. */
  onOpenSmith?: (projectKey: string) => void;
  onOpenProject?: (projectId: string) => void;
  /** Preview helper: start with the context popover expanded. */
  defaultContextOpen?: boolean;
  /** Preview helper: start with the 「切到无头」 confirm sheet open. */
  defaultHeadlessMoveOpen?: boolean;
  /** Preview helper: start with the worktree force-delete confirm dialog open. */
  defaultWorktreeDeleteConfirm?: WorktreeResultView;
  /** Preview helper: lock the composer stop button in its busy stopping state. */
  composerStopping?: boolean;
}) {
  const hub = useHub();
  const detail = hub.details[props.session.id];
  const workers = props.session.role === "leader" ? workersOf(hub, props.session.id) : [];
  const shownWorker = workers.find((w) => w.id === props.worker);

  if (!detail) return <EmptyState title="会话不在了" detail="它可能已经被删除，或者在没连上的 Firelink 上。" />;

  return (
    <div data-own-scroll-header="" className="@container relative flex h-full min-h-0">
      <div
        data-pane=""
        data-focused={!shownWorker || !props.workerFocused ? "" : undefined}
        className="@container/talk relative flex min-w-0 flex-1 flex-col"
        onFocusCapture={() => props.onWorkerFocus?.(false)}
        onPointerDownCapture={() => props.onWorkerFocus?.(false)}
      >
        <TerminalDock key={props.session.id} sessionId={props.session.id}>
          <SessionPaneBody {...props} workers={workers} />
        </TerminalDock>
      </div>
      {shownWorker ? (
        <div
          data-pane=""
          data-focused={props.workerFocused ? "" : undefined}
          className={cn(
            "motion-fade flex shrink-0 flex-col border-l border-border bg-bg @max-2xl:absolute @max-2xl:inset-0 @max-2xl:z-10 @max-2xl:border-l-0 @2xl:w-2/5 @2xl:max-w-120",
            props.workerFocused && "ring-1 ring-inset ring-focus/40",
          )}
          onFocusCapture={() => props.onWorkerFocus?.(true)}
          onPointerDownCapture={() => props.onWorkerFocus?.(true)}
        >
          <TerminalDock key={shownWorker.id} sessionId={shownWorker.id}>
            {shownWorker.takenOver ? (
              <SessionView
                sessionId={shownWorker.id}
                composerMode="desktop"
                shortHeader
                showProjectButton={false}
                teamTab={false}
                showConnection={false}
                onOpenSession={props.onOpen}
                onReplaceSession={(id) => props.onWorker(id)}
                headerActions={
                  <IconButton
                    icon={CloseIcon}
                    size="sm"
                    variant="ghost"
                    label={`关掉 Worker ${nameOf(shownWorker)}`}
                    onClick={() => props.onWorker(undefined)}
                  />
                }
                topSlot={<WorkerTakenOverBar leaderName={nameOf(props.session)} />}
              />
            ) : (
              <WorkerPane
                worker={shownWorker}
                onClose={() => props.onWorker(undefined)}
                onOpenSession={props.onOpen}
                onReplaceSession={(id) => props.onWorker(id)}
              />
            )}
          </TerminalDock>
        </div>
      ) : null}
    </div>
  );
}

function SessionPaneBody({
  session,
  worker,
  inspector = false,
  onInspector,
  onWorker,
  onOpen,
  onReplaceSession,
  onOpenSmith,
  onOpenProject,
  defaultContextOpen = false,
  defaultHeadlessMoveOpen = false,
  defaultWorktreeDeleteConfirm,
  composerStopping,
  workers,
}: {
  session: Session;
  worker?: string;
  inspector?: boolean;
  onInspector?: () => void;
  onWorker: (id: string | undefined) => void;
  onOpen: (id: string) => void;
  onReplaceSession?: (id: string) => void;
  onOpenSmith?: (projectKey: string) => void;
  onOpenProject?: (projectId: string) => void;
  defaultContextOpen?: boolean;
  defaultHeadlessMoveOpen?: boolean;
  defaultWorktreeDeleteConfirm?: WorktreeResultView;
  composerStopping?: boolean;
  workers: Session[];
}) {
  const hub = useHub();
  const transport = useTransport();
  const localMachineId = useLocalMachine()?.machineId;
  const detail = hub.details[session.id]!;
  const isSessionLocal = Boolean(
    localMachineId && (session.machineId === localMachineId || runsOnMachine(session.id, localMachineId)),
  );
  const sessionMachine = hub.machines.find((m) => m.id === session.machineId || m.name === session.machine);
  const showMachineChip = Boolean(session.machine && !isSessionLocal);
  const compaction = useSessionCompact(hub.hub, session, detail.turns);
  const name = nameOf(session);
  const [confirmEnd, setConfirmEnd] = useState(false);
  const [notice, setNotice] = useState<{ tone: NoticeTone; text: string } | null>(null);
  const [terminalNotice, setTerminalNotice] = useState<{ tone: NoticeTone; text: string }>();
  const terminal = useTerminalActions(session, (tone, text) => setTerminalNotice({ tone, text }));
  const box = useRef<SendBoxHandle>(null);
  const files = useSessionAttachments(session.id, session, hub.hub.role !== "readonly", box, setNotice);
  const [composerDraft] = useSessionDraft(transport, session.id, `sendbox:${session.id}`);
  const { entries: outgoing } = useOutgoingMessages(transport, session.id, {
    detail,
    draft: session.draft,
    composerDraft,
    working: session.attention === "working",
  });
  const { scroller, onScroll, beginHold, endHold, atBottom, scrollToBottom } = useSessionScroll(session.id);
  const { edge, onScrollCapture } = useScrollEdgeKey(session.id);
  useMarkSeen(session);
  useWatch(session.id);
  const working = session.attention === "working";
  const isLeader = session.role === "leader";
  const hasPinnedAsk = pinnedItems(hub, session).length > 0;
  const projectKey = sessionProjectKey(hub, session);
  const projectName = (projectKey ? projectById(hub, projectKey)?.name : undefined) ?? session.project;
  const canOpenProject = Boolean(onOpenProject && projectKey && projectById(hub, projectKey));
  const fail = (e: unknown) => setNotice({ tone: "error", text: e instanceof Error ? e.message : String(e) });
  const failText = (text: string) => setNotice({ tone: "error", text });
  const handleRetryOutgoing = (localId: string) => {
    void retryOutgoingMessage(transport, session.id, localId, {
      onRestore: (text, error) => {
        if (putBack(error)) box.current?.appendDraft(text);
        if (error instanceof ScreenUnrecognizedError) {
          box.current?.showScreenUnrecognized(failureText("没发出去", error));
        } else {
          setNotice({ tone: "error", text: failureText("没发出去", error) });
        }
      },
    });
  };
  const headlessMove = useHeadlessMoveController(session, { defaultConfirmOpen: defaultHeadlessMoveOpen });
  const sessionMenu = useSessionMenuActions(hub.hub, session, setNotice, { onHeadlessMove: headlessMove.openConfirm });
  const showBackToSmith = Boolean(isLeader && projectKey && onOpenSmith);
  const hasMenu = Boolean(showBackToSmith || canOpenProject || terminal.focus || sessionMenu.hasItems || !session.ended);
  const hasBgTasks = sessionHasBackgroundTasks(session, detail.background);

  return (
    <div {...files.dropHandlers} className="relative flex h-full min-h-0 flex-col">
      <header
        className={cn(
          "flex min-h-11 shrink-0 items-center gap-2 border-b bg-bg py-1.5 pr-2 pl-3 transition-colors duration-fast ease-out",
          edge ? "border-border" : "border-transparent",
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
          <div className="flex min-w-0 flex-1 flex-col">
            <div className="flex min-w-0 items-center gap-1.5">
              {projectName && projectKey && onOpenSmith ? (
                <>
                  <Tooltip label={`回到 ${NAMES.keeper(projectName)}`}>
                    <button
                      type="button"
                      onClick={() => onOpenSmith(projectKey)}
                      className="-mx-1.5 -my-0.5 shrink-0 cursor-pointer rounded-sm px-1.5 py-0.5 text-base text-secondary outline-none hover:bg-hover hover:text-text focus-visible:ring-2 focus-visible:ring-focus/45 focus-visible:ring-offset-1 focus-visible:ring-offset-bg"
                    >
                      {projectName}
                    </button>
                  </Tooltip>
                  <span aria-hidden className="shrink-0 text-tertiary">
                    ›
                  </span>
                  <h1 className="min-w-0 truncate text-base font-medium text-text">{name}</h1>
                </>
              ) : (
                <h1 className="min-w-0 truncate text-base font-medium text-text">
                  {projectName ? `${projectName} › ${name}` : name}
                </h1>
              )}
              {showMachineChip && session.machine ? (
                <span className="ml-1 shrink-0">
                  <MachineChip name={session.machine} online={sessionMachine?.online ?? true} label="" />
                </span>
              ) : null}
            </div>
            <div className="flex min-w-0 items-center gap-1.5 overflow-hidden text-xs text-secondary">
              {isLeader ? (
                <span className="min-w-0 truncate">{`Leader · ${agentName(session.agent)}`}</span>
              ) : (
                <>
                  {projectName ? <span className="max-w-32 shrink-0 truncate">{projectName}</span> : <span className="shrink-0">其他会话</span>}
                  <HeaderPart className="shrink-0 @max-xl/talk:hidden">{agentName(session.agent)}</HeaderPart>
                </>
              )}
              {session.model ? <HeaderPart className="max-w-40 min-w-0 shrink @max-2xl/talk:hidden">{modelName(session.model)}</HeaderPart> : null}
              <HeaderPart className="min-w-0 shrink @max-sm/talk:hidden">
                <SessionStateWords session={session} />
              </HeaderPart>
            </div>
          </div>
        </div>
        {hasMenu ? (
          <Menu trigger={<IconButton icon={MoreIcon} size="sm" variant="ghost" label={`${name}的更多操作`} noTooltip />}>
            {showBackToSmith && projectKey ? (
              <MenuItem icon={BackIcon} onSelect={() => onOpenSmith?.(projectKey)}>
                {`回到 ${NAMES.keeperWord}`}
              </MenuItem>
            ) : null}
            {canOpenProject && projectKey ? (
              <MenuItem icon={ProjectIcon} onSelect={() => onOpenProject?.(projectKey)}>
                打开项目
              </MenuItem>
            ) : null}
            {terminal.focus ? <MenuItem icon={ComputerIcon} disabled={terminal.busy} onSelect={terminal.focus}>回到电脑</MenuItem> : null}
            {sessionMenu.items}
            {!session.ended ? (
              <MenuItem icon={isLeader ? DisbandIcon : EndSessionIcon} danger onSelect={() => setConfirmEnd(true)}>
                {isLeader ? "解散队伍" : "结束会话"}
              </MenuItem>
            ) : null}
          </Menu>
        ) : null}
        {terminal.open ? <IconButton icon={TerminalIcon} label="打开终端" size="sm" variant="ghost" onClick={terminal.open} /> : null}
        {onInspector ? (
          <IconButton
            icon={InspectorIcon}
            size="sm"
            variant={inspector ? "secondary" : "ghost"}
            label={
              inspector
                ? "收起检视"
                : hasBgTasks
                  ? "打开检视：任务、团队、改动、后台任务"
                  : "打开检视：任务、团队、改动"
            }
            hint={`${MOD}I`}
            aria-pressed={inspector}
            onClick={onInspector}
          />
        ) : null}
      </header>
      {sessionMenu.sheet}
      <HeadlessMoveNotice
        session={session}
        controller={headlessMove}
        onOpenSession={onOpen}
        onReplaceSession={onReplaceSession ?? onOpen}
      />
      {workers.length ? (
        <div className="shrink-0 px-4 pt-3 pb-1">
          <div className="mx-auto w-full max-w-chat">
            <WorkerDisclosure
              workers={workers}
              openWorkerId={worker}
              onOpenWorker={(id) => onWorker(id === worker ? undefined : id)}
            />
          </div>
        </div>
      ) : null}
      <div
        ref={scroller}
        onScroll={onScroll}
        onScrollCapture={onScrollCapture}
        data-session-scroller=""
        className={hasPinnedAsk ? "min-h-0 flex-initial overflow-y-auto" : "min-h-0 flex-1 overflow-y-auto"}
      >
        <div className={hasPinnedAsk ? "mx-auto flex w-full max-w-chat flex-col gap-3 px-4 pt-4 pb-2" : "mx-auto flex w-full max-w-chat flex-col gap-3 px-4 py-4"}>
          <WorktreeContextLine worktree={session.worktree} />
          <BriefHead session={session} />
          <MovedFromLine session={session} onOpenSession={onOpen} />
          <EarlierTurns key={session.id} sessionId={session.id} hasEarlier={detail.hasEarlier} onBeforeLoad={beginHold} onAfterLoad={endHold} />
          <Timeline
            turns={withoutPending(compaction.turns)}
            outgoing={outgoing}
            session={session}
            cwd={session.cwd}
            live={working && !compaction.compacting}
            now={hub.now}
            onOpenSession={(id) => (workers.some((w) => w.id === id) ? onWorker(id) : onOpen(id))}
            onOpenTerminal={terminal.open}
            onRetryOutgoing={handleRetryOutgoing}
            onRespond={(interactionId, resolution) => transport.respond(session.id, interactionId, resolution)}
          />
          <CompactionStatus status={compaction.status} onRetry={compaction.retry} retryDisabled={compaction.retryDisabled} />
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
        <SessionCwdProvider cwd={session.cwd}>
          <PinnedAsk
            key={session.id}
            session={session}
            className="mx-auto w-full max-w-chat px-4 pt-1 pb-2"
            onOpenWorker={(id) => onWorker(id)}
            onOpenTerminal={terminal.open}
            onReceiptSettled={() => box.current?.focus()}
          />
        </SessionCwdProvider>
        <div className="mx-auto flex w-full max-w-chat flex-col gap-2 px-4 pt-2 pb-3">
          {terminalNotice ? <Notice tone={terminalNotice.tone} onDismiss={() => setTerminalNotice(undefined)}>{terminalNotice.text}</Notice> : null}
          {notice ? (
            <Notice tone={notice.tone} onDismiss={() => setNotice(null)}>
              {notice.text}
            </Notice>
          ) : null}
          <SessionTroubleNotice session={session} />
          <WorktreeAskCard session={session} defaultDeleteConfirm={defaultWorktreeDeleteConfirm} />
          {session.ended ? (
            hasUserTrouble(hub, session) && session.trouble?.kind === "interrupted" ? null : (
              <EndedBar session={session} />
            )
          ) : (
            <SendBox
              ref={box}
              session={session}
              name={name}
              files={files}
              showOutgoing
              needs={hasPinnedAsk || session.attention === "waiting"}
              onOpenTerminal={terminal.open}
              onSentBubble={() => requestAnimationFrame(scrollToBottom)}
              defaultContextOpen={defaultContextOpen}
              compactRing={compaction.ring}
              stopping={composerStopping}
            />
          )}
        </div>
      </div>
      {files.overlay}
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

/**
 * A project's Keeper chat (IA-1, ia-common rules 2, 3, 4):
 * - Header: project avatar + project name + multi-computer sub-line 「my-mac · dev-box」 + Keeper controls + inspector toggle.
 * - Body: full-width Keeper conversation (InlineLeader shows single event lines, no LeaderBoard beside it).
 * - Without a running Keeper: show the start composer below the last conversation or empty state.
 */
interface SmithPaneProps {
  repo: Repo;
  smithId?: string;
  onSelectSmith?: (id: string) => void;
  inspector: boolean;
  onInspector: () => void;
  onOpen: (id: string) => void;
  onReplaceSession?: (id: string) => void;
  onOpenProject?: (projectId: string) => void;
  defaultContextOpen?: boolean;
  defaultHeadlessMoveOpen?: boolean;
  defaultWorktreeDeleteConfirm?: WorktreeResultView;
  composerStopping?: boolean;
}

/**
 * The Keeper shown in a project's pane: the chosen one (also an ended one no longer listed, such as a Keeper
 * moved to headless, opened from 「从终端切过来 ›」), else the first running, else the last ended.
 */
function activeSmithOf(hub: HubSnapshot, repo: Repo, smithId?: string): Session | undefined {
  const smithList = repo.smiths && repo.smiths.length > 0 ? repo.smiths : repo.smith ? [repo.smith] : [];
  const chosen = smithId ? (smithList.find((s) => s.id === smithId) ?? sessionById(hub, smithId)) : undefined;
  return chosen ?? smithList[0] ?? repo.lastSmith;
}

export function SmithPane(props: SmithPaneProps) {
  const hub = useHub();
  // The dock wraps the header too, so its 「打开终端」 sits in the header like a session pane's (no extra row).
  const activeSmith = activeSmithOf(hub, props.repo, props.smithId);
  return (
    <TerminalDock key={activeSmith?.id ?? "none"} sessionId={activeSmith?.id}>
      <SmithPaneBody {...props} />
    </TerminalDock>
  );
}

function SmithPaneBody({
  repo,
  smithId,
  onSelectSmith,
  inspector,
  onInspector,
  onOpen,
  onReplaceSession,
  onOpenProject,
  defaultContextOpen = false,
  defaultHeadlessMoveOpen = false,
  composerStopping,
}: SmithPaneProps) {
  const hub = useHub();
  const transport = useTransport();
  const localMachineId = useLocalMachine()?.machineId;
  const [confirmEnd, setConfirmEnd] = useState(false);
  const [notice, setNotice] = useState<{ tone: NoticeTone; text: string } | null>(null);
  const [terminalNotice, setTerminalNotice] = useState<{ tone: NoticeTone; text: string }>();
  const { edge, onScrollCapture } = useScrollEdgeKey(`smith:${repo.key}:${smithId ?? ""}`);

  const smithList = repo.smiths && repo.smiths.length > 0 ? repo.smiths : repo.smith ? [repo.smith] : [];
  const activeSmith = activeSmithOf(hub, repo, smithId);
  const smithIsLocal = Boolean(
    localMachineId && activeSmith && (activeSmith.machineId === localMachineId || runsOnMachine(activeSmith.id, localMachineId)),
  );
  const smithMachine = activeSmith ? hub.machines.find((m) => m.id === activeSmith.machineId || m.name === activeSmith.machine) : undefined;
  const showSmithMachineChip = Boolean(smithList.length <= 1 && activeSmith?.machine && !smithIsLocal);
  const projectId = repo.projectId ?? repo.project;
  const terminal = useTerminalActions(activeSmith, (tone, text) => setTerminalNotice({ tone, text }));
  const repoAvatar = projectById(hub, repo.projectId)?.repoAvatar;
  const name = NAMES.keeper(repo.project);
  const fail = (e: unknown) => setNotice({ tone: "error", text: e instanceof Error ? e.message : String(e) });
  const headlessMove = useHeadlessMoveController(activeSmith, { defaultConfirmOpen: defaultHeadlessMoveOpen });
  const sessionMenu = useSessionMenuActions(hub.hub, activeSmith, setNotice, { onHeadlessMove: headlessMove.openConfirm });
  const smithHasMenu = Boolean(activeSmith && (terminal.focus || sessionMenu.hasItems || !activeSmith.ended));
  const hasBgTasks = Boolean(activeSmith && sessionHasBackgroundTasks(activeSmith, hub.details[activeSmith.id]?.background ?? []));

  const smithState = activeSmith ? sessionState(hub, activeSmith, true) : undefined;
  const smithStatus = activeSmith ? leaderStatus(activeSmith, hub.now) : undefined;
  const smithElapsed = smithStatus
    ? "text" in smithStatus.time
      ? smithStatus.time.text
      : (smithStatus.time.style === "for" ? duration : agoFor)(hub.now - smithStatus.time.since)
    : "";
  const smithTooltip = activeSmith && smithState
    ? [repo.machine ? `位置：${repo.machine}` : "", STATE_WORDS[smithState], activeSmith.ended ? "" : smithElapsed].filter(Boolean).join(" · ")
    : "";

  return (
    <div data-pane="" data-focused="" data-smith-pane="" className="flex h-full min-h-0 flex-col bg-bg">
      <header
        className={cn(
          "flex min-h-11 shrink-0 items-center gap-2 border-b bg-bg py-1.5 pr-2 pl-3 transition-colors duration-fast ease-out",
          edge ? "border-border" : "border-transparent",
        )}
      >
        <div className="flex min-w-0 flex-1 items-center gap-3">
          <ProjectAvatar project={repo.project} projectId={repo.projectId} repoAvatar={repoAvatar} size="sm" />
          <div className="flex min-w-0 flex-1 flex-col">
            <div className="flex min-w-0 items-center gap-1.5">
              <h1 className="min-w-0 truncate text-base font-medium text-text">{activeSmith?.titleByUser ? activeSmith.title : repo.project}</h1>
              {showSmithMachineChip && activeSmith?.machine ? (
                <span className="ml-1 shrink-0">
                  <MachineChip name={activeSmith.machine} online={smithMachine?.online ?? true} label="" />
                </span>
              ) : null}
            </div>
            {smithList.length > 1 && activeSmith ? (
              <div className="flex min-w-0 items-center gap-1.5 text-xs text-secondary">
                <Tooltip label={smithTooltip}>
                  <span className="shrink-0">{`${NAMES.keeperWord} · ${agentName(activeSmith.agent)}`}</span>
                </Tooltip>
                <span aria-hidden>·</span>
                {smithList.map((s, i) => (
                  <span key={s.id} className="inline-flex items-center gap-1.5">
                    {i > 0 ? <span aria-hidden>·</span> : null}
                    <button
                      type="button"
                      onClick={() => onSelectSmith?.(s.id)}
                      className={cn(
                        "cursor-pointer rounded-sm outline-none hover:text-text focus-visible:ring-2 focus-visible:ring-focus/45 focus-visible:ring-offset-1 focus-visible:ring-offset-bg",
                        activeSmith?.id === s.id ? "font-medium text-text" : "text-secondary",
                      )}
                    >
                      {s.machine}
                    </button>
                  </span>
                ))}
              </div>
            ) : activeSmith ? (
              <Tooltip label={smithTooltip}>
                <span className="flex w-fit max-w-full items-center gap-1.5 truncate text-xs text-secondary">
                  <span className="truncate">
                    {`${NAMES.keeperWord} · ${agentName(activeSmith.agent)}${activeSmith.machine ? ` · ${activeSmith.machine}` : ""}`}
                  </span>
                  {hasParentToldTrouble(hub, activeSmith) ? (
                    <>
                      <span aria-hidden>·</span>
                      <ParentToldNote session={activeSmith} />
                    </>
                  ) : null}
                </span>
              </Tooltip>
            ) : (
              <span className="truncate text-xs text-secondary">
                {`${NAMES.keeperWord}${repo.machine ? ` · ${repo.machine}` : ""}`}
              </span>
            )}
          </div>
        </div>
        {activeSmith && smithHasMenu ? (
          <Menu trigger={<IconButton icon={MoreIcon} size="sm" variant="ghost" label={`${name}的更多操作`} noTooltip />}>
            {terminal.focus ? <MenuItem icon={ComputerIcon} disabled={terminal.busy} onSelect={terminal.focus}>回到电脑</MenuItem> : null}
            {sessionMenu.items}
            {!activeSmith.ended ? (
              <MenuItem icon={EndSessionIcon} danger onSelect={() => setConfirmEnd(true)}>
                结束会话
              </MenuItem>
            ) : null}
          </Menu>
        ) : null}
        {terminal.open ? <IconButton icon={TerminalIcon} label="打开终端" size="sm" variant="ghost" onClick={terminal.open} /> : null}
        <IconButton
          icon={InspectorIcon}
          size="sm"
          variant={inspector ? "secondary" : "ghost"}
          label={inspector ? "收起检视" : hasBgTasks ? "打开检视：账本、任务、改动、后台任务" : "打开检视：账本、任务、改动"}
          hint={`${MOD}I`}
          aria-pressed={inspector}
          onClick={onInspector}
        />
      </header>
      {sessionMenu.sheet}
      {terminalNotice ? (
        <div className="px-4 pt-2">
          <Notice tone={terminalNotice.tone} onDismiss={() => setTerminalNotice(undefined)}>
            {terminalNotice.text}
          </Notice>
        </div>
      ) : null}
      {notice ? (
        <div className="px-4 pt-2">
          <Notice tone={notice.tone} onDismiss={() => setNotice(null)}>
            {notice.text}
          </Notice>
        </div>
      ) : null}
      <div className="min-h-0 flex-1" onScrollCapture={onScrollCapture}>
        {activeSmith ? (
          <SessionView
            key={activeSmith.id}
            sessionId={activeSmith.id}
            composerMode="desktop"
            header={false}
            showTerminalStrip={false}
            showConnection={false}
            teamTab={false}
            compactControls="auto"
            defaultContextOpen={defaultContextOpen}
            headlessMoveController={headlessMove}
            composerStopping={composerStopping}
            endedComposer={activeSmith.ended && smithList.length === 0 ? <StartSmithComposer projectId={projectId} machineKey={repo.machineKey} /> : undefined}
            onOpenSession={onOpen}
            onReplaceSession={onReplaceSession ?? onOpen}
            onOpenProject={onOpenProject}
          />
        ) : (
          <NoSmith project={repo.project} projectId={projectId} machineKey={repo.machineKey} onSessionCreated={onOpen} />
        )}
      </div>
      {activeSmith ? (
        <ConfirmDialog
          open={confirmEnd}
          onOpenChange={setConfirmEnd}
          title={`结束「${name}」？`}
          description="agent 会停下。对话记录还在，之后能恢复会话。"
          confirmLabel="结束"
          onConfirm={() => transport.endSession(activeSmith.id).catch(fail)}
        />
      ) : null}
    </div>
  );
}

/** The brief on top of the conversation: goal, now, outcome. What it asks is pinned above the input, not here again (0.4). */
function BriefHead({ session }: { session: Session }) {
  const brief = session.brief;
  if (!brief) return null;
  return (
    <section aria-label="简报" className="flex flex-col gap-1 border-b-hairline border-border pb-3">
      <p className="text-base font-medium text-text">{brief.goal}</p>
      {brief.outcome ? <p className="text-sm text-text">结果：{brief.outcome}</p> : null}
    </section>
  );
}

/** An ended session's foot: 恢复, a spinner while it goes (1.8); a failure stays under it, not retried (5.7, 5.10). */
function EndedBar({ session }: { session: Session }) {
  const hub = useHub();
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  if (!session.caps.resume) return <Notice tone="info">已结束</Notice>;
  const env = sessionEnv(hub, session.id);
  const startingHerdr = Boolean(!error && env && (env.hostState === "starting" || (busy && env.launchable && env.hostState === "down")));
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
      {startingHerdr ? (
        <Notice tone="progress">正在启动 herdr…</Notice>
      ) : error ? (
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
