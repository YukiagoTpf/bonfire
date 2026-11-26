import { useEffect, useRef, useState } from "react";

import { cn } from "./cn";
import { enterSends } from "./enterToSend";
import { AttachIcon, SendIcon } from "./icons";
import { IconButton } from "./IconButton";

/**
 * One line and a send button, for jotting something down without opening
 * a page. Like the composer: Enter while the input method composes does
 * not send (3.6), and sending keeps the field enabled and focused (8.6).
 * The send button is not solid: the page keeps its one strong button (1.6).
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
}: {
  placeholder: string;
  /** Verb + object for the button (1.2): 「记下这一句」. */
  sendLabel: string;
  onSend: (text: string) => void;
  /** Controlled: the text lives with the caller (an answer kept while moving between questions). */
  value?: string;
  onChange?: (value: string) => void;
  /** Empty the field after sending; off when the text is the answer itself. */
  clearOnSend?: boolean;
  /** Take the focus when it appears: only right after the user asked for it (「自己写…」). */
  focusOnMount?: boolean;
  /** Add a picture or a file, as in the composer; none, no button (1.11). */
  onAttach?: () => void;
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
  const compositionEndedAt = useRef(0);
  const send = () => {
    const text = value.trim();
    if (!text) return;
    onSend(text);
    if (clearOnSend) setValue("");
    field.current?.focus();
  };
  return (
    <div className={cn("flex items-center gap-1 rounded-lg border border-border bg-surface-sunken focus-within:border-border-strong", onAttach ? "pl-0.5" : "pl-3")}>
      {onAttach ? <IconButton icon={AttachIcon} label="添加图片或文件" size="sm" onClick={onAttach} /> : null}
      <input
        ref={field}
        type="text"
        value={value}
        aria-label={placeholder}
        placeholder={placeholder}
        onChange={(e) => setValue(e.target.value)}
        onCompositionStart={() => {
          composing.current = true;
        }}
        onCompositionEnd={() => {
          composing.current = false;
          compositionEndedAt.current = performance.now();
        }}
        onKeyDown={(event) => {
          const sends = enterSends({
            key: event.key,
            shiftKey: event.shiftKey,
            altKey: event.altKey,
            isComposing: event.nativeEvent.isComposing,
            keyCode: event.keyCode,
            composing: composing.current,
            msSinceCompositionEnd: performance.now() - compositionEndedAt.current,
          });
          if (sends) {
            event.preventDefault();
            send();
          }
        }}
        className="h-9 min-w-0 flex-1 bg-transparent text-sm text-text outline-none placeholder:text-tertiary pointer-coarse:h-11"
      />
      <IconButton icon={SendIcon} label={sendLabel} onClick={send} />
    </div>
  );
}
