import { cva } from "class-variance-authority";
import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";

import { Button } from "./Button";
import { installFocusModalityTracker } from "./focusModality";
import { AlertIcon, CloseIcon, DoneIcon, ForwardIcon, InfoIcon, RetryIcon } from "./icons";
import { IconButton } from "./IconButton";
import { Spinner } from "./Spinner";

installFocusModalityTracker();

export type NoticeTone = "error" | "warning" | "info" | "done" | "progress";

const row = cva("flex w-full items-start gap-2 rounded-lg border border-border bg-surface px-3 py-2 text-left text-sm text-text motion-appear", {
  variants: {
    openable: {
      true: "cursor-pointer transition-colors duration-fast outline-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
      false: "",
    },
  },
});

const AUTO_DISMISS_MS: Partial<Record<NoticeTone, number>> = { done: 2000, info: 4000 };
/** Exit fade duration matching --duration-exit-base (design-system 5.1, 5.2). */
const EXIT_MS = 150;

function ToneIcon({ tone }: { tone: NoticeTone }) {
  switch (tone) {
    case "error":
      return <AlertIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-danger" />;
    case "warning":
      return <AlertIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-warning" />;
    case "info":
      return <InfoIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-secondary" />;
    case "done":
      return <DoneIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-new-text" />;
    case "progress":
      return (
        <span className="mt-0.5 flex size-4 shrink-0 items-center justify-center">
          <Spinner size="sm" />
        </span>
      );
  }
}

/**
 * The one way to say an error, a warning or a note (ui-guidelines 5.10):
 * the card's own background, a small icon, one sentence of at most three
 * lines. Errors stay until dismissed or retried; a done note leaves after
 * about 2 s, an info note after about 4 s with a 150 ms exit fade.
 */
export function Notice({
  tone,
  children,
  action,
  onRetry,
  retryLabel,
  retryText,
  onDismiss,
  onOpen,
  live: speaks = true,
}: {
  tone: NoticeTone;
  /** What happened + what to do (11.4). */
  children: ReactNode;
  /** Optional inline action control (e.g. 「看终端」) placed beside the message. */
  action?: ReactNode;
  onRetry?: () => void;
  /** 「重试发送」: verb + object (1.2). */
  retryLabel?: string;
  /** Optional visible short button label (e.g. 「重连」) in place of an icon-only retry button. */
  retryText?: string;
  onDismiss?: () => void;
  /** Goes somewhere else: the whole row is the button, with a ›. */
  onOpen?: () => void;
  /** Off for a line that comes and goes as the page scrolls: it is not news (5.9). */
  live?: boolean;
}) {
  const [leaving, setLeaving] = useState(false);
  const exitTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const onDismissRef = useRef(onDismiss);
  useEffect(() => {
    onDismissRef.current = onDismiss;
  }, [onDismiss]);

  const dismissWithExit = useCallback(() => {
    if (exitTimer.current !== undefined) return;
    setLeaving(true);
    exitTimer.current = setTimeout(() => {
      exitTimer.current = undefined;
      onDismissRef.current?.();
    }, EXIT_MS);
  }, []);

  useEffect(() => {
    return () => {
      if (exitTimer.current !== undefined) {
        clearTimeout(exitTimer.current);
        exitTimer.current = undefined;
      }
    };
  }, []);

  useEffect(() => {
    const after = AUTO_DISMISS_MS[tone];
    if (!after || !onDismiss) return;
    const timer = setTimeout(dismissWithExit, Math.max(0, after - EXIT_MS));
    return () => clearTimeout(timer);
  }, [tone, onDismiss, dismissWithExit]);

  const text = <span className="line-clamp-3 min-w-0 flex-1">{children}</span>;
  const live = !speaks ? undefined : tone === "error" ? "assertive" : "polite";

  if (onOpen) {
    return (
      <button
        type="button"
        data-leaving={leaving ? "" : undefined}
        className={row({ openable: true })}
        onClick={onOpen}
        aria-live={live}
      >
        <ToneIcon tone={tone} />
        {text}
        <ForwardIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-tertiary" />
      </button>
    );
  }
  const dismissButton =
    onDismiss && tone === "error" ? (
      <IconButton icon={CloseIcon} label="关掉这条提示" size="sm" shape="round" variant="ghost" onClick={dismissWithExit} />
    ) : null;
  return (
    <div
      role={speaks ? (tone === "error" ? "alert" : "status") : undefined}
      aria-live={live}
      data-leaving={leaving ? "" : undefined}
      className={row({ openable: false })}
    >
      <ToneIcon tone={tone} />
      {text}
      {action ? (
        <span className="-my-1 -mr-1 flex shrink-0 items-center gap-2">
          {action}
          {dismissButton}
        </span>
      ) : onRetry && retryText ? (
        <span className="-my-1 -mr-1 shrink-0">
          <Button size="sm" variant="ghost" aria-label={retryLabel ?? retryText} onClick={onRetry}>
            {retryText}
          </Button>
        </span>
      ) : onRetry && retryLabel ? (
        <span className="-my-1 -mr-2 shrink-0">
          <IconButton icon={RetryIcon} label={retryLabel} size="sm" shape="round" variant="ghost" onClick={onRetry} />
        </span>
      ) : dismissButton ? (
        <span className="-my-1 -mr-2 shrink-0">{dismissButton}</span>
      ) : null}
    </div>
  );
}
