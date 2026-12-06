import { Toast as BaseToast } from "@base-ui/react/toast";
import { createContext, useCallback, useContext, useMemo, type ReactNode } from "react";

import { cn } from "./cn";
import { AlertIcon, CloseIcon, DoneIcon, InfoIcon } from "./icons";
import { IconButton } from "./IconButton";
import { Spinner } from "./Spinner";

export type ToastTone = "error" | "warning" | "info" | "done" | "progress";

/** Auto-dismiss timing per ui-guidelines 5.10 (matching Notice): done 2 s, info 4 s, error/warning/progress stay. */
export const TOAST_TIMEOUT_MS: Record<ToastTone, number> = {
  done: 2000,
  info: 4000,
  warning: 0,
  error: 0,
  progress: 0,
};

/** Maximum visible toasts stacked at once. */
export const TOAST_LIMIT = 3;

export const toastCardClass =
  "pointer-events-auto flex w-full max-w-popover items-start gap-2 rounded-lg border border-border bg-surface-raised px-4 py-2 text-sm text-text shadow-popover outline-none select-none";

export interface ToastOptions {
  /** Short message (one sentence, ui-guidelines 5.10). */
  title: ReactNode;
  /** Optional second line of detail. */
  description?: ReactNode;
  tone?: ToastTone;
  /** Override auto-dismiss delay in ms (0 stays until dismissed). */
  timeout?: number;
  /** Optional action button inside the toast. */
  action?: { label: string; onClick: () => void };
  /** Stable id to update an existing toast in place. */
  id?: string;
  onClose?: () => void;
}

export interface ToastData {
  tone: ToastTone;
}

/** Builds normalized Base UI ToastManager add options from high-level ToastOptions. */
export function resolveToastAddOptions(options: ToastOptions) {
  const tone: ToastTone = options.tone ?? "info";
  const timeout = options.timeout ?? TOAST_TIMEOUT_MS[tone];
  return {
    id: options.id,
    title: options.title,
    description: options.description,
    type: tone,
    timeout,
    priority: tone === "error" ? ("high" as const) : ("low" as const),
    data: { tone } satisfies ToastData,
    actionProps: options.action ? { children: options.action.label, onClick: options.action.onClick } : undefined,
    onClose: options.onClose,
  };
}

function ToastToneIcon({ tone }: { tone: ToastTone }) {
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

function ToastViewportList() {
  const { toasts } = BaseToast.useToastManager<ToastData>();
  return (
    <BaseToast.Portal>
      <BaseToast.Viewport
        className={cn(
          "fixed inset-x-4 bottom-4 z-50 flex flex-col items-center gap-2 outline-none sm:inset-x-auto sm:right-4 sm:items-end",
          toasts.length === 0 && "pointer-events-none",
        )}
      >
        {toasts.map((toast) => {
          const tone: ToastTone = toast.data?.tone ?? (toast.type as ToastTone | undefined) ?? "info";
          const dismissible = tone === "error" || tone === "warning";
          return (
            <BaseToast.Root
              key={toast.id}
              toast={toast}
              swipeDirection={["down", "right"]}
              className={cn(
                toastCardClass,
                "transition-[opacity,transform] duration-fast ease-out data-[ending-style]:opacity-0 data-[ending-style]:duration-instant data-[ending-style]:ease-in data-[limited]:hidden data-[starting-style]:translate-y-2 data-[starting-style]:opacity-0",
              )}
            >
              <ToastToneIcon tone={tone} />
              <BaseToast.Content className="flex min-w-0 flex-1 flex-col gap-0.5">
                {toast.title ? <BaseToast.Title className="text-sm font-medium text-text">{toast.title}</BaseToast.Title> : null}
                {toast.description ? <BaseToast.Description className="text-xs text-secondary">{toast.description}</BaseToast.Description> : null}
              </BaseToast.Content>
              {toast.actionProps ? (
                <BaseToast.Action className="-my-1 shrink-0 cursor-pointer rounded-md px-2 py-1 text-xs font-medium text-text outline-none hover:bg-hover focus-visible:ring-2 focus-visible:ring-focus/45" />
              ) : null}
              {dismissible ? (
                <span className="-my-1 -mr-2 shrink-0">
                  <BaseToast.Close render={<IconButton icon={CloseIcon} label="关闭提示" size="sm" shape="round" noTooltip />} />
                </span>
              ) : null}
            </BaseToast.Root>
          );
        })}
      </BaseToast.Viewport>
    </BaseToast.Portal>
  );
}

/** Static visual preview of a Toast card for the primitive gallery. */
export function ToastPreview({
  tone,
  title,
  description,
  actionLabel,
}: {
  tone: ToastTone;
  title: ReactNode;
  description?: ReactNode;
  actionLabel?: string;
}) {
  const dismissible = tone === "error" || tone === "warning";
  return (
    <div className={toastCardClass}>
      <ToastToneIcon tone={tone} />
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <div className="text-sm font-medium text-text">{title}</div>
        {description ? <div className="text-xs text-secondary">{description}</div> : null}
      </div>
      {actionLabel ? (
        <span className="-my-1 shrink-0 rounded-md px-2 py-1 text-xs font-medium text-text">{actionLabel}</span>
      ) : null}
      {dismissible ? (
        <span className="-my-1 -mr-2 shrink-0 inline-flex size-ctl-sm items-center justify-center rounded-full text-secondary">
          <CloseIcon aria-hidden className="size-4" />
        </span>
      ) : null}
    </div>
  );
}

export interface ToastProviderProps {
  children: ReactNode;
  /** Maximum stacked toasts visible at once (default 3). */
  limit?: number;
  /** Optional external Base UI toast manager (useful for imperative triggers or tests). */
  toastManager?: ReturnType<typeof BaseToast.createToastManager<ToastData>>;
}

type ToastManager = ReturnType<typeof BaseToast.useToastManager<ToastData>>;

const ToastManagerContext = createContext<ToastManager | null>(null);
const NOOP_TOASTS: ToastManager["toasts"] = [];

function ToastManagerBridge({ children }: { children: ReactNode }) {
  const manager = BaseToast.useToastManager<ToastData>();
  return <ToastManagerContext.Provider value={manager}>{children}</ToastManagerContext.Provider>;
}

/**
 * Provides transient feedback toasts built on Base UI Toast. Bottom-centred on
 * narrow viewports, bottom-right on wide viewports, stacked up to 3, swipeable
 * on touch, with auto-dismiss timing matching Notice (5.10).
 */
export function ToastProvider({ children, limit = TOAST_LIMIT, toastManager }: ToastProviderProps) {
  return (
    <BaseToast.Provider limit={limit} timeout={TOAST_TIMEOUT_MS.info} toastManager={toastManager}>
      <ToastManagerBridge>{children}</ToastManagerBridge>
      <ToastViewportList />
    </BaseToast.Provider>
  );
}

export function createToastManager() {
  return BaseToast.createToastManager<ToastData>();
}

/** Imperative handle to show, update or dismiss toasts within a <ToastProvider> (no-ops cleanly if none). */
export function useToast() {
  const manager = useContext(ToastManagerContext);

  const show = useCallback(
    (options: ToastOptions) => (manager ? manager.add(resolveToastAddOptions(options)) : ""),
    [manager],
  );

  const done = useCallback(
    (title: ReactNode, extra?: Omit<ToastOptions, "title" | "tone">) => show({ ...extra, title, tone: "done" }),
    [show],
  );

  const info = useCallback(
    (title: ReactNode, extra?: Omit<ToastOptions, "title" | "tone">) => show({ ...extra, title, tone: "info" }),
    [show],
  );

  const warning = useCallback(
    (title: ReactNode, extra?: Omit<ToastOptions, "title" | "tone">) => show({ ...extra, title, tone: "warning" }),
    [show],
  );

  const error = useCallback(
    (title: ReactNode, extra?: Omit<ToastOptions, "title" | "tone">) => show({ ...extra, title, tone: "error" }),
    [show],
  );

  const progress = useCallback(
    (title: ReactNode, extra?: Omit<ToastOptions, "title" | "tone">) => show({ ...extra, title, tone: "progress" }),
    [show],
  );

  const update = useCallback(
    (id: string, options: Partial<ToastOptions>) => {
      if (!manager) return;
      const tone = options.tone;
      manager.update(id, {
        ...(options.title !== undefined ? { title: options.title } : {}),
        ...(options.description !== undefined ? { description: options.description } : {}),
        ...(tone !== undefined
          ? {
              type: tone,
              timeout: options.timeout ?? TOAST_TIMEOUT_MS[tone],
              priority: tone === "error" ? ("high" as const) : ("low" as const),
              data: { tone },
            }
          : options.timeout !== undefined
            ? { timeout: options.timeout }
            : {}),
      });
    },
    [manager],
  );

  const close = useCallback((id?: string) => manager?.close(id), [manager]);

  const toasts = manager?.toasts ?? NOOP_TOASTS;

  return useMemo(
    () => ({ show, done, info, warning, error, progress, update, close, toasts }),
    [show, done, info, warning, error, progress, update, close, toasts],
  );
}
