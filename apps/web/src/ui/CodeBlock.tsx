import { cva } from "class-variance-authority";
import { Fragment, useState, type ReactNode } from "react";

import { cn } from "./cn";
import { WrapIcon } from "./icons";
import { IconButton } from "./IconButton";
import { copyIconProps, useCopy } from "./useCopy";

type DiffKind = "added" | "removed" | "context" | "hunk" | "meta";

interface DiffLine {
  index: number;
  kind: DiffKind;
  text: string;
}

const diffLine = cva("block w-full px-3 whitespace-pre", {
  variants: {
    kind: {
      added: "bg-diff-added-bg text-text",
      removed: "bg-diff-removed-bg text-text",
      context: "text-secondary",
      hunk: "border-y border-border bg-hover py-0.5 text-tertiary first:border-t-0",
      meta: "text-tertiary",
    },
  },
});

const diffSign = cva("mr-2 inline-block w-3 text-center select-none", {
  variants: {
    kind: {
      added: "text-diff-added",
      removed: "text-diff-removed",
      context: "text-tertiary",
      hunk: "",
      meta: "",
    },
  },
});

function isGitMetaLine(text: string): boolean {
  return (
    text.startsWith("index ") ||
    text.startsWith("--- ") ||
    text.startsWith("+++ ") ||
    text.startsWith("new file ") ||
    text.startsWith("deleted file ") ||
    text.startsWith("old mode ") ||
    text.startsWith("new mode ") ||
    text.startsWith("rename ") ||
    text.startsWith("similarity index ")
  );
}

function isHeaderPathPair(minusLine: string, plusLine: string | undefined, nextLine: string | undefined): boolean {
  if (!minusLine.startsWith("--- ") || !plusLine?.startsWith("+++ ")) return false;
  const oldPath = minusLine.slice(4);
  const newPath = plusLine.slice(4);
  const isGitPaths =
    (oldPath.startsWith("a/") || oldPath === "/dev/null") &&
    (newPath.startsWith("b/") || newPath === "/dev/null");
  return isGitPaths || Boolean(nextLine?.startsWith("@@ "));
}

/**
 * Classifies unified diff lines while keeping real file headers muted without
 * swallowing removed `-- ` lines in headerless agent diffs.
 */
export function classifyDiffLines(lines: readonly string[]): DiffLine[] {
  let inHunk = false;
  let inGitHeader = false;
  let expectPlusHeader = false;
  return lines.map((text, index) => {
    if (text.startsWith("diff --git ")) {
      inHunk = false;
      inGitHeader = true;
      expectPlusHeader = false;
      return { index, kind: "meta", text };
    }
    if (text.startsWith("@@")) {
      inHunk = true;
      inGitHeader = false;
      expectPlusHeader = false;
      return { index, kind: "hunk", text };
    }
    if (text.startsWith("\\")) {
      return { index, kind: "meta", text };
    }
    if (!inHunk) {
      if (expectPlusHeader && text.startsWith("+++ ")) {
        expectPlusHeader = false;
        return { index, kind: "meta", text };
      }
      expectPlusHeader = false;
      if (inGitHeader && isGitMetaLine(text)) {
        return { index, kind: "meta", text };
      }
      inGitHeader = false;
      if (isHeaderPathPair(text, lines[index + 1], lines[index + 2])) {
        expectPlusHeader = true;
        return { index, kind: "meta", text };
      }
    }
    inHunk = true;
    if (text.startsWith("+")) return { index, kind: "added", text };
    if (text.startsWith("-")) return { index, kind: "removed", text };
    return { index, kind: "context", text };
  });
}

/** About 30 lines of 20 px for non-Markdown output blocks when expanded. */
const OPEN_MAX = "max-h-150";
/** Diff lines that fit within the 320 px box before inner scroll + footer activate. */
const DIFF_CAP_LINES = 16;

/**
 * Code, a command, a tool's output or a diff (ui-guidelines 3.3, 3.8):
 * monospace, selectable (3.7), with hover/focus actions. Fenced code folds
 * past 24 lines with a bottom fade and expands in full; diffs cap at 320 px
 * with inner scroll and an expand footer. Streaming blocks never fold until
 * closed.
 */
export function CodeBlock({
  code,
  kind = "text",
  caption,
  lines,
  wrap = true,
  copy = true,
  tone = "default",
  label,
  highlighted,
  streaming = false,
  uncapped = false,
  wrapToggle,
}: {
  code: string;
  kind?: "text" | "diff";
  /** A path or a language, on a header bar above the code. */
  caption?: string;
  /** Lines shown before folding: 10 for output, 24 for fenced code, 16 (~320 px) for diffs. */
  lines?: number;
  wrap?: boolean;
  copy?: boolean;
  /** Output is secondary text; code and commands are the default. */
  tone?: "default" | "secondary";
  /** What the block is, for screen readers: 「npm test 的输出」. */
  label: string;
  /** Optional pre-rendered highlighted lines (or node) from the lazy Markdown chunk. */
  highlighted?: ReactNode | readonly ReactNode[];
  /** While streaming, the block never folds until the fence closes. */
  streaming?: boolean;
  /** When true, expanding shows all lines without an inner vertical scroll cap. */
  uncapped?: boolean;
  /** Show the per-block wrap toggle in the header bar (defaults on for captioned text blocks). */
  wrapToggle?: boolean;
}) {
  const all = code.replace(/\n$/u, "").split("\n");
  const limit = lines ?? (kind === "diff" ? DIFF_CAP_LINES : 10);
  const [open, setOpen] = useState(false);
  const [wrapped, setWrapped] = useState(wrap);
  const clipboard = useCopy();

  const long = !streaming && all.length > limit;
  const isWrapEnabled = kind === "diff" ? false : wrapped;
  const showWrapToggle = wrapToggle ?? (kind === "text" && Boolean(caption));
  const diffCapped = kind === "diff" && long && !open;
  const textOpenCapped = kind === "text" && open && !uncapped;
  const scrolls = kind === "diff" || !isWrapEnabled || diffCapped || (textOpenCapped && all.length > 30);

  const wrapButton = showWrapToggle ? (
    <IconButton
      icon={WrapIcon}
      label={wrapped ? "不换行" : "自动换行"}
      aria-pressed={wrapped}
      size="sm"
      shape="round"
      variant={wrapped ? "secondary" : "ghost"}
      insetFocus
      onClick={() => setWrapped((w) => !w)}
    />
  ) : null;

  const copyButton = copy ? (
    <IconButton
      {...copyIconProps(clipboard.state, `复制${label}`)}
      size="sm"
      shape="round"
      variant="ghost"
      insetFocus
      onClick={() => void clipboard.copy(code)}
    />
  ) : null;

  const renderTextBody = () => {
    if (Array.isArray(highlighted)) {
      const shownNodes = (long && !open ? highlighted.slice(0, limit) : highlighted).map((node, lineNumber) => ({
        lineNumber,
        node,
      }));
      return (
        <code>
          {shownNodes.map(({ lineNumber, node }, pos) => (
            <Fragment key={lineNumber}>
              {node}
              {pos < shownNodes.length - 1 ? "\n" : null}
            </Fragment>
          ))}
        </code>
      );
    }
    if (highlighted !== undefined) {
      return <code>{highlighted}</code>;
    }
    const shown = long && !open ? all.slice(0, limit) : all;
    return <code>{shown.join("\n")}</code>;
  };

  const body =
    kind === "diff" ? (
      <code className="block w-max min-w-full">
        {/* Diff lines repeat; a line's place is its identity. */}
        {classifyDiffLines(all).map(({ index, kind: lineKind, text }) => (
          <span key={index} className={diffLine({ kind: lineKind })}>
            {lineKind === "hunk" || lineKind === "meta" ? (
              text
            ) : (
              <>
                <span aria-hidden className={diffSign({ kind: lineKind })}>
                  {lineKind === "added" ? "+" : lineKind === "removed" ? "−" : " "}
                </span>
                {lineKind === "added" || lineKind === "removed" ? text.slice(1) : text.startsWith(" ") ? text.slice(1) : text}
              </>
            )}
          </span>
        ))}
      </code>
    ) : (
      renderTextBody()
    );

  const hasHeaderActions = Boolean(wrapButton || copyButton);
  const opaqueHighlightFold = kind === "text" && long && !open && highlighted !== undefined && !Array.isArray(highlighted);

  return (
    <figure
      data-code-kind={kind}
      className={cn(
        "group/code min-w-0 overflow-hidden border border-border bg-surface-sunken in-[[data-well]]:bg-surface",
        kind === "diff" ? "rounded-md" : "rounded-lg",
      )}
    >
      {caption ? (
        <figcaption data-code-header="" className="flex min-h-8 items-center gap-2 border-b border-border text-xs text-tertiary">
          <span className="min-w-0 flex-1 truncate font-mono">{caption}</span>
          {hasHeaderActions ? (
            <span
              className={cn(
                "-mr-1.5 flex shrink-0 items-center gap-2 opacity-0 transition-opacity duration-fast group-hover/code:opacity-100 group-focus-within/code:opacity-100 pointer-coarse:opacity-100",
                clipboard.state !== "idle" && "opacity-100",
              )}
            >
              {wrapButton}
              {copyButton}
            </span>
          ) : null}
        </figcaption>
      ) : null}
      <div className="relative flex items-start">
        <pre
          // A block that scrolls is a region the keyboard can reach (WCAG 2.1.1).
          tabIndex={scrolls ? 0 : undefined}
          role={scrolls ? "region" : undefined}
          aria-label={scrolls ? label : undefined}
          className={cn(
            "min-w-0 flex-1 overflow-x-auto font-mono select-text outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
            kind === "diff" ? "py-2 text-xs whitespace-pre" : "text-sm leading-5",
            kind === "text" && (isWrapEnabled ? "break-words whitespace-pre-wrap" : "whitespace-pre"),
            tone === "secondary" ? "text-secondary" : "text-text",
            diffCapped && "max-h-80 overflow-y-auto",
            opaqueHighlightFold && "max-h-120 overflow-hidden",
            textOpenCapped && OPEN_MAX,
            textOpenCapped && "overflow-y-auto",
          )}
        >
          {body}
        </pre>
        {!caption && copyButton ? <span className="mt-1.5 mr-1.5 shrink-0">{copyButton}</span> : null}
        {kind === "text" && long && !open ? (
          <div
            aria-hidden
            data-code-fade=""
            className="pointer-events-none absolute inset-x-0 bottom-0 h-8 bg-linear-to-t from-surface-sunken to-transparent in-[[data-well]]:from-surface"
          />
        ) : null}
      </div>
      {long ? (
        <button
          type="button"
          aria-expanded={open}
          onClick={() => setOpen((o) => !o)}
          className="relative flex min-h-8 w-full cursor-pointer items-center border-t border-border px-3 text-left text-xs text-secondary tabular-nums outline-none transition-colors duration-fast hover:bg-hover hover:text-text active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45 pointer-coarse:before:absolute pointer-coarse:before:inset-x-0 pointer-coarse:before:-inset-y-1.5"
        >
          {open ? "收起" : kind === "diff" ? "展开全部" : `显示全部 ${all.length} 行`}
        </button>
      ) : null}
    </figure>
  );
}
