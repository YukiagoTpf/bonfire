import { useImperativeHandle, useRef, useState, type FocusEvent, type KeyboardEvent, type Ref } from "react";

import { cn } from "./cn";
import { Disclosure } from "./Disclosure";
import { installFocusModalityTracker } from "./focusModality";
import { DoneIcon } from "./icons";
import { LineInput } from "./LineInput";

installFocusModalityTracker();

export interface ChoiceOption {
  value: string;
  label: string;
  detail?: string;
  /** Preformatted option preview shown in the dedicated preview pane (ui-guidelines 8.17). */
  preview?: string;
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

/** Scrollable monospace preview body shared by wide and narrow layouts (no wrap, no truncation, 8.16, 8.17). */
function PreviewBody({ option, maxHeight }: { option: ChoiceOption; maxHeight?: string }) {
  if (!option.preview) {
    return (
      <div className="flex min-h-24 flex-1 items-center justify-center px-3 py-4">
        <p className="text-xs text-secondary">这个选项没有预览</p>
      </div>
    );
  }
  return (
    <section
      // A scrollable region is keyboard-reachable with an accessible name (WCAG 2.1.1).
      // oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- scrollable region must be keyboard-focusable (WCAG 2.1.1)
      tabIndex={0}
      aria-label={`${option.label}的预览`}
      className={cn(
        "min-h-0 min-w-0 flex-1 overflow-x-auto overflow-y-auto outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
        maxHeight,
      )}
    >
      <pre className="px-3 py-2 font-mono text-xs leading-5 whitespace-pre text-text select-text">
        <code>{option.preview}</code>
      </pre>
    </section>
  );
}

/**
 * One question's options as full-width rows (ui-guidelines 8.11, 8.12, 8.17):
 * one or several picked, the recommended one marked 「推荐」, and an optional
 * last row 「自己写…」 that turns into a field. Up and down move between rows;
 * with a mouse, rows show 1–9 and the number keys pick them while focus is in
 * the list (the card can forward them with `pickNumber`).
 *
 * When any option carries a `preview`, previews move out of the rows into a
 * single container-queried preview area: side-by-side on wide cards (hover ->
 * focus -> picked/last toggled -> first) and a collapsed 「看预览」 disclosure
 * below the list on narrow cards (picked/last toggled -> first).
 */
export function ChoiceList({
  label,
  options,
  multiple = false,
  value,
  onChange,
  onPick,
  own,
  defaultPreviewOpen = false,
  handle,
}: {
  /** The question: names the group for screen readers. */
  label: string;
  options: readonly ChoiceOption[];
  multiple?: boolean;
  /** The options picked. */
  value: readonly string[];
  onChange: (value: string[]) => void;
  /** Single choice: an option picked on purpose (omitted for preview questions so clicks only pick). */
  onPick?: (value: string) => void;
  /** The 「自己写…」 row: the text, and what Enter does with it. */
  own?: { text: string; onText: (text: string) => void; onSubmit: () => void };
  /** Starts the narrow 「看预览」 row expanded (used by review scenes and tests). */
  defaultPreviewOpen?: boolean;
  handle?: Ref<ChoiceListHandle>;
}) {
  const rows = useRef<Array<HTMLButtonElement | null>>([]);
  const listRef = useRef<HTMLDivElement>(null);
  const lastPointerType = useRef<string>("mouse");
  const [writing, setWriting] = useState(Boolean(own?.text));
  const [hovered, setHovered] = useState<string | null>(null);
  const [focused, setFocused] = useState<string | null>(null);
  const [lastToggled, setLastToggled] = useState<string | null>(null);
  const [previewOpen, setPreviewOpen] = useState(defaultPreviewOpen);

  const hasPreviews = options.some((o) => Boolean(o.preview));
  const picked = (v: string) => value.includes(v);
  const choose = (v: string) => {
    setLastToggled(v);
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

  const onListBlur = (event: FocusEvent<HTMLDivElement>) => {
    const next = event.relatedTarget;
    if (!(next instanceof Node) || !listRef.current?.contains(next)) {
      setFocused(null);
    }
  };

  const findOption = (v: string | null | undefined) => (v ? options.find((o) => o.value === v) : undefined);
  const pickedOption = multiple ? (findOption(lastToggled) ?? findOption(value.at(-1))) : findOption(value[0]);
  const wideOption = findOption(hovered) ?? findOption(focused) ?? pickedOption ?? options[0];
  const narrowOption = pickedOption ?? options[0];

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
        className={cn(row, "border-border bg-surface text-secondary hover:bg-hover")}
      >
        <RowNumber n={options.length + 1} />
        <span className="text-sm">自己写…</span>
      </button>
    )
  ) : null;

  const optionList = (
    // oxlint-disable-next-line jsx-a11y/no-static-element-interactions -- the role is radiogroup or group, chosen at run time
    <div
      ref={listRef}
      role={multiple ? "group" : "radiogroup"}
      aria-label={label}
      onKeyDown={onKeyDown}
      onBlur={onListBlur}
      className="flex min-w-0 flex-col gap-1.5"
    >
      {options.map((option, index) => {
        const on = picked(option.value);
        return (
          <button
            key={option.value}
            type="button"
            role={multiple ? "checkbox" : "radio"}
            aria-checked={on}
            ref={(el) => {
              rows.current[index] = el;
            }}
            onPointerEnter={(event) => {
              lastPointerType.current = event.pointerType || "mouse";
              if (lastPointerType.current !== "touch") setHovered(option.value);
            }}
            onMouseEnter={() => {
              if (lastPointerType.current !== "touch") setHovered(option.value);
            }}
            onPointerLeave={() => {
              if (lastPointerType.current !== "touch") setHovered((cur) => (cur === option.value ? null : cur));
            }}
            onMouseLeave={() => {
              if (lastPointerType.current !== "touch") setHovered((cur) => (cur === option.value ? null : cur));
            }}
            onFocus={() => setFocused(option.value)}
            onClick={() => choose(option.value)}
            className={cn(row, on ? "border-focus/55 bg-selected" : "border-border bg-surface hover:bg-hover")}
          >
            <RowNumber n={index + 1} />
            <span className="flex min-w-0 flex-1 flex-col">
              <span className="flex min-w-0 items-baseline gap-2 text-sm text-text">
                <span className="min-w-0 truncate">{option.label}</span>
                {option.recommended ? <span className="shrink-0 text-xs text-tertiary">推荐</span> : null}
              </span>
              {option.detail ? <span className="text-xs text-secondary">{option.detail}</span> : null}
            </span>
            {on ? <DoneIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-text" /> : null}
          </button>
        );
      })}
      {ownRow}
    </div>
  );

  if (!hasPreviews) return optionList;

  return (
    <div className="@container/choice min-w-0">
      <div className="grid grid-cols-1 gap-3 @xl/choice:grid-cols-12 @xl/choice:items-start">
        <div className="min-w-0 @xl/choice:col-span-6">{optionList}</div>
        {wideOption ? (
          <div
            data-option-preview=""
            data-preview-pane="wide"
            className="hidden max-h-60 min-w-0 flex-col overflow-hidden rounded-lg border border-border bg-surface-sunken @xl/choice:col-span-6 @xl/choice:flex"
          >
            <div className="flex shrink-0 items-center gap-1.5 border-b border-border px-3 py-1.5 text-xs text-secondary">
              <span className="shrink-0">预览</span>
              <span aria-hidden>·</span>
              <span data-preview-caption="" className="min-w-0 flex-1 truncate font-medium text-text">
                {wideOption.label}
              </span>
            </div>
            <PreviewBody option={wideOption} />
          </div>
        ) : null}
        {narrowOption ? (
          <div
            data-option-preview=""
            data-preview-pane="narrow"
            className="min-w-0 overflow-hidden rounded-lg border border-border bg-surface-sunken @xl/choice:hidden"
          >
            <Disclosure
              look="row"
              open={previewOpen}
              onOpenChange={setPreviewOpen}
              summary={
                <>
                  <span className="shrink-0 font-medium text-text">看预览</span>
                  <span className="min-w-0 flex-1 truncate text-xs text-secondary">{narrowOption.label}</span>
                </>
              }
            >
              <div className="border-t border-border">
                <PreviewBody option={narrowOption} maxHeight="max-h-56" />
              </div>
            </Disclosure>
          </div>
        ) : null}
      </div>
    </div>
  );
}
