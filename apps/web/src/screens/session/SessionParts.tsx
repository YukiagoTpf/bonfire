import { useEffect, useRef, useState } from "react";

import { resolutionLine } from "@/model/answered";
import { effectiveBackgroundState, isBackgroundTaskRunning } from "@/model/backgroundTasks";
import { answerData, escalationCard } from "@/model/cards";
import { duration } from "@/model/format";
import { useHub, useTransport } from "@/model/hub";
import { sessionById, sessionName, taskOfSession } from "@/model/selectors";
import { hasParentToldTrouble, hasUserTrouble } from "@/model/trouble";
import type { BackgroundTaskView, Delivery, QueuedMessage, SessionView } from "@/model/types";
import { worktreeShortPath } from "@/model/worktree";
import { useNames } from "@/model/names";
import { failureText } from "@/model/transport";
import { ATTENTION_TONE, SEND_WHILE_WORKING } from "@/model/words";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { Disclosure } from "@/ui/Disclosure";
import { Elapsed } from "@/ui/Elapsed";
import { BackgroundTaskIcon, DeleteIcon, ForwardIcon, MoreIcon, SendIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Menu, MenuItem } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";
import { Reveal } from "@/ui/Reveal";
import { StateLabel, StatusDot } from "@/ui/StatusDot";
import { Tooltip } from "@/ui/Tooltip";

import {
  BACKGROUND_TASK_KIND,
  BackgroundTaskStatusLabel,
  BackgroundTaskStopButton,
  formatBackgroundTaskTitle,
  useStopBackgroundTask,
} from "./BackgroundHistory";
import { AnsweredLine } from "../cards/AnsweredLine";
import { AnswerButtons } from "../cards/AnswerButtons";
import { useCardAnswer } from "../cards/useCardAnswer";
import { InteractionCard } from "./InteractionCard";
import { ParentToldNote } from "./TroubleNotice";
import { useAnswer } from "./useAnswer";

/** An answer given in the brief shows this long before the line goes (ui-guidelines 5.11). */
const ANSWERED_MS = 2000;

/** Quiet one-line worktree context shown above the conversation while the worktree exists. */
export function WorktreeContextLine({ worktree }: { worktree?: SessionView["worktree"] }) {
  if (!worktree || worktree.state === "removed") return null;
  const displayPath = worktreeShortPath(worktree);
  return (
    <p data-worktree-context="" className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-xs text-secondary select-text">
      <span>
        新分支 <span className="font-mono text-text">{worktree.branch}</span>
      </span>
      {worktree.base ? (
        <>
          <span aria-hidden className="text-tertiary">·</span>
          <span>
            从 <span className="font-mono">{worktree.base}</span>
          </span>
        </>
      ) : null}
      <span aria-hidden className="text-tertiary">·</span>
      <span className="font-mono break-all text-tertiary">{displayPath}</span>
    </p>
  );
}

/**
 * The brief at the top of a session (docs/layout.md 11.3): goal, now,
 * outcome, and a red line when something is up to you. No background, not
 * foldable; scrolls away with the conversation.
 */
export function BriefLines({
  session,
  onOpenSession,
  showAsk = true,
}: {
  session: SessionView;
  onOpenSession?: (id: string) => void;
  /** Hide the brief's inline 「待处理」 row when the card zone above the composer already presents it (0.4). */
  showAsk?: boolean;
}) {
  const [answered, setAnswered] = useState<string | null>(null);
  useEffect(() => {
    if (!answered) return;
    const timer = setTimeout(() => setAnswered(null), ANSWERED_MS);
    return () => clearTimeout(timer);
  }, [answered]);
  const brief = session.brief;
  if (!brief || session.role === "keeper" || session.role === "super") return null;
  const escalation = session.escalation;
  const ask = showAsk ? (escalation?.text ?? brief.ask) : undefined;
  // Its own card is further down; one passed up (a Worker's) is answered here.
  const ownCard = !escalation || escalation.card?.sessionId === session.id;
  return (
    <section aria-label="简报" className="flex flex-col gap-1 border-b-hairline border-border pb-3">
      <h2 className="text-base font-medium text-text select-text">{brief.goal}</h2>
      {brief.now ? <p className="text-sm text-secondary select-text">{brief.now}</p> : null}
      {brief.outcome ? <p className="text-sm text-text">结果：{brief.outcome}</p> : null}
      {answered ? (
        <AnsweredLine size="sm" text={answered} />
      ) : ask ? (
        <p className="flex items-center gap-2 text-sm text-waiting-text">
          <StatusDot tone="waiting" />
          <span data-ask-line="" className="min-w-0 flex-1">
            待处理：{ask}
          </span>
          {ownCard ? (
            <Button size="sm" variant="ghost" onClick={(e) => showPendingCard(e.currentTarget)}>
              见下方
            </Button>
          ) : null}
        </p>
      ) : null}
      {ask && !ownCard && !answered ? <PassedUpAnswer session={session} onOpen={() => onOpenSession?.(session.id)} onAnswered={setAnswered} /> : null}
    </section>
  );
}

/**
 * The answer to a request passed up (a Worker's, through this Leader),
 * right in the brief (layout 11.3); a failure shows under it (5.11). A
 * permission that cannot be undone is never one click here: the whole
 * card shows instead, the command in full, its scope and 「拒绝」 (6.4).
 */
function PassedUpAnswer({ session, onOpen, onAnswered }: { session: SessionView; onOpen: () => void; onAnswered: (line: string) => void }) {
  const hub = useHub();
  const card = escalationCard(hub, session);
  if (card?.kind === "permission" && card.state === "pending" && card.destructive) {
    return <PassedUpCard session={session} card={card} onAnswered={onAnswered} />;
  }
  return <PassedUpButtons session={session} onOpen={onOpen} onAnswered={onAnswered} />;
}

/** A destructive permission passed up: the Worker's own card, read in full before anything is allowed. */
function PassedUpCard({
  session,
  card,
  onAnswered,
}: {
  session: SessionView;
  card: Extract<NonNullable<ReturnType<typeof escalationCard>>, { kind: "permission" }>;
  onAnswered: (line: string) => void;
}) {
  const transport = useTransport();
  const where = session.escalation?.card?.sessionId ?? session.id;
  return (
    <div className="flex flex-col gap-2">
      <Notice tone="warning" live={false}>
        这一步改不回来，看清楚再允许
      </Notice>
      <InteractionCard
        interaction={card}
        onRespond={(resolution) => transport.respond(where, card.id, resolution).then(() => onAnswered(resolutionLine(card, resolution)))}
      />
    </div>
  );
}

function PassedUpButtons({ session, onOpen, onAnswered }: { session: SessionView; onOpen: () => void; onAnswered: (line: string) => void }) {
  const hub = useHub();
  const answerFor = useAnswer();
  const card = escalationCard(hub, session);
  const data = { answer: answerData(hub, session), subject: card?.kind === "permission" ? card.summary : undefined, card: card?.state === "pending" ? card.kind : undefined };
  const { state, send, dismiss } = useCardAnswer(data, answerFor(session));
  useEffect(() => {
    if (state.kind === "done") onAnswered(state.line);
  }, [state, onAnswered]);
  return (
    <div className="flex flex-col items-end gap-2">
      <AnswerButtons answer={data.answer} state={state} onAnswer={(pick) => void send(pick)} onOpen={onOpen} />
      {state.kind === "failed" ? (
        <div className="self-stretch">
          <Notice tone="error" onDismiss={dismiss}>
            {state.text}
          </Notice>
        </div>
      ) : null}
    </div>
  );
}

/** Scrolls the session's waiting card into view and puts the focus on its first button (docs/layout.md 11.3). */
export function showPendingCard(from: Element | null) {
  const card = from?.closest("[data-session-scroller]")?.querySelector<HTMLElement>("[data-pending-card]");
  if (!card) return;
  const still = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  card.scrollIntoView({ block: "center", behavior: still ? "auto" : "smooth" });
  card.querySelector<HTMLElement>("button, [tabindex]")?.focus({ preventScroll: true });
}

/** A Worker's place in its team, and taking it over via TakeOver (proto CapTeams, 11.3). */
export function WorkerBanner({ session, onOpenSession }: { session: SessionView; onOpenSession?: (id: string) => void }) {
  const hub = useHub();
  const transport = useTransport();
  const [confirmTakeOver, setConfirmTakeOver] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  if (session.role !== "worker") return null;
  const leader = sessionById(hub, session.parentId);
  const workerName = sessionName(session);
  const canTakeOver = !session.ended && !session.takenOver && hub.hub.role !== "readonly" && hub.hub.caps.teams;
  return (
    <div className="flex flex-col gap-2 pb-2">
      {leader ? (
        <button
          type="button"
          onClick={() => onOpenSession?.(leader.id)}
          className="press flex min-h-ctl-row min-w-0 cursor-pointer items-center gap-1 rounded-md px-2 text-left text-xs text-secondary outline-none hover:bg-hover hover:text-text active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
        >
          <span className="truncate">
            {session.project} › {sessionName(leader)} › Worker：{workerName}
          </span>
          <ForwardIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
        </button>
      ) : null}
      {session.takenOver ? (
        <div className="flex items-center gap-3 rounded-lg bg-surface px-3 py-2 text-sm text-secondary">
          <span className="min-w-0 flex-1">已接管：这个 Worker 的卡片会直接发给你</span>
        </div>
      ) : canTakeOver ? (
        <div className="flex items-center gap-3 rounded-lg bg-surface px-3 py-2 text-sm text-secondary">
          <span className="min-w-0 flex-1">这是 Leader 开的 Worker。接管后，提问和审批请求会直接发给你，Leader 也会收到通知</span>
          <Button size="sm" variant="outline" busy={busy} onClick={() => setConfirmTakeOver(true)}>
            接管
          </Button>
        </div>
      ) : null}
      <ConfirmDialog
        open={confirmTakeOver}
        onOpenChange={setConfirmTakeOver}
        title={`接管「${workerName}」？`}
        description="接管后，这个 Worker 的提问和权限卡会直接发给你，同时通知它的 Leader。"
        confirmLabel="接管"
        onConfirm={() => {
          setBusy(true);
          setError(null);
          void transport
            .takeOver(session.id)
            .catch((e: unknown) => setError(failureText("没接管成", e)))
            .finally(() => setBusy(false));
        }}
      />
      {error ? (
        <Notice tone="error" onDismiss={() => setError(null)}>
          {error}
        </Notice>
      ) : null}
    </div>
  );
}

/**
 * Messages waiting for the agent: queued, or held until the turn ends.
 * With two or more, each says its place: 「下一条」「第 2 条」. Same bubble
 * shape as sent messages with a dashed border; actions reveal on hover/focus
 * in the label row above instead of floating beside the bubble (1.4).
 */
export function QueuedList({
  session,
  queued,
  onWithdrawn,
  onError,
}: {
  session: SessionView;
  queued: QueuedMessage[];
  onWithdrawn?: (text: string) => void;
  onError: (message: string) => void;
}) {
  const transport = useTransport();
  if (queued.length === 0) return null;
  const label = "等这轮结束";
  const sendNow = (id: string) => {
    void transport.sendQueuedNow(session.id, id).catch((e: unknown) => onError(failureText("没发出去", e)));
  };
  const withdraw = (id: string) => {
    void transport.withdrawQueued(session.id, id).then(
      (text) => onWithdrawn?.(text),
      (e: unknown) => onError(failureText("没撤回", e)),
    );
  };
  const { queueSendNow, withdrawQueued } = session.caps;
  return (
    <section aria-label={label} className="flex flex-col items-end gap-3">
      {queued.map((q, index) => {
        const short = q.text.slice(0, 12);
        const action =
          queueSendNow && withdrawQueued ? (
            <Menu trigger={<IconButton icon={MoreIcon} label={`排队的消息「${short}」的操作`} size="sm" variant="ghost" noTooltip />}>
              <MenuItem icon={SendIcon} onSelect={() => sendNow(q.id)}>
                立即发送
              </MenuItem>
              <MenuItem icon={DeleteIcon} onSelect={() => withdraw(q.id)}>
                撤回
              </MenuItem>
            </Menu>
          ) : queueSendNow ? (
            <IconButton icon={SendIcon} label={`立即发送「${short}」`} size="sm" variant="ghost" onClick={() => sendNow(q.id)} />
          ) : withdrawQueued ? (
            <IconButton icon={DeleteIcon} label={`撤回「${short}」`} size="sm" variant="ghost" onClick={() => withdraw(q.id)} />
          ) : null;
        return (
          <div key={q.id} className="group/queued motion-appear flex max-w-3/4 flex-col items-end gap-1">
            <div className="flex items-center gap-1">
              {action ? (
                <span className="flex items-center gap-2 opacity-0 transition-opacity duration-fast delay-200 group-hover/queued:opacity-100 group-hover/queued:delay-0 group-focus-within/queued:opacity-100 group-focus-within/queued:delay-0 pointer-coarse:opacity-100">
                  {action}
                </span>
              ) : null}
              <span className="text-xs text-tertiary">{queued.length > 1 ? (index === 0 ? "下一条" : `第 ${index + 1} 条`) : label}</span>
            </div>
            <span className="rounded-bubble bg-bubble-out/65 px-4 py-2 text-md break-words whitespace-pre-wrap text-secondary select-text">
              {q.text}
            </span>
          </div>
        );
      })}
    </section>
  );
}

export const BACKGROUND_LINGER_MS = 5_000;
export const BACKGROUND_HOLD_CAP_MS = 30_000;
const BAR_EXIT_MS = 220;

interface BarState {
  sessionId: string;
  ended: boolean;
  cap: boolean;
  tasksRef: readonly BackgroundTaskView[];
  inside: boolean;
  capReached: boolean;
  knownRunning: ReadonlyMap<string, BackgroundTaskView>;
  linger: ReadonlyMap<string, BackgroundTaskView>;
  held: ReadonlyMap<string, BackgroundTaskView>;
  order: readonly string[];
  closing: boolean;
}

function createBarState(session: SessionView, tasks: readonly BackgroundTaskView[]): BarState {
  const cap = Boolean(session.caps.backgroundTasks);
  const ended = Boolean(session.ended);
  const running = cap && !ended ? tasks.filter((t) => isBackgroundTaskRunning(session, t)) : [];
  return {
    sessionId: session.id,
    ended,
    cap,
    tasksRef: tasks,
    inside: false,
    capReached: false,
    knownRunning: new Map(running.map((t) => [t.id, t])),
    linger: new Map(),
    held: new Map(),
    order: running.map((t) => t.id),
    closing: false,
  };
}

function buildOrder(
  prevOrder: readonly string[],
  running: readonly BackgroundTaskView[],
  linger: ReadonlyMap<string, BackgroundTaskView>,
  held: ReadonlyMap<string, BackgroundTaskView>,
  freezeOrder: boolean,
): string[] {
  const presentIds = new Set<string>([...running.map((t) => t.id), ...linger.keys(), ...held.keys()]);
  const order: string[] = [];
  const seen = new Set<string>();
  const push = (id: string) => {
    if (!seen.has(id)) {
      seen.add(id);
      order.push(id);
    }
  };
  if (freezeOrder) {
    for (const id of prevOrder) if (presentIds.has(id)) push(id);
    for (const t of running) push(t.id);
    for (const id of linger.keys()) push(id);
    return order;
  }
  for (const t of running) push(t.id);
  for (const id of prevOrder) if (linger.has(id)) push(id);
  for (const id of linger.keys()) push(id);
  return order;
}

function syncBarFromProps(prev: BarState, session: SessionView, tasks: readonly BackgroundTaskView[]): BarState {
  if (session.id !== prev.sessionId) return createBarState(session, tasks);

  const cap = Boolean(session.caps.backgroundTasks);
  const ended = Boolean(session.ended);
  const hadVisible = prev.order.length > 0 && prev.cap && !prev.ended;

  if (!cap || ended) {
    return {
      sessionId: session.id,
      ended,
      cap,
      tasksRef: tasks,
      inside: prev.inside,
      capReached: false,
      knownRunning: new Map(),
      linger: new Map(),
      held: new Map(),
      order: [],
      closing: hadVisible ? true : prev.closing,
    };
  }

  const byId = new Map(tasks.map((t) => [t.id, t]));
  const running = tasks.filter((t) => isBackgroundTaskRunning(session, t));
  const runningById = new Map(running.map((t) => [t.id, t]));

  const nextLinger = new Map<string, BackgroundTaskView>();
  for (const [id, task] of prev.linger) {
    if (runningById.has(id)) continue;
    const latest = byId.get(id);
    nextLinger.set(id, latest ? { ...latest, state: effectiveBackgroundState(session, latest) } : task);
  }

  const nextHeld = new Map<string, BackgroundTaskView>();
  if (prev.inside && !prev.capReached) {
    for (const [id, task] of prev.held) {
      if (runningById.has(id)) continue;
      const latest = byId.get(id);
      nextHeld.set(id, latest ? { ...latest, state: effectiveBackgroundState(session, latest) } : task);
    }
  }

  for (const [id, prevTask] of prev.knownRunning) {
    if (runningById.has(id)) continue;
    nextHeld.delete(id);
    const latest = byId.get(id);
    nextLinger.set(
      id,
      latest
        ? { ...latest, state: effectiveBackgroundState(session, latest) }
        : { ...prevTask, state: "completed" },
    );
  }

  const order = buildOrder(prev.order, running, nextLinger, nextHeld, prev.inside && !prev.capReached);
  const hasVisible = order.length > 0;
  return {
    sessionId: session.id,
    ended,
    cap,
    tasksRef: tasks,
    inside: prev.inside,
    capReached: prev.capReached,
    knownRunning: runningById,
    linger: nextLinger,
    held: nextHeld,
    order,
    closing: hasVisible ? false : hadVisible ? true : prev.closing,
  };
}

function expireLingerTask(prev: BarState, id: string): BarState {
  const lingeringTask = prev.linger.get(id);
  if (!lingeringTask) return prev;
  const hadVisible = prev.order.length > 0 && prev.cap && !prev.ended;
  const nextLinger = new Map(prev.linger);
  nextLinger.delete(id);
  const nextHeld = new Map(prev.held);
  if (prev.inside && !prev.capReached) {
    nextHeld.set(id, lingeringTask);
    return { ...prev, linger: nextLinger, held: nextHeld };
  }
  const running = [...prev.knownRunning.values()];
  const order = buildOrder(prev.order, running, nextLinger, nextHeld, false);
  return {
    ...prev,
    linger: nextLinger,
    held: nextHeld,
    order,
    closing: order.length > 0 ? false : hadVisible ? true : prev.closing,
  };
}

function setInsideState(prev: BarState, inside: boolean): BarState {
  if (prev.inside === inside) return prev;
  if (inside) return { ...prev, inside: true, capReached: false };
  const hadVisible = prev.order.length > 0 && prev.cap && !prev.ended;
  const running = [...prev.knownRunning.values()];
  const order = buildOrder(prev.order, running, prev.linger, new Map(), false);
  return {
    ...prev,
    inside: false,
    capReached: false,
    held: new Map(),
    order,
    closing: order.length > 0 ? false : hadVisible ? true : prev.closing,
  };
}

function releaseHoldOnCap(prev: BarState): BarState {
  if (!prev.inside || (prev.held.size === 0 && prev.linger.size === 0)) return prev;
  const hadVisible = prev.order.length > 0 && prev.cap && !prev.ended;
  const running = [...prev.knownRunning.values()];
  const order = buildOrder(prev.order, running, prev.linger, new Map(), false);
  return {
    ...prev,
    capReached: true,
    held: new Map(),
    order,
    closing: order.length > 0 ? false : hadVisible ? true : prev.closing,
  };
}

function backgroundSummaryText(runningCount: number, justFinishedCount: number): string {
  if (runningCount > 0 && justFinishedCount > 0) {
    return `后台任务 · ${runningCount} 个工作中，${justFinishedCount} 个刚结束`;
  }
  if (runningCount > 0) return `后台任务 · ${runningCount} 个工作中`;
  return "后台任务 · 刚结束";
}

function BackgroundBarDisclosure({
  session,
  rows,
  now,
  onError,
}: {
  session: SessionView;
  rows: Array<{ task: BackgroundTaskView; justFinished: boolean }>;
  now: number;
  onError: (m: string) => void;
}) {
  const [open, setOpen] = useState(true);
  const { stopping, stop } = useStopBackgroundTask(session.id, onError);
  const runningCount = rows.filter((r) => !r.justFinished).length;
  const justFinishedCount = rows.length - runningCount;

  return (
    <Disclosure
      open={open}
      onOpenChange={setOpen}
      summary={
        <>
          <BackgroundTaskIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
          <span>{backgroundSummaryText(runningCount, justFinishedCount)}</span>
        </>
      }
    >
      <ul className="mt-1 flex flex-col gap-0.5 pl-4">
        {rows.map(({ task, justFinished }) => {
          const { icon: TaskIcon } = BACKGROUND_TASK_KIND[task.kind];
          const title = formatBackgroundTaskTitle(task);
          const state = justFinished ? effectiveBackgroundState(session, task) : "running";
          const canStop = !justFinished && session.caps.stopSingleTask;
          return (
            <li key={task.id} className="group/bg flex min-h-ctl-xs items-center gap-2 rounded-md px-2 py-0.5 transition-colors duration-fast hover:bg-hover">
              <TaskIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
              <Tooltip label={title}>
                <span className="min-w-0 flex-1 truncate text-sm text-secondary sm:w-56 sm:flex-none">{title}</span>
              </Tooltip>
              <span className={cn("shrink-0 text-xs tabular-nums", state === "failed" ? "text-danger" : "text-tertiary")}>
                <BackgroundTaskStatusLabel task={task} state={state} now={now} />
              </span>
              {canStop ? <BackgroundTaskStopButton task={task} stopping={stopping} onStop={stop} /> : null}
            </li>
          );
        })}
      </ul>
    </Disclosure>
  );
}

/**
 * The agent's background tasks bar (ui-guidelines 7.10, 9.1):
 * renders only while at least 1 task is running, plus a 5s linger for just-finished
 * rows, held while hovered or focused (up to 30s), then slides collapsed out.
 */
export function BackgroundTasks({
  session,
  tasks,
  onError,
}: {
  session: SessionView;
  tasks: BackgroundTaskView[];
  onError: (m: string) => void;
}) {
  const hub = useHub();
  const [barEl, setBarEl] = useState<HTMLElement | null>(null);
  const [state, setState] = useState<BarState>(() => createBarState(session, tasks));
  const lingerTimersRef = useRef(new Map<string, ReturnType<typeof setTimeout>>());

  const cap = Boolean(session.caps.backgroundTasks);
  const ended = Boolean(session.ended);
  if (state.sessionId !== session.id || state.ended !== ended || state.cap !== cap || state.tasksRef !== tasks) {
    setState(syncBarFromProps(state, session, tasks));
  }

  useEffect(() => {
    if (!barEl) return;
    let hovered = false;
    let focusNode: Element | null = null;
    const sync = () => {
      if (focusNode && (!focusNode.isConnected || !barEl.contains(focusNode))) {
        focusNode = null;
      }
      const nextInside = hovered || focusNode !== null;
      setState((prev) => setInsideState(prev, nextInside));
    };

    const onPointerEnter = () => {
      hovered = true;
      sync();
    };
    const onPointerLeave = () => {
      hovered = false;
      sync();
    };
    const onFocusIn = (e: FocusEvent) => {
      focusNode = e.target instanceof Element ? e.target : barEl;
      sync();
    };
    const onFocusOut = (e: FocusEvent) => {
      const next = e.relatedTarget;
      if (!(next instanceof Node) || !barEl.contains(next)) {
        focusNode = null;
      } else if (next instanceof Element) {
        focusNode = next;
      }
      sync();
    };

    const observer = new MutationObserver(sync);
    observer.observe(barEl, { childList: true, subtree: true });
    barEl.addEventListener("pointerenter", onPointerEnter);
    barEl.addEventListener("mouseenter", onPointerEnter);
    barEl.addEventListener("pointerleave", onPointerLeave);
    barEl.addEventListener("mouseleave", onPointerLeave);
    barEl.addEventListener("focusin", onFocusIn);
    barEl.addEventListener("focusout", onFocusOut);
    return () => {
      observer.disconnect();
      barEl.removeEventListener("pointerenter", onPointerEnter);
      barEl.removeEventListener("mouseenter", onPointerEnter);
      barEl.removeEventListener("pointerleave", onPointerLeave);
      barEl.removeEventListener("mouseleave", onPointerLeave);
      barEl.removeEventListener("focusin", onFocusIn);
      barEl.removeEventListener("focusout", onFocusOut);
    };
  }, [barEl]);

  useEffect(() => {
    const timers = lingerTimersRef.current;
    for (const [id, timer] of timers) {
      if (!state.linger.has(id)) {
        clearTimeout(timer);
        timers.delete(id);
      }
    }
    for (const id of state.linger.keys()) {
      if (!timers.has(id)) {
        timers.set(
          id,
          setTimeout(() => {
            timers.delete(id);
            setState((prev) => expireLingerTask(prev, id));
          }, BACKGROUND_LINGER_MS),
        );
      }
    }
  }, [state.linger]);

  useEffect(() => {
    const timers = lingerTimersRef.current;
    return () => {
      for (const timer of timers.values()) clearTimeout(timer);
      timers.clear();
    };
  }, []);

  const holding = state.inside && (state.linger.size > 0 || state.held.size > 0);
  useEffect(() => {
    if (!holding) return;
    const timer = setTimeout(() => {
      setState((prev) => releaseHoldOnCap(prev));
    }, BACKGROUND_HOLD_CAP_MS);
    return () => clearTimeout(timer);
  }, [holding]);

  const isEmpty = !state.cap || state.ended || state.order.length === 0;
  useEffect(() => {
    if (!state.closing || !isEmpty) return;
    const timer = setTimeout(() => {
      setState((prev) => (prev.closing ? { ...prev, closing: false } : prev));
    }, BAR_EXIT_MS);
    return () => clearTimeout(timer);
  }, [state.closing, isEmpty]);

  const rows: Array<{ task: BackgroundTaskView; justFinished: boolean }> = [];
  if (state.cap && !state.ended) {
    for (const id of state.order) {
      const runningTask = state.knownRunning.get(id);
      if (runningTask) {
        rows.push({ task: runningTask, justFinished: false });
      } else {
        const finishedTask = state.linger.get(id) ?? state.held.get(id);
        if (finishedTask) rows.push({ task: finishedTask, justFinished: true });
      }
    }
  }

  const open = rows.length > 0;
  if (!open && !state.closing) return null;

  return (
    <div ref={setBarEl} data-background-tasks="">
      <Reveal open={open}>
        {rows.length > 0 ? (
          <BackgroundBarDisclosure session={session} rows={rows} now={hub.now} onError={onError} />
        ) : null}
      </Reveal>
    </div>
  );
}

/** Title line under the header: state word and where it runs. `compact` keeps just the state word (plus parent-told/sleeping) for the 44 px phone bar. */
export function SessionStateLine({ session, compact = false }: { session: SessionView; compact?: boolean }) {
  const hub = useHub();
  const names = useNames();
  const task = taskOfSession(hub, session);
  const parentTold = hasParentToldTrouble(hub, session);
  const userInterrupted = hasUserTrouble(hub, session) && session.trouble?.kind === "interrupted";
  const machine = session.machineId ? hub.machines.find((m) => m.id === session.machineId) : undefined;
  const offline = Boolean(machine && !machine.online && !session.ended);
  // Starting: say 「启动中」 without a running timer until the agent is up; working: timer by the minute (ui-guidelines 7.8).
  const state =
    session.starting && !session.ended ? (
      "启动中"
    ) : offline ? (
      "离线"
    ) : session.attention === "working" && session.turnStartedAt ? (
      <>
        工作中 · <Elapsed since={session.turnStartedAt} now={hub.now} every="minute" format={duration} />
      </>
    ) : userInterrupted ? (
      names.attention("waiting")
    ) : session.ended ? (
      "已结束"
    ) : (
      names.attention(session.attention)
    );
  const labelTone = offline ? "offline" : userInterrupted ? ATTENTION_TONE.waiting : session.ended ? "offline" : ATTENTION_TONE[session.attention];
  if (compact) {
    return (
      <span data-phone-session-state="" className="inline-flex shrink-0 items-center gap-1 text-xs leading-4 text-secondary">
        <StateLabel tone={labelTone}>{state}</StateLabel>
        {parentTold ? (
          <span className="shrink-0">
            · <ParentToldNote session={session} />
          </span>
        ) : null}
        {session.sleeping && !offline && !session.ended ? <span className="shrink-0 text-tertiary">· 已休眠</span> : null}
      </span>
    );
  }
  return (
    <span className="flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-0.5 text-sm text-secondary">
      <span className="shrink-0">
        <StateLabel tone={labelTone}>{state}</StateLabel>
      </span>
      {parentTold ? (
        <span className="shrink-0">
          · <ParentToldNote session={session} />
        </span>
      ) : null}
      <span className="truncate text-tertiary">
        · {session.machine}
        {task ? ` · 任务：${task.goal}` : ""}
        {session.sleeping ? " · 已休眠" : ""}
      </span>
    </span>
  );
}

/** The send button's words: 「发送消息」, or while it works how the message lands. */
export function sendLabel(session: SessionView, delivery: Delivery = session.busyDefault): string {
  return session.attention === "working" ? SEND_WHILE_WORKING[delivery] : "发送消息";
}

/**
 * The agent takes a message mid-turn and it can also wait for the turn to
 * end: the user picks (ui-guidelines 8.13). Under contract v4 every agent
 * can wait (the daemon's queue), so this is the agents that steer.
 */
export function takesBothWays(session: SessionView): boolean {
  return session.caps.steer && session.caps.queueAfterTurn;
}
