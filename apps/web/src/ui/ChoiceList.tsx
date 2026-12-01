import { Fragment, useImperativeHandle, useRef, useState, type KeyboardEvent, type ReactNode, type Ref } from "react";

import { cn } from "./cn";
import { installFocusModalityTracker } from "./focusModality";
import { DoneIcon } from "./icons";
import { LineInput } from "./LineInput";

installFocusModalityTracker();

export interface ChoiceOption {
  value: string;
  label: string;
  detail?: string;
  preview?: ReactNode;
  /** Shown first by the caller, with a secondary 「推荐」 (ui-guidelines 8.11). */
  recommended?: boolean;
}

export interface ChoiceListHandle {
  /** Picks option `n` (1-based); one past the last opens 「自己写…」. False when there is no such row. */
  pickNumber: (n: number) => boolean;
  /** Focuses the picked option, or the first. */
  focus: () => void;
}

const row =
  "flex min-h-ctl-lg w-full cursor-pointer items-start gap-3 rounded-md border px-3 py-2 text-left outline-none select-none press focus-visible:ring-2 focus-visible:ring-focus/45 focus-visible:ring-offset-2 focus-visible:ring-offset-bg";

/** A row's number, for the keyboard; only with a mouse, never on touch screens (8.11, 11.1). */
function RowNumber({ n }: { n: number }) {
  if (n > 9) return <span aria-hidden className="hidden min-w-4 shrink-0 pointer-fine:inline-block" />;
  return (
    <span
      aria-hidden
      className="mt-0.5 hidden min-w-4 shrink-0 items-center justify-center rounded-xs border border-border bg-surface-sunken px-1 text-2xs text-tertiary tabular-nums pointer-fine:inline-flex"
    >
      {n}
    </span>
  );
}

/**
 * One question's options as full-width rows (ui-guidelines 8.11): one or
 * several picked, the recommended one marked 「推荐」, and a last row
 * 「自己写…」 that turns into a field. Up and down move between rows; with
 * a mouse, rows show 1–9 and the number keys pick them while the focus is
 * in the list (the card can forward them with `pickNumber`). Single
 * choice: a click, Space, Enter or a number is a pick (`onPick`); moving
 * with the arrows is not.
 */
export function ChoiceList({
  label,
  options,
  multiple = false,
  value,
  onChange,
  onPick,
  own,
  handle,
}: {
  /** The question: names the group for screen readers. */
  label: string;
  options: readonly ChoiceOption[];
  multiple?: boolean;
  /** The options picked. */
  value: readonly string[];
  onChange: (value: string[]) => void;
  /** Single choice: an option picked on purpose. */
  onPick?: (value: string) => void;
  /** The 「自己写…」 row: the text, and what Enter does with it. */
  own?: { text: string; onText: (text: string) => void; onSubmit: () => void };
  handle?: Ref<ChoiceListHandle>;
}) {
  const rows = useRef<Array<HTMLButtonElement | null>>([]);
  const [writing, setWriting] = useState(Boolean(own?.text));
  const picked = (v: string) => value.includes(v);
  const choose = (v: string) => {
    if (multiple) onChange(picked(v) ? value.filter((x) => x !== v) : [...value, v]);
    else {
      onChange([v]);
      onPick?.(v);
    }
  };
  const openOwn = () => setWriting(true);

  const pickNumber = (n: number) => {
    const option = options[n - 1];
    if (option) {
      choose(option.value);
      rows.current[n - 1]?.focus();
      return true;
    }
    if (own && n === options.length + 1) {
      openOwn();
      return true;
    }
    return false;
  };
  const focusRow = () => {
    const at = Math.max(0, options.findIndex((o) => picked(o.value)));
    rows.current[at]?.focus();
  };
  useImperativeHandle(handle, () => ({ pickNumber, focus: focusRow }));

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.target instanceof HTMLInputElement) return;
    if (event.target instanceof Element && event.target.closest("[data-option-preview]")) return;
    const at = rows.current.findIndex((r) => r === event.target);
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      const count = rows.current.filter(Boolean).length;
      if (at < 0 || count === 0) return;
      event.preventDefault();
      rows.current[(at + (event.key === "ArrowDown" ? 1 : count - 1)) % count]?.focus();
      return;
    }
    if (/^[1-9]$/u.test(event.key) && !event.altKey && !event.metaKey && !event.ctrlKey) {
      if (pickNumber(Number.parseInt(event.key, 10))) event.preventDefault();
    }
  };

  const ownRow = own ? (
    writing ? (
      <LineInput
        value={own.text}
        onChange={own.onText}
        clearOnSend={false}
        focusOnMount
        placeholder="自己写…"
        sendLabel="用这句回答"
        onSend={() => own.onSubmit()}
      />
    ) : (
      <button
        type="button"
        ref={(el) => {
          rows.current[options.length] = el;
        }}
        onClick={openOwn}
        className={cn(row, "border-dashed border-border-strong bg-surface text-secondary hover:bg-hover")}
      >
        <RowNumber n={options.length + 1} />
        <span className="text-sm">自己写…</span>
      </button>
    )
  ) : null;

  return (
    // oxlint-disable-next-line jsx-a11y/no-static-element-interactions -- the role is radiogroup or group, chosen at run time
    <div role={multiple ? "group" : "radiogroup"} aria-label={label} onKeyDown={onKeyDown} className="flex flex-col gap-1.5">
      {options.map((option, index) => {
        const on = picked(option.value);
        return (
          <Fragment key={option.value}>
            <button
              type="button"
              role={multiple ? "checkbox" : "radio"}
              aria-checked={on}
              ref={(el) => {
                rows.current[index] = el;
              }}
              onClick={() => choose(option.value)}
              className={cn(row, on ? "border-focus/55 bg-selected" : "border-border bg-surface hover:bg-hover")}
            >
              <RowNumber n={index + 1} />
              <span className="flex min-w-0 flex-1 flex-col">
                <span className="flex min-w-0 flex-wrap items-baseline gap-x-2 text-sm text-text">
                  {option.label}
                  {option.recommended ? <span className="text-xs text-tertiary">推荐</span> : null}
                </span>
                {option.detail ? <span className="text-xs text-secondary">{option.detail}</span> : null}
              </span>
              {on ? <DoneIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-text" /> : null}
            </button>
            {option.preview ? <div data-option-preview="">{option.preview}</div> : null}
          </Fragment>
        );
      })}
      {ownRow}
    </div>
  );
}
