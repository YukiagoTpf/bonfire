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
  type SessionOption,
  type WorktreeResultView,
} from "@/model/transport";
import type { Block, Delivery, SessionView as Session, TurnView } from "@/model/types";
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
  AddIcon,
  AttachIcon,
  BackIcon,
  ChangesIcon,
  CloseIcon,
  ComputerIcon,
  DisbandIcon,
  EndSessionIcon,
  InspectorIcon,
  MoreIcon,
  ProjectIcon,
  TerminalIcon,
} from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Menu, MenuChoices, MenuItem, MenuSeparator } from "@/ui/Menu";
import { Notice, type NoticeTone } from "@/ui/Notice";
import { Pill, PillSummary } from "@/ui/Pill";
import { Sheet } from "@/ui/Sheet";
import { usePaneVisible } from "@/ui/paneVisible";

import { PinnedAsk, pinnedItems } from "../main/layoutI/PinnedAsk";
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
import { DANGEROUS_MODES, SessionModelPill, effortText, isDefaultPermission } from "./ModelPill";
import { Timeline } from "./Timeline";
import { SessionCwdProvider } from "./ToolCalls";
import { SessionTroubleNotice } from "./TroubleNotice";
import { WorkerDisclosure } from "./WorkerDisclosure";
import { WorkerPane, WorkerTakenOverBar } from "./WorkerPane";
import { WorktreeAskCard } from "./WorktreeCard";

/** Remove pending interaction cards from turns when the pinned card zone renders them above the composer (0.4). */
function withoutPending(turns: TurnView[]): TurnView[] {
  return turns.map((turn) => ({
    ...turn,
    blocks: turn.blocks.filter((b) => !(b.kind === "interaction" && b.interaction.state === "pending")),
  }));
}

function phoneRoleWord(role: Session["role"]): string {
  switch (role) {
    case "leader":
      return "Leader";
    case "keeper":
      return "Keeper";
    case "worker":
      return "Worker";
    case "super":
      return "Fire Keeper";
    case "solo":
      return "其他会话";
  }
}

/**
 * The session page: the one the three layouts share (docs/layout.md 11.3).
 * Every control follows the session's caps (ui-guidelines 1.11).
 */
export function SessionView({
  sessionId,
  phoneChrome = false,
  composerMode,
  onBack,
  backLabel,
  onOpenSession,
  onReplaceSession,
  onOpenWorker,
  onOpenProject,
  showProjectButton = true,
  headerActions,
  topSlot,
  onOpenInspector,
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
  afterTimeline,
  composerPlaceholder,
  renderOriginPrompt,
  renderLaunchedWorkers,
  hideInternalWakes = false,
  chat = false,
}: {
  sessionId: string;
  /** Phone & Fold top bar (44 px: back, title + 「project · role」, single ⋯ menu) and 「+」 composer sheet (design-system 6, 7.2). */
  phoneChrome?: boolean;
  /** Composer bar layout: phone (settings inside 「+」), desktop (one model pill), or full (all pills inline). */
  composerMode?: "phone" | "desktop" | "full";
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
  /** Wire phone 「⋯」 menu item 「检视」 (opens Inspector sheet). */
  onOpenInspector?: () => void;
  /** Wire header 「改动」 / 「看改动」 menu item (Phone bottom sheet). */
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
  /** Rendered directly below the transcript inside the scroll area (e.g. 「在等 Worker」). */
  afterTimeline?: ReactNode;
  /** Custom idle composer placeholder (e.g. 「跟 Leader 说…」「跟 Worker 说…」). */
  composerPlaceholder?: string;
  /** Optional origin prompt bubble renderer passed to Timeline. */
  renderOriginPrompt?: (turn: TurnView, index: number) => ReactNode;
  /** Optional inline Worker cards renderer passed to Timeline. */
  renderLaunchedWorkers?: (workerIds: readonly string[], turn: TurnView) => ReactNode;
  /** Suppress pure internal wake prompts with no visible output. */
  hideInternalWakes?: boolean;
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
  const showPinnedAsk = !userTroubled && pinnedItems(hub, session).length > 0;
  const visibleTurns = showPinnedAsk ? withoutPending(compaction.turns) : compaction.turns;
  const effectiveComposerMode: "phone" | "desktop" | "full" = composerMode ?? (phoneChrome ? "phone" : "full");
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
            phoneChrome={phoneChrome}
            onBack={onBack}
            backLabel={backLabel}
            onOpenProject={onOpenProject}
            showProjectButton={showProjectButton}
            actions={headerActions}
            onOpenInspector={onOpenInspector}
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
            <BriefLines session={session} showAsk={!showPinnedAsk} onOpenSession={onOpenSession} />
            <MovedFromLine session={session} onOpenSession={onOpenSession} />
            <EarlierTurns key={session.id} sessionId={session.id} hasEarlier={detail.hasEarlier} onBeforeLoad={beginHold} onAfterLoad={endHold} />
            {chat ? (
              <ChatTimeline
                turns={visibleTurns}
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
                turns={visibleTurns}
                outgoing={outgoing}
                session={session}
                cwd={session.cwd}
                live={session.attention === "working" && !compaction.compacting}
                now={hub.now}
                onOpenSession={openWorkerOrSession}
                onOpenTerminal={terminal.open}
                onRetryOutgoing={handleRetryOutgoing}
                renderOriginPrompt={renderOriginPrompt}
                renderLaunchedWorkers={renderLaunchedWorkers}
                hideInternalWakes={hideInternalWakes}
                // A failure is said under the card that failed (ui-guidelines 5.11).
                onRespond={(interactionId, resolution) => transport.respond(session.id, interactionId, resolution)}
              />
            )}
            {afterTimeline}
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
        <div className="relative shrink-0 bg-bg">
          <div aria-hidden className="pointer-events-none absolute inset-x-0 bottom-full z-10 h-6 bg-linear-to-t from-bg to-transparent" />
          <ScrollToBottomButton visible={!atBottom} onClick={scrollToBottom} />
          {!userTroubled ? (
            <SessionCwdProvider cwd={session.cwd}>
              <PinnedAsk
                key={session.id}
                session={session}
                className="mx-auto w-full max-w-chat px-4 pt-1 pb-2 sm:px-6"
                onOpenWorker={openWorkerOrSession}
                onOpenTerminal={terminal.open}
                onReceiptSettled={() => composer.current?.focus()}
              />
            </SessionCwdProvider>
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
                mode={effectiveComposerMode}
                resumeSecondary={endedComposer !== undefined}
                files={files}
                chat={chat}
                draft={draft}
                onDraft={setDraft}
                onDraftComposition={setDraftComposing}
                placeholderOverride={composerPlaceholder}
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
                  !showPinnedAsk && pendingOut ? (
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
          {shownWorker.takenOver ? (
            <SessionView
              sessionId={shownWorker.id}
              composerMode="desktop"
              shortHeader
              showProjectButton={false}
              teamTab={false}
              showConnection={false}
              onOpenSession={onOpenSession}
              onReplaceSession={onReplaceSession ?? onOpenSession}
              headerActions={
                <IconButton
                  icon={CloseIcon}
                  size="sm"
                  variant="ghost"
                  label={`关掉 Worker ${shownWorker.titleByUser ? shownWorker.title : names.session(shownWorker)}`}
                  onClick={() => setOpenWorkerId(undefined)}
                />
              }
              topSlot={<WorkerTakenOverBar leaderName={session.titleByUser ? session.title : names.session(session)} />}
            />
          ) : (
            <WorkerPane worker={shownWorker} onClose={() => setOpenWorkerId(undefined)} />
          )}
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
  phoneChrome = false,
  onBack,
  backLabel,
  onOpenProject,
  showProjectButton = true,
  actions,
  onOpenInspector,
  onOpenChanges,
  onError,
  onNotice,
  onHeadlessMove,
  short = false,
  safeTop = false,
  terminal,
}: {
  session: Session;
  phoneChrome?: boolean;
  onBack?: () => void;
  backLabel?: string;
  onOpenProject?: (projectId: string) => void;
  showProjectButton?: boolean;
  actions?: ReactNode;
  onOpenInspector?: () => void;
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

  if (phoneChrome) {
    // Phone & Fold session top bar (design-system 7.2): 44 px — back, avatar, title + 「acme-api · Leader · state」, single ⋯ menu.
    const phoneTitle = isKeeper && projectName && !session.titleByUser ? projectName : name;
    const roleLabel = phoneRoleWord(session.role);
    const phoneSub = [projectName, roleLabel].filter(Boolean).join(" · ");

    return (
      <header data-safe-top={safeTop ? "" : undefined} data-phone-session-header="" className="shrink-0 border-b-hairline border-border bg-surface">
        <div className="flex h-11 items-center gap-1.5 px-2">
          {onBack ? (
            <IconButton
              icon={BackIcon}
              size="sm"
              variant="ghost"
              label={resolvedBack ? `回到列表（${resolvedBack}）` : "返回"}
              onClick={onBack}
            />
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
            <h1 className="truncate text-base leading-5 font-medium text-text">{phoneTitle}</h1>
            <div className="flex min-w-0 items-center gap-1 text-xs leading-4 text-secondary">
              {phoneSub ? (
                <>
                  <span className="min-w-0 truncate">{phoneSub}</span>
                  <span aria-hidden className="shrink-0 text-tertiary">
                    ·
                  </span>
                </>
              ) : null}
              <SessionStateLine session={session} compact />
            </div>
          </div>
          <Menu trigger={<IconButton icon={MoreIcon} size="sm" variant="ghost" label={`${name}的更多操作`} noTooltip />}>
            {onOpenInspector ? (
              <MenuItem icon={InspectorIcon} onSelect={onOpenInspector}>
                检视
              </MenuItem>
            ) : null}
            {onOpenChanges ? (
              <MenuItem icon={ChangesIcon} onSelect={onOpenChanges}>
                改动
              </MenuItem>
            ) : null}
            {terminal.open ? (
              <MenuItem icon={TerminalIcon} onSelect={terminal.open}>
                终端
              </MenuItem>
            ) : null}
            {sessionMenu.items}
            {projectKey && onOpenProject ? (
              <MenuItem icon={ProjectIcon} onSelect={() => onOpenProject(projectKey)}>
                打开项目
              </MenuItem>
            ) : null}
            {terminal.focus ? (
              <MenuItem icon={ComputerIcon} disabled={terminal.busy} onSelect={terminal.focus}>
                回到电脑
              </MenuItem>
            ) : null}
            {!session.ended ? (
              <>
                <MenuSeparator />
                <MenuItem icon={isLeader ? DisbandIcon : EndSessionIcon} danger onSelect={() => setConfirmEnd(true)}>
                  结束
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

/** Input bar and the pills above it, each by caps (1.11). */
function SessionComposer({
  field,
  mode = "full",
  files,
  session,
  draft,
  onDraft,
  onDraftComposition,
  placeholderOverride,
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
  mode?: "phone" | "desktop" | "full";
  files: ReturnType<typeof useSessionAttachments>;
  session: Session;
  draft: string;
  onDraft: (next: string | ((current: string) => string)) => void;
  onDraftComposition: (active: boolean) => void;
  placeholderOverride?: string;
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
  const fileInputRef = useRef<HTMLInputElement>(null);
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
    return <Notice tone="warning">暂时无法确认窗格。修改 thread-id 设置后，请重启已打开的 Codex。</Notice>;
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

  // One pill for model, effort and permission (design-system 6): 「Opus 5.5 · xhigh」 opens all three.
  const modelPill = (
    <SessionModelPill
      key={session.id}
      session={session}
      working={working}
      onPick={(value, relaunch) => change("model")(value, relaunch ? { relaunch: true } : undefined)}
      onEffort={change("effort")}
      onPermission={change("permissionMode")}
    />
  );

  // The permission mode also reads beside it when it is not the agent's default, or cannot be changed live.
  const permissionPill =
    caps.permissionModes.length > 0 && session.permissionMode && (!isDefaultPermission(session) || !caps.livePermissionSwitch) ? (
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
    ) : null;

  const busyPill = both ? (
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
  ) : null;

  const toolbar = (
    <>
      {modelPill}
      {permissionPill}
      {busyPill}
      {!compact ? renderContextRing(defaultContextOpen) : null}
    </>
  );

  const effort = effortText(session);
  const summary: Array<{ key: string; text: string; tone?: "default" | "warning" | "danger" }> = session.model ? [{ key: "model", text: modelName(session.model) }] : [];
  if (effort) summary.push({ key: "effort", text: effort });
  if (caps.permissionModes.length > 0 && session.permissionMode) {
    summary.push({ key: "mode", text: permissionModeName(session.permissionMode), tone: DANGEROUS_MODES.has(session.permissionMode) ? "warning" : "default" });
  }
  if (both) summary.push({ key: "busy", text: `忙时：${BUSY_WAY[busyWay]}` });

  const modelPillShown = Boolean(
    session.model ||
      caps.liveModelSwitch ||
      (caps.liveEffortSwitch && session.efforts.length > 0) ||
      (caps.livePermissionSwitch && caps.permissionModes.length > 0 && session.permissionMode),
  );
  const hasSheetSettings = Boolean(modelPillShown || permissionPill || busyPill);
  const singleRow = mode === "phone" || mode === "desktop";

  const hiddenFileInput =
    files.showPicker && singleRow ? (
      <input
        ref={fileInputRef}
        hidden
        type="file"
        multiple
        accept={files.imagesOnly ? "image/*" : undefined}
        onChange={(event) => {
          const picked = Array.from(event.currentTarget.files ?? []);
          event.currentTarget.value = "";
          if (picked.length) {
            files.onAddFiles?.(picked, "picker");
            field.current?.focus();
          }
        }}
      />
    ) : null;

  const openFilePicker = () => {
    setControlsOpen(false);
    fileInputRef.current?.click();
  };

  // Phone: the model pill (model, effort, permission), busy-mode and file attach live in 「+」 (design-system 6).
  // Desktop: 「+」 only attaches files; the model pill sits beside send.
  const plusTrigger =
    mode === "phone" && !chat && (files.showPicker || hasSheetSettings) ? (
      <>
        {hiddenFileInput}
        <IconButton
          icon={AddIcon}
          size="sm"
          shape="round"
          variant="secondary"
          label="输入选项"
          onClick={() => setControlsOpen(true)}
        />
        <Sheet open={controlsOpen} onOpenChange={setControlsOpen} title="输入选项">
          <div data-composer-options="" className="flex flex-col gap-3">
            {files.showPicker ? (
              <Button size="md" variant="outline" onClick={openFilePicker}>
                <AttachIcon aria-hidden />
                {files.imagesOnly ? "添加图片" : "添加图片或文件"}
              </Button>
            ) : null}
            {hasSheetSettings ? (
              <div className="flex flex-wrap items-center gap-2">
                {modelPill}
                {permissionPill}
                {busyPill}
              </div>
            ) : null}
          </div>
        </Sheet>
      </>
    ) : mode === "desktop" && !chat && files.showPicker ? (
      <>
        {hiddenFileInput}
        <IconButton
          icon={AttachIcon}
          size="sm"
          shape="round"
          variant="secondary"
          label={files.imagesOnly ? "添加图片" : "添加图片或文件"}
          onClick={openFilePicker}
        />
      </>
    ) : undefined;

  const controls =
    mode === "phone" ? (
      renderContextRing(defaultContextOpen)
    ) : mode === "desktop" ? (
      <>
        {busyPill}
        {modelPill}
        {/* Narrow panes keep it in the model pill's menu only. */}
        {permissionPill ? <span className="contents @max-xl:hidden">{permissionPill}</span> : null}
        {renderContextRing(defaultContextOpen)}
      </>
    ) : compact ? (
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
      singleRow={singleRow}
      leading={plusTrigger}
      value={draft}
      onChange={onDraft}
      onCompositionChange={onDraftComposition}
      placeholder={
        working
          ? label
          : placeholderOverride
            ? placeholderOverride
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
