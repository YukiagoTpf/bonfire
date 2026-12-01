import { cva } from "class-variance-authority";
import { useEffect, useState } from "react";

import { cn } from "./cn";
import { CopyIcon } from "./icons";
import { IconButton } from "./IconButton";

// Diff lines: "+" added, "-" removed, " " around them, "@@" for lines left out
// (Item.diff, as the agent adapter sends it).
const diffLine = cva("block min-w-max px-3 whitespace-pre", {
  variants: {
    kind: {
      added: "bg-diff-added-bg text-text",
      removed: "bg-diff-removed-bg text-text",
      context: "text-secondary",
      gap: "py-0.5 text-tertiary",
    },
  },
});

const diffSign = cva("mr-2 inline-block w-3 select-none", {
  variants: {
    kind: { added: "text-diff-added", removed: "text-diff-removed", context: "text-tertiary", gap: "" },
  },
});

type DiffKind = "added" | "removed" | "context" | "gap";

function diffKind(text: string): DiffKind {
  if (text.startsWith("@@")) return "gap";
  if (text.startsWith("+")) return "added";
  if (text.startsWith("-")) return "removed";
  return "context";
}

/** About 30 lines of 20 px: past that, the open block scrolls inside itself. */
const OPEN_MAX = "max-h-150";

const COPIED_MS = 1500;

/**
 * Code, a command, a tool's output or a diff (ui-guidelines 3.3, 3.8):
 * monospace, selectable (3.7), with a copy button. Long ones show their
 * first `lines` lines and 「显示全部」; open, they stop at about 30 lines
 * and scroll inside. Text wraps on narrow screens unless `wrap` is off
 * (code in an answer); a diff never wraps and scrolls sideways. A block
 * that can scroll takes the keyboard focus and is a named region, so it
 * can be scrolled without a mouse.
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
}: {
  code: string;
  kind?: "text" | "diff";
  /** A path or a language, on a line above the code. */
  caption?: string;
  /** Lines shown before 「显示全部」: 10 for output, 60 for a diff by default. */
  lines?: number;
  wrap?: boolean;
  copy?: boolean;
  /** Output is secondary text; code and commands are the default. */
  tone?: "default" | "secondary";
  /** What the block is, for screen readers: 「npm test 的输出」. */
  label: string;
}) {
  const all = code.replace(/\n$/u, "").split("\n");
  const limit = lines ?? (kind === "diff" ? 60 : 10);
  const [open, setOpen] = useState(false);
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) return;
    const timer = setTimeout(() => setCopied(false), COPIED_MS);
    return () => clearTimeout(timer);
  }, [copied]);

  const long = all.length > limit;
  const shown = long && !open ? all.slice(0, limit) : all;
  const scrolls = kind === "diff" || !wrap || (open && all.length > 30);
  const copyButton = copy ? (
    <IconButton
      icon={CopyIcon}
      label={copied ? "已复制" : `复制${label}`}
      size="sm"
      variant="ghost"
      done={copied}
      onClick={() => {
        // Without clipboard access (an insecure page, no focus) nothing happens; the text stays selectable (3.7).
        navigator.clipboard
          ?.writeText(code)
          .then(() => setCopied(true))
          .catch(() => {});
      }}
    />
  ) : null;

  const body =
    kind === "diff" ? (
      <code>
        {/* Diff lines repeat; a line's place is its identity. */}
        {shown
          .map((text, n) => ({ n, text, k: diffKind(text) }))
          .map(({ n, text, k }) => (
            <span key={n} className={diffLine({ kind: k })}>
              {k === "gap" ? (
                "⋯"
              ) : (
                <>
                  <span aria-hidden className={diffSign({ kind: k })}>
                    {text.slice(0, 1).trim()}
                  </span>
                  {text.slice(1)}
                </>
              )}
            </span>
          ))}
      </code>
    ) : (
      <code>{shown.join("\n")}</code>
    );

  return (
    <figure className="min-w-0 overflow-hidden rounded-lg border border-border bg-surface-sunken">
      {caption ? (
        <figcaption className="flex min-h-8 items-center gap-2 border-b border-border px-3 text-xs text-secondary">
          <span className="min-w-0 flex-1 truncate font-mono">{caption}</span>
          {copyButton ? <span className="-mr-1.5 shrink-0">{copyButton}</span> : null}
        </figcaption>
      ) : null}
      <div className="flex items-start">
        <pre
          // A block that scrolls is a region the keyboard can reach (WCAG 2.1.1).
          tabIndex={scrolls ? 0 : undefined}
          role={scrolls ? "region" : undefined}
          aria-label={scrolls ? label : undefined}
          className={cn(
            "min-w-0 flex-1 overflow-x-auto font-mono text-sm leading-5 select-text outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus",
            // oxlint-disable-next-line bonfire/spacing-scale -- 10 px vertical padding inside CodeBlock per surface spec
            kind === "diff" ? "py-2.5" : "px-3 py-2.5",
            kind === "text" && wrap ? "break-words whitespace-pre-wrap" : "whitespace-pre",
            tone === "secondary" ? "text-secondary" : "text-text",
            open && OPEN_MAX,
            open && "overflow-y-auto",
          )}
        >
          {body}
        </pre>
        {!caption && copyButton ? <span className="mt-1.5 mr-1.5 shrink-0">{copyButton}</span> : null}
      </div>
      {long ? (
        <button
          type="button"
          aria-expanded={open}
          onClick={() => setOpen((o) => !o)}
          className="relative flex min-h-8 w-full cursor-pointer items-center border-t border-border px-3 text-left text-xs text-secondary outline-none hover:bg-hover hover:text-text active:bg-selected focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus pointer-coarse:before:absolute pointer-coarse:before:inset-x-0 pointer-coarse:before:-inset-y-1.5"
        >
          {open ? "收起" : `显示全部 ${all.length} 行`}
        </button>
      ) : null}
    </figure>
  );
}
