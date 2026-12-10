/**
 * Changed files list with expandable inline mini diff table (design-system 6).
 *
 * Inline diff table tint rows and compact file disclosure adapted from
 * beautifului (https://www.beautifului.dev, components/diff-table.tsx;
 * MIT License, Copyright (c) 2026 Turbo).
 */
import { useState } from "react";

import { relativeToCwd, type TurnChanges } from "@/model/process";

import { Card, Tray } from "../Card";
import { cn } from "../cn";
import { classifyDiffLines } from "../CodeBlock";
import { EditFileIcon, ForwardIcon } from "../icons";
import { Tooltip } from "../Tooltip";
import { DiffCounts } from "./ToolTrail";

export interface ChangeDiffLine {
  /** Line number shown in the left gutter (tabular-nums). */
  ln: string;
  type: "ctx" | "add" | "del";
  code: string;
}

export interface ChangeFileItem {
  id?: string;
  /** Display path (often relative to session `cwd`). */
  path: string;
  /** Optional full path for Tooltip when truncated. */
  fullPath?: string;
  added: number;
  removed: number;
  /** Optional raw unified diff string (parsed into hunk + mini diff lines automatically). */
  diff?: string;
  /** Optional pre-parsed hunk header, e.g. `@@ -78,6 +78,10 @@`. */
  hunk?: string;
  /** Optional pre-parsed diff lines. */
  lines?: readonly ChangeDiffLine[];
  /** Start expanded (only applies when diff/lines are present). */
  defaultOpen?: boolean;
}

export interface ChangesProps {
  /** Header title, defaults to 「改动 · N 个文件」. */
  title?: string;
  /** Optional override for total added lines (defaults to sum of `files`). */
  totalAdded?: number;
  /** Optional override for total removed lines (defaults to sum of `files`). */
  totalRemoved?: number;
  files: readonly ChangeFileItem[];
  /** Cap initially visible file rows and show a 「还有 N 个」 button to reveal the rest. */
  maxVisible?: number;
  /** Omit the outer Tray wrapper when already nested inside a card/panel. */
  bare?: boolean;
}

const HUNK_RE = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/u;

/** Parse a unified diff string into an optional hunk header and numbered `ChangeDiffLine[]`. */
export function parseUnifiedDiff(diff: string): { hunk?: string; lines: ChangeDiffLine[] } {
  const rawLines = diff.replace(/\n$/u, "").split("\n");
  const classified = classifyDiffLines(rawLines);
  let hunk: string | undefined;
  let oldLn = 1;
  let newLn = 1;
  const lines: ChangeDiffLine[] = [];

  for (const entry of classified) {
    if (entry.kind === "meta") continue;
    if (entry.kind === "hunk") {
      if (!hunk) hunk = entry.text;
      const m = HUNK_RE.exec(entry.text);
      if (m) {
        oldLn = Number.parseInt(m[1] ?? "1", 10);
        newLn = Number.parseInt(m[2] ?? "1", 10);
      }
      continue;
    }
    if (entry.kind === "added") {
      lines.push({ ln: String(newLn++), type: "add", code: entry.text.slice(1) });
    } else if (entry.kind === "removed") {
      lines.push({ ln: String(oldLn++), type: "del", code: entry.text.slice(1) });
    } else {
      const code = entry.text.startsWith(" ") ? entry.text.slice(1) : entry.text;
      lines.push({ ln: String(newLn++), type: "ctx", code });
      oldLn++;
    }
  }
  return { hunk, lines };
}

/** Map `TurnChanges` from `model/process.ts` to `ChangesProps`. */
export function turnChangesToProps(
  changes: TurnChanges,
  cwd?: string,
  opts?: { title?: string; maxVisible?: number; bare?: boolean },
): ChangesProps {
  return {
    title: opts?.title ?? `改了 ${changes.files.length} 个文件`,
    totalAdded: changes.added,
    totalRemoved: changes.removed,
    maxVisible: opts?.maxVisible,
    bare: opts?.bare,
    files: changes.files.map((f) => ({
      id: f.id,
      path: relativeToCwd(f.path, cwd),
      fullPath: f.path,
      added: f.added,
      removed: f.removed,
      diff: f.diff,
    })),
  };
}

function ChangeRow({ file, isLast }: { file: ChangeFileItem; isLast: boolean }) {
  const parsed = file.lines ? { hunk: file.hunk, lines: file.lines } : file.diff ? parseUnifiedDiff(file.diff) : null;
  const hasDiff = Boolean(parsed && parsed.lines.length > 0);
  const [open, setOpen] = useState(Boolean(file.defaultOpen) && hasDiff);
  const tooltipPath = file.fullPath ?? file.path;

  const pathSpan = (
    <span dir="rtl" className={cn("min-w-0 flex-1 truncate text-left font-mono text-xs text-text", !hasDiff && "select-text")}>
      <bdi dir="ltr">{file.path}</bdi>
    </span>
  );

  const rowInner = (
    <>
      <span className="inline-grid size-4 shrink-0 place-items-center">
        {hasDiff ? (
          <ForwardIcon
            aria-hidden
            className={cn(
              "size-3.5 text-tertiary transition-transform duration-fast ease-out",
              open && "rotate-90",
            )}
          />
        ) : null}
      </span>
      {!hasDiff ? <Tooltip label={tooltipPath}>{pathSpan}</Tooltip> : pathSpan}
      <DiffCounts added={file.added} removed={file.removed} omitZeroDel />
    </>
  );

  const rowClass = cn(
    "flex min-h-ctl-md w-full min-w-0 items-center gap-2 px-3 py-1.5 text-left transition-colors duration-fast ease-out",
    (!isLast || open) && "border-b-hairline border-border",
  );

  return (
    <li data-change-row="" className="min-w-0">
      {hasDiff ? (
        <Tooltip label={tooltipPath}>
          <button
            type="button"
            aria-expanded={open}
            onClick={() => setOpen((v) => !v)}
            className={cn(
              rowClass,
              "cursor-pointer outline-none select-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
            )}
          >
            {rowInner}
          </button>
        </Tooltip>
      ) : (
        <div className={rowClass}>{rowInner}</div>
      )}
      {hasDiff && parsed ? (
        <div data-open={open ? "true" : "false"} className="motion-fold">
          <div className="min-h-0 overflow-hidden">
            <div
              className={cn(
                "overflow-x-auto bg-surface-sunken",
                !isLast && "border-b-hairline border-border",
              )}
            >
              {parsed.hunk ? (
                <div className="border-b-hairline border-border px-3 py-1 font-mono text-xs text-tertiary">
                  {parsed.hunk}
                </div>
              ) : null}
              <table className="w-full border-collapse text-xs leading-5">
                <tbody>
                  {parsed.lines.map((line, idx) => (
                    <tr
                      // oxlint-disable-next-line react/no-array-index-key -- diff lines repeat and position is identity
                      key={`${idx}:${line.ln}:${line.type}`}
                      className={cn(
                        line.type === "add" && "bg-diff-added-bg text-text",
                        line.type === "del" && "bg-diff-removed-bg text-secondary",
                        line.type === "ctx" && "text-secondary",
                      )}
                    >
                      <td className="w-9 px-2 py-0 text-right text-tertiary tabular-nums select-none">
                        {line.ln}
                      </td>
                      <td
                        aria-hidden
                        className={cn(
                          "w-4 px-1 py-0 text-center font-mono select-none",
                          line.type === "add" && "text-diff-added",
                          line.type === "del" && "text-diff-removed",
                          line.type === "ctx" && "text-tertiary",
                        )}
                      >
                        {line.type === "add" ? "+" : line.type === "del" ? "−" : " "}
                      </td>
                      <td
                        className={cn(
                          "px-2 py-0 font-mono whitespace-pre select-text",
                          line.type === "del" && "line-through",
                        )}
                      >
                        {line.code}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        </div>
      ) : null}
    </li>
  );
}

/**
 * File changes card with inline expandable mini diff table (design-system 6).
 */
export function Changes({
  title,
  totalAdded,
  totalRemoved,
  files,
  maxVisible,
  bare = false,
}: ChangesProps) {
  const [showAll, setShowAll] = useState(false);
  const added = totalAdded ?? files.reduce((s, f) => s + f.added, 0);
  const removed = totalRemoved ?? files.reduce((s, f) => s + f.removed, 0);
  const heading = title ?? `改动 · ${files.length} 个文件`;
  const visible = maxVisible !== undefined && !showAll ? files.slice(0, maxVisible) : files;
  const rest = files.length - visible.length;

  const card = (
    <Card padding="none">
      <div className="flex items-center justify-between gap-2 border-b-hairline border-border px-3 py-2">
        <span className="inline-flex min-w-0 items-center gap-2 text-sm font-medium text-text tabular-nums">
          <EditFileIcon aria-hidden className="size-4 shrink-0 text-tertiary" />
          <span className="truncate">{heading}</span>
        </span>
        <DiffCounts added={added} removed={removed} />
      </div>
      <ul className="flex flex-col">
        {visible.map((file, idx) => (
          <ChangeRow
            key={file.id ?? file.fullPath ?? file.path}
            file={file}
            isLast={idx === visible.length - 1 && rest === 0}
          />
        ))}
      </ul>
      {rest > 0 ? (
        <button
          type="button"
          onClick={() => setShowAll(true)}
          className="flex min-h-ctl-md w-full cursor-pointer items-center px-3 text-left text-xs text-secondary tabular-nums transition-colors duration-fast ease-out outline-none hover:bg-hover hover:text-text active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
        >
          还有 {rest} 个
        </button>
      ) : null}
    </Card>
  );

  return (
    <div data-changes="" className="min-w-0">
      {bare ? card : <Tray>{card}</Tray>}
    </div>
  );
}
