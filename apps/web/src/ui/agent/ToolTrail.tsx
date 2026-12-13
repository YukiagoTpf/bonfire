/**
 * Collapsible turn work trail (design-system 6).
 *
 * Hover icon-to-chevron swap and mono file-diff pills adapted from beautifului
 * (https://github.com/TurboKach/ai-native-react-components, components/tool-chips.tsx;
 * MIT License, Copyright (c) 2026 Turbo). Auto-expanding error output with 220 px
 * bottom mask adapted from affectui (https://github.com/flohoeller/affectui,
 * components/tool-call-card-clean.tsx; MIT License,
 * Copyright (c) 2026 Florian Höller (adfects)).
 */
import { useLayoutEffect, useRef, useState, type ReactNode } from "react";

import { elapsed } from "@/model/format";
import {
  batchToolCalls,
  processSummary,
  relativeToCwd,
  STEP_VERB,
  stepTime,
  turnFileEdits,
  type BatchFamily,
  type ProcessCountChip,
} from "@/model/process";
import type { Block, ToolCall, ToolKind } from "@/model/types";

import { Card, Tray } from "../Card";
import { cn } from "../cn";
import { CodeBlock } from "../CodeBlock";
import { Elapsed } from "../Elapsed";
import {
  AlertIcon,
  EditFileIcon,
  ForwardIcon,
  ReadFileIcon,
  SearchIcon,
  SubagentIcon,
  TerminalIcon,
  TodoIcon,
  ToolIcon,
  WebIcon,
  type Icon,
} from "../icons";
import { IconButton } from "../IconButton";
import { Spinner } from "../Spinner";
import { Tooltip } from "../Tooltip";
import { copyIconProps, useCopy } from "../useCopy";
import { FoldSection } from "./FoldPanel";
import { Rhythm, type RhythmBar } from "./Rhythm";

export type ToolTrailKind = ToolKind;
export type ToolTrailStatus = "done" | "running" | "error";

export interface ToolTrailRow {
  id: string;
  kind: ToolTrailKind;
  /** Short verb, defaults to 「读」/「改」/「跑」/「搜」 etc. */
  verb?: string;
  /** Monospace command, path, or query shown inside the chip. */
  chip: string;
  /** Optional full path/command shown in Tooltip and in expanded run boxes. */
  fullChip?: string;
  status?: ToolTrailStatus;
  /** Duration or live elapsed indicator (rendered in tabular-nums). */
  duration?: ReactNode;
  /** Start timestamp (ms) for live 「在跑 · N 秒」 ticking on running rows. */
  startedAt?: number;
  /** Reference clock (ms) paired with `startedAt`. */
  now?: number;
  added?: number;
  removed?: number;
  /** Expandable output log (220 px max height with bottom fade; auto-opens on error or live stream). */
  detail?: string;
  /** Optional unified diff shown when expanded. */
  diff?: string;
  /** Override initial expanded state for this row. */
  defaultOpen?: boolean;
}

export interface ToolTrailBatch {
  id: string;
  family: BatchFamily;
  label: string;
  rows: readonly ToolTrailRow[];
  added?: number;
  removed?: number;
  failed?: number;
  running?: boolean;
  duration?: string;
  defaultOpen?: boolean;
}

export type ToolTrailEntry =
  | { entryKind: "row"; row: ToolTrailRow }
  | { entryKind: "batch"; batch: ToolTrailBatch };

export interface ToolTrailFile {
  /** Stable unique identifier (defaults to `path ?? name`). */
  id?: string;
  /** Full or relative path used to disambiguate files with identical basenames. */
  path?: string;
  name: string;
  add: number;
  del: number;
}

export interface ToolTrailProps {
  /** Folded header text, e.g. 「已处理 1 分 12 秒 · 4 次工具调用」. */
  summary: ReactNode;
  /** Compact header prefix (「已处理 1 分 12 秒」) paired with `chips` and `rhythm` (layout 13.5). */
  header?: string;
  /** Compact icon + count chips rendered beside `header` with hover tooltips. */
  chips?: readonly ProcessCountChip[];
  /** Micro-rhythm strip rendered at the tail of the folded turn row. */
  rhythm?: readonly RhythmBar[];
  /** Optional failed count displayed in danger tone on the header. */
  failedCount?: number;
  /** Flat tool rows (used when not supplying batched `entries` or custom `children`). */
  rows?: readonly ToolTrailRow[];
  /** Batched tool entries produced by `turnBlocksToToolTrail` (`batchToolCalls`). */
  entries?: readonly ToolTrailEntry[];
  /** Optional custom content rendered inside the Card (used by mixed-block `ProcessFold` turns). */
  children?: ReactNode;
  /** Optional footer file diff pills, e.g. `auth.go +34 −9`. */
  files?: readonly ToolTrailFile[];
  /** Additional hidden files count rendered as 「还有 N 个」 pill. */
  moreFiles?: number;
  /** Open the last batch entry by default while the turn is active (matching `ToolsBlockView.activeBatchOpen`). */
  activeBatchOpen?: boolean;
  /** Initial open state. Auto-opens if any row/batch has an error unless explicitly set. */
  defaultOpen?: boolean;
  /** Controlled open state. */
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  /** Omit the outer Tray wrapper when already inside a card/container. */
  bare?: boolean;
}

const KIND_ICON: Record<ToolKind, Icon> = {
  read: ReadFileIcon,
  edit: EditFileIcon,
  run: TerminalIcon,
  search: SearchIcon,
  web: WebIcon,
  agent: SubagentIcon,
  tasks: TodoIcon,
  other: ToolIcon,
};

const FAMILY_ICON: Record<BatchFamily, Icon> = {
  explore: ReadFileIcon,
  run: TerminalIcon,
  edit: EditFileIcon,
};

const COMPACT_VERB: Record<ToolKind, string> = {
  read: "读",
  edit: "改",
  run: "跑",
  search: "搜",
  web: "查",
  agent: "派",
  tasks: "待办",
  other: STEP_VERB.other,
};

/** `+N −M` diff counts with zero values dimmed in tertiary (design-system 3.4, 6). */
export function DiffCounts({
  added,
  removed,
  omitZeroDel = false,
}: {
  added: number;
  removed: number;
  omitZeroDel?: boolean;
}) {
  if (!added && !removed) return null;
  return (
    <span className="inline-flex shrink-0 items-center gap-1 text-xs tabular-nums">
      <span className={added > 0 ? "text-diff-added" : "text-tertiary"}>+{added}</span>
      {!omitZeroDel || removed > 0 ? (
        <span className={removed > 0 ? "text-diff-removed" : "text-tertiary"}>−{removed}</span>
      ) : null}
    </span>
  );
}

/** Map a `ToolCall` from `model/types.ts` to a `ToolTrailRow` using Chinese `stepTime`. */
export function toolCallToTrailRow(
  call: ToolCall,
  cwd?: string,
  now?: number,
): ToolTrailRow {
  const shown = call.summary ? relativeToCwd(call.summary, cwd) : "";
  const status: ToolTrailStatus = call.failed ? "error" : call.running ? "running" : "done";
  const took =
    !call.running && call.startedAt !== undefined && call.endedAt !== undefined
      ? stepTime(call.endedAt - call.startedAt)
      : "";
  return {
    id: call.id,
    kind: call.kind,
    verb: COMPACT_VERB[call.kind],
    chip: shown || STEP_VERB[call.kind],
    fullChip: call.summary || undefined,
    status,
    duration: took || undefined,
    startedAt: call.running ? call.startedAt : undefined,
    now,
    added: call.added,
    removed: call.removed,
    detail: call.output,
    diff: call.diff,
  };
}

function blocksToRhythm(blocks: readonly Block[]): RhythmBar[] {
  const bars: RhythmBar[] = [];
  for (const block of blocks) {
    if (block.kind === "thinking") {
      bars.push({ id: block.id, kind: "think" });
    } else if (block.kind === "tools") {
      for (const call of block.calls) {
        const kind = call.failed
          ? "error"
          : call.kind === "edit"
            ? "edit"
            : call.kind === "run"
              ? "run"
              : "read";
        bars.push({ id: call.id, kind, label: call.summary || STEP_VERB[call.kind] });
      }
    } else if (block.kind === "subagent") {
      bars.push({ id: block.id, kind: block.state === "failed" ? "error" : "run", label: block.name });
    }
  }
  return bars.slice(-16);
}

/** Map finished-turn `Block[]` into batched `ToolTrailProps` (preserving `batchToolCalls`). */
export function turnBlocksToToolTrail(
  blocks: readonly Block[],
  durationMs?: number,
  cwd?: string,
  now?: number,
  opts?: { activeBatchOpen?: boolean },
): ToolTrailProps {
  const { header, parts, chips, failed } = processSummary(blocks, durationMs);
  const allCalls: ToolCall[] = [];
  for (const block of blocks) {
    if (block.kind === "tools") allCalls.push(...block.calls);
  }
  const groups = batchToolCalls(allCalls);
  const entries: ToolTrailEntry[] = groups.map((group) =>
    group.kind === "single"
      ? { entryKind: "row", row: toolCallToTrailRow(group.call, cwd, now) }
      : {
          entryKind: "batch",
          batch: {
            id: group.id,
            family: group.family,
            label: group.label,
            rows: group.calls.map((c) => toolCallToTrailRow(c, cwd, now)),
            added: group.added,
            removed: group.removed,
            failed: group.failed,
            running: group.running,
            duration: !group.running ? stepTime(group.ms) || undefined : undefined,
          },
        },
  );
  const edits = turnFileEdits(blocks);
  const maxPills = 3;
  const files: ToolTrailFile[] = edits.files.slice(0, maxPills).map((f) => ({
    id: f.id,
    path: f.path,
    name: relativeToCwd(f.path, cwd).split("/").at(-1) ?? f.path,
    add: f.added,
    del: f.removed,
  }));
  const rhythm = blocksToRhythm(blocks);
  return {
    summary: parts.length > 0 ? `${header} · ${parts.join(" · ")}` : header,
    header,
    chips: chips.length > 0 ? chips : undefined,
    rhythm: rhythm.length > 0 ? rhythm : undefined,
    failedCount: failed,
    entries,
    files: files.length > 0 ? files : undefined,
    moreFiles: Math.max(0, edits.files.length - maxPills),
    activeBatchOpen: opts?.activeBatchOpen,
    defaultOpen: failed > 0,
  };
}

/** Pin scrollable output to tail while streaming. */
function useTailScroll(content: string | undefined, follow: boolean) {
  const viewportRef = useRef<HTMLElement | null>(null);
  const stickToBottom = useRef(true);

  const onScroll = () => {
    const el = viewportRef.current;
    if (!el) return;
    stickToBottom.current = el.scrollHeight - el.scrollTop - el.clientHeight <= 8;
  };

  useLayoutEffect(() => {
    const el = viewportRef.current;
    if (!el || content === undefined) return;
    if (follow && stickToBottom.current) {
      el.scrollTop = el.scrollHeight;
    }
  }, [content, follow]);

  return { viewportRef, onScroll };
}

function TrailOutputBox({
  command,
  output,
  status,
  label,
}: {
  command?: string;
  output?: string;
  status: ToolTrailStatus;
  label: string;
}) {
  const [cmdOpen, setCmdOpen] = useState(false);
  const { state, copy } = useCopy();
  const running = status === "running";
  const isError = status === "error";
  const { viewportRef, onScroll } = useTailScroll(output, running);
  const copySource = output || command || "";
  const longCmd = Boolean(command && (command.split("\n").length > 3 || command.length > 168));

  const copyButton = copySource ? (
    <IconButton
      {...copyIconProps(state, `复制${label}`)}
      size="sm"
      shape="round"
      variant="ghost"
      insetFocus
      onClick={() => void copy(copySource)}
    />
  ) : null;

  return (
    <div
      className={cn(
        "group/run relative overflow-hidden rounded-md",
        isError ? "surface-error-log" : "border-hairline border-border bg-surface-sunken",
      )}
    >
      <div className={cn("relative", copyButton && "flex items-start")}>
        <section
          ref={viewportRef}
          onScroll={onScroll}
          aria-label={label}
          className="max-h-55 min-w-0 flex-1 overflow-y-auto px-3 py-2 pb-6 font-mono text-xs leading-4.5 outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
        >
          {command ? (
            <div>
              <p
                className={cn(
                  "break-words whitespace-pre-wrap text-text select-text",
                  longCmd && !cmdOpen && "line-clamp-3",
                )}
              >
                <span aria-hidden className="text-tertiary select-none">
                  ${" "}
                </span>
                {command}
              </p>
              {longCmd ? (
                <button
                  type="button"
                  aria-expanded={cmdOpen}
                  onClick={() => setCmdOpen((v) => !v)}
                  className="mt-0.5 cursor-pointer rounded-xs font-sans text-xs text-secondary underline decoration-border-strong underline-offset-2 outline-none hover:text-text focus-visible:ring-2 focus-visible:ring-focus/45"
                >
                  {cmdOpen ? "收起命令" : "展开命令"}
                </button>
              ) : null}
            </div>
          ) : null}
          {output ? (
            <pre
              className={cn(
                "m-0 font-mono break-words whitespace-pre-wrap text-secondary select-text",
                command && "mt-1.5",
              )}
            >
              {output}
            </pre>
          ) : null}
        </section>
        {copyButton ? (
          <span
            className={cn(
              "relative z-20 mt-1 mr-1 shrink-0 font-sans opacity-0 transition-opacity duration-fast group-hover/run:opacity-100 group-focus-within/run:opacity-100 pointer-coarse:opacity-100",
              state !== "idle" && "opacity-100",
            )}
          >
            {copyButton}
          </span>
        ) : null}
      </div>
      <div
        aria-hidden
        className={cn(
          "pointer-events-none absolute inset-x-0 bottom-0 h-8",
          isError ? "fade-error-log" : "bg-linear-to-t from-surface-sunken to-transparent",
        )}
      />
    </div>
  );
}

function TrailRowView({ row }: { row: ToolTrailRow }) {
  const status = row.status ?? "done";
  const hasDetail = Boolean(row.detail || row.diff);
  const autoOpen = (status === "error" || status === "running") && hasDetail;
  const [chosen, setChosen] = useState<boolean | undefined>(row.defaultOpen);
  const open = hasDetail && (chosen ?? autoOpen);

  const IconGlyph = KIND_ICON[row.kind];
  const verb = row.verb ?? COMPACT_VERB[row.kind];
  const tooltipLabel = row.fullChip ?? (row.chip || undefined);

  const mainIcon =
    status === "running" ? (
      <Spinner size="sm" />
    ) : status === "error" ? (
      <AlertIcon aria-hidden className="size-3.5 text-danger" />
    ) : (
      <IconGlyph aria-hidden className="size-3.5 text-tertiary" />
    );

  const meta =
    status === "running" ? (
      <span className="shrink-0 text-xs text-secondary tabular-nums">
        工作中
        {row.startedAt !== undefined && row.now !== undefined ? (
          <>
            {" "}
            · <Elapsed since={row.startedAt} now={row.now} format={elapsed} />
          </>
        ) : row.duration ? (
          <> · {row.duration}</>
        ) : null}
      </span>
    ) : status === "error" ? (
      <span className="inline-flex shrink-0 items-center gap-1 text-xs text-danger tabular-nums">
        <span>失败</span>
        {row.duration ? <span>· {row.duration}</span> : null}
      </span>
    ) : row.duration ? (
      <span className="shrink-0 text-xs text-tertiary tabular-nums">{row.duration}</span>
    ) : null;

  const chipNode = (
    <span className="block max-w-full truncate rounded-sm border-hairline border-border bg-surface-sunken px-1.5 py-0.5 font-mono text-xs text-secondary">
      {row.chip}
    </span>
  );

  const inner = (
    <>
      <span className="relative inline-grid size-4 shrink-0 place-items-center">
        <span
          className={cn(
            "inline-grid place-items-center transition-opacity duration-instant ease-out",
            hasDetail && "group-hover/row:opacity-0",
            hasDetail && open && "opacity-0",
          )}
        >
          {mainIcon}
        </span>
        {hasDetail ? (
          <span
            className={cn(
              "absolute inset-0 inline-grid place-items-center opacity-0 transition-[opacity,transform] duration-fast ease-out group-hover/row:opacity-100",
              open && "rotate-90 opacity-100",
            )}
          >
            <ForwardIcon aria-hidden className="size-3.5 text-tertiary" />
          </span>
        ) : null}
      </span>
      <span className="shrink-0 text-sm font-medium text-text">{verb}</span>
      <span className="flex min-w-0 flex-1">
        {!hasDetail && tooltipLabel ? <Tooltip label={tooltipLabel}>{chipNode}</Tooltip> : chipNode}
      </span>
      {row.added || row.removed ? <DiffCounts added={row.added ?? 0} removed={row.removed ?? 0} /> : null}
      {meta}
    </>
  );

  if (!hasDetail) {
    return (
      <div data-trail-row={status} data-tool-call-id={row.id} className="min-w-0">
        <div className="flex min-h-ctl-md w-full min-w-0 items-center gap-2 rounded-md px-2 py-1 text-left">
          {inner}
        </div>
      </div>
    );
  }

  const button = (
    <button
      type="button"
      className="group/row flex min-h-ctl-md w-full min-w-0 cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-left transition-colors duration-instant ease-out outline-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
    >
      {inner}
    </button>
  );

  const commandText = row.kind === "run" ? (row.fullChip ?? row.chip) : undefined;
  const outputLabel = `${row.fullChip ?? row.chip} 的输出`;

  return (
    <div data-trail-row={status} data-tool-call-id={row.id} className="min-w-0">
      <FoldSection
        open={open}
        onOpenChange={setChosen}
        lazy
        tooltip={tooltipLabel}
        trigger={button}
      >
        <div className="my-1 mr-1.5 ml-4 flex flex-col gap-1.5 border-l border-border pl-3">
          {row.diff ? <CodeBlock kind="diff" code={row.diff} label={`${row.chip} 的改动`} /> : null}
          {row.detail ? (
            <TrailOutputBox
              command={commandText}
              output={row.detail}
              status={status}
              label={outputLabel}
            />
          ) : null}
        </div>
      </FoldSection>
    </div>
  );
}

function TrailBatchView({ batch, defaultOpen = false }: { batch: ToolTrailBatch; defaultOpen?: boolean }) {
  const [chosen, setChosen] = useState<boolean | undefined>(undefined);
  const open = chosen ?? (defaultOpen || Boolean(batch.defaultOpen) || (batch.failed ?? 0) > 0);
  const IconGlyph = FAMILY_ICON[batch.family];

  return (
    <div data-trail-batch={batch.family} className="min-w-0">
      <FoldSection
        open={open}
        onOpenChange={setChosen}
        trigger={
          <button
            type="button"
            className="flex min-h-ctl-md w-full min-w-0 cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-left transition-colors duration-instant ease-out outline-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
          >
            <span className="inline-grid size-4 shrink-0 place-items-center">
              <ForwardIcon
                aria-hidden
                className={cn(
                  "size-3.5 text-tertiary transition-transform duration-fast ease-out",
                  open && "rotate-90",
                )}
              />
            </span>
            <span className="inline-grid size-4 shrink-0 place-items-center">
              <IconGlyph aria-hidden className="size-3.5 text-tertiary" />
            </span>
            <span className="min-w-0 flex-1 truncate text-xs text-secondary">{batch.label}</span>
            {batch.family === "edit" && (batch.added || batch.removed) ? (
              <DiffCounts added={batch.added ?? 0} removed={batch.removed ?? 0} />
            ) : null}
            {batch.duration ? (
              <span className="shrink-0 text-xs text-tertiary tabular-nums">{batch.duration}</span>
            ) : null}
            {!open && batch.running ? (
              <span className="shrink-0 text-xs text-secondary">工作中</span>
            ) : null}
            {(batch.failed ?? 0) > 0 ? (
              <span className="inline-flex shrink-0 items-center gap-1 text-xs text-danger tabular-nums">
                <AlertIcon aria-hidden className="size-3.5 shrink-0 text-danger" />
                <span>{batch.failed} 个出错</span>
              </span>
            ) : null}
          </button>
        }
      >
        <div className="my-1 ml-4 flex flex-col gap-0.5 border-l border-border pl-3">
          {batch.rows.map((row) => (
            <TrailRowView key={row.id} row={row} />
          ))}
        </div>
      </FoldSection>
    </div>
  );
}

/**
 * Collapsible tool-call trail for an agent turn (design-system 6):
 * folds to one summary line using Base UI `Collapsible` (`hiddenUntilFound`),
 * expands into batched/single read/edit/run/search rows inside a Tray+Card,
 * auto-expands failed or live-streaming rows (220 px capped log with copy &
 * command toggle), and appends unique-keyed file-diff pills at the foot.
 */
export function ToolTrail({
  summary,
  header,
  chips,
  rhythm,
  failedCount = 0,
  rows,
  entries,
  children,
  files,
  moreFiles = 0,
  activeBatchOpen = false,
  defaultOpen,
  open: controlledOpen,
  onOpenChange,
  bare = false,
}: ToolTrailProps) {
  const hasError =
    failedCount > 0 ||
    Boolean(rows?.some((r) => r.status === "error")) ||
    Boolean(
      entries?.some((e) =>
        e.entryKind === "row" ? e.row.status === "error" : (e.batch.failed ?? 0) > 0,
      ),
    );
  const [chosen, setChosen] = useState<boolean | undefined>(undefined);
  const isOpen = controlledOpen ?? chosen ?? (defaultOpen ?? hasError);

  const handleOpenChange = (next: boolean) => {
    if (controlledOpen === undefined) setChosen(next);
    onOpenChange?.(next);
  };

  const body = (
    <Card padding="none">
      <div className="flex flex-col gap-0.5 p-1.5">
        {children}
        {entries
          ? entries.map((entry, index) =>
              entry.entryKind === "row" ? (
                <TrailRowView key={entry.row.id} row={entry.row} />
              ) : (
                <TrailBatchView
                  key={entry.batch.id}
                  batch={entry.batch}
                  defaultOpen={activeBatchOpen && index === entries.length - 1}
                />
              ),
            )
          : rows?.map((row) => <TrailRowView key={row.id} row={row} />)}
        {files && files.length > 0 ? (
          <div data-trail-files="" className="mt-1.5 flex flex-wrap items-center gap-1.5 border-t-hairline border-border px-2 pt-2 pb-0.5">
            {files.map((file) => (
              <span
                key={file.id ?? file.path ?? file.name}
                className="inline-flex min-h-6 max-w-full items-center gap-1.5 rounded-sm border-hairline border-border bg-surface px-2 py-0.5 text-xs shadow-xs"
              >
                <span className="truncate font-mono text-text">{file.name}</span>
                <DiffCounts added={file.add} removed={file.del} omitZeroDel />
              </span>
            ))}
            {moreFiles > 0 ? (
              <span className="inline-flex min-h-6 items-center rounded-sm bg-surface-sunken px-2 py-0.5 text-xs text-secondary tabular-nums">
                还有 {moreFiles} 个
              </span>
            ) : null}
          </div>
        ) : null}
      </div>
    </Card>
  );

  return (
    <div data-tool-trail="" className="min-w-0">
      <FoldSection
        open={isOpen}
        onOpenChange={handleOpenChange}
        trigger={
          <button
            type="button"
            className="inline-flex min-h-ctl-sm max-w-full cursor-pointer flex-wrap items-center gap-2 rounded-md px-1.5 py-1 text-left text-sm font-medium text-secondary transition-colors duration-fast ease-out outline-none hover:bg-hover hover:text-text active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
          >
            <span className="inline-grid size-4 shrink-0 place-items-center">
              <span
                className={cn(
                  "inline-flex transition-transform duration-fast ease-out",
                  isOpen && "rotate-90",
                )}
              >
                <ForwardIcon aria-hidden className="size-3.5 text-tertiary" />
              </span>
            </span>
            {header && chips && chips.length > 0 ? (
              <span className="inline-flex min-w-0 flex-wrap items-center gap-2 tabular-nums">
                <span className="shrink-0">{header}</span>
                {chips.map((chip) => {
                  const IconGlyph = KIND_ICON[chip.kind];
                  return (
                    <Tooltip key={chip.kind} label={chip.label}>
                      <span
                        aria-label={chip.label}
                        className="inline-flex shrink-0 items-center gap-1 text-xs font-normal text-secondary tabular-nums"
                      >
                        <IconGlyph aria-hidden className="size-3.5 text-tertiary" />
                        <span>{chip.count}</span>
                        {chip.kind === "edit" && (chip.added || chip.removed) ? (
                          <DiffCounts added={chip.added ?? 0} removed={chip.removed ?? 0} />
                        ) : null}
                      </span>
                    </Tooltip>
                  );
                })}
              </span>
            ) : (
              <span className="min-w-0 truncate tabular-nums">{summary}</span>
            )}
            {rhythm && rhythm.length > 0 ? <Rhythm size="sm" hideCaption plain bars={rhythm} /> : null}
            {failedCount > 0 ? (
              <span className="inline-flex shrink-0 items-center gap-1 text-xs text-danger tabular-nums">
                <AlertIcon aria-hidden className="size-3.5 text-danger" />
                <span>{failedCount} 个出错</span>
              </span>
            ) : null}
          </button>
        }
      >
        <div className="mt-1.5">{bare ? body : <Tray>{body}</Tray>}</div>
      </FoldSection>
    </div>
  );
}
