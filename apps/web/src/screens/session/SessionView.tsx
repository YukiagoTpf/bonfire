import { useEffect, useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from "react";

import { modelName } from "@/model/format";
import { useHub, useTransport, useWatch } from "@/model/hub";
import { useNames, type Names } from "@/model/names";
import { outgoingMessagesFor, retryOutgoingMessage, useOutgoingMessages } from "@/model/outgoingMessages";
import { projectById, sessionById, sessionEnv, sessionProjectKey, workersOf } from "@/model/selectors";
import { hasUserTrouble } from "@/model/trouble";
import {
  ScreenUnrecognizedError,
  appendWithdrawn,
  failureText,
  interruptFailureText,
  putBack,
  type ModelOption,
  type SessionOption,
  type WorktreeResultView,
} from "@/model/transport";
import type { Block, Delivery, SessionView as Session } from "@/model/types";
import { BUSY_WAY, permissionModeName, SEND_WHILE_WORKING } from "@/model/words";
import { SessionAvatar } from "@/ui/Avatar";
import { BackButton } from "@/ui/BackButton";
import { Button } from "@/ui/Button";
import { Composer, type ComposerHandle } from "@/ui/Composer";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { ContextRing } from "@/ui/ContextRing";
import { EmptyState } from "@/ui/EmptyState";
import { FireKeeperAvatar } from "@/ui/FireKeeperAvatar";
import {
  BackIcon,
  ChangesIcon,
  ComputerIcon,
  DisbandIcon,
  EndSessionIcon,
  MoreIcon,
  ProjectIcon,
  TerminalIcon,
} from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Menu, MenuChoices, MenuItem, MenuLabel, MenuSeparator } from "@/ui/Menu";
import { Notice, type NoticeTone } from "@/ui/Notice";
import { Pill, PillSummary } from "@/ui/Pill";
import { Sheet } from "@/ui/Sheet";
import { Spinner } from "@/ui/Spinner";
import { usePaneVisible } from "@/ui/paneVisible";

import { PinnedAsk, pinnedItems } from "../main/layoutI/PinnedAsk";
import { workerAsks } from "../main/layoutI/model";
import { useTerminalActions } from "../terminal/TerminalOverlay";
import "../main/layoutH/safeArea.css";
import { composerIsCompact } from "./compactControls";
import { useSessionDraft } from "@/model/useSessionDraft";
import { ConnectionLine } from "../main/parts";
import { EarlierTurns, ScrollToBottomButton, useSessionScroll } from "./EarlierTurns";
import { ATTACHMENT_QUEUE_HINT, ATTACHMENT_QUEUE_LABEL, useSessionAttachments } from "./SessionAttachments";
import { useSessionMenuActions } from "./SessionActions";
import { CompactionStatus, useSessionCompact } from "./SessionCompaction";
import { BackgroundTasks, BriefLines, QueuedList, SessionStateLine, WorkerBanner, WorktreeContextLine, sendLabel, showPendingCard, takesBothWays } from "./SessionParts";
import { ChatExtras, withTarget } from "./ChatExtras";
import { ChatTimeline } from "./ChatTimeline";
import { HeadlessMoveNotice, MovedFromLine, useHeadlessMoveController, type HeadlessMoveController } from "./HeadlessMoveNotice";
import { Timeline } from "./Timeline";
import { SessionCwdProvider } from "./ToolCalls";
import { SessionTroubleNotice } from "./TroubleNotice";
import { WorkerDisclosure } from "./WorkerDisclosure";
import { WorkerPane } from "./WorkerPane";
import { WorktreeAskCard } from "./WorktreeCard";

/**
 * The session page: the one the three layouts share (docs/layout.md 11.3).
 * Every control follows the session's caps (ui-guidelines 1.11).
 */
export function SessionView({
  sessionId,
  onBack,
  backLabel,
  onOpenSession,
  onReplaceSession,
  onOpenWorker,
  onOpenProject,
  showProjectButton = true,
  headerActions,
  topSlot,
  onOpenChanges,
  scrollToQuestion,
  showConnection = true,
  teamTab = true,
  compactControls = false,
  composerAccessory,
  endedComposer,
  defaultContextOpen = false,
  defaultHeadlessMoveOpen = false,
  defaultWorktreeDeleteConfirm,
  headlessMoveController,
  composerStopping,
  shortHeader = false,
  header = true,
  showTerminalStrip = true,
  safeTop = false,
  safeBottom = false,
  intro,
  chat = false,
}: {
  sessionId: string;
  /** Narrow windows: back to the list. */
  onBack?: () => void;
  /** Custom label next to the back chevron on pushed mobile screens. */
  backLabel?: string;
  onOpenSession?: (id: string) => void;
  /** Replace the current route in-place when a headless move succeeds. */
  onReplaceSession?: (id: string) => void;
  /** Push or focus one of this Leader's Workers when `teamTab` is off. */
  onOpenWorker?: (workerId: string) => void;
  onOpenProject?: (projectId: string) => void;
  showProjectButton?: boolean;
  /** Layout-specific buttons in the header, e.g. the task panel toggle. */
  headerActions?: ReactNode;
  /** Layout-specific bar right under the header (e.g. Phone Leader's Workers summary). */
  topSlot?: ReactNode;
  /** Wire header 「看改动」 menu item (Phone bottom sheet). */
  onOpenChanges?: () => void;
  /** Monotonic trigger or truthy flag to scroll to & focus the pending question. */
  scrollToQuestion?: number | boolean;
  /** Say here that the Firelink is out of reach; off when the page already says it (0.4). */
  showConnection?: boolean;
  /**
   * A Leader's 「对话 / 队伍」 switch and a Worker's banner. Off where
   * Workers are left to their Leader and never shown.
   */
  teamTab?: boolean;
  /**
   * Fold the pills above the input into one 28 px line that opens them
   * in a sheet: true, or "auto" for pages under 700 px high or 400 to
   * 500 px wide (compactControls.ts). Off by default.
   */
  compactControls?: boolean | "auto";
  /**
   * A line above the input when nothing else is said there: the
   * SuperAgent's 「交给 acme-api ›」 (docs/layout.md 12.4). Notices win.
   */
  composerAccessory?: ReactNode;
  /** A project's start-Keeper composer below its ended conversation's resume action. */
  endedComposer?: ReactNode;
  /** Preview helper: start with the context popover expanded. */
  defaultContextOpen?: boolean;
  /** Preview helper: start with the 「切到无头」 confirm sheet open. */
  defaultHeadlessMoveOpen?: boolean;
  /** Preview helper: start with the worktree force-delete confirm dialog open. */
  defaultWorktreeDeleteConfirm?: WorktreeResultView;
  /** Optional shared headless-move controller when the outer layout owns the header menu. */
  headlessMoveController?: HeadlessMoveController;
  /** Preview helper: lock the stop button in its busy stopping state. */
  composerStopping?: boolean;
  /** A 48 px header instead of 56, for short windows (680 px high or less, docs/layout.md 12.2). */
  shortHeader?: boolean;
  /** The header with its name and 「⋯」; off where the page's own bar already says whose it is (layout H's Fire Keeper page). */
  header?: boolean;
  /** Render the small terminal strip below when `header` is false. */
  showTerminalStrip?: boolean;
  /** Pad header top for mobile safe-area inset. */
  safeTop?: boolean;
  /** Pad composer bottom for mobile safe-area inset. */
  safeBottom?: boolean;
  /** Above the conversation, scrolling with it: layout H's Fire Keeper says who it is there. */
  intro?: ReactNode;
  /**
   * Draw the conversation as a chat (ChatTimeline: bubbles, a tool line,
   * handoff cards) and leave the model and effort pills off the input:
   * layout H's Fire Keeper (docs/layout.md 12.4). Others keep the agent timeline.
   */
  chat?: boolean;
}) {
  const hub = useHub();
  const transport = useTransport();
  const names = useNames();
  const session = sessionById(hub, sessionId);
  const detail = hub.details[sessionId];
  const localHeadlessMove = useHeadlessMoveController(session, {
    defaultConfirmOpen: headlessMoveController ? false : defaultHeadlessMoveOpen,
  });
  const headlessMove = headlessMoveController ?? localHeadlessMove;
  const compaction = useSessionCompact(hub.hub, session, detail?.turns);
  const [notice, setNotice] = useState<SessionNotice | null>(null);
  const [draft, setDraft, setDraftComposing] = useSessionDraft(transport, sessionId, `session:${sessionId}`);
  const terminal = useTerminalActions(session, (tone, text) => setNotice({ tone, text }));
  const [openWorkerId, setOpenWorkerId] = useState<string | undefined>();
  const { scroller, onScroll, beginHold, endHold, atBottom, scrollToBottom } = useSessionScroll(sessionId);
  const setDraftFor = (_id: string, next: string | ((cur: string) => string)) => setDraft(next);
  const page = useRef<HTMLDivElement>(null);
  const composer = useRef<ComposerHandle>(null);
  const files = useSessionAttachments(sessionId, session, hub.hub.role !== "readonly", composer, setNotice);
  const { entries: outgoing } = useOutgoingMessages(transport, sessionId, {
    detail,
    draft: session?.draft,
    composerDraft: draft,
    working: session?.attention === "working",
  });
  const size = useSize(page, compactControls === "auto");
  const compact = compactControls === true || (compactControls === "auto" && composerIsCompact(size));

  useWatch(sessionId);
  // Seen once open (新进展 → quiet); not while it sits on the strip's hidden page.
  const visible = usePaneVisible();
  useEffect(() => {
    if (visible && session?.attention === "new") transport.markSeen(sessionId);
  }, [visible, session?.attention, sessionId, transport]);

  // A card waiting on the user that is out of view, with the brief's 「要你定」 line out of view too (11.3, ui-guidelines 0.4).
  const pendingOut = usePendingOutOfView(scroller, pendingCard(detail));

  useEffect(() => {
    if (!scrollToQuestion || !visible) return;
    const raf = requestAnimationFrame(() => {
      const root = page.current;
      if (!root) return;
      const target =
        root.querySelector<HTMLElement>("[data-pending-card]") ??
        root.querySelector<HTMLElement>("[data-pinned-ask]") ??
        root.querySelector<HTMLElement>("[data-trouble-notice]") ??
        root.querySelector<HTMLElement>("[data-worktree-ask]") ??
        root.querySelector<HTMLElement>("[data-ask-line]");
      if (!target) return;
      target.scrollIntoView?.({ block: "center" });
      const focusScope = target.hasAttribute("data-ask-line") ? (target.closest("[aria-label='简报']") ?? target) : target;
      const focusable = focusScope.querySelector<HTMLElement>("button:not([disabled]), textarea:not([disabled]), input:not([disabled])");
      focusable?.focus({ preventScroll: true });
    });
    return () => cancelAnimationFrame(raf);
  }, [scrollToQuestion, visible]);

  if (!session || !detail) {
    return <EmptyState title="会话不在了" detail="它可能已经被删除，或者在没连上的 Firelink 上。" />;
  }

  const fail = (text: string) => setNotice({ tone: "error", text });
  const handleRetryOutgoing = (localId: string) => {
    void retryOutgoingMessage(transport, sessionId, localId, {
      onRestore: (text, error) => {
        if (putBack(error)) setDraft((current) => appendWithdrawn(current, text));
        setNotice({
          tone: "error",
          text: failureText("没发出去", error),
          ...(error instanceof ScreenUnrecognizedError ? { screenUnrecognized: {} } : {}),
        });
      },
    });
  };
  const workers = session.role === "leader" ? workersOf(hub, session.id) : [];
  const shownWorker = teamTab ? workers.find((w) => w.id === openWorkerId) : undefined;
  const userTroubled = hasUserTrouble(hub, session);
  const hideDuplicateResume = Boolean(userTroubled && session.trouble?.kind === "interrupted");
  const showPinnedAsk =
    !userTroubled &&
    (session.role === "keeper" || (session.role === "leader" && !session.escalation && !session.brief?.ask && workerAsks(hub, session).length > 0)) &&
    pinnedItems(hub, session).length > 0;
  const openWorkerOrSession = (id: string) => {
    if (workers.some((w) => w.id === id)) {
      if (teamTab) setOpenWorkerId(id);
      else if (onOpenWorker) onOpenWorker(id);
      else onOpenSession?.(id);
      return;
    }
    onOpenSession?.(id);
  };

  return (
    <div ref={page} {...files.dropHandlers} className="@container relative flex h-full min-h-0 bg-bg">
      <div className="relative flex min-w-0 flex-1 flex-col">
        {header ? (
          <SessionHeader
            session={session}
            onBack={onBack}
            backLabel={backLabel}
            onOpenProject={onOpenProject}
            showProjectButton={showProjectButton}
            actions={headerActions}
            onOpenChanges={onOpenChanges}
            onError={fail}
            onNotice={setNotice}
            onHeadlessMove={headlessMove.openConfirm}
            short={shortHeader}
            safeTop={safeTop}
            terminal={terminal}
          />
        ) : showTerminalStrip && (terminal.open || terminal.focus) ? (
          <div className="flex shrink-0 justify-end gap-2 border-b border-border bg-bg px-2 py-1">
            {terminal.open ? <IconButton icon={TerminalIcon} label="打开终端" size="sm" variant="ghost" onClick={terminal.open} /> : null}
            {terminal.focus ? <IconButton icon={ComputerIcon} label="回到电脑" size="sm" variant="ghost" disabled={terminal.busy} onClick={terminal.focus} /> : null}
          </div>
        ) : null}
        <HeadlessMoveNotice
          session={session}
          controller={headlessMove}
          onOpenSession={onOpenSession}
          onReplaceSession={onReplaceSession ?? onOpenSession}
        />
        {showConnection && !hub.hub.connected ? (
          <div className="border-b border-border bg-bg">
            <ConnectionLine />
          </div>
        ) : null}
        {teamTab && session.role === "leader" && workers.length > 0 ? (
          <div className="shrink-0 px-4 pt-3 pb-1 sm:px-6">
            <div className="mx-auto w-full max-w-chat">
              <WorkerDisclosure
                workers={workers}
                openWorkerId={openWorkerId}
                onOpenWorker={(id) => setOpenWorkerId((cur) => (cur === id ? undefined : id))}
              />
            </div>
          </div>
        ) : null}
        {topSlot}
        <div
          ref={scroller}
          data-session-scroller=""
          onScroll={onScroll}
          className={showPinnedAsk ? "min-h-0 flex-initial overflow-y-auto" : "min-h-0 flex-1 overflow-y-auto"}
        >
          <div className={showPinnedAsk ? "mx-auto flex w-full max-w-chat flex-col gap-4 px-4 pt-4 pb-2 sm:px-6" : "mx-auto flex w-full max-w-chat flex-col gap-4 px-4 py-4 sm:px-6"}>
            {intro}
            {teamTab ? <WorkerBanner session={session} onOpenSession={onOpenSession} /> : null}
            <WorktreeContextLine worktree={session.worktree} />
            <BriefLines session={session} onOpenSession={onOpenSession} />
            <MovedFromLine session={session} onOpenSession={onOpenSession} />
            <EarlierTurns key={session.id} sessionId={session.id} hasEarlier={detail.hasEarlier} onBeforeLoad={beginHold} onAfterLoad={endHold} />
            {chat ? (
              <ChatTimeline
                turns={compaction.turns}
                outgoing={outgoing}
                handoffs={session.handoffs}
                session={session}
                cwd={session.cwd}
                readOnly={session.ended || session.paneUnverified}
                live={session.attention === "working" && !compaction.compacting}
                now={hub.now}
                onOpenSession={onOpenSession}
                onOpenProject={onOpenProject}
                onOpenTerminal={terminal.open}
                onRetryOutgoing={handleRetryOutgoing}
                onRespond={(interactionId, resolution) => transport.respond(session.id, interactionId, resolution)}
              />
            ) : (
              <Timeline
                turns={compaction.turns}
                outgoing={outgoing}
                session={session}
                cwd={session.cwd}
                live={session.attention === "working" && !compaction.compacting}
                now={hub.now}
                onOpenSession={openWorkerOrSession}
                onOpenTerminal={terminal.open}
                onRetryOutgoing={handleRetryOutgoing}
                // A failure is said under the card that failed (ui-guidelines 5.11).
                onRespond={(interactionId, resolution) => transport.respond(session.id, interactionId, resolution)}
              />
            )}
            <CompactionStatus status={compaction.status} onRetry={compaction.retry} retryDisabled={compaction.retryDisabled} />
            <BackgroundTasks session={session} tasks={detail.background} onError={fail} />
            <QueuedList
              session={session}
              queued={detail.queued}
              onWithdrawn={(taken) => {
                setDraftFor(session.id, (cur) => appendWithdrawn(cur, taken));
                setNotice({ tone: "done", text: "已撤回，放回输入框了" });
              }}
              onError={fail}
            />
          </div>
        </div>
        {showPinnedAsk ? (
          <div className="relative shrink-0 bg-bg">
            <div aria-hidden className="pointer-events-none absolute inset-x-0 bottom-full z-10 h-6 bg-linear-to-t from-bg to-transparent" />
            <ScrollToBottomButton visible={!atBottom} onClick={scrollToBottom} />
            <div className="mx-auto flex w-full max-w-chat flex-col gap-2 px-4 pt-1 pb-2 sm:px-6">
              <SessionCwdProvider cwd={session.cwd}>
                <PinnedAsk session={session} onOpenWorker={openWorkerOrSession} />
              </SessionCwdProvider>
            </div>
          </div>
        ) : null}
        <div className={showPinnedAsk ? "relative mt-auto bg-bg" : "relative bg-bg"}>
          {!showPinnedAsk ? (
            <>
              <div aria-hidden className="pointer-events-none absolute inset-x-0 bottom-full z-10 h-6 bg-linear-to-t from-bg to-transparent" />
              <ScrollToBottomButton visible={!atBottom} onClick={scrollToBottom} />
            </>
          ) : null}
          <div
            data-safe-composer={safeBottom ? "" : undefined}
            className={safeBottom ? "mx-auto flex w-full max-w-chat flex-col gap-2 px-4 pt-2 sm:px-6" : "mx-auto flex w-full max-w-chat flex-col gap-2 px-4 pt-2 pb-3 sm:px-6"}
          >
            <SessionTroubleNotice session={session} />
            <WorktreeAskCard session={session} defaultDeleteConfirm={defaultWorktreeDeleteConfirm} />
            {hideDuplicateResume ? null : (
              <SessionComposer
                key={session.id}
                field={composer}
                resumeSecondary={endedComposer !== undefined}
                files={files}
                chat={chat}
                draft={draft}
                onDraft={setDraft}
                onDraftComposition={setDraftComposing}
                suggestions={detail.suggestions ?? []}
                session={session}
                notice={notice}
                onNotice={setNotice}
                onOpenTerminal={terminal.open}
                onSentBubble={() => requestAnimationFrame(scrollToBottom)}
                compact={compact}
                compactRing={compaction.ring}
                defaultContextOpen={defaultContextOpen}
                needs={showPinnedAsk || session.attention === "waiting"}
                stopping={composerStopping}
                pointer={
                  pendingOut ? (
                    // Not read out each time it shows: the card itself was (ui-guidelines 5.9).
                    <Notice tone="info" live={false} onOpen={() => showPendingCard(scroller.current?.firstElementChild ?? null)}>
                      {names.pending[pendingOut]}
                    </Notice>
                  ) : (
                    (composerAccessory ?? null)
                  )
                }
              />
            )}
            {session.ended ? endedComposer : null}
          </div>
        </div>
        {files.overlay}
      </div>
      {shownWorker ? (
        <div className="motion-fade flex shrink-0 flex-col border-l border-border bg-bg @max-2xl:absolute @max-2xl:inset-0 @max-2xl:z-10 @max-2xl:border-l-0 @2xl:w-2/5 @2xl:max-w-120">
          <WorkerPane worker={shownWorker} onClose={() => setOpenWorkerId(undefined)} />
        </div>
      ) : null}
    </div>
  );
}

/** The element's size while `watch`, else 0 × 0. */
function useSize(ref: RefObject<HTMLElement | null>, watch: boolean): { width: number; height: number } {
  const [size, setSize] = useState({ width: 0, height: 0 });
  useLayoutEffect(() => {
    const element = ref.current;
    if (!watch || !element) return;
    const measure = () => setSize((old) => (old.width === element.clientWidth && old.height === element.clientHeight ? old : { width: element.clientWidth, height: element.clientHeight }));
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => observer.disconnect();
  }, [ref, watch]);
  return watch ? size : { width: 0, height: 0 };
}

type PendingKind = keyof Names["pending"];

/** The session's card waiting on the user, if any. */
function pendingCard(detail: { turns: Array<{ blocks: Block[] }> } | undefined): { id: string; kind: PendingKind } | undefined {
  for (const turn of detail?.turns ?? []) {
    for (const block of turn.blocks) {
      if (block.kind === "interaction" && block.interaction.state === "pending") return { id: block.interaction.id, kind: block.interaction.kind };
    }
  }
  return undefined;
}

/** The waiting card's kind when neither it nor the brief's ask line can be seen. */
function usePendingOutOfView(scroller: RefObject<HTMLDivElement | null>, pending: { id: string; kind: PendingKind } | undefined): PendingKind | null {
  const [hidden, setHidden] = useState(false);
  const id = pending?.id;
  useEffect(() => {
    const root = scroller.current;
    const card = root?.querySelector<HTMLElement>("[data-pending-card]");
    if (!root || !card || !id) return;
    const seen = new Map<Element, boolean>();
    const observer = new IntersectionObserver(
      (entries) => {
        for (const entry of entries) seen.set(entry.target, entry.isIntersecting);
        setHidden(![...seen.values()].some(Boolean));
      },
      { root },
    );
    observer.observe(card);
    const ask = root.querySelector("[data-ask-line]");
    if (ask) observer.observe(ask);
    return () => observer.disconnect();
  }, [scroller, id]);
  return pending && hidden ? pending.kind : null;
}

function SessionHeader({
  session,
  onBack,
  backLabel,
  onOpenProject,
  showProjectButton = true,
  actions,
  onOpenChanges,
  onError,
  onNotice,
  onHeadlessMove,
  short = false,
  safeTop = false,
  terminal,
}: {
  session: Session;
  onBack?: () => void;
  backLabel?: string;
  onOpenProject?: (projectId: string) => void;
  showProjectButton?: boolean;
  actions?: ReactNode;
  onOpenChanges?: () => void;
  onError: (text: string) => void;
  onNotice: (notice: { tone: NoticeTone; text: string }) => void;
  onHeadlessMove?: () => void;
  short?: boolean;
  safeTop?: boolean;
  terminal: ReturnType<typeof useTerminalActions>;
}) {
  const hub = useHub();
  const transport = useTransport();
  const names = useNames();
  const name = session.titleByUser ? session.title : names.session(session);
  const sessionMenu = useSessionMenuActions(hub.hub, session, onNotice, { onHeadlessMove });
  const [confirmEnd, setConfirmEnd] = useState(false);
  const isLeader = session.role === "leader";
  const isKeeper = session.role === "keeper";
  const projectKey = sessionProjectKey(hub, session);
  const projectName = (projectKey ? projectById(hub, projectKey)?.name : undefined) ?? session.project;
  const canOpenProject = Boolean(projectKey && onOpenProject && projectById(hub, projectKey));
  const resolvedBack = backLabel ?? (isLeader ? projectName : undefined);
  const compactBack = Boolean(onBack && resolvedBack);
  const heading = isKeeper && projectName && !session.titleByUser ? projectName : compactBack ? name : isLeader && projectName ? `${projectName} › ${name}` : name;
  return (
    <header data-safe-top={safeTop ? "" : undefined} className="shrink-0 border-b border-border bg-bg">
      <div className={short ? "flex min-h-11 items-center gap-2 px-2 py-1" : "flex min-h-11 items-center gap-2 px-2 py-1.5"}>
        {compactBack && onBack && resolvedBack ? (
          <BackButton
            label={resolvedBack}
            ariaLabel={`回到列表（${resolvedBack}）`}
            maxWidth="sm"
            onClick={onBack}
          />
        ) : onBack ? (
          <IconButton icon={BackIcon} size="sm" variant="ghost" label="回到列表" onClick={onBack} />
        ) : (
          <span className="w-1" />
        )}
        {session.role === "super" ? (
          <FireKeeperAvatar size="sm" />
        ) : (
          <SessionAvatar
            project={session.project}
            projectId={session.projectId}
            agent={session.agent}
            model={session.model}
            emoji={session.emoji}
            repoAvatar={session.repoAvatar}
            size="sm"
          />
        )}
        <div className="flex min-w-0 flex-1 flex-col">
          <h1 className="truncate text-base font-medium text-text">{heading}</h1>
          <SessionStateLine session={session} />
        </div>
        {showProjectButton && isKeeper && canOpenProject && projectKey ? (
          <Button size="sm" variant="secondary" onClick={() => onOpenProject?.(projectKey)}>
            <ProjectIcon aria-hidden />
            项目
          </Button>
        ) : null}
        {actions}
        {terminal.open ? <IconButton icon={TerminalIcon} size="sm" variant="ghost" label="打开终端" onClick={terminal.open} /> : null}
        <Menu trigger={<IconButton icon={MoreIcon} size="sm" variant="ghost" label={`${name}的更多操作`} noTooltip />}>
          {projectKey && onOpenProject ? (
            <MenuItem icon={ProjectIcon} onSelect={() => onOpenProject(projectKey)}>
              打开项目
            </MenuItem>
          ) : null}
          {sessionMenu.items}
          <MenuItem icon={ChangesIcon} onSelect={onOpenChanges}>
            看改动
          </MenuItem>
          {terminal.focus ? <MenuItem icon={ComputerIcon} disabled={terminal.busy} onSelect={terminal.focus}>回到电脑</MenuItem> : null}
          {!session.ended && !session.paneUnverified ? (
            <>
              <MenuSeparator />
              <MenuItem icon={isLeader ? DisbandIcon : EndSessionIcon} danger onSelect={() => setConfirmEnd(true)}>
                {isLeader ? "解散队伍" : "结束会话"}
              </MenuItem>
            </>
          ) : null}
        </Menu>
      </div>
      {sessionMenu.sheet}
      <ConfirmDialog
        open={confirmEnd}
        onOpenChange={setConfirmEnd}
        title={isLeader ? `解散「${name}」的队伍？` : `结束「${name}」？`}
        description={
          isLeader
            ? "Leader 和它的 Worker 都会停下。对话记录还在，能恢复。"
            : "agent 会停下。对话记录还在，之后能恢复会话。"
        }
        confirmLabel={isLeader ? "解散" : "结束"}
        onConfirm={() => transport.endSession(session.id).catch((e: unknown) => onError(String(e)))}
      />
    </header>
  );
}

type SessionNotice = {
  tone: NoticeTone;
  text: string;
  screenUnrecognized?: { other?: boolean };
};

/** Permission mode ids shown in the warning colour. */
const DANGEROUS_MODES = new Set(["auto", "full access", "bypassPermissions"]);

/** Input bar and the pills above it, each by caps (1.11). */
function SessionComposer({
  field,
  files,
  session,
  draft,
  onDraft,
  onDraftComposition,
  notice,
  onNotice,
  onOpenTerminal,
  onSentBubble,
  pointer,
  compact,
  compactRing,
  defaultContextOpen = false,
  needs = false,
  stopping,
  chat,
  suggestions,
  resumeSecondary = false,
}: {
  field: RefObject<ComposerHandle | null>;
  files: ReturnType<typeof useSessionAttachments>;
  session: Session;
  draft: string;
  onDraft: (next: string | ((current: string) => string)) => void;
  onDraftComposition: (active: boolean) => void;
  /** A chat's input: no pills; quick replies and 「@项目」 over it instead (ChatExtras). */
  chat: boolean;
  suggestions: readonly string[];
  notice: SessionNotice | null;
  onNotice: (n: SessionNotice | null) => void;
  onOpenTerminal?: () => void;
  onSentBubble?: () => void;
  /** The pills as one line that opens them in a sheet. */
  compact: boolean;
  compactRing?: ReturnType<typeof useSessionCompact>["ring"];
  defaultContextOpen?: boolean;
  needs?: boolean;
  stopping?: boolean;
  /** 「有一个提问要你回答 ›」 when that card is out of view. */
  pointer?: ReactNode;
  /** An ended session with a composer under it: that composer's send is the primary (1.6), 恢复会话 steps back. */
  resumeSecondary?: boolean;
}) {
  const hub = useHub();
  const transport = useTransport();
  const names = useNames();
  const [target, setTarget] = useState<string | null>(null);
  const [resuming, setResuming] = useState(false);
  const [controlsOpen, setControlsOpen] = useState(false);
  const working = session.attention === "working";
  const caps = session.caps;
  // How a message sent while it works lands (8.13): it waits for the turn to end
  // unless the user picks 「立即发送」; an agent with one way just uses it.
  const both = takesBothWays(session);
  const [busyWay, setBusyWay] = useState<Delivery>(session.busyDefault);
  const way: Delivery = both ? busyWay : session.busyDefault;
  const otherWay: Delivery = way === "steer" ? "after_turn" : "steer";
  const label = files.queueOnly ? ATTACHMENT_QUEUE_LABEL : sendLabel(session, way);

  const submitMessage = (rawText: string, other: boolean, sendAnyway = false): boolean => {
    const text = rawText.trim();
    if (!text && !files.attachments.length) return false;
    const handTo = chat ? target : null;
    const payload = withTarget(text, handTo);
    const delivery = working ? (other ? otherWay : way) : undefined;
    const sent = files.startSend(payload, delivery, sendAnyway ? { sendAnyway: true } : undefined);
    if (!sent) return false;
    const store = outgoingMessagesFor(transport, session.id);
    const localId = store.startSend({
      clientMsgId: sent.messageId,
      text: payload,
      ...(sent.attachments.length ? { attachments: sent.attachments } : {}),
      ...(sent.uploaded.length ? { uploadedAttachments: sent.uploaded } : {}),
      ...(delivery ? { delivery } : {}),
      anchor: { detail: hub.details[session.id], draft: session.draft, working },
    });
    setTarget(null);
    onNotice(null);
    onSentBubble?.();
    void sent.promise.then(
      () => {
        store.resolveSend(localId);
      },
      (e: unknown) => {
        const outcome = store.failSend(localId, e);
        if (outcome === "restore") {
          if (putBack(e)) {
            onDraft((current) => appendWithdrawn(current, text));
            setTarget((current) => current ?? handTo);
          }
          onNotice({
            tone: "error",
            text: failureText("没发出去", e),
            ...(e instanceof ScreenUnrecognizedError && !sendAnyway ? { screenUnrecognized: { other } } : {}),
          });
        }
      },
    );
    return true;
  };

  const resendAnyway = () => {
    const other = notice?.screenUnrecognized?.other ?? false;
    if (!submitMessage(draft, other, true)) return;
    onDraft("");
    field.current?.focus();
  };

  const noticeLine = files.uploadNotice ?? (notice ? (
    <Notice
      tone={notice.tone}
      action={
        notice.screenUnrecognized ? (
          <>
            {onOpenTerminal ? (
              <Button size="sm" variant="ghost" onClick={onOpenTerminal}>
                看终端
              </Button>
            ) : null}
            <Button size="sm" variant="ghost" onClick={resendAnyway}>
              仍然发送
            </Button>
          </>
        ) : undefined
      }
      onDismiss={() => onNotice(null)}
    >
      {notice.text}
    </Notice>
  ) : (
    pointer ?? null
  ));

  if (session.paneUnverified) {
    return <Notice tone="warning">暂时无法确认这个会话所在的窗格。可在 Codex 状态栏显示 thread-id。</Notice>;
  }

  if (session.ended) {
    if (!caps.resume || session.role === "super") return <Notice tone="info">会话已结束</Notice>;
    const env = sessionEnv(hub, session.id);
    const startingHerdr = Boolean(env && (env.hostState === "starting" || (resuming && env.launchable && env.hostState === "down")));
    const resumeNotice = files.uploadNotice ?? (notice ? (
      <Notice tone={notice.tone} onDismiss={() => onNotice(null)}>
        {notice.text}
      </Notice>
    ) : startingHerdr ? (
      <Notice tone="progress">正在启动 herdr…</Notice>
    ) : (
      pointer ?? null
    ));
    return (
      <div className="flex flex-col gap-2">
        {resumeNotice}
        <Button
          variant={resumeSecondary ? "secondary" : "primary"}
          busy={resuming}
          onClick={async () => {
            onNotice(null);
            setResuming(true);
            try {
              await transport.resumeSession(session.id);
            } catch (e) {
              onNotice({ tone: "error", text: failureText("没恢复成", e) });
            } finally {
              setResuming(false);
            }
          }}
        >
          恢复会话
        </Button>
      </div>
    );
  }

  const change = (option: SessionOption) => (value: string, options?: { relaunch?: boolean }) =>
    transport.setOption(session.id, option, value, options).catch((e: unknown) => onNotice({ tone: "error", text: failureText("没换成功", e) }));
  const renderContextRing = (autoOpen = false) =>
    compactRing ? <ContextRing {...compactRing} defaultOpen={autoOpen} /> : null;

  const toolbar = (
    <>
      <ModelPill key={session.id} session={session} working={working} onPick={(value, relaunch) => change("model")(value, relaunch ? { relaunch: true } : undefined)} />
      {session.effort && session.efforts.length > 0 ? (
        <Pill
          label="思考强度"
          disabled={working}
          menu={caps.liveEffortSwitch ? <MenuChoices label="思考强度" value={session.effort} options={session.efforts.map((m) => ({ value: m, label: m }))} onChange={change("effort")} /> : undefined}
        >
          {session.effort}
        </Pill>
      ) : null}
      {caps.permissionModes.length > 0 && session.permissionMode ? (
        <Pill
          label="权限模式"
          tone={DANGEROUS_MODES.has(session.permissionMode) ? "warning" : "default"}
          menu={
            caps.livePermissionSwitch ? (
              <MenuChoices
                label="权限模式"
                value={session.permissionMode}
                options={caps.permissionModes.map((m) => ({ value: m, label: permissionModeName(m), warning: DANGEROUS_MODES.has(m) }))}
                onChange={change("permissionMode")}
              />
            ) : undefined
          }
        >
          {permissionModeName(session.permissionMode)}
        </Pill>
      ) : null}
      {both ? (
        <Pill
          label="忙时发话"
          menu={
            <MenuChoices
              label="agent 工作时发的话"
              value={busyWay}
              options={[
                { value: "after_turn", label: BUSY_WAY.after_turn, detail: "这一轮做完再按顺序发" },
                { value: "steer", label: BUSY_WAY.steer, detail: "插进正在做的这一轮" },
              ]}
              onChange={(next: Delivery) => setBusyWay(next)}
            />
          }
        >
          {`忙时：${BUSY_WAY[busyWay]}`}
        </Pill>
      ) : null}
      {!compact ? renderContextRing(defaultContextOpen) : null}
    </>
  );

  const summary: Array<{ key: string; text: string; tone?: "default" | "warning" | "danger" }> = session.model ? [{ key: "model", text: modelName(session.model) }] : [];
  if (session.effort && session.efforts.length > 0) summary.push({ key: "effort", text: session.effort });
  if (caps.permissionModes.length > 0 && session.permissionMode) {
    summary.push({ key: "mode", text: permissionModeName(session.permissionMode), tone: DANGEROUS_MODES.has(session.permissionMode) ? "warning" : "default" });
  }
  if (both) summary.push({ key: "busy", text: `忙时：${BUSY_WAY[busyWay]}` });

  const controls = compact ? (
    <div className="flex min-w-0 items-center gap-2">
      {summary.length > 0 ? <PillSummary items={summary} label="改模型、思考强度和权限模式" onOpen={() => setControlsOpen(true)} /> : null}
      {renderContextRing(defaultContextOpen)}
      {summary.length > 0 ? (
        <Sheet open={controlsOpen} onOpenChange={setControlsOpen} title="会话设置">
          <div className="flex flex-wrap items-center gap-1.5">{toolbar}</div>
        </Sheet>
      ) : null}
    </div>
  ) : (
    toolbar
  );

  return (
    <Composer
      ref={field}
      value={draft}
      onChange={onDraft}
      onCompositionChange={onDraftComposition}
      placeholder={
        working
          ? label
          : chat
            ? `跟 ${names.superAgent} 说…`
            : session.role === "keeper"
              ? `跟 ${names.keeper(session.project)} 说`
              : session.role === "super"
                ? "随手记一句…"
                : "发消息"
      }
      sendLabel={label}
      sendHint={files.queueOnly ? ATTACHMENT_QUEUE_HINT : undefined}
      otherLabel={both ? SEND_WHILE_WORKING[otherWay] : undefined}
      working={working}
      needs={needs}
      attachments={files.attachments}
      sending={files.sending}
      showPicker={files.showPicker}
      imagesOnly={files.imagesOnly}
      onAddFiles={files.onAddFiles}
      onRemoveAttachment={files.onRemoveAttachment}
      onRetryAttachment={files.onRetryAttachment}
      onSend={(text, other) => submitMessage(text, other)}
      stopping={stopping}
      sessionKey={session.id}
      onInterrupt={
        caps.interrupt
          ? () =>
              transport.interrupt(session.id).catch((e: unknown) => {
                onNotice({ tone: "error", text: interruptFailureText(e) });
                throw e;
              })
          : undefined
      }
      above={
        chat ? <ChatExtras draft={draft} onDraft={onDraft} target={target} onTarget={setTarget} suggestions={suggestions} idle={!working} /> : undefined
      }
      toolbar={chat ? undefined : controls}
      notice={noticeLine}
    />
  );
}

/**
 * The model pill (docs/protocol.md §8.3): lists models via ListModels ONLY
 * when the user opens the menu (never on session open, because on a computer
 * it opens the agent's own picker). Shows loading, retryable error, and
 * confirms before relaunching into a gateway model (ui-guidelines 5.2–5.4, 6.1).
 */
function ModelPill({
  session,
  working,
  onPick,
}: {
  session: Session;
  working: boolean;
  onPick: (value: string, relaunch: boolean) => Promise<void>;
}) {
  const transport = useTransport();
  const [status, setStatus] = useState<"idle" | "loading" | "ready" | "error">("idle");
  const [models, setModels] = useState<ModelOption[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [relaunching, setRelaunching] = useState<ModelOption | null>(null);
  const reqId = useRef(0);

  useEffect(
    () => () => {
      reqId.current++;
    },
    [],
  );

  const load = async () => {
    const id = ++reqId.current;
    setStatus("loading");
    setError(null);
    try {
      const list = await transport.listModels(session.id);
      if (reqId.current !== id) return;
      setModels(list);
      setStatus("ready");
    } catch (e) {
      if (reqId.current !== id) return;
      setError(failureText("没读到模型列表", e));
      setStatus("error");
    }
  };

  const canSwitch = session.caps.liveModelSwitch;
  if (!canSwitch && !session.model) return null;

  const live = models.filter((m) => !m.relaunch);
  const more = models.filter((m) => m.relaunch);
  const current =
    live.find((m) => m.current || (Boolean(session.model) && (m.value === session.model || m.value.endsWith(`/${session.model}`))))?.value ??
    session.model;

  const menu = canSwitch ? (
    status === "error" ? (
      <div className="p-1">
        <Notice tone="error" onRetry={() => void load()} retryLabel="重试读模型列表">
          {error}
        </Notice>
      </div>
    ) : status === "ready" ? (
      models.length === 0 ? (
        <div className="flex min-h-12 items-center px-2 py-2 text-xs text-secondary">没有可换的模型</div>
      ) : (
        <>
          {live.length > 0 ? (
            <MenuChoices
              label="模型"
              value={current}
              options={live.map((m) => ({ value: m.value, label: modelName(m.value), detail: m.description }))}
              onChange={(value) => void onPick(value, false)}
            />
          ) : null}
          {more.length > 0 ? (
            <>
              {live.length > 0 ? <MenuSeparator /> : null}
              <MenuLabel>重开会话才能用</MenuLabel>
              {more.map((m) => (
                <MenuItem key={m.value} detail={m.description} onSelect={() => setRelaunching(m)}>
                  {modelName(m.value)}
                </MenuItem>
              ))}
            </>
          ) : null}
        </>
      )
    ) : (
      <output className="flex min-h-12 items-center gap-2 px-2 py-2 text-xs text-secondary">
        <Spinner size="sm" />
        <span>正在读模型列表</span>
      </output>
    )
  ) : undefined;

  return (
    <>
      <Pill
        label="模型"
        disabled={working}
        onOpenChange={(open) => {
          if (open) void load();
        }}
        menu={menu}
      >
        {modelName(session.model) || "模型"}
      </Pill>
      <ConfirmDialog
        open={relaunching !== null}
        onOpenChange={(open) => {
          if (!open) setRelaunching(null);
        }}
        title={relaunching ? `重开会话换成 ${modelName(relaunching.value)}？` : ""}
        description="agent 先退出，再带着这个模型接着这段对话。"
        confirmLabel="重开"
        onConfirm={() => (relaunching ? onPick(relaunching.value, true) : undefined)}
      />
    </>
  );
}
