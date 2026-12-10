/**
 * Changed files list with expandable inline mini diff table (design-system 6).
 *
 * Inline diff table tint rows and compact file disclosure adapted from
 * beautifului (https://github.com/TurboKach/ai-native-react-components,
 * components/diff-table.tsx; MIT License, Copyright (c) 2026 Turbo).
 */
import { useMemo, useState } from "react";

import { relativeToCwd, type TurnChanges } from "@/model/process";

import { Card, Tray } from "../Card";
import { cn } from "../cn";
import { classifyDiffLines } from "../CodeBlock";
import { EditFileIcon, ForwardIcon } from "../icons";
import { IconButton } from "../IconButton";
import { Tooltip } from "../Tooltip";
import { TruncatedPath } from "../TruncatedText";
import { copyIconProps, useCopy } from "../useCopy";
import { FoldSection } from "./FoldPanel";
import { DiffCounts } from "./ToolTrail";

export interface ChangeDiffLine {
  /** Line number shown in the left gutter (empty when hunk headers omit numbers). */
  ln: string;
  type: "ctx" | "add" | "del" | "gap" | "hunk";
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
  /** Optional raw unified diff string (parsed into hunk + mini diff lines lazily on first open). */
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
  /** Use middle-ellipsis `TruncatedPath` for diff-less file rows (e.g. narrow inspector). */
  truncatePath?: boolean;
}

const HUNK_RE = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/u;
const DIFF_CAP_LINES = 16;

/**
 * Parse a unified diff string without inventing line numbers:
 * - Only emits line numbers when a numbered `@@ -old +new @@` hunk header supplies them.
 * - Preserves every bare `@@` gap marker as a visible `"gap"` row (`…`), and resets
 *   line numbering after bare gaps so joined edits never display fabricated numbers.
 * - Preserves subsequent numbered `@@` headers as inline `"hunk"` separator rows.
 */
export function parseUnifiedDiff(diff: string): {
  hunk?: string;
  lines: ChangeDiffLine[];
  hasLineNumbers: boolean;
} {
  const rawLines = diff.replace(/\n$/u, "").split("\n");
  const classified = classifyDiffLines(rawLines);
  let hunk: string | undefined;
  let oldLn: number | null = null;
  let newLn: number | null = null;
  let hasLineNumbers = false;
  const lines: ChangeDiffLine[] = [];

  for (const entry of classified) {
    if (entry.kind === "meta") continue;
    if (entry.kind === "hunk") {
      const m = HUNK_RE.exec(entry.text);
      if (m) {
        oldLn = Number.parseInt(m[1] ?? "1", 10);
        newLn = Number.parseInt(m[2] ?? "1", 10);
        if (!hunk && lines.length === 0) {
          hunk = entry.text;
        } else if (lines.at(-1)?.type === "gap") {
          lines[lines.length - 1] = { ln: "", type: "hunk", code: entry.text };
        } else {
          lines.push({ ln: "", type: "hunk", code: entry.text });
        }
      } else {
        // Bare `@@` gap marker (e.g. internal/agent/tools.go or joined edits): never invent numbers.
        oldLn = null;
        newLn = null;
        if (lines.at(-1)?.type !== "gap") {
          lines.push({ ln: "", type: "gap", code: "…" });
        }
      }
      continue;
    }
    if (entry.kind === "added") {
      const ln = newLn !== null ? String(newLn++) : "";
      if (ln) hasLineNumbers = true;
      lines.push({ ln, type: "add", code: entry.text.slice(1) });
    } else if (entry.kind === "removed") {
      const ln = oldLn !== null ? String(oldLn++) : "";
      if (ln) hasLineNumbers = true;
      lines.push({ ln, type: "del", code: entry.text.slice(1) });
    } else {
      const code = entry.text.startsWith(" ") ? entry.text.slice(1) : entry.text;
      const ln = newLn !== null ? String(newLn++) : "";
      if (oldLn !== null) oldLn++;
      if (ln) hasLineNumbers = true;
      lines.push({ ln, type: "ctx", code });
    }
  }
  return { hunk, lines, hasLineNumbers };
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

function ChangeDiffBody({
  file,
  isLast,
}: {
  file: ChangeFileItem;
  isLast: boolean;
}) {
  const [expanded, setExpanded] = useState(false);
  const { state: copyState, copy } = useCopy();

  const parsed = useMemo(() => {
    if (file.lines) {
      return {
        hunk: file.hunk,
        lines: file.lines,
        hasLineNumbers: file.lines.some((l) => l.ln.trim() !== ""),
      };
    }
    if (file.diff) return parseUnifiedDiff(file.diff);
    return { hunk: undefined, lines: [], hasLineNumbers: false };
  }, [file.diff, file.hunk, file.lines]);

  const long = parsed.lines.length > DIFF_CAP_LINES;
  const capped = long && !expanded;
  const copySource = useMemo(() => {
    if (file.diff) return file.diff;
    return parsed.lines
      .map((l) => {
        if (l.type === "gap") return "@@";
        if (l.type === "hunk") return l.code;
        return `${l.type === "add" ? "+" : l.type === "del" ? "-" : " "}${l.code}`;
      })
      .join("\n");
  }, [file.diff, parsed.lines]);

  return (
    <div
      className={cn(
        "group/diff relative bg-surface-sunken",
        !isLast && "border-b-hairline border-border",
      )}
    >
      {parsed.hunk ? (
        <div className="flex items-center justify-between gap-2 border-b-hairline border-border px-3 py-1 font-mono text-xs text-tertiary">
          <span className="min-w-0 truncate">{parsed.hunk}</span>
          {copySource ? (
            <span
              className={cn(
                "shrink-0 font-sans opacity-0 transition-opacity duration-fast group-hover/diff:opacity-100 group-focus-within/diff:opacity-100 pointer-coarse:opacity-100",
                copyState !== "idle" && "opacity-100",
              )}
            >
              <IconButton
                {...copyIconProps(copyState, `复制${file.path} 的改动`)}
                size="sm"
                shape="round"
                variant="ghost"
                insetFocus
                onClick={() => void copy(copySource)}
              />
            </span>
          ) : null}
        </div>
      ) : copySource ? (
        <span
          className={cn(
            "absolute top-1 right-1 z-10 opacity-0 transition-opacity duration-fast group-hover/diff:opacity-100 group-focus-within/diff:opacity-100 pointer-coarse:opacity-100",
            copyState !== "idle" && "opacity-100",
          )}
        >
          <IconButton
            {...copyIconProps(copyState, `复制${file.path} 的改动`)}
            size="sm"
            shape="round"
            variant="ghost"
            insetFocus
            onClick={() => void copy(copySource)}
          />
        </span>
      ) : null}
      <section
        aria-label={`${file.path} 的改动`}
        className={cn(
          "overflow-x-auto outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
          capped && "max-h-80 overflow-y-auto",
        )}
      >
        <table className="w-full border-collapse text-xs leading-5">
          <tbody>
            {parsed.lines.map((line, idx) => {
              if (line.type === "gap" || line.type === "hunk") {
                return (
                  <tr
                    // oxlint-disable-next-line react/no-array-index-key -- diff lines repeat and position is identity
                    key={`${idx}:${line.type}:${line.code}`}
                    data-diff-gap={line.type === "gap" ? "" : undefined}
                    className="border-t-hairline border-b-hairline border-border bg-hover text-tertiary"
                  >
                    <td
                      colSpan={parsed.hasLineNumbers ? 3 : 2}
                      className="px-3 py-0.5 font-mono text-xs select-none"
                    >
                      {line.code}
                    </td>
                  </tr>
                );
              }
              return (
                <tr
                  // oxlint-disable-next-line react/no-array-index-key -- diff lines repeat and position is identity
                  key={`${idx}:${line.ln}:${line.type}`}
                  className={cn(
                    line.type === "add" && "bg-diff-added-bg text-text",
                    line.type === "del" && "bg-diff-removed-bg text-secondary",
                    line.type === "ctx" && "text-secondary",
                  )}
                >
                  {parsed.hasLineNumbers ? (
                    <td className="w-9 px-2 py-0 text-right text-tertiary tabular-nums select-none">
                      {line.ln}
                    </td>
                  ) : null}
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
              );
            })}
          </tbody>
        </table>
      </section>
      {long ? (
        <button
          type="button"
          aria-expanded={expanded}
          onClick={() => setExpanded((v) => !v)}
          className="flex min-h-8 w-full cursor-pointer items-center border-t-hairline border-border px-3 text-left text-xs text-secondary tabular-nums transition-colors duration-fast outline-none hover:bg-hover hover:text-text active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
        >
          {expanded ? "收起" : "展开全部"}
        </button>
      ) : null}
    </div>
  );
}

function ChangeRow({ file, isLast, truncatePath = false }: { file: ChangeFileItem; isLast: boolean; truncatePath?: boolean }) {
  const hasDiff = Boolean((file.lines && file.lines.length > 0) || (file.diff && file.diff.trim() !== ""));
  const [open, setOpen] = useState(Boolean(file.defaultOpen) && hasDiff);
  const tooltipPath = file.fullPath ?? file.path;

  const pathSpan = (
    <span
      dir="rtl"
      className={cn(
        "min-w-0 flex-1 truncate text-left font-mono text-xs text-text",
        !hasDiff && "select-text",
      )}
    >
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
      {!hasDiff ? (
        truncatePath ? (
          <TruncatedPath tone="text" className="min-w-0 flex-1 text-xs">
            {file.path}
          </TruncatedPath>
        ) : (
          <Tooltip label={tooltipPath}>{pathSpan}</Tooltip>
        )
      ) : (
        pathSpan
      )}
      <DiffCounts added={file.added} removed={file.removed} omitZeroDel />
    </>
  );

  const rowClass = cn(
    "flex min-h-ctl-md w-full min-w-0 items-center gap-2 px-3 py-1.5 text-left transition-colors duration-fast ease-out",
    (!isLast || open) && "border-b-hairline border-border",
  );

  if (!hasDiff) {
    return (
      <li data-change-row="" className="min-w-0">
        <div className={rowClass}>{rowInner}</div>
      </li>
    );
  }

  return (
    <li data-change-row="" className="min-w-0">
      <FoldSection
        open={open}
        onOpenChange={setOpen}
        lazy
        tooltip={tooltipPath}
        trigger={
          <button
            type="button"
            className={cn(
              rowClass,
              "cursor-pointer outline-none select-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
            )}
          >
            {rowInner}
          </button>
        }
      >
        <ChangeDiffBody file={file} isLast={isLast} />
      </FoldSection>
    </li>
  );
}

/**
 * File changes card with lazily-mounted, capped inline mini diff table (design-system 6).
 */
export function Changes({
  title,
  totalAdded,
  totalRemoved,
  files,
  maxVisible,
  bare = false,
  truncatePath = false,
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
            truncatePath={truncatePath}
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
