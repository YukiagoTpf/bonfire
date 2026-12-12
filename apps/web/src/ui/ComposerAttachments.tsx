import { useEffect, useLayoutEffect, useRef, useState, type ClipboardEvent } from "react";

import { byteSize } from "@/model/attachments";
import { clipboardFiles, insertPaths } from "@/model/composerFiles";
import type { DraftFile } from "@/model/draftFiles";

import { cn } from "./cn";
import { installFocusModalityTracker } from "./focusModality";
import { AttachIcon, CloseIcon, ImageIcon, ReadFileIcon, RetryIcon, SendIcon } from "./icons";
import { IconButton } from "./IconButton";
import { Lightbox } from "./Lightbox";
import { Spinner } from "./Spinner";
import { Tooltip } from "./Tooltip";

installFocusModalityTracker();

export type ComposerAttachment = Omit<DraftFile, "file" | "mime" | "uploaded">;

/**
 * The input bar's look, shared by the session composer and layout I's send
 * box (web-ui 3.2): a raised 28 px container with a soft float shadow; the
 * field on top, a borderless row of attach + pills + round send button under it.
 */
export const composerShell =
  "relative flex flex-col rounded-3xl border border-border bg-surface-raised shadow-composer transition-[border-color,box-shadow] duration-fast ease-out focus-within:border-border-strong";
/** A one-line box inside a row (layout I's 插话): smaller corner, no shadow. */
export const composerShellLine = "flex flex-col rounded-xl border bg-surface transition-colors duration-fast ease-out focus-within:border-border-strong";
export const composerField =
  "block min-h-14 w-full min-w-0 resize-none bg-transparent px-4 pt-4 pb-2 text-md text-text outline-none placeholder:text-tertiary";
export const composerFieldLine = "block min-h-ctl-md min-w-0 flex-1 resize-none bg-transparent px-2 py-1 text-base pointer-coarse:text-md text-text outline-none placeholder:text-tertiary";
/** One line is exactly a control tall, so the text shares the controls' centre line (design-system 3.5). */
export const composerFieldRow =
  "block min-h-ctl-md min-w-0 flex-1 resize-none bg-transparent px-1.5 py-[calc((var(--ctl-md)-var(--lh-md))/2)] text-md text-text outline-none placeholder:text-placeholder";
export const composerActions = "flex min-w-0 items-center gap-1.5 px-3 pt-1 pb-3";
export const composerRow = "flex min-w-0 items-end gap-1.5 px-2 py-1.5";

export function AttachmentStrip({
  attachments,
  onRemove,
  onRetry,
}: {
  attachments: readonly ComposerAttachment[];
  onRemove?: (id: string) => void;
  onRetry?: (id: string) => void;
}) {
  const [previewId, setPreviewId] = useState<string>();
  const [brokenPreviews, setBrokenPreviews] = useState<Set<string>>(() => new Set());
  const [leavingIds, setLeavingIds] = useState<Set<string>>(() => new Set());
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const focusTimer = useRef<number | undefined>(undefined);
  const exitTimers = useRef(new Map<string, number>());
  useEffect(
    () => () => {
      window.clearTimeout(focusTimer.current);
      for (const timer of exitTimers.current.values()) window.clearTimeout(timer);
      exitTimers.current.clear();
    },
    [],
  );
  const removeWithExit = (id: string) => {
    if (!onRemove || exitTimers.current.has(id)) return;
    setLeavingIds((prev) => {
      const next = new Set(prev);
      next.add(id);
      return next;
    });
    const timer = window.setTimeout(() => {
      exitTimers.current.delete(id);
      setLeavingIds((prev) => {
        if (!prev.has(id)) return prev;
        const next = new Set(prev);
        next.delete(id);
        return next;
      });
      onRemove(id);
    }, 150);
    exitTimers.current.set(id, timer);
  };
  const preview = attachments.find((file) => file.id === previewId);
  if (!attachments.length) return null;
  return (
    <div className="flex flex-wrap gap-2 px-4 pt-3">
      {attachments.map((file) => {
        const failed = file.state === "failed";
        const uploading = file.state === "uploading";
        const leaving = leavingIds.has(file.id);
        const border = failed ? "border-danger" : "border-border";
        return (
          <div key={file.id} data-leaving={leaving ? "" : undefined} className="group/chip relative min-w-0 max-w-full motion-appear">
            {file.previewUrl ? (
              <button
                type="button"
                aria-label={`查看 ${file.name}`}
                onClick={(event) => {
                  window.clearTimeout(focusTimer.current);
                  triggerRef.current = event.currentTarget;
                  setPreviewId(file.id);
                }}
                className={cn(
                  "press relative flex size-14 cursor-pointer items-center justify-center overflow-hidden rounded-lg border bg-surface-sunken outline-none hover:border-border-strong focus-visible:ring-2 focus-visible:ring-focus/45 focus-visible:ring-offset-2 focus-visible:ring-offset-bg",
                  border,
                  // oxlint-disable-next-line bonfire/no-opacity-text -- The uploading preview contains only an image.
                  uploading && "opacity-60",
                )}
              >
                {brokenPreviews.has(file.previewUrl) ? (
                  <ImageIcon aria-hidden className="size-4 text-tertiary" />
                ) : (
                  <img
                    src={file.previewUrl}
                    alt=""
                    width={56}
                    height={56}
                    onError={() => {
                      const failedUrl = file.previewUrl;
                      if (!failedUrl) return;
                      setBrokenPreviews((prev) => {
                        if (prev.has(failedUrl)) return prev;
                        const next = new Set(prev);
                        next.add(failedUrl);
                        return next;
                      });
                    }}
                    className="absolute inset-0 size-full object-cover"
                  />
                )}
              </button>
            ) : (
              <div className={cn("flex h-14 min-w-0 items-center gap-2 rounded-lg border bg-surface-sunken pr-3 pl-2", border)}>
                <span className="flex size-9 shrink-0 items-center justify-center rounded-md bg-surface text-secondary">
                  {uploading ? <Spinner label={`正在上传 ${file.name}`} /> : failed && onRetry ? (
                    <IconButton icon={RetryIcon} variant="ghost" size="sm" shape="round" label={`重新上传 ${file.name}`} onClick={() => onRetry(file.id)} />
                  ) : <ReadFileIcon aria-hidden className={cn("size-4", failed && "text-danger")} />}
                </span>
                <div className="min-w-0 max-w-40">
                  <div className="truncate text-sm text-text">{file.name}</div>
                  <div className="text-xs text-tertiary tabular-nums">{byteSize(file.size) || "0 B"}</div>
                </div>
              </div>
            )}
            {file.previewUrl && (uploading || (failed && onRetry)) ? (
              <div className="pointer-events-none absolute inset-0 flex items-center justify-center">
                {uploading ? <Spinner label={`正在上传 ${file.name}`} /> : (
                  <div className="pointer-events-auto">
                    <IconButton icon={RetryIcon} variant="secondary" size="sm" shape="round" label={`重新上传 ${file.name}`} onClick={() => onRetry?.(file.id)} />
                  </div>
                )}
              </div>
            ) : null}
            {onRemove ? (
              <div className="absolute -top-1.5 -right-1.5 opacity-0 transition-opacity duration-fast group-hover/chip:opacity-100 group-focus-within/chip:opacity-100 pointer-coarse:opacity-100">
                <IconButton icon={CloseIcon} variant="secondary" size="compact" shape="round" label={`移除 ${file.name}`} onClick={() => removeWithExit(file.id)} />
              </div>
            ) : null}
          </div>
        );
      })}
      <Lightbox
        open={Boolean(preview?.previewUrl)}
        onOpenChange={(open) => {
          if (!open) {
            setPreviewId(undefined);
            const trigger = triggerRef.current;
            triggerRef.current = null;
            if (trigger) {
              window.clearTimeout(focusTimer.current);
              focusTimer.current = window.setTimeout(() => {
                if (trigger.isConnected && (document.activeElement === null || document.activeElement === document.body)) {
                  trigger.focus();
                }
              }, 220);
            }
          }
        }}
        src={preview?.previewUrl}
        title={preview?.name ?? ""}
      />
    </div>
  );
}

export function AttachmentPicker({ imagesOnly, onFiles }: { imagesOnly?: boolean; onFiles: (files: File[]) => void }) {
  const input = useRef<HTMLInputElement>(null);
  return (
    <>
      <input
        ref={input}
        hidden
        type="file"
        multiple
        accept={imagesOnly ? "image/*" : undefined}
        onChange={(event) => {
          const files = Array.from(event.currentTarget.files ?? []);
          event.currentTarget.value = "";
          if (files.length) onFiles(files);
        }}
      />
      <IconButton icon={AttachIcon} size="sm" shape="round" label={imagesOnly ? "添加图片" : "添加图片或文件"} onClick={() => input.current?.click()} />
    </>
  );
}

export function ComposerSendButton({ label, hint, blocked, size, onSend }: {
  label: string;
  hint?: string;
  blocked?: string;
  size?: "sm" | "md";
  onSend: () => void;
}) {
  return blocked ? (
    <Tooltip label={blocked}>
      <span className="inline-flex">
        <IconButton icon={SendIcon} label={blocked} variant="primary" shape="round" size={size} disabled noTooltip />
      </span>
    </Tooltip>
  ) : (
    <IconButton icon={SendIcon} label={label} hint={hint} variant="primary" shape="round" size={size} onClick={onSend} />
  );
}

export function pasteAttachments(event: ClipboardEvent<HTMLTextAreaElement>, addFiles?: (files: File[]) => void): void {
  if (!addFiles) return;
  const files = clipboardFiles(event.clipboardData);
  if (!files.length) return;
  event.preventDefault();
  addFiles(files);
}

/**
 * The field grows with the text up to `maxHeight`, or by default to a quarter
 * of the window (at least 200 px), then scrolls inside.
 */
export function useComposerField(value: string, onChange: (value: string) => void, maxHeight?: number) {
  const field = useRef<HTMLTextAreaElement>(null);
  const pendingCaret = useRef<number>(undefined);
  useLayoutEffect(() => {
    const element = field.current;
    if (!element) return;
    // Grow with the text up to the height limit.
    element.style.height = "auto";
    const limit = maxHeight ?? Math.max(200, Math.round(window.innerHeight / 4));
    element.style.height = `${Math.min(element.scrollHeight, limit)}px`;
    if (pendingCaret.current === undefined) return;
    element.setSelectionRange(pendingCaret.current, pendingCaret.current);
    pendingCaret.current = undefined;
  });
  return {
    field,
    focus: () => field.current?.focus(),
    insertPaths: (paths: readonly string[]) => {
      const next = insertPaths(value, paths, field.current?.selectionStart ?? value.length, field.current?.selectionEnd);
      field.current?.focus();
      if (next.value === value) field.current?.setSelectionRange(next.caret, next.caret);
      else {
        pendingCaret.current = next.caret;
        onChange(next.value);
      }
    },
  };
}
