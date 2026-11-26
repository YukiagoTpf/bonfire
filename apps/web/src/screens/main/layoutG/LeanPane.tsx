import { useLayoutEffect, useRef, useState, type DragEvent } from "react";

import { activityText, currentActivity, runningTurn } from "@/model/activity";
import { escalationCard } from "@/model/cards";
import { duration } from "@/model/format";
import { useHub, useTransport } from "@/model/hub";
import { leaderStatus } from "@/model/leaderStatus";
import { sessionById, sessionName } from "@/model/selectors";
import type { Delivery, SessionView as Session } from "@/model/types";
import { ATTENTION_TONE, ATTENTION_WORD, SEND_WHILE_WORKING } from "@/model/words";
import { SessionAvatar, SuperAgentAvatar } from "@/ui/Avatar";
import { cn } from "@/ui/cn";
import { Elapsed } from "@/ui/Elapsed";
import { enterAction } from "@/ui/enterToSend";
import { CloseIcon, OpenIcon, SendIcon, StopIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Notice } from "@/ui/Notice";
import type { StateTone } from "@/ui/StatusDot";
import { StatusDot } from "@/ui/StatusDot";

import { LeaderStatusLine } from "../../cards/LeaderStatusLine";
import { takesBothWays } from "../../session/SessionParts";
import { InteractionCard } from "../../session/InteractionCard";
import { Timeline } from "../../session/Timeline";
import { DRAG_TYPE, PaneMark } from "./LeaderLine";

const MAC = typeof navigator !== "undefined" && /Mac|iPhone|iPad/u.test(navigator.platform);
const ALT = MAC ? "⌥" : "Alt+";

/** The state's colour as the pane's top line (19-agy P2: red 等你, amber 工作中, green 新进展). */
const TOP_LINE: Record<StateTone, string> = {
  waiting: "bg-waiting",
  working: "bg-working",
  new: "bg-new",
  idle: "bg-border-strong",
  offline: "bg-offline",
};

/**
 * One pane of the PC's split and 2×2 views: a lean monitor (agy note 5).
 * A 36 px header with the state's colour on top, 停 and 扩; the tail of
 * the live output (the last two turns, its cards answerable in place); no
 * control pills; one line to interject: Enter waits for the turn to end,
 * ⌥Enter sends now. Only the focused pane may turn a spinner (9.7): the
 * others say what runs in still words, their time by the minute, so four
 * panes never all spin at once.
 */
export function LeanPane({
  sessionId,
  index,
  focused,
  onFocus,
  onExpand,
  onClear,
  onDropSession,
}: {
  sessionId?: string;
  index: number;
  focused: boolean;
  onFocus: () => void;
  onExpand: () => void;
  onClear: () => void;
  onDropSession: (id: string) => void;
}) {
  const hub = useHub();
  const session = sessionById(hub, sessionId);
  const [over, setOver] = useState(false);

  const drop = {
    onDragOver: (e: DragEvent) => {
      if (!e.dataTransfer.types.includes(DRAG_TYPE)) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = "copy";
      setOver(true);
    },
    onDragLeave: () => setOver(false),
    onDrop: (e: DragEvent) => {
      setOver(false);
      const id = e.dataTransfer.getData(DRAG_TYPE);
      if (id) {
        e.preventDefault();
        onDropSession(id);
      }
    },
  };

  const frame = cn(
    "relative flex min-h-0 min-w-0 flex-col overflow-hidden rounded-lg border bg-surface",
    over ? "border-focus" : focused ? "border-secondary" : "border-border",
  );

  if (!session) {
    return (
      // A drop target and a focus target; the keyboard way in is the left column.
      // oxlint-disable-next-line jsx-a11y/no-static-element-interactions -- the pane takes drops and a click to focus; its controls are buttons
      <div {...drop} onPointerDown={onFocus} aria-label={`窗格 ${index + 1}，空`} className={cn(frame, "items-center justify-center border-dashed")}>
        <p className="px-6 text-center text-sm text-secondary">从左边点一个 Keeper 或 Leader，或拖到这里</p>
      </div>
    );
  }

  const name = sessionName(session);
  const tone: StateTone = session.ended ? "offline" : ATTENTION_TONE[session.attention];
  const working = session.attention === "working";
  return (
    <section
      {...drop}
      aria-label={`窗格 ${index + 1}：${name}`}
      onPointerDownCapture={onFocus}
      onFocusCapture={onFocus}
      className={frame}
    >
      <span aria-hidden className={cn("h-0.5 shrink-0", TOP_LINE[tone])} />
      <header className="flex h-9 shrink-0 items-center gap-1.5 border-b border-border pr-1 pl-2">
        <PaneMark index={index} label={`窗格 ${index + 1}`} />
        {session.role === "super" ? <SuperAgentAvatar size="xs" /> : <SessionAvatar project={session.project} agent={session.agent} emoji={session.emoji} size="xs" badge={false} />}
        <h3 className="min-w-0 flex-1 truncate text-sm text-text">
          {name}
          {session.project && session.role !== "keeper" ? <span className="text-xs text-secondary"> · {session.project}</span> : null}
        </h3>
        <span className="flex shrink-0 items-center gap-1 text-xs text-secondary">
          <StatusDot tone={tone} />
          {session.ended ? "熄火" : ATTENTION_WORD[session.attention]}
          {working && session.turnStartedAt ? (
            <span className="tabular-nums">
              · <Elapsed since={session.turnStartedAt} now={hub.now} every="minute" format={duration} />
            </span>
          ) : null}
        </span>
        {working && session.caps.interrupt ? <StopButton session={session} /> : null}
        <IconButton icon={OpenIcon} size="sm" label={`在单窗里看「${name}」`} onClick={onExpand} />
        <IconButton icon={CloseIcon} size="sm" label={`把「${name}」移出窗格 ${index + 1}`} onClick={onClear} />
      </header>
      {session.role === "leader" ? (
        <div className="shrink-0 border-b border-border px-3 py-1">
          <LeaderStatusLine status={leaderStatus(session, hub.now)} parts={["doing", "todos", "lines", "workers"]} />
        </div>
      ) : null}
      <Tail session={session} spin={focused} />
      <InterjectLine session={session} index={index} />
    </section>
  );
}

function StopButton({ session }: { session: Session }) {
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState<string | null>(null);
  const name = sessionName(session);
  return (
    <>
      <IconButton
        icon={StopIcon}
        size="sm"
        busy={busy}
        label={`中断「${name}」这一轮`}
        onClick={() => {
          setBusy(true);
          setFailed(null);
          transport
            .interrupt(session.id)
            .catch((e: unknown) => setFailed(e instanceof Error ? e.message : String(e)))
            .finally(() => setBusy(false));
        }}
      />
      {failed ? (
        <span className="absolute inset-x-2 top-11 z-10">
          <Notice tone="error" onDismiss={() => setFailed(null)}>
            {failed}
          </Notice>
        </span>
      ) : null}
    </>
  );
}

/** The live tail: the last two turns, kept at the end while the user has not scrolled up. */
function Tail({ session, spin }: { session: Session; spin: boolean }) {
  const hub = useHub();
  const transport = useTransport();
  const detail = hub.details[session.id];
  const scroller = useRef<HTMLDivElement>(null);
  const atEnd = useRef(true);
  useLayoutEffect(() => {
    const element = scroller.current;
    if (element && atEnd.current) element.scrollTop = element.scrollHeight;
  });
  const turns = detail?.turns.slice(-2) ?? [];
  const running = runningTurn(session, detail);
  const live = session.attention === "working";
  return (
    <div
      ref={scroller}
      onScroll={(e) => {
        const element = e.currentTarget;
        atEnd.current = element.scrollHeight - element.scrollTop - element.clientHeight < 40;
      }}
      className="min-h-0 flex-1 overflow-y-auto px-3 py-2"
    >
      {turns.length ? (
        <Timeline
          turns={turns}
          role={session.role}
          // Only the focused pane turns its spinner (9.7).
          live={live && spin}
          now={hub.now}
          onRespond={(interactionId, resolution) => transport.respond(session.id, interactionId, resolution)}
        />
      ) : (
        <p className="text-sm text-secondary">{session.brief?.now || "还没有对话"}</p>
      )}
      <PassedUp session={session} />
      {running && live && !spin ? (
        // The still line in place of the spinner: what runs, and for how long by the minute.
        <p className="mt-2 flex min-w-0 items-center gap-2 text-xs text-secondary">
          <StatusDot tone="working" />
          <span className="min-w-0 truncate">{activityText(currentActivity(running))}</span>
          <span className="ml-auto shrink-0 tabular-nums">
            <Elapsed since={running.startedAt} now={hub.now} every="minute" format={duration} />
          </span>
        </p>
      ) : null}
    </div>
  );
}

/**
 * A card passed up to this session (a Worker's through its Leader, a
 * Leader's through its Keeper): the card itself at the tail, so a
 * permission that cannot be undone is read in full, with its scope and
 * 「拒绝」, before it is allowed (6.4).
 */
function PassedUp({ session }: { session: Session }) {
  const hub = useHub();
  const transport = useTransport();
  const from = session.escalation?.card;
  const card = escalationCard(hub, session);
  if (!from || from.sessionId === session.id || !card || card.state !== "pending") return null;
  return (
    <div className="mt-3 flex flex-col gap-1.5">
      <p className="text-xs text-waiting-text">要你定：{session.escalation?.text}</p>
      <InteractionCard interaction={card} onRespond={(resolution) => transport.respond(from.sessionId, from.interactionId, resolution)} />
    </div>
  );
}

/**
 * One line to interject (8.13): while the agent works, Enter waits for
 * the turn to end and ⌥Enter sends now, where the agent can steer; Esc in
 * the empty line interrupts. Idle, Enter just sends. Never disabled while
 * sending (8.6); an input method's Enter does not send (3.6).
 */
function InterjectLine({ session, index }: { session: Session; index: number }) {
  const hub = useHub();
  const transport = useTransport();
  const [value, setValue] = useState("");
  const [error, setError] = useState<string | null>(null);
  const composing = useRef(false);
  const endedAt = useRef(0);
  const field = useRef<HTMLInputElement>(null);
  const working = session.attention === "working";
  const both = working && takesBothWays(session);
  const queued = hub.details[session.id]?.queued ?? [];
  if (session.ended) return null;

  const send = (other: boolean) => {
    const text = value.trim();
    if (!text) return;
    const delivery: Delivery | undefined = working ? (other ? "steer" : "after_turn") : undefined;
    setValue("");
    setError(null);
    transport.send(session.id, text, delivery).catch((e: unknown) => {
      setValue(text);
      setError(`没发出去：${e instanceof Error ? e.message : String(e)}`);
    });
    field.current?.focus();
  };
  const label = working ? SEND_WHILE_WORKING.after_turn : "发送消息";
  const hint = both ? `${ALT}Enter ${SEND_WHILE_WORKING.steer}` : undefined;
  const placeholder = working ? `给窗格 ${index + 1} 插话${both ? `（${ALT}Enter 立即发送）` : "（等这轮结束）"}` : `给窗格 ${index + 1} 发消息`;

  return (
    <div className="shrink-0 border-t border-border px-2 py-1.5">
      {error ? (
        <div className="pb-1.5">
          <Notice tone="error" onDismiss={() => setError(null)}>
            {error}
          </Notice>
        </div>
      ) : null}
      {queued.length ? (
        <p className="truncate px-1 pb-1 text-xs text-secondary">
          等这轮结束 · {queued.length > 1 ? `${queued.length} 条，下一条：` : ""}
          {queued[0]?.text}
        </p>
      ) : null}
      <div className="flex items-center gap-1 rounded-lg border border-border bg-surface-sunken pl-3 focus-within:border-border-strong">
        <input
          ref={field}
          type="text"
          value={value}
          aria-label={placeholder}
          placeholder={placeholder}
          onChange={(e) => setValue(e.target.value)}
          onCompositionStart={() => {
            composing.current = true;
          }}
          onCompositionEnd={() => {
            composing.current = false;
            endedAt.current = performance.now();
          }}
          onKeyDown={(event) => {
            if (event.key === "Escape" && working && session.caps.interrupt && value.trim() === "" && !composing.current && !event.nativeEvent.isComposing) {
              event.preventDefault();
              void transport.interrupt(session.id).catch((e: unknown) => setError(e instanceof Error ? e.message : String(e)));
              return;
            }
            const action = enterAction(
              {
                key: event.key,
                shiftKey: event.shiftKey,
                altKey: event.altKey,
                isComposing: event.nativeEvent.isComposing,
                keyCode: event.keyCode,
                composing: composing.current,
                msSinceCompositionEnd: performance.now() - endedAt.current,
              },
              both,
            );
            if (action) {
              event.preventDefault();
              send(action === "send-other");
            }
          }}
          className="h-8 min-w-0 flex-1 bg-transparent text-sm text-text outline-none placeholder:text-tertiary"
        />
        <IconButton icon={SendIcon} size="sm" label={label} hint={hint} onClick={() => send(false)} />
      </div>
    </div>
  );
}
