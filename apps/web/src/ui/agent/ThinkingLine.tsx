import { useState } from "react";

import { duration, elapsed } from "@/model/format";

import { cn } from "../cn";
import { Elapsed } from "../Elapsed";
import { ForwardIcon } from "../icons";
import { OrbitSpinner } from "../OrbitSpinner";
import { ScrollArea } from "../ScrollArea";
import { FoldSection } from "./FoldPanel";
import { StatusMark } from "./StatusMark";

export type ThinkingLineProps =
  | {
      state: "live";
      /** Current rolling stage text, e.g. 「正在分析上下文」 or 「运行」. */
      stage: string;
      /** Optional monospace subject shown right after `stage` (path, command). */
      subject?: string;
      /** Step start timestamp (ms); renders ticking elapsed time when paired with `now`. */
      since?: number;
      /** Turn start timestamp (ms); past 60 s renders 「这一轮 N 分」 on the trailing edge. */
      turnStartedAt?: number;
      /** Reference clock (ms) for `<Elapsed>`. */
      now?: number;
    }
  | {
      state: "settled";
      /** Duration in seconds for 「思考了 N 秒」 (when <= 0 renders 「已思考」). */
      seconds?: number;
      /** Optional custom label override. */
      label?: string;
      /** Optional expandable thinking trace lines. */
      trace?: readonly string[];
      /** Initial expanded state for trace disclosure. Default false. */
      defaultOpen?: boolean;
      /** Controlled expanded state for trace disclosure. */
      open?: boolean;
      onOpenChange?: (open: boolean) => void;
    };

const turnTotal = (ms: number) => (ms >= 60_000 ? `这一轮 ${duration(ms)}` : "");

/**
 * Zero-jitter rolling label (design-system 6):
 * adjusts state synchronously during render on stage change so the browser
 * paints each roll-out/roll-in transition exactly once with no flash.
 */
function RollingStage({ text }: { text: string }) {
  const [roll, setRoll] = useState<{ current: string; leaving?: string; epoch: number }>({
    current: text,
    leaving: undefined,
    epoch: 0,
  });

  if (roll.current !== text) {
    setRoll({ current: text, leaving: roll.current, epoch: roll.epoch + 1 });
  }

  return (
    <span
      key={roll.epoch}
      data-leaving={roll.leaving}
      className="min-w-0 font-medium text-secondary motion-roll"
    >
      <span data-roll-current="" className="col-start-1 row-start-1 truncate">
        {roll.current}
      </span>
    </span>
  );
}

/**
 * Agent thinking indicator and settled trace (design-system 5.3, 6):
 * - `live`: reuses `OrbitSpinner` (`ui/orbit/engine.ts` with ember center dot) +
 *   zero-jitter rolling stage text + optional mono subject and ticking elapsed time.
 * - `settled`: 「思考了 N 秒」 with check mark; expands via `FoldSection` (`hiddenUntilFound`)
 *   into a `max-h-60` `ScrollArea` with edge fade inside a 1 px rail.
 */
export function ThinkingLine(props: ThinkingLineProps) {
  const [uncontrolledOpen, setUncontrolledOpen] = useState(
    props.state === "settled" ? Boolean(props.defaultOpen) : false,
  );

  if (props.state === "live") {
    const { stage, subject, since, turnStartedAt, now } = props;
    return (
      <div
        data-thinking-line="live"
        className="flex min-h-6 min-w-0 items-center gap-2 text-sm text-secondary"
      >
        <span className="inline-grid size-4 shrink-0 place-items-center">
          <OrbitSpinner size="sm" />
        </span>
        <span className="flex min-w-0 items-center gap-1.5">
          <RollingStage text={stage} />
          {subject ? (
            <span className="min-w-0 truncate font-mono text-xs text-secondary">{subject}</span>
          ) : null}
        </span>
        {since !== undefined && now !== undefined ? (
          <span className="shrink-0 text-xs text-tertiary tabular-nums">
            · <Elapsed since={since} now={now} format={elapsed} />
          </span>
        ) : null}
        {turnStartedAt !== undefined && now !== undefined ? (
          <span className="ml-auto shrink-0 text-xs text-tertiary tabular-nums">
            <Elapsed since={turnStartedAt} now={now} every="minute" format={turnTotal} />
          </span>
        ) : null}
      </div>
    );
  }

  const { seconds, label, trace = [], open: controlledOpen, onOpenChange } = props;
  const isOpen = controlledOpen ?? uncontrolledOpen;
  const hasTrace = trace.length > 0;
  const text = label ?? (seconds !== undefined && seconds > 0 ? `思考了 ${seconds} 秒` : "已思考");

  const handleOpenChange = (next: boolean) => {
    if (controlledOpen === undefined) setUncontrolledOpen(next);
    onOpenChange?.(next);
  };

  if (!hasTrace) {
    return (
      <div data-thinking-line="settled" className="min-w-0">
        <div className="inline-flex min-h-ctl-xs max-w-full items-center gap-1.5 rounded-md px-1.5 py-1 text-sm font-medium text-secondary">
          <StatusMark state="done" />
          <span className="truncate tabular-nums">{text}</span>
        </div>
      </div>
    );
  }

  return (
    <div data-thinking-line="settled" className="min-w-0">
      <FoldSection
        open={isOpen}
        onOpenChange={handleOpenChange}
        trigger={
          <button
            type="button"
            className="inline-flex min-h-ctl-xs max-w-full cursor-pointer items-center gap-1.5 rounded-md px-1.5 py-1 text-left text-sm font-medium text-secondary transition-colors duration-fast outline-none hover:bg-hover hover:text-text active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
          >
            <StatusMark state="done" />
            <span className="truncate tabular-nums">{text}</span>
            <ForwardIcon
              aria-hidden
              className={cn(
                "size-3.5 shrink-0 text-tertiary transition-transform duration-fast ease-out",
                isOpen && "rotate-90",
              )}
            />
          </button>
        }
      >
        <div className="mt-1 ml-2 border-l border-border pl-3">
          <ScrollArea edgeFade fadeFrom="bg" aria-label="思考过程" viewportClassName="max-h-60">
            <div className="flex flex-col gap-1 py-1 text-sm text-secondary select-text">
              {trace.map((line, i) => (
                // oxlint-disable-next-line react/no-array-index-key -- trace lines are plain strings that may repeat
                <p key={`${i}:${line.slice(0, 24)}`} className="break-words whitespace-pre-wrap">
                  {line}
                </p>
              ))}
            </div>
          </ScrollArea>
        </div>
      </FoldSection>
    </div>
  );
}
