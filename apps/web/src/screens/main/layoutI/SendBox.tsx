import { forwardRef, useEffect, useImperativeHandle, useState } from "react";

import { attachmentSendBlock } from "@/model/draftFiles";
import { useTransport } from "@/model/hub";
import { outgoingMessagesFor } from "@/model/outgoingMessages";
import type { Delivery, SessionView as Session } from "@/model/types";
import { ScreenUnrecognizedError, appendWithdrawn, failureText, interruptFailureText, putBack } from "@/model/transport";
import { useDraftId } from "@/model/messageId";
import { useSessionDraft } from "@/model/useSessionDraft";
import { HearthFilament } from "@/ui/agent";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import type { ComposerHandle } from "@/ui/Composer";
import {
  AttachmentPicker,
  AttachmentStrip,
  composerActions,
  composerField,
  composerFieldLine,
  composerFieldRow,
  composerRow,
  composerShell,
  composerShellLine,
  pasteAttachments,
  useComposerField,
} from "@/ui/ComposerAttachments";
import { ComposerSendSlot, useComposerInterrupt } from "@/ui/ComposerSendSlot";
import { ContextRing } from "@/ui/ContextRing";
import { enterAction, escapeAction } from "@/ui/enterToSend";
import { Notice } from "@/ui/Notice";
import { useComposerComposition } from "@/ui/useComposerComposition";

import { SessionModelPill, SessionPermissionPill } from "../../session/ModelPill";
import { ATTACHMENT_QUEUE_HINT, ATTACHMENT_QUEUE_LABEL, type useSessionAttachments } from "../../session/SessionAttachments";
import type { useSessionCompact } from "../../session/SessionCompaction";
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
  /** Surfaces a screen-unrecognized refusal notice with 「看终端」 and 「仍然发送」. */
  showScreenUnrecognized: (text: string) => void;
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
  /** Optional custom placeholder when idle (e.g. 「跟 Leader 说…」 or 「跟 Worker 说…」). */
  placeholder?: string;
  line?: boolean;
  /** Place controls on a bottom row below the textarea (for narrow panes such as the 380-460 px Worker panel). */
  stacked?: boolean;
  focusOnMount?: boolean;
  defaultContextOpen?: boolean;
  compactRing?: ReturnType<typeof useSessionCompact>["ring"];
  needs?: boolean;
  stopping?: boolean;
  showOutgoing?: boolean;
  onSentBubble?: () => void;
  onSent?: (how: Sent) => void;
  onCancel?: () => void;
  onOpenTerminal?: () => void;
  files?: ReturnType<typeof useSessionAttachments>;
}>(function SendBox({ session, name, placeholder: customPlaceholder, line = false, stacked = false, focusOnMount = false, defaultContextOpen = false, compactRing, needs = false, stopping, showOutgoing = false, onSentBubble, onSent, onCancel, onOpenTerminal, files }, ref) {
  const transport = useTransport();
  // One id per draft: sent again after a failure, the same words are not typed twice (docs/protocol.md §8.1).
  const draftId = useDraftId();
  const [value, setValue, setDraftComposing] = useSessionDraft(transport, session.id, `sendbox:${line ? "line:" : ""}${session.id}`);
  const [said, setSaid] = useState<Sent | null>(null);
  const [error, setError] = useState<{ text: string; screenUnrecognized?: { now: boolean } } | null>(null);
  const { field, focus, insertPaths } = useComposerField(value, setValue, line ? 72 : undefined);
  const composition = useComposerComposition(value, setDraftComposing);
  useImperativeHandle(
    ref,
    () => ({
      focus,
      insertPaths,
      appendDraft: (text: string) => {
        setValue((cur) => appendWithdrawn(cur, text));
        focus();
      },
      showScreenUnrecognized: (text: string) => {
        setError({ text, screenUnrecognized: { now: false } });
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
    return transport.interrupt(session.id).catch((e: unknown) => {
      setError({ text: interruptFailureText(e) });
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

  const send = (now: boolean, sendAnyway = false) => {
    const text = value.trim();
    if (sendBlocked || (!text && !attachments.length)) return;
    const way: Delivery = now && canSteer && !files?.queueOnly ? "steer" : "after_turn";
    const how: Sent = working ? way : "idle";
    const delivery = working ? way : undefined;
    if (!files && sendAnyway) draftId.sent();
    const id = files ? undefined : draftId.for(text);
    const sendOptions = sendAnyway ? { sendAnyway: true } : undefined;
    const tracked = files
      ? files.startSend(text, delivery, sendOptions)
      : id
        ? {
            messageId: id,
            uploaded: [],
            attachments: [],
            promise: (sendOptions
              ? transport.send(session.id, text, delivery, id, undefined, sendOptions)
              : transport.send(session.id, text, delivery, id)
            ).then(
              () => {
                draftId.sent(id);
              },
              (err: unknown) => {
                if (!putBack(err)) draftId.sent(id);
                throw err;
              },
            ),
          }
        : undefined;
    if (!tracked) return;
    const snapshot = showOutgoing ? transport.getSnapshot() : undefined;
    const store = showOutgoing ? outgoingMessagesFor(transport, session.id) : undefined;
    const localId = store?.startSend({
      clientMsgId: tracked.messageId,
      text,
      ...(tracked.attachments.length ? { attachments: tracked.attachments } : {}),
      ...(tracked.uploaded.length ? { uploadedAttachments: tracked.uploaded } : {}),
      ...(delivery ? { delivery } : {}),
      anchor: { detail: snapshot?.details[session.id], draft: session.draft, working },
    });
    setValue("");
    setError(null);
    focus();
    if (localId) onSentBubble?.();
    void tracked.promise.then(
      () => {
        if (localId) store?.resolveSend(localId);
        else setSaid(how);
        onSent?.(how);
      },
      (e: unknown) => {
        const outcome = localId ? store?.failSend(localId, e) : "restore";
        if (outcome === "restore") {
          if (putBack(e)) setValue((current) => appendWithdrawn(current, text));
          setError({
            text: failureText("没发出去", e),
            ...(e instanceof ScreenUnrecognizedError && !sendAnyway ? { screenUnrecognized: { now } } : {}),
          });
        }
      },
    );
  };

  const placeholder = !working
    ? (customPlaceholder ?? `跟「${name}」说…`)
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
    !line && compactRing ? <ContextRing {...compactRing} defaultOpen={defaultContextOpen} /> : null;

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
      <Notice
        tone="error"
        action={
          error.screenUnrecognized ? (
            <>
              {onOpenTerminal ? (
                <Button size="sm" variant="ghost" onClick={onOpenTerminal}>
                  看终端
                </Button>
              ) : null}
              <Button size="sm" variant="ghost" onClick={() => send(error.screenUnrecognized!.now, true)}>
                仍然发送
              </Button>
            </>
          ) : undefined
        }
        onDismiss={() => setError(null)}
      >
        {error.text}
      </Notice>
    ) : said ? (
      <Notice tone="done">{SENT_WORDS[said]}</Notice>
    ) : null);

  const setSessionOption = (option: "effort" | "permissionMode") => (next: string) => {
    void transport
      .setOption(session.id, option, next)
      .catch((e: unknown) => setError({ text: failureText("没换成功", e) }));
  };

  const modelPill = !line ? (
    <SessionModelPill
      key={session.id}
      session={session}
      working={working}
      onPick={(next, relaunch) =>
        transport
          .setOption(session.id, "model", next, relaunch ? { relaunch: true } : undefined)
          .catch((e: unknown) => setError({ text: failureText("没换成功", e) }))
      }
      onEffort={setSessionOption("effort")}
      onPermission={setSessionOption("permissionMode")}
    />
  ) : null;

  const permissionPill = !line ? (
    <SessionPermissionPill session={session} onPermission={setSessionOption("permissionMode")} />
  ) : null;

  const useStacked = stacked && !line;
  const textareaNode = (
    <textarea
      ref={field}
      rows={1}
      value={value}
      aria-label={line ? `插话给「${name}」` : `给「${name}」的话`}
      placeholder={placeholder}
      onChange={(event) => {
        composition.markEdit(event.currentTarget.value);
        setValue(event.currentTarget.value);
      }}
      onPaste={(event) => pasteAttachments(event, files?.onAddFiles && ((picked) => add(picked, "paste")))}
      {...composition.handlers}
      onKeyDown={(event) => {
        // ⌘↩ (Ctrl+Enter elsewhere) and ⌥↩ both steer.
        const key = composition.keyDown(event, event.altKey || event.metaKey || event.ctrlKey);
        if (event.key === "Escape") {
          const esc = escapeAction(key, { line, canStop: interrupt.canEscInterrupt, canFold: onCancel !== undefined });
          if (esc) {
            event.preventDefault();
            event.stopPropagation();
          }
          if (esc === "interrupt") interrupt.trigger();
          else if (esc === "fold") onCancel?.();
          return;
        }
        const action = enterAction(key, true);
        if (!action) return;
        event.preventDefault();
        send(action === "send-other");
      }}
      className={line ? composerFieldLine : useStacked ? composerField : composerFieldRow}
    />
  );

  return (
    <div className="flex flex-col gap-1.5">
      {feedback}
      <div className={cn(line ? composerShellLine : composerShell, "border-border")}>
        {!line ? <HearthFilament state={needs ? "needs" : working ? "working" : "idle"} /> : null}
        <AttachmentStrip attachments={attachments} onRemove={files && ((id) => { files.onRemoveAttachment(id); focus(); })} onRetry={files?.onRetryAttachment} />
        {useStacked ? (
          <>
            {textareaNode}
            <div className={composerActions}>
              {files?.showPicker ? <AttachmentPicker imagesOnly={files.imagesOnly} onFiles={(picked) => add(picked, "picker")} /> : null}
              <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
                {modelPill}
                {permissionPill}
                {contextRing}
              </div>
              {sendOrStop}
            </div>
          </>
        ) : (
          <div className={line ? "flex items-end gap-1 p-1" : composerRow}>
            {files?.showPicker ? <AttachmentPicker imagesOnly={files.imagesOnly} onFiles={(picked) => add(picked, "picker")} /> : null}
            {textareaNode}
            {!line && (modelPill || permissionPill || contextRing) ? (
              <div className="flex shrink-0 items-center gap-1.5">
                {modelPill}
                {permissionPill}
                {contextRing}
              </div>
            ) : null}
            {sendOrStop}
          </div>
        )}
      </div>
    </div>
  );
});
