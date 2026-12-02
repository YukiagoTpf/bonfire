import { forwardRef, useEffect, useImperativeHandle, useRef, useState } from "react";

import { attachmentSendBlock } from "@/model/draftFiles";
import { useHub, useTransport } from "@/model/hub";
import type { Delivery, SessionView as Session } from "@/model/types";
import { appendWithdrawn, failureText, interruptFailureText, putBack } from "@/model/transport";
import { useDraftId } from "@/model/messageId";
import { useSessionDraft } from "@/model/useSessionDraft";
import { cn } from "@/ui/cn";
import type { ComposerHandle } from "@/ui/Composer";
import {
  AttachmentPicker,
  AttachmentStrip,
  composerActions,
  composerField,
  composerFieldLine,
  composerShell,
  composerShellLine,
  pasteAttachments,
  useComposerField,
} from "@/ui/ComposerAttachments";
import { ComposerSendSlot, useComposerInterrupt } from "@/ui/ComposerSendSlot";
import { ContextRing } from "@/ui/ContextRing";
import { enterAction, escapeAction } from "@/ui/enterToSend";
import { Notice, type NoticeTone } from "@/ui/Notice";

import { useSessionCompact } from "../../session/SessionActions";
import { ATTACHMENT_QUEUE_HINT, ATTACHMENT_QUEUE_LABEL, type useSessionAttachments } from "../../session/SessionAttachments";
import { ANSWERED_MS } from "../layoutH/useAsks";
import { MOD } from "./keys";

/** How a line went in: queued for the turn's end, steered into it, or a plain message to an idle agent. */
export type Sent = Delivery | "idle";

export const SENT_WORDS: Record<Sent, string> = {
  after_turn: "已排队，等这轮结束再发",
  steer: "已插进这一轮",
  idle: "已发出",
};

export interface SendBoxHandle extends ComposerHandle {
  /** Puts a withdrawn queued message back without clobbering an unsaved draft. */
  appendDraft: (text: string) => void;
}

/**
 * Layout I's input to a Leader or solo session (docs/layout.md 12.5): ↩ queues
 * the words for the turn's end, ⌘↩ (or ⌥↩) steers them into the running turn
 * (when the agent can), Esc while it runs and the field is empty interrupts;
 * not the Esc that closes the input method's candidates (3.6). The keys are only
 * in the buttons' hover labels, not on screen (8.11). Never while the input
 * method composes (3.6). The field stays enabled while sending (8.6); a failure
 * keeps the words and says why (5.10). One primary slot, filled (1.6).
 *
 * `line`: one row, for an inline follow-up; Esc only folds it (interrupting
 * there is the button alone, so closing the box never stops the turn).
 */
export const SendBox = forwardRef<SendBoxHandle, {
  session: Session;
  name: string;
  line?: boolean;
  focusOnMount?: boolean;
  defaultContextOpen?: boolean;
  stopping?: boolean;
  onSent?: (how: Sent) => void;
  onCancel?: () => void;
  files?: ReturnType<typeof useSessionAttachments>;
}>(function SendBox({ session, name, line = false, focusOnMount = false, defaultContextOpen = false, stopping, onSent, onCancel, files }, ref) {
  const hub = useHub();
  const transport = useTransport();
  // One id per draft: sent again after a failure, the same words are not typed twice (docs/protocol.md §8.1).
  const draftId = useDraftId();
  const [value, setValue, setDraftComposing] = useSessionDraft(transport, session.id, `sendbox:${line ? "line:" : ""}${session.id}`);
  const [said, setSaid] = useState<Sent | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [compactNotice, setCompactNotice] = useState<{ tone: NoticeTone; text: string } | null>(null);
  const notifyCompact = (next: { tone: NoticeTone; text: string } | null) => {
    setError(null);
    setSaid(null);
    setCompactNotice(next);
  };
  const compactAction = useSessionCompact(hub.hub, session, notifyCompact);
  const { field, focus, insertPaths } = useComposerField(value, setValue, line ? 72 : undefined);
  const composing = useRef(false);
  const compositionEndedAt = useRef(-Infinity);
  useImperativeHandle(
    ref,
    () => ({
      focus,
      insertPaths,
      appendDraft: (text: string) => {
        setValue((cur) => appendWithdrawn(cur, text));
        focus();
      },
    }),
  );
  useEffect(() => {
    if (focusOnMount) field.current?.focus();
  }, [focusOnMount, field]);
  useEffect(() => {
    if (!said) return;
    const timer = setTimeout(() => setSaid(null), ANSWERED_MS);
    return () => clearTimeout(timer);
  }, [said]);
  const working = session.attention === "working";
  const canSteer = session.caps.steer;
  const attachments = files?.attachments ?? [];
  const sendBlocked = attachmentSendBlock(attachments, files?.sending ?? false);
  const empty = value.trim() === "" && !attachments.length;

  const handleInterrupt = () => {
    setError(null);
    setSaid(null);
    setCompactNotice(null);
    return transport.interrupt(session.id).catch((e: unknown) => {
      setError(interruptFailureText(e));
      throw e;
    });
  };

  const interrupt = useComposerInterrupt({
    working,
    canInterrupt: session.caps.interrupt,
    empty,
    blocked: Boolean(sendBlocked),
    stopping,
    onInterrupt: session.caps.interrupt ? handleInterrupt : undefined,
    sessionKey: session.id,
  });

  const send = (now: boolean) => {
    const text = value.trim();
    if (sendBlocked || (!text && !attachments.length)) return;
    const way: Delivery = now && canSteer && !files?.queueOnly ? "steer" : "after_turn";
    const how: Sent = working ? way : "idle";
    const delivery = working ? way : undefined;
    const id = files ? undefined : draftId.for(text);
    const result = files ? files.send(text, delivery) : transport.send(session.id, text, delivery, id);
    if (!result) return;
    setValue("");
    setError(null);
    setCompactNotice(null);
    focus();
    void result.then(
      () => {
        if (id) draftId.sent(id);
        setSaid(how);
        onSent?.(how);
      },
      (e: unknown) => {
        if (putBack(e)) setValue((current) => appendWithdrawn(current, text));
        setError(failureText("没发出去", e));
      },
    );
  };

  const placeholder = !working
    ? `跟「${name}」说…`
    : files?.queueOnly
      ? ATTACHMENT_QUEUE_LABEL
      : canSteer
        ? "等这轮做完再发…"
        : "等这轮做完再发…（它不能中途插话）";
  const sendWords = !working ? `发给「${name}」` : files?.queueOnly ? ATTACHMENT_QUEUE_LABEL : "等这轮结束再发";
  const add = (picked: File[], how: "picker" | "paste") => {
    files?.onAddFiles?.(picked, how);
    focus();
  };

  const contextRing =
    !line && session.caps.contextWindow && session.context ? (
      <ContextRing
        used={session.context.used}
        window={session.context.window}
        canCompact={compactAction.canCompact}
        compactDisabled={compactAction.compactDisabled}
        compacting={compactAction.compacting}
        onCompact={compactAction.onCompact}
        defaultOpen={defaultContextOpen}
      />
    ) : null;

  const sendOrStop = (
    <ComposerSendSlot
      working={working}
      canInterrupt={session.caps.interrupt}
      empty={empty}
      sendLabel={sendWords}
      sendHint={files?.queueOnly ? ATTACHMENT_QUEUE_HINT : working && canSteer ? `${MOD}Enter 插话` : undefined}
      sendBlocked={sendBlocked}
      stopLabel={`中断「${name}」这一轮`}
      stopping={interrupt.stopping}
      size={line ? "sm" : "md"}
      sessionKey={session.id}
      onSend={() => send(false)}
      onInterrupt={session.caps.interrupt ? interrupt.trigger : undefined}
    />
  );

  const feedback =
    files?.uploadNotice ??
    (error ? (
      <Notice tone="error" onDismiss={() => setError(null)}>
        {error}
      </Notice>
    ) : compactNotice ? (
      <Notice
        tone={compactNotice.tone}
        onDismiss={compactNotice.tone === "progress" ? undefined : () => setCompactNotice(null)}
      >
        {compactNotice.text}
      </Notice>
    ) : said ? (
      <Notice tone="done">{SENT_WORDS[said]}</Notice>
    ) : null);

  return (
    <div className="flex flex-col gap-1.5">
      {feedback}
      <div className={cn(line ? composerShellLine : composerShell, "border-border")}>
        <AttachmentStrip attachments={attachments} onRemove={files && ((id) => { files.onRemoveAttachment(id); focus(); })} onRetry={files?.onRetryAttachment} />
        <div className={line ? "flex items-end gap-1 p-1" : "contents"}>
          {line && files?.showPicker ? <AttachmentPicker imagesOnly={files.imagesOnly} onFiles={(picked) => add(picked, "picker")} /> : null}
          <textarea
            ref={field}
            rows={1}
            value={value}
            aria-label={line ? `插话给「${name}」` : `给「${name}」的话`}
            placeholder={placeholder}
            onChange={(e) => setValue(e.target.value)}
            onPaste={(event) => pasteAttachments(event, files?.onAddFiles && ((picked) => add(picked, "paste")))}
            onCompositionStart={() => {
              composing.current = true;
              setDraftComposing(true);
            }}
            onCompositionEnd={() => {
              composing.current = false;
              compositionEndedAt.current = performance.now();
              setDraftComposing(false);
            }}
            onBlur={() => setDraftComposing(false)}
            onKeyDown={(event) => {
              const native = event.nativeEvent;
              const key = {
                key: event.key,
                shiftKey: event.shiftKey,
                // ⌘↩ (Ctrl+Enter elsewhere) and ⌥↩ both steer.
                altKey: event.altKey || event.metaKey || event.ctrlKey,
                isComposing: native.isComposing,
                keyCode: event.keyCode,
                composing: composing.current,
                msSinceCompositionEnd: performance.now() - compositionEndedAt.current,
              };
              if (event.key === "Escape") {
                const esc = escapeAction(key, { line, canStop: interrupt.canEscInterrupt, canFold: onCancel !== undefined });
                if (esc) event.preventDefault();
                if (esc === "interrupt") interrupt.trigger();
                else if (esc === "fold") onCancel?.();
                return;
              }
              const action = enterAction(key, true);
              if (!action) return;
              event.preventDefault();
              send(action === "send-other");
            }}
            className={line ? composerFieldLine : composerField}
          />
          {line ? null : (
            <div className={composerActions}>
              {files?.showPicker ? <AttachmentPicker imagesOnly={files.imagesOnly} onFiles={(picked) => add(picked, "picker")} /> : null}
              {contextRing}
              <span className="flex-1" />
              {sendOrStop}
            </div>
          )}
          {line ? sendOrStop : null}
        </div>
      </div>
    </div>
  );
});
