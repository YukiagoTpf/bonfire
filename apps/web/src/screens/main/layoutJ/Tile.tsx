import { useEffect, useRef, useState, type KeyboardEvent } from "react";

import { useHub, useTransport } from "@/model/hub";
import { leaderStatus, type LeaderStatusPart } from "@/model/leaderStatus";
import type { Delivery, SessionView as Session } from "@/model/types";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { enterAction } from "@/ui/enterToSend";
import { EnlargeIcon, SendIcon, StopIcon, UnpinIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { useAnnounce } from "@/ui/LiveRegion";
import { Notice } from "@/ui/Notice";
import { Spinner } from "@/ui/Spinner";
import { Tooltip } from "@/ui/Tooltip";

import { AnsweredLine } from "../../cards/AnsweredLine";
import { LeaderStatusLine } from "../../cards/LeaderStatusLine";
import { useCardAnswer } from "../../cards/useCardAnswer";
import { nameOf } from "../layoutH/names";
import { ANSWERED_MS, askLine, type Ask } from "../layoutH/useAsks";
import { liveLines, tileWorkers, wallState, WALL_STATE_WORD, type WallState } from "./model";
import { MOD, MOD_ARIA, MOD_HINT } from "./keys";
import { StatusMark, unseenName } from "./StatusMark";

/** The footer's state word, short: the bold name already says a finished one is unseen. */
const TILE_WORD: Record<WallState, string> = { asks: "要你回答", error: "出错", working: "工作中", unseen: "做完了", idle: "空闲" };

/** What the footer counts beside the word; fewer where a button or a question shares the line, so the time is never pushed out (7.8). */
const FOOT_PARTS: Record<WallState, readonly LeaderStatusPart[]> = {
  asks: ["todos", "time"],
  error: ["todos", "lines", "time"],
  working: ["todos", "lines", "time"],
  unseen: ["lines", "time"],
  idle: ["todos", "lines", "time"],
};

/**
 * One tile of the wall (discussion 22, section 6): enough to read,
 * interject, stop and answer without opening the session.
 *
 * - Header, 32: its state, 「repo · title」, 停 this turn, ⤢ to fill the wall.
 * - The last few lines of what it does, newest at the foot.
 * - Its Workers as dots, its state in words, to-dos, lines, time.
 * - A question, when one waits: answered right here, except a command
 *   that cannot be undone, which only offers 进去看 (6.4).
 * - One line to talk to it: ↩ waits for this turn, ⌘↩ goes in now.
 *
 * The focused tile has a 1 px accent border, and only it may turn a
 * spinner (9.7); the others' working dots say enough.
 */
export function Tile({
  session,
  ask,
  focused,
  pinned,
  onEnlarge,
  onUnpin,
}: {
  session: Session;
  ask: Ask | undefined;
  focused: boolean;
  pinned: boolean;
  onEnlarge: () => void;
  onUnpin: () => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const state = wallState(hub, session);
  const name = nameOf(session);
  const working = session.attention === "working";
  const lines = liveLines(hub, session, ask ? 4 : 8);
  const workers = tileWorkers(hub, session);
  const status = leaderStatus(session, hub.now);
  const [stopping, setStopping] = useState(false);
  const [said, setSaid] = useState<{ tone: "done" | "error"; text: string } | null>(null);
  useEffect(() => {
    if (said?.tone !== "done") return;
    const timer = setTimeout(() => setSaid(null), ANSWERED_MS);
    return () => clearTimeout(timer);
  }, [said]);

  const stop = () => {
    setStopping(true);
    transport
      .interrupt(session.id)
      .then(() => setSaid({ tone: "done", text: "已停下这一轮" }))
      .catch((e: unknown) => setSaid({ tone: "error", text: `没停成：${e instanceof Error ? e.message : String(e)}` }))
      .finally(() => setStopping(false));
  };

  const word = session.ended ? "熄火" : WALL_STATE_WORD[state];
  return (
    <article
      aria-label={`${name}，${session.project}，${word}`}
      className={cn(
        "flex h-full min-h-0 min-w-0 flex-col overflow-hidden rounded-lg border bg-surface transition-colors duration-fast",
        focused ? "border-focus" : "border-border",
      )}
    >
      <div className="flex h-8 shrink-0 items-center gap-1.5 border-b border-border pr-1 pl-3">
        <StatusMark state={state} />
        <Tooltip label={`${session.project} · ${name}（↩ 铺满）`}>
          <button
            type="button"
            data-tile-title=""
            onClick={onEnlarge}
            aria-label={`铺满「${name}」，${session.project}，${word}`}
            className="flex min-w-0 flex-1 cursor-pointer items-baseline gap-1 rounded-sm text-left outline-none focus-visible:outline-2 focus-visible:outline-focus"
          >
            <span className="max-w-2/5 shrink-0 truncate text-xs text-secondary">{session.project}</span>
            <span aria-hidden className="shrink-0 text-xs text-tertiary">
              ·
            </span>
            <span className={unseenName(state === "unseen")}>{name}</span>
          </button>
        </Tooltip>
        {pinned ? <IconButton icon={UnpinIcon} size="sm" label={`取消钉住「${name}」`} onClick={onUnpin} /> : null}
        {session.caps.interrupt && !session.ended ? (
          <IconButton icon={StopIcon} size="sm" label={`停下「${name}」这一轮`} disabled={!working} busy={stopping} onClick={stop} />
        ) : null}
        <IconButton icon={EnlargeIcon} size="sm" label={`铺满「${name}」`} hint={`${MOD_HINT}⇧↩`} onClick={onEnlarge} />
      </div>

      <div aria-label={`${name} 最近的输出`} role="log" className="flex min-h-0 flex-1 flex-col justify-end gap-0.5 overflow-hidden px-3 py-2">
        {session.brief?.outcome && state === "unseen" ? <p className="truncate text-row text-text">{`做完了：${session.brief.outcome}`}</p> : null}
        {lines.map((line, i) => (
          <p
            key={line.key}
            className={cn(
              "flex min-w-0 items-center gap-1.5",
              line.kind === "step" || line.kind === "error" ? "font-mono text-xs" : "text-xs",
              line.kind === "error" ? "text-danger" : line.kind === "you" ? "text-text" : i === lines.length - 1 ? "text-text" : "text-secondary",
            )}
          >
            {line.kind === "you" ? <span className="shrink-0 text-tertiary">你：</span> : null}
            <span className="min-w-0 truncate">{line.text}</span>
            {/* The one spinner a wall may turn: on the focused tile, by its running step (9.7). */}
            {focused && working && line.running && i === lines.length - 1 ? <Spinner size="sm" /> : null}
          </p>
        ))}
      </div>

      <div className="flex h-7 shrink-0 items-center gap-2 px-3 text-xs text-secondary">
        {workers.length ? (
          <span className="flex shrink-0 items-center gap-0.5">
            <span className="sr-only">{`${workers.length} 个 Worker：${workers.map((w) => `${w.title}，${WALL_STATE_WORD[wallState(hub, w)]}`).join("；")}`}</span>
            <span aria-hidden className="pr-0.5">
              Worker
            </span>
            {workers.slice(0, 8).map((w) => (
              <StatusMark key={w.id} size="sm" state={wallState(hub, w)} />
            ))}
            {workers.length > 8 ? <span aria-hidden>+{workers.length - 8}</span> : null}
          </span>
        ) : null}
        <span className="min-w-0 flex-1">
          {session.role === "leader" ? (
            <span className="flex min-w-0 items-center gap-1 tabular-nums">
              <span className="shrink-0">{session.ended ? word : TILE_WORD[state]}</span>
              <span aria-hidden className="shrink-0">
                ·
              </span>
              <span className="min-w-0 flex-1">
                <LeaderStatusLine status={status} parts={FOOT_PARTS[state]} />
              </span>
            </span>
          ) : (
            <span className="truncate">{word}</span>
          )}
        </span>
        {state === "unseen" ? (
          <Button size="sm" variant="ghost" onClick={onEnlarge}>
            看结果
          </Button>
        ) : null}
      </div>

      {ask ? <TileAsk ask={ask} onOpen={onEnlarge} /> : null}

      {session.ended ? null : (
        <div className="flex shrink-0 flex-col gap-1 border-t border-border px-2 py-1.5">
          <TileInput session={session} onStop={stop} onSaid={setSaid} />
          {said ? (
            said.tone === "done" ? (
              <p className="px-1 text-xs text-secondary">{said.text}</p>
            ) : (
              <Notice tone="error" onDismiss={() => setSaid(null)}>
                {said.text}
              </Notice>
            )
          ) : null}
        </div>
      )}
    </article>
  );
}

/**
 * A question inside a tile, as a band (no card inside a card): what it
 * asks, the command in full for a permission, then the answers. 1–9 pick
 * an answer while focus is on one of its buttons; a destructive permission has
 * no allow here and no key, only 进去看, which fills the wall with the
 * session where the whole card is (6.4).
 */
function TileAsk({ ask, onOpen }: { ask: Ask; onOpen: () => void }) {
  const { data, permission, destructive } = ask;
  const { state, send, dismiss } = useCardAnswer(data, ask.onAnswer);
  const [picked, setPicked] = useState<number | null>(null);
  const busy = state.kind === "busy";
  const done = state.kind === "done" ? state.word : undefined;
  const choices = data.answer.kind === "choose" ? data.answer.choices : [];
  const allow = data.answer.kind === "allow" && !destructive;

  const onKeyDown = (event: KeyboardEvent<HTMLElement>) => {
    if (event.metaKey || event.ctrlKey || event.altKey || event.nativeEvent.isComposing) return;
    if (event.target instanceof HTMLElement && event.target.closest("input, textarea")) return;
    const n = Number(event.key);
    if (!Number.isInteger(n) || n < 1 || n > 9 || busy || done) return;
    if (choices[n - 1]) {
      event.preventDefault();
      setPicked(n - 1);
      void send({ kind: "choose", index: n - 1 });
    } else if (n === 1 && allow) {
      event.preventDefault();
      void send({ kind: "allow" });
    }
  };

  return (
    <section
      data-ask={ask.session.id}
      aria-label={`${data.title}要你回答的事`}
      className="flex shrink-0 flex-col gap-1.5 border-t border-border bg-surface-sunken px-3 py-2"
    >
      {state.kind === "done" ? (
        <AnsweredLine text={state.line} />
      ) : (
        <>
          <p className="flex min-w-0 items-start gap-1.5 text-row text-text">
            <span aria-hidden className="pt-1">
              <StatusMark size="sm" state="asks" />
            </span>
            <span className="line-clamp-2 min-w-0 select-text">{permission ? `${permission.tool === "edit" ? "要改" : "要运行"}${permission.reason ? `：${permission.reason}` : ""}` : askLine(data)}</span>
          </p>
          {permission ? (
            <div className="rounded-sm bg-surface px-1.5 py-1">
              <code className="line-clamp-2 font-mono text-xs break-all text-text select-text">{permission.summary}</code>
            </div>
          ) : null}
          {destructive ? <p className="text-xs text-warning">这一步改不回来，进去看清楚再定</p> : null}
          <div className="flex flex-wrap items-center gap-1.5">
            {allow ? (
              <Button size="sm" data-answer="" busy={busy} done={done} aria-keyshortcuts="1" onKeyDown={onKeyDown} onClick={() => void send({ kind: "allow" })}>
                允许这一次
              </Button>
            ) : null}
            {choices.slice(0, 3).map((choice, index) => (
              <Button
                key={choice.label}
                size="sm"
                data-answer={index === 0 ? "" : undefined}
                aria-keyshortcuts={String(index + 1)}
                onKeyDown={onKeyDown}
                busy={busy && picked === index}
                done={done && picked === index ? done : undefined}
                disabled={(busy || Boolean(done)) && picked !== index}
                onClick={() => {
                  setPicked(index);
                  void send({ kind: "choose", index });
                }}
              >
                {choice.recommended ? `${choice.label} · 推荐` : choice.label}
              </Button>
            ))}
            <Button size="sm" variant="ghost" data-answer={!allow && choices.length === 0 ? "" : undefined} onKeyDown={onKeyDown} onClick={onOpen}>
              进去看
            </Button>
          </div>
        </>
      )}
      {state.kind === "failed" ? (
        <Notice tone="error" onDismiss={dismiss}>
          {state.text}
        </Notice>
      ) : null}
    </section>
  );
}

/** What a line sent from a tile did, said under it for 2 s. */
const SENT_WORDS: Record<Delivery | "idle", string> = {
  after_turn: "已排队，等这轮结束再发",
  steer: "已插进这一轮",
  idle: "已发出",
};

/**
 * A tile's one line. While it works: ↩ waits for the turn to end, ⌘↩
 * goes into this turn when the agent takes that (8.13), Esc stops the
 * turn and keeps the words. Idle: ↩ sends. Never while the input method
 * composes (3.6); a failure keeps the words (5.7).
 */
function TileInput({ session, onStop, onSaid }: { session: Session; onStop: () => void; onSaid: (said: { tone: "done" | "error"; text: string }) => void }) {
  const transport = useTransport();
  const announce = useAnnounce();
  const [value, setValue] = useState("");
  const [busy, setBusy] = useState(false);
  const composing = useRef(false);
  const compositionEndedAt = useRef(0);
  const name = nameOf(session);
  const working = session.attention === "working";
  const steer = working && session.caps.steer;

  const send = (now: boolean) => {
    const text = value.trim();
    if (!text || busy) return;
    const delivery: Delivery | undefined = working ? (now && steer ? "steer" : "after_turn") : undefined;
    setBusy(true);
    transport
      .send(session.id, text, delivery)
      .then(
        () => {
          setValue("");
          const words = SENT_WORDS[delivery ?? "idle"];
          onSaid({ tone: "done", text: words });
          announce(`${words}：${name}`);
        },
        (e: unknown) => onSaid({ tone: "error", text: `没发出去：${e instanceof Error ? e.message : String(e)}` }),
      )
      .finally(() => setBusy(false));
  };

  const placeholder = working ? (steer ? `插话：↩ 等这轮结束，${MOD_HINT}↩ 插进这一轮` : "插话：等这轮结束再发") : `发给「${name}」`;
  return (
    <div className="flex items-center gap-1 rounded-md border border-border bg-surface-sunken pl-2 focus-within:border-border-strong">
      <input
        type="text"
        value={value}
        aria-label={working ? `插话给「${name}」` : `发给「${name}」`}
        aria-keyshortcuts={steer ? `${MOD_ARIA}+Enter Escape` : undefined}
        placeholder={placeholder}
        onChange={(e) => setValue(e.target.value)}
        onCompositionStart={() => {
          composing.current = true;
        }}
        onCompositionEnd={() => {
          composing.current = false;
          compositionEndedAt.current = performance.now();
        }}
        onKeyDown={(event) => {
          const native = event.nativeEvent;
          const ime = native.isComposing || composing.current;
          if (event.key === "Escape" && !ime) {
            event.preventDefault();
            // Esc stops a running turn and leaves the words in the field (section 7).
            if (working && session.caps.interrupt) onStop();
            else event.currentTarget.blur();
            return;
          }
          const action = enterAction(
            {
              key: event.key,
              shiftKey: event.shiftKey,
              altKey: event.altKey,
              isComposing: native.isComposing,
              keyCode: event.keyCode,
              composing: composing.current,
              msSinceCompositionEnd: performance.now() - compositionEndedAt.current,
            },
            false,
          );
          if (!action) return;
          event.preventDefault();
          // The tile's own key for 「now」 is ⌘↩, not ⌥↩ (section 7).
          send(MOD(native));
        }}
        className="h-7 min-w-0 flex-1 bg-transparent text-xs text-text outline-none placeholder:text-tertiary"
      />
      <IconButton
        icon={SendIcon}
        size="sm"
        busy={busy}
        label={working ? "等这轮结束再发" : `发给「${name}」`}
        hint={steer ? `${MOD_HINT}↩ 插进这一轮` : undefined}
        onClick={() => send(false)}
      />
    </div>
  );
}
