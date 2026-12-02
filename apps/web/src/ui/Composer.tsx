import { useEffect, useImperativeHandle, useRef, type ReactNode, type Ref } from "react";

import { attachmentSendBlock } from "@/model/draftFiles";

import {
  AttachmentPicker,
  AttachmentStrip,
  composerActions,
  composerField,
  composerShell,
  pasteAttachments,
  useComposerField,
  type ComposerAttachment,
} from "./ComposerAttachments";
import { ComposerSendSlot, useComposerInterrupt } from "./ComposerSendSlot";
import { enterAction, escapeAction } from "./enterToSend";
import { cn } from "./cn";

/** ⌥ on a Mac, Alt elsewhere. */
const ALT = typeof navigator !== "undefined" && /Mac|iPhone|iPad/u.test(navigator.platform) ? "⌥" : "Alt+";

/**
 * The input bar at the bottom of a session. Enter sends, Shift+Enter is a
 * new line, Enter while the input method composes does neither (3.6).
 * Sending never disables the field (8.6): the text clears and the focus
 * stays.
 *
 * Buttons follow the session's caps (1.11). While the agent works and the
 * field is empty, the send slot becomes the neutral filled stop (1.6), and
 * Esc in the empty field interrupts (8.11); when text or attachments are
 * present, Send stays primary and a small round ghost stop sits beside it.
 * While it works and takes a message two ways (`otherLabel`), ⌥Enter sends
 * the other way; the one send button stays (8.13). Shortcuts are only in
 * the hover labels.
 */
export function Composer({
  ref,
  value,
  onChange,
  onCompositionChange,
  onSend,
  placeholder,
  sendLabel = "发送消息",
  otherLabel,
  sendHint,
  sending = false,
  working = false,
  stopping,
  sessionKey,
  onInterrupt,
  attachments = [],
  showPicker = false,
  imagesOnly,
  onAddFiles,
  onRemoveAttachment,
  onRetryAttachment,
  toolbar,
  above,
  notice,
}: {
  ref?: Ref<ComposerHandle>;
  value: string;
  onChange: (value: string) => void;
  onCompositionChange?: (active: boolean) => void;
  /** `other`: sent with ⌥Enter, the way that is not the pill's. */
  onSend: (text: string, other: boolean) => boolean | void;
  placeholder: string;
  /** Verb + object: 「发送消息」「等这轮结束再发」「立即发送」. */
  sendLabel?: string;
  /** While working, the other way a message can land (「立即发送」): ⌥Enter. */
  otherLabel?: string;
  sendHint?: string;
  sending?: boolean;
  working?: boolean;
  stopping?: boolean;
  sessionKey?: string;
  onInterrupt?: () => void | Promise<unknown>;
  attachments?: readonly ComposerAttachment[];
  showPicker?: boolean;
  imagesOnly?: boolean;
  onAddFiles?: (files: File[], how: "picker" | "paste") => void;
  onRemoveAttachment?: (id: string) => void;
  onRetryAttachment?: (id: string) => void;
  /** The pills in the row under the field: model, effort, permission mode. */
  toolbar?: ReactNode;
  /** Optional row rendered between the notice and the input box (e.g. Fire Keeper quick replies, layout.md 12.4). */
  above?: ReactNode;
  /** One notice line above it all (5.10). */
  notice?: ReactNode;
}) {
  const { field, focus, insertPaths } = useComposerField(value, onChange);
  useImperativeHandle(ref, () => ({ focus, insertPaths }));
  const composing = useRef(false);
  useEffect(() => () => onCompositionChange?.(false), [onCompositionChange]);
  const compositionEndedAt = useRef(-Infinity);
  const sendBlocked = attachmentSendBlock(attachments, sending);
  const empty = value.trim() === "" && !attachments.length;
  const interrupt = useComposerInterrupt({
    working,
    canInterrupt: onInterrupt !== undefined,
    empty,
    blocked: Boolean(sendBlocked),
    stopping,
    onInterrupt,
    sessionKey,
  });

  const send = (other = false) => {
    const text = value.trim();
    if (sendBlocked || (!text && !attachments.length)) return;
    if (onSend(text, other) === false) return;
    onChange("");
    field.current?.focus();
  };
  const twoWays = working && otherLabel !== undefined;

  const remove = onRemoveAttachment && ((id: string) => { onRemoveAttachment(id); focus(); });
  const add = onAddFiles && ((files: File[], how: "picker" | "paste") => { onAddFiles(files, how); focus(); });

  return (
    <div className="flex flex-col gap-2">
      {notice}
      {above}
      <div className={cn(composerShell, "border-border")}>
        <AttachmentStrip attachments={attachments} onRemove={remove} onRetry={onRetryAttachment} />
        <textarea
            ref={field}
            rows={1}
            value={value}
            aria-label={placeholder}
            placeholder={placeholder}
            onChange={(event) => onChange(event.target.value)}
            onPaste={(event) => pasteAttachments(event, add && ((files) => add(files, "paste")))}
            onCompositionStart={() => {
              composing.current = true;
              onCompositionChange?.(true);
            }}
            onCompositionEnd={() => {
              composing.current = false;
              compositionEndedAt.current = performance.now();
              onCompositionChange?.(false);
            }}
            onBlur={() => onCompositionChange?.(false)}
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
              if (escapeAction(key, { line: false, canStop: interrupt.canEscInterrupt, canFold: false }) === "interrupt") {
                event.preventDefault();
                interrupt.trigger();
                return;
              }
              const action = enterAction(key, twoWays);
              // Otherwise the Enter is a new line, or the input method's.
              if (action) {
                event.preventDefault();
                send(action === "send-other");
              }
            }}
            className={composerField}
          />
        <div className={composerActions}>
          {showPicker && add ? <AttachmentPicker imagesOnly={imagesOnly} onFiles={(files) => add(files, "picker")} /> : null}
          <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">{toolbar}</div>
          <ComposerSendSlot
            working={working}
            canInterrupt={onInterrupt !== undefined}
            empty={empty}
            sendLabel={sendLabel}
            sendHint={sendHint ?? (twoWays ? `${ALT}Enter ${otherLabel}` : undefined)}
            sendBlocked={sendBlocked}
            stopping={interrupt.stopping}
            sessionKey={sessionKey}
            onSend={() => send()}
            onInterrupt={interrupt.trigger}
          />
        </div>
      </div>
    </div>
  );
}

export interface ComposerHandle {
  focus: () => void;
  insertPaths: (paths: readonly string[]) => void;
}
