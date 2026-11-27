import { useLayoutEffect, useRef, type ReactNode } from "react";

import { enterAction, escapeAction } from "./enterToSend";
import { AttachIcon, SendIcon, StopIcon } from "./icons";
import { IconButton } from "./IconButton";

const MAX_HEIGHT_PX = 200;

/** ⌥ on a Mac, Alt elsewhere. */
const ALT = typeof navigator !== "undefined" && /Mac|iPhone|iPad/u.test(navigator.platform) ? "⌥" : "Alt+";

/**
 * The input bar at the bottom of a session. Enter sends, Shift+Enter is a
 * new line, Enter while the input method composes does neither (3.6).
 * Sending never disables the field (8.6): the text clears and the focus
 * stays.
 *
 * Buttons follow the session's caps (1.11): no `onAttach`, no attach
 * button; no `onInterrupt`, no stop button. While the agent works and the
 * field is empty, the send button becomes the red stop (1.6), and Esc in
 * the empty field interrupts (8.11). While it works and takes a message
 * two ways (`otherLabel`), ⌥Enter sends the other way; the one send
 * button stays (8.13). Shortcuts are only in the hover labels.
 */
export function Composer({
  value,
  onChange,
  onSend,
  placeholder,
  sendLabel = "发送消息",
  otherLabel,
  working = false,
  onInterrupt,
  onAttach,
  toolbar,
  notice,
}: {
  value: string;
  onChange: (value: string) => void;
  /** `other`: sent with ⌥Enter, the way that is not the pill's. */
  onSend: (text: string, other: boolean) => void;
  placeholder: string;
  /** Verb + object: 「发送消息」「等这轮结束再发」「立即发送」. */
  sendLabel?: string;
  /** While working, the other way a message can land (「立即发送」): ⌥Enter. */
  otherLabel?: string;
  working?: boolean;
  onInterrupt?: () => void;
  onAttach?: () => void;
  /** The pills above the field: model, effort, permission mode. */
  toolbar?: ReactNode;
  /** One notice line above it all (5.10). */
  notice?: ReactNode;
}) {
  const field = useRef<HTMLTextAreaElement>(null);
  const composing = useRef(false);
  const compositionEndedAt = useRef(0);

  // Grow with the text up to MAX_HEIGHT_PX; cheap enough to run on every render.
  useLayoutEffect(() => {
    const element = field.current;
    if (!element) return;
    element.style.height = "auto";
    element.style.height = `${Math.min(element.scrollHeight, MAX_HEIGHT_PX)}px`;
  });

  const send = (other = false) => {
    const text = value.trim();
    if (!text) return;
    onSend(text, other);
    onChange("");
    field.current?.focus();
  };
  const twoWays = working && otherLabel !== undefined;

  const showStop = working && onInterrupt !== undefined && value.trim() === "";

  return (
    <div className="flex flex-col gap-2">
      {notice}
      {toolbar ? <div className="flex min-w-0 flex-wrap items-center gap-1.5">{toolbar}</div> : null}
      <div className="flex items-end gap-1.5 rounded-xl border border-border bg-surface p-1.5 focus-within:border-border-strong">
        {onAttach ? <IconButton icon={AttachIcon} label="添加图片或文件" onClick={onAttach} /> : null}
        <textarea
          ref={field}
          rows={1}
          value={value}
          aria-label={placeholder}
          placeholder={placeholder}
          onChange={(event) => onChange(event.target.value)}
          onCompositionStart={() => {
            composing.current = true;
          }}
          onCompositionEnd={() => {
            composing.current = false;
            compositionEndedAt.current = performance.now();
          }}
          onKeyDown={(event) => {
            const key = {
              key: event.key,
              shiftKey: event.shiftKey,
              altKey: event.altKey,
              isComposing: event.nativeEvent.isComposing,
              keyCode: event.keyCode,
              composing: composing.current,
              msSinceCompositionEnd: performance.now() - compositionEndedAt.current,
            };
            // Esc in the empty field while it works: interrupt (the stop button's shortcut), not the input method's Esc.
            if (escapeAction(key, { line: false, canStop: showStop, canFold: false }) === "interrupt") {
              event.preventDefault();
              onInterrupt?.();
              return;
            }
            const action = enterAction(key, twoWays);
            // Otherwise the Enter is a new line, or the input method's.
            if (action) {
              event.preventDefault();
              send(action === "send-other");
            }
          }}
          className="max-h-50 min-h-9 flex-1 resize-none bg-transparent px-2 py-1.5 text-sm leading-6 text-text outline-none placeholder:text-tertiary"
        />
        {showStop ? (
          <IconButton icon={StopIcon} label="中断这一轮" hint="Esc" keyShortcuts="Escape" variant="danger" shape="round" onClick={onInterrupt} />
        ) : (
          <IconButton
            icon={SendIcon}
            label={sendLabel}
            hint={twoWays ? `${ALT}Enter ${otherLabel}` : undefined}
            variant="primary"
            shape="round"
            onClick={() => send()}
          />
        )}
      </div>
    </div>
  );
}
