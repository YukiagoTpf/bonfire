import { useEffect, useState } from "react";

import { ago, duration } from "@/model/format";
import { Elapsed } from "@/ui/Elapsed";
import { resolutionLine } from "@/model/answered";
import { answerData, escalationCard } from "@/model/cards";
import { useHub, useTransport } from "@/model/hub";
import { sessionById, sessionName, taskOfSession } from "@/model/selectors";
import type { BackgroundTaskView, Delivery, QueuedMessage, SessionView } from "@/model/types";
import { useNames } from "@/model/names";
import { failureText } from "@/model/transport";
import { ATTENTION_TONE, SEND_WHILE_WORKING } from "@/model/words";
import { Button } from "@/ui/Button";
import { Disclosure } from "@/ui/Disclosure";
import { BackgroundTaskIcon, DeleteIcon, ForwardIcon, MonitorTaskIcon, MoreIcon, SendIcon, StopIcon, WakeIcon, WorkflowIcon, type Icon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Menu, MenuItem } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";
import { StateLabel, StatusDot } from "@/ui/StatusDot";

import { AnsweredLine } from "../cards/AnsweredLine";
import { AnswerButtons } from "../cards/AnswerButtons";
import { useCardAnswer } from "../cards/useCardAnswer";
import { InteractionCard } from "./InteractionCard";
import { useAnswer } from "./useAnswer";

/** An answer given in the brief shows this long before the line goes (ui-guidelines 5.11). */
const ANSWERED_MS = 2000;

/**
 * The brief at the top of a session (docs/layout.md 11.3): goal, now,
 * outcome, and a red line when something is up to you. No background, not
 * foldable; scrolls away with the conversation.
 */
export function BriefLines({ session, onOpenSession }: { session: SessionView; onOpenSession?: (id: string) => void }) {
  const [answered, setAnswered] = useState<string | null>(null);
  useEffect(() => {
    if (!answered) return;
    const timer = setTimeout(() => setAnswered(null), ANSWERED_MS);
    return () => clearTimeout(timer);
  }, [answered]);
  const brief = session.brief;
  if (!brief || session.role === "keeper" || session.role === "super") return null;
  const escalation = session.escalation;
  const ask = escalation?.text ?? brief.ask;
  // Its own card is further down; one passed up (a Worker's) is answered here.
  const ownCard = !escalation || escalation.card?.sessionId === session.id;
  return (
    <section aria-label="简报" className="flex flex-col gap-1 pb-2">
      <h2 className="text-base font-medium text-text">{brief.goal}</h2>
      <p className="text-sm text-secondary">{brief.now}</p>
      {brief.outcome ? <p className="text-sm text-text">结果：{brief.outcome}</p> : null}
      {answered ? (
        <AnsweredLine size="sm" text={answered} />
      ) : ask ? (
        <p className="flex items-center gap-2 text-sm text-waiting-text">
          <StatusDot tone="waiting" />
          <span data-ask-line="" className="min-w-0 flex-1">
            要你定：{ask}
          </span>
          {ownCard ? (
            <button type="button" onClick={(e) => showPendingCard(e.currentTarget)} className="min-h-8 shrink-0 cursor-pointer rounded-md px-1 text-xs text-secondary hover:text-text pointer-coarse:min-h-11">
              见下方
            </button>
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

/** A Worker's place in its team, and taking it over (11.3). */
export function WorkerBanner({ session, onOpenSession }: { session: SessionView; onOpenSession?: (id: string) => void }) {
  const hub = useHub();
  const [taken, setTaken] = useState(false);
  if (session.role !== "worker") return null;
  const leader = sessionById(hub, session.parentId);
  return (
    <div className="flex flex-col gap-2 pb-3">
      {leader ? (
        <button
          type="button"
          onClick={() => onOpenSession?.(leader.id)}
          className="flex min-h-9 min-w-0 cursor-pointer items-center gap-1 rounded-md text-left text-xs text-secondary hover:text-text"
        >
          <span className="truncate">
            {session.project} › {sessionName(leader)} › Worker：{sessionName(session)}
          </span>
          <ForwardIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
        </button>
      ) : null}
      {taken ? null : (
        <div className="flex items-center gap-3 rounded-lg bg-surface-sunken px-3 py-2 text-xs text-secondary">
          <span className="min-w-0 flex-1">这是 Leader 派的 Worker，你说的话会打断它的安排</span>
          <Button size="sm" onClick={() => setTaken(true)}>
            接管
          </Button>
        </div>
      )}
    </div>
  );
}

/**
 * Messages waiting for the agent: queued, or held until the turn ends.
 * With two or more, each says its place: 「下一条」「第 2 条」. One action
 * is an icon on the bubble; two go in a 「⋯」 (ui-guidelines 1.4).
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
    <section aria-label={label} className="flex flex-col items-end gap-1.5">
      {queued.map((q, index) => {
        const short = q.text.slice(0, 12);
        const action =
          queueSendNow && withdrawQueued ? (
            <Menu trigger={<IconButton icon={MoreIcon} label={`排队的消息「${short}」的操作`} size="sm" noTooltip />}>
              <MenuItem icon={SendIcon} onSelect={() => sendNow(q.id)}>
                立即发送
              </MenuItem>
              <MenuItem icon={DeleteIcon} onSelect={() => withdraw(q.id)}>
                撤回
              </MenuItem>
            </Menu>
          ) : queueSendNow ? (
            <IconButton icon={SendIcon} label={`立即发送「${short}」`} size="sm" onClick={() => sendNow(q.id)} />
          ) : withdrawQueued ? (
            <IconButton icon={DeleteIcon} label={`撤回「${short}」`} size="sm" onClick={() => withdraw(q.id)} />
          ) : null;
        return (
          // oxlint-disable-next-line bonfire/spacing-scale -- 48 px left of a queued message: off the 2.4 scale; moving it changes the layout, so it waits for a decision
          <div key={q.id} className="ml-12 flex max-w-full items-center gap-1">
            {action}
            <div className="flex min-w-0 flex-col items-end gap-0.5">
              <span className="text-xs text-secondary">{queued.length > 1 ? (index === 0 ? "下一条" : `第 ${index + 1} 条`) : label}</span>
              <span className="rounded-xl border border-dashed border-border-strong px-3 py-1.5 text-sm whitespace-pre-wrap text-secondary">{q.text}</span>
            </div>
          </div>
        );
      })}
    </section>
  );
}

const TASK_WORD = { running: "在跑", completed: "完成", failed: "出错", stopped: "已停止" } as const;
const BACKGROUND_TASK_KIND: Record<BackgroundTaskView["kind"], { icon: Icon; label?: string }> = {
  shell: { icon: BackgroundTaskIcon },
  agent: { icon: BackgroundTaskIcon },
  monitor: { icon: MonitorTaskIcon },
  workflow: { icon: WorkflowIcon, label: "工作流" },
  schedule: { icon: WakeIcon, label: "定时任务" },
};

/** The agent's background tasks (redesign 4.5). */
export function BackgroundTasks({ session, tasks, onError }: { session: SessionView; tasks: BackgroundTaskView[]; onError: (m: string) => void }) {
  const hub = useHub();
  const transport = useTransport();
  const [stopping, setStopping] = useState<string | null>(null);
  if (tasks.length === 0 || !session.caps.backgroundTasks) return null;
  const running = tasks.filter((t) => t.state === "running").length;
  const stop = async (id: string) => {
    setStopping(id);
    try {
      await transport.stopTask(session.id, id);
    } catch (e) {
      onError(e instanceof Error ? e.message : String(e));
    } finally {
      setStopping(null);
    }
  };
  return (
    <Disclosure
      defaultOpen={running > 0}
      summary={
        <>
          <BackgroundTaskIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
          <span>
            后台任务 · {running} 个在跑{tasks.length > running ? `，${tasks.length - running} 个结束` : ""}
          </span>
        </>
      }
    >
      <ul className="ml-2 flex flex-col border-l border-border pl-4">
        {tasks.map((task) => {
          const { icon: TaskIcon, label } = BACKGROUND_TASK_KIND[task.kind];
          return (
            <li key={task.id} className="flex min-h-9 items-center gap-2 text-xs">
              <TaskIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
              <span className="min-w-0 flex-1 truncate text-text">{label ? `${label} · ${task.description}` : task.description}</span>
              <span className={task.state === "failed" ? "shrink-0 text-danger" : "shrink-0 text-secondary"}>
                {TASK_WORD[task.state]} · {task.state === "running" ? duration(hub.now - task.startedAt) : ago(task.endedAt ?? task.startedAt, hub.now)}
              </span>
              {task.state === "running" && session.caps.stopSingleTask ? (
                <IconButton icon={StopIcon} label={`停止后台任务 ${task.description}`} size="sm" busy={stopping === task.id} onClick={() => stop(task.id)} />
              ) : null}
            </li>
          );
        })}
      </ul>
    </Disclosure>
  );
}

/** Title line under the header: state word and where it runs. */
export function SessionStateLine({ session }: { session: SessionView }) {
  const hub = useHub();
  const names = useNames();
  const task = taskOfSession(hub, session);
  // Working: its time runs by the minute (ui-guidelines 7.8).
  const state =
    session.attention === "working" && session.turnStartedAt ? (
      <>
        工作中 · <Elapsed since={session.turnStartedAt} now={hub.now} every="minute" format={duration} />
      </>
    ) : session.ended ? (
      "已结束"
    ) : (
      names.attention(session.attention)
    );
  return (
    <span className="flex min-w-0 items-center gap-1.5 text-xs text-secondary">
      <span className="shrink-0">
        <StateLabel tone={session.ended ? "offline" : ATTENTION_TONE[session.attention]}>{state}</StateLabel>
      </span>
      <span className="truncate">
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
