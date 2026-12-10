/**
 * Collapsible turn work trail (design-system 6).
 *
 * Hover icon-to-chevron swap and mono file-diff pills adapted from beautifului
 * (https://www.beautifului.dev, components/tool-chips.tsx; MIT License,
 * Copyright (c) 2026 Turbo). Auto-expanding error output with 220 px bottom mask
 * adapted from affectui (https://www.affectui.com, components/tool-call-card-clean.tsx;
 * MIT License, Copyright (c) 2026 Florian Höller (adfects)).
 */
import { useState, type ReactNode } from "react";

import { processSummary, relativeToCwd, STEP_VERB, turnFileEdits } from "@/model/process";
import type { Block, ToolCall, ToolKind } from "@/model/types";

import { Card, Tray } from "../Card";
import { cn } from "../cn";
import { CodeBlock } from "../CodeBlock";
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
import { Spinner } from "../Spinner";
import { Tooltip } from "../Tooltip";

export type ToolTrailKind = ToolKind;
export type ToolTrailStatus = "done" | "running" | "error";

export interface ToolTrailRow {
  id: string;
  kind: ToolTrailKind;
  /** Short verb, defaults to 「读」/「改」/「跑」/「搜」 etc. */
  verb?: string;
  /** Monospace command, path, or query shown inside the chip. */
  chip: string;
  /** Optional full path/command shown in Tooltip when truncated. */
  fullChip?: string;
  status?: ToolTrailStatus;
  /** Duration or live elapsed indicator (rendered in tabular-nums). */
  duration?: ReactNode;
  added?: number;
  removed?: number;
  /** Expandable output log (220 px max height with bottom fade; auto-opens on error). */
  detail?: string;
  /** Optional unified diff shown when expanded. */
  diff?: string;
  /** Override initial expanded state for this row. */
  defaultOpen?: boolean;
}

export interface ToolTrailFile {
  name: string;
  add: number;
  del: number;
}

export interface ToolTrailProps {
  /** Folded header text, e.g. 「已处理 1 分 12 秒 · 4 次工具调用」. */
  summary: ReactNode;
  /** Optional failed count displayed in danger tone on the header. */
  failedCount?: number;
  rows: readonly ToolTrailRow[];
  /** Optional footer file diff pills, e.g. `auth.go +34 −9`. */
  files?: readonly ToolTrailFile[];
  /** Additional hidden files count rendered as 「还有 N 个」 pill. */
  moreFiles?: number;
  /** Initial open state. Auto-opens if any row has `status === "error"` unless explicitly set. */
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

/** Map a `ToolCall` from `model/types.ts` to a `ToolTrailRow`. */
export function toolCallToTrailRow(call: ToolCall, cwd?: string): ToolTrailRow {
  const shown = call.summary ? relativeToCwd(call.summary, cwd) : "";
  const status: ToolTrailStatus = call.failed ? "error" : call.running ? "running" : "done";
  let durationText: string | undefined;
  if (!call.running && call.startedAt !== undefined && call.endedAt !== undefined && call.endedAt > call.startedAt) {
    const ms = call.endedAt - call.startedAt;
    durationText = ms < 1000 ? `${(ms / 1000).toFixed(1)}s` : `${(ms / 1000).toFixed(ms < 10_000 ? 1 : 0)}s`;
  }
  return {
    id: call.id,
    kind: call.kind,
    verb: COMPACT_VERB[call.kind],
    chip: shown || STEP_VERB[call.kind],
    fullChip: call.summary || undefined,
    status,
    duration: durationText,
    added: call.added,
    removed: call.removed,
    detail: call.output,
    diff: call.diff,
  };
}

/** Map finished-turn `Block[]` into `ToolTrailProps`. */
export function turnBlocksToToolTrail(
  blocks: readonly Block[],
  durationMs?: number,
  cwd?: string,
): ToolTrailProps {
  const { header, parts, failed } = processSummary(blocks, durationMs);
  const rows: ToolTrailRow[] = [];
  for (const block of blocks) {
    if (block.kind === "tools") {
      for (const call of block.calls) rows.push(toolCallToTrailRow(call, cwd));
    }
  }
  const edits = turnFileEdits(blocks);
  const maxPills = 3;
  const files: ToolTrailFile[] = edits.files.slice(0, maxPills).map((f) => ({
    name: relativeToCwd(f.path, cwd).split("/").at(-1) ?? f.path,
    add: f.added,
    del: f.removed,
  }));
  return {
    summary: parts.length > 0 ? `${header} · ${parts.join(" · ")}` : header,
    failedCount: failed,
    rows,
    files: files.length > 0 ? files : undefined,
    moreFiles: Math.max(0, edits.files.length - maxPills),
    defaultOpen: failed > 0,
  };
}

function TrailRowView({ row }: { row: ToolTrailRow }) {
  const status = row.status ?? "done";
  const hasDetail = Boolean(row.detail || row.diff);
  const [open, setOpen] = useState(
    row.defaultOpen !== undefined ? row.defaultOpen : status === "error" && hasDetail,
  );

  const IconGlyph = KIND_ICON[row.kind];
  const verb = row.verb ?? COMPACT_VERB[row.kind];

  const mainIcon =
    status === "running" ? (
      <Spinner size="sm" />
    ) : status === "error" ? (
      <AlertIcon aria-hidden className="size-3.5 text-danger" />
    ) : (
      <IconGlyph aria-hidden className="size-3.5 text-tertiary" />
    );

  const meta =
    status === "error" ? (
      <span className="inline-flex shrink-0 items-center gap-1 text-xs text-danger tabular-nums">
        <span>失败</span>
        {row.duration ? <span>· {row.duration}</span> : null}
      </span>
    ) : row.duration ? (
      <span className="shrink-0 text-xs text-tertiary tabular-nums">{row.duration}</span>
    ) : null;

  const chipNode = (
    <span className="inline-flex min-w-0 max-w-full items-center truncate rounded-sm border-hairline border-border bg-surface-sunken px-1.5 py-0.5 font-mono text-xs text-secondary">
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
      <span className="min-w-0 flex-1">
        {row.fullChip && row.fullChip !== row.chip && !hasDetail ? (
          <Tooltip label={row.fullChip}>{chipNode}</Tooltip>
        ) : (
          chipNode
        )}
      </span>
      {row.added || row.removed ? <DiffCounts added={row.added ?? 0} removed={row.removed ?? 0} /> : null}
      {meta}
    </>
  );

  return (
    <div data-trail-row={status} className="min-w-0">
      {hasDetail ? (
        <button
          type="button"
          aria-expanded={open}
          onClick={() => setOpen((v) => !v)}
          className="group/row flex min-h-ctl-md w-full min-w-0 cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-left transition-colors duration-instant ease-out outline-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
        >
          {inner}
        </button>
      ) : (
        <div className="flex min-h-ctl-md w-full min-w-0 items-center gap-2 rounded-md px-2 py-1 text-left">
          {inner}
        </div>
      )}
      {hasDetail ? (
        <div data-open={open ? "true" : "false"} className="motion-fold">
          <div className="min-h-0 overflow-hidden">
            <div className="my-1 mr-1.5 ml-4 flex flex-col gap-1.5 border-l border-border pl-3">
              {row.diff ? <CodeBlock kind="diff" code={row.diff} label={`${row.chip} 的改动`} /> : null}
              {row.detail ? (
                <div
                  className={cn(
                    "relative overflow-hidden rounded-md border-hairline",
                    status === "error"
                      ? "border-danger bg-danger-tint"
                      : "border-border bg-surface-sunken",
                  )}
                >
                  <pre className="m-0 max-h-55 overflow-y-auto px-3 py-2 pb-6 font-mono text-xs leading-4.5 whitespace-pre text-secondary select-text">
                    {row.detail}
                  </pre>
                  <div
                    aria-hidden
                    className={cn(
                      "pointer-events-none absolute inset-x-0 bottom-0 h-8 bg-linear-to-t to-transparent",
                      status === "error" ? "from-danger-tint" : "from-surface-sunken",
                    )}
                  />
                </div>
              ) : null}
            </div>
          </div>
        </div>
      ) : null}
    </div>
  );
}

/**
 * Collapsible tool-call trail for an agent turn (design-system 6):
 * folds to one summary line, expands into read/edit/run/search rows inside a
 * Tray+Card, auto-expands failed rows (220 px capped log with bottom fade),
 * and appends compact file-diff pills at the foot.
 */
export function ToolTrail({
  summary,
  failedCount = 0,
  rows,
  files,
  moreFiles = 0,
  defaultOpen,
  open: controlledOpen,
  onOpenChange,
  bare = false,
}: ToolTrailProps) {
  const hasError = failedCount > 0 || rows.some((r) => r.status === "error");
  const [uncontrolledOpen, setUncontrolledOpen] = useState(defaultOpen ?? hasError);
  const isOpen = controlledOpen ?? uncontrolledOpen;

  const toggle = () => {
    const next = !isOpen;
    if (controlledOpen === undefined) setUncontrolledOpen(next);
    onOpenChange?.(next);
  };

  const body = (
    <Card padding="none">
      <div className="flex flex-col gap-0.5 p-1.5">
        {rows.map((row) => (
          <TrailRowView key={row.id} row={row} />
        ))}
        {files && files.length > 0 ? (
          <div className="mt-1.5 flex flex-wrap items-center gap-1.5 border-t-hairline border-border px-2 pt-2 pb-0.5">
            {files.map((file) => (
              <span
                key={file.name}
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
      <button
        type="button"
        aria-expanded={isOpen}
        onClick={toggle}
        className="inline-flex min-h-ctl-sm max-w-full cursor-pointer items-center gap-1.5 rounded-md px-1.5 py-1 text-left text-sm font-medium text-secondary transition-colors duration-fast ease-out outline-none hover:bg-hover hover:text-text active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
      >
        <span className="inline-grid size-4 shrink-0 place-items-center">
          <ForwardIcon
            aria-hidden
            className={cn(
              "size-3.5 text-tertiary transition-transform duration-fast ease-out",
              isOpen && "rotate-90",
            )}
          />
        </span>
        <span className="min-w-0 truncate tabular-nums">{summary}</span>
        {failedCount > 0 ? (
          <span className="inline-flex shrink-0 items-center gap-1 text-xs text-danger tabular-nums">
            <AlertIcon aria-hidden className="size-3.5 text-danger" />
            <span>{failedCount} 个出错</span>
          </span>
        ) : null}
      </button>
      <div data-open={isOpen ? "true" : "false"} className="motion-fold">
        <div className="min-h-0 overflow-hidden">
          <div className="mt-1.5">{bare ? body : <Tray>{body}</Tray>}</div>
        </div>
      </div>
    </div>
  );
}
