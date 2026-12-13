import { useState } from "react";

import { cn } from "../cn";

export type RhythmKind = "think" | "read" | "run" | "edit" | "error";

export interface RhythmBar {
  id?: string;
  kind: RhythmKind;
  /** Optional step description shown in the caption readout on pointer hover. */
  label?: string;
  /** Highlight the trailing active step in ember. */
  live?: boolean;
}

export interface RhythmProps {
  bars: readonly RhythmBar[];
  /** Default caption next to the strip. Defaults to 「近 10 分钟活动」. */
  caption?: string;
  /** `sm` (compact, ~80-96×18 px) for list rows; `lg` (160×26 px) for desktop overview cards. */
  size?: "sm" | "lg";
  /** Hide the text caption beside the strip. */
  hideCaption?: boolean;
  /** Plain bars without sunken background or border (task cards & folded turns, layout 13.4/13.5). */
  plain?: boolean;
}

const DEFAULT_LABEL: Record<RhythmKind, string> = {
  think: "思考",
  read: "读文件",
  run: "跑命令",
  edit: "改文件",
  error: "失败",
};

const SM_HEIGHT: Record<RhythmKind, string> = {
  think: "h-1",
  read: "h-2",
  run: "h-2.5",
  edit: "h-3.5",
  error: "h-3.5",
};

const LG_HEIGHT: Record<RhythmKind, string> = {
  think: "h-1.5",
  read: "h-2.5",
  run: "h-4",
  edit: "h-5",
  error: "h-5",
};

function barColor(bar: RhythmBar): string {
  if (bar.live) return "bg-ember";
  switch (bar.kind) {
    case "error":
      return "bg-danger";
    case "edit":
      return "bg-ink";
    case "run":
      return "bg-secondary";
    case "read":
      return "bg-tertiary";
    case "think":
      return "bg-border-strong";
  }
}

/**
 * Work-rhythm micro-bar strip (design-system 6):
 * encodes the last ~10 minutes of steps across 4 height tiers
 * (think / read / run / edit), with ember for the live tail and red only for errors.
 */
export function Rhythm({
  bars,
  caption = "近 10 分钟活动",
  size = "sm",
  hideCaption = false,
  plain = false,
}: RhythmProps) {
  const [hoveredTip, setHoveredTip] = useState<string | null>(null);
  const isLg = size === "lg";
  const heights = isLg ? LG_HEIGHT : SM_HEIGHT;

  return (
    <div
      data-rhythm={size}
      data-rhythm-plain={plain ? "" : undefined}
      onPointerLeave={() => setHoveredTip(null)}
      className="inline-flex max-w-full flex-wrap items-center gap-2"
    >
      <div
        aria-hidden={!hideCaption}
        className={cn(
          "inline-flex shrink-0 items-end justify-end overflow-hidden gap-0.5",
          plain
            ? isLg
              ? "h-5 max-w-40"
              : "h-3.5 max-w-24"
            : cn(
                "border-hairline border-border bg-surface-sunken",
                isLg
                  ? "h-6.5 w-40 max-w-full rounded-md px-1.5 py-1"
                  : "h-4.5 min-w-20 max-w-24 rounded-sm px-1.5 py-0.5",
              ),
        )}
      >
        {bars.map((bar, idx) => {
          const tip = bar.label ?? DEFAULT_LABEL[bar.kind];
          return (
            <span
              // oxlint-disable-next-line react/no-array-index-key -- chronological bar sequence
              key={bar.id ?? `${idx}:${bar.kind}`}
              aria-hidden
              data-rhythm-kind={bar.kind}
              data-live={bar.live ? "true" : undefined}
              onPointerEnter={() => setHoveredTip(tip)}
              className={cn(
                "shrink-0 origin-bottom rounded-full transition-transform duration-fast ease-out hover:scale-y-110",
                isLg ? "w-1" : "w-0.75",
                heights[bar.kind],
                barColor(bar),
              )}
            />
          );
        })}
      </div>
      {hideCaption ? (
        <span className="sr-only">{caption}</span>
      ) : (
        <span className="truncate text-xs text-secondary whitespace-nowrap">
          {hoveredTip ?? caption}
        </span>
      )}
    </div>
  );
}
