import { useEffect, useRef, useState } from "react";

import { cn } from "./cn";
import { enterAction } from "./enterToSend";
import { AttachIcon, SendIcon } from "./icons";
import { IconButton } from "./IconButton";

const ALT = typeof navigator !== "undefined" && /Mac|iPhone|iPad/u.test(navigator.platform) ? "⌥" : "Alt+";

/**
 * One line and a send button, for jotting something down without opening
 * a page. Like the composer: Enter while the input method composes does
 * not send (3.6), and sending keeps the field enabled and focused (8.6).
 * The send button is not solid: the page keeps its one strong button (1.6).
 * With `otherLabel`, ⌥Enter sends the other way (`onSend(text, true)`), as
 * the composer does while an agent works (8.13).
 */
export function LineInput({
  placeholder,
  sendLabel,
  onSend,
  value: controlled,
  onChange,
  clearOnSend = true,
  focusOnMount = false,
  onAttach,
  otherLabel,
  label,
  busy = false,
  onFocusChange,
  onCompositionChange,
}: {
  placeholder: string;
  /** The field's name for screen readers when the placeholder does not say enough (whom it answers); defaults to the placeholder. */
  label?: string;
  /** Sending: the button turns (1.8) and another send waits; the field stays open for writing (8.6). */
  busy?: boolean;
  /** The field took or lost the focus. */
  onFocusChange?: (focused: boolean) => void;
  onCompositionChange?: (active: boolean) => void;
  /** Verb + object for the button (1.2): 「记下这一句」. */
  sendLabel: string;
  onSend: (text: string, other?: boolean) => void;
  /** Controlled: the text lives with the caller (an answer kept while moving between questions). */
  value?: string;
  onChange?: (value: string) => void;
  /** Empty the field after sending; off when the text is the answer itself. */
  clearOnSend?: boolean;
  /** Take the focus when it appears: only right after the user asked for it (「自己写…」). */
  focusOnMount?: boolean;
  /** Add a picture or a file, as in the composer; none, no button (1.11). */
  onAttach?: () => void;
  /** ⌥Enter sends the other way, named here for the send button's hint: 「立即发送」. */
  otherLabel?: string;
}) {
  const [own, setOwn] = useState("");
  const value = controlled ?? own;
  const setValue = (next: string) => {
    if (controlled === undefined) setOwn(next);
    onChange?.(next);
  };
  const field = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (focusOnMount) field.current?.focus();
  }, [focusOnMount]);
  const composing = useRef(false);
  const compositionEndedAt = useRef(-Infinity);
  const send = (other = false) => {
    const text = value.trim();
    if (!text || busy) return;
    onSend(text, other);
    if (clearOnSend) setValue("");
    field.current?.focus();
  };
  return (
    <div
      className={cn(
        "flex h-ctl-lg pointer-coarse:h-12 items-center gap-1 rounded-md border border-border bg-surface pr-1 transition-[border-color,box-shadow] duration-fast ease-out hover:border-border-strong focus-within:border-focus/55 focus-within:ring-2 focus-within:ring-focus/25",
        onAttach ? "pl-1" : "pl-3",
      )}
    >
      {onAttach ? <IconButton icon={AttachIcon} label="添加图片或文件" size="sm" shape="round" onClick={onAttach} /> : null}
      <input
        ref={field}
        type="text"
        value={value}
        aria-label={label ?? placeholder}
        onFocus={() => onFocusChange?.(true)}
        onBlur={() => {
          onFocusChange?.(false);
          onCompositionChange?.(false);
        }}
        placeholder={placeholder}
        onChange={(e) => setValue(e.target.value)}
        onCompositionStart={() => {
          composing.current = true;
          onCompositionChange?.(true);
        }}
        onCompositionEnd={() => {
          composing.current = false;
          compositionEndedAt.current = performance.now();
          onCompositionChange?.(false);
        }}
        onKeyDown={(event) => {
          const action = enterAction(
            {
              key: event.key,
              shiftKey: event.shiftKey,
              altKey: event.altKey,
              isComposing: event.nativeEvent.isComposing,
              keyCode: event.keyCode,
              composing: composing.current,
              msSinceCompositionEnd: performance.now() - compositionEndedAt.current,
            },
            otherLabel !== undefined,
          );
          if (action) {
            event.preventDefault();
            send(action === "send-other");
          }
        }}
        className="h-full min-w-0 flex-1 bg-transparent text-base pointer-coarse:text-md text-text outline-none placeholder:text-tertiary focus-visible:outline-none"
      />
      <IconButton
        icon={SendIcon}
        label={sendLabel}
        variant="ghost"
        size="sm"
        shape="round"
        busy={busy}
        hint={otherLabel !== undefined ? `${ALT}Enter ${otherLabel}` : undefined}
        onClick={() => send()}
      />
    </div>
  );
}
