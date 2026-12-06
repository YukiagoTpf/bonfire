import type { OutgoingMessage } from "@/model/outgoingMessages";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { AlertIcon } from "@/ui/icons";

import { MediaBlock } from "./MediaBlock";

/**
 * Local outgoing user bubble drawn at the end of a timeline on send: solid like
 * a regular user bubble (never greyed out), with a reserved-height delivery
 * status line underneath so transitions never jump (`docs/ui-research.md` R3).
 */
export function OutgoingBubble({
  message,
  chat = false,
  onRetry,
  onOpenTerminal,
}: {
  message: OutgoingMessage;
  chat?: boolean;
  onRetry?: (localId: string) => void;
  onOpenTerminal?: () => void;
}) {
  const files = message.attachments ?? [];
  const bubble = (
    <div
      data-outgoing-status={message.retrying ? "retrying" : message.status}
      className={cn(
        "motion-appear flex min-w-0 max-w-3/4 flex-col items-end",
        chat ? "gap-1.5" : "gap-1 self-end",
      )}
    >
      {files.length > 0 ? <MediaBlock files={[...files]} align="end" /> : null}
      {message.text ? (
        <div className="rounded-bubble bg-bubble-out px-4 py-2 text-md break-words whitespace-pre-wrap text-text select-text">
          {message.text}
        </div>
      ) : null}
      <OutgoingStatusLine message={message} onRetry={onRetry} onOpenTerminal={onOpenTerminal} />
    </div>
  );

  if (chat) return <div className="flex justify-end">{bubble}</div>;
  return bubble;
}

function OutgoingStatusLine({
  message,
  onRetry,
  onOpenTerminal,
}: {
  message: OutgoingMessage;
  onRetry?: (localId: string) => void;
  onOpenTerminal?: () => void;
}) {
  const showSending =
    message.status === "sending" && (message.showSendingLabel || message.retrying);

  return (
    <div
      aria-live="polite"
      className="flex min-h-ctl-sm flex-wrap items-center justify-end gap-x-2 gap-y-0.5 text-xs"
    >
      {message.status === "unsure" ? (
        <>
          <span className="inline-flex items-center gap-1 text-warning">
            <AlertIcon aria-hidden className="size-3.5 shrink-0" />
            <span>可能没发出去</span>
          </span>
          <Button size="sm" variant="ghost" onClick={() => onRetry?.(message.localId)}>
            重发
          </Button>
          {onOpenTerminal ? (
            <Button size="sm" variant="ghost" onClick={onOpenTerminal}>
              看终端
            </Button>
          ) : null}
        </>
      ) : message.retrying ? (
        <>
          <span className="text-tertiary">发送中</span>
          <Button size="sm" variant="ghost" busy onClick={() => onRetry?.(message.localId)}>
            重发
          </Button>
          {onOpenTerminal ? (
            <Button size="sm" variant="ghost" onClick={onOpenTerminal}>
              看终端
            </Button>
          ) : null}
        </>
      ) : message.status === "maybe" ? (
        <>
          <span className="text-secondary">可能已经发出去了，先看看对话里有没有</span>
          {onOpenTerminal ? (
            <Button size="sm" variant="ghost" onClick={onOpenTerminal}>
              看终端
            </Button>
          ) : null}
        </>
      ) : showSending ? (
        <span className="text-tertiary">发送中</span>
      ) : null}
    </div>
  );
}
