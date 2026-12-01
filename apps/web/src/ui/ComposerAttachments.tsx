import { useLayoutEffect, useRef, useState, type ClipboardEvent } from "react";

import { byteSize } from "@/model/attachments";
import { clipboardFiles, insertPaths } from "@/model/composerFiles";
import type { DraftFile } from "@/model/draftFiles";

import { cn } from "./cn";
import { AttachIcon, CloseIcon, ReadFileIcon, RetryIcon, SendIcon } from "./icons";
import { IconButton } from "./IconButton";
import { Lightbox } from "./Lightbox";
import { Spinner } from "./Spinner";
import { Tooltip } from "./Tooltip";

export type ComposerAttachment = Omit<DraftFile, "file" | "mime" | "uploaded">;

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
  const preview = attachments.find((file) => file.id === previewId);
  if (!attachments.length) return null;
  return (
    <div className="flex flex-wrap gap-2 px-1.5 pt-1.5">
      {attachments.map((file) => {
        const failed = file.state === "failed";
        const uploading = file.state === "uploading";
        const border = failed ? "border-danger" : "border-border";
        return (
          <div key={file.id} className="relative min-w-0 max-w-full">
            {file.previewUrl ? (
              <button
                type="button"
                aria-label={`查看 ${file.name}`}
                onClick={() => setPreviewId(file.id)}
                className={cn("block size-14 cursor-pointer rounded-lg border", border, uploading && "opacity-60")}
              >
                <img src={file.previewUrl} alt="" className="size-full rounded-lg object-cover" />
              </button>
            ) : (
              // oxlint-disable-next-line bonfire/spacing-scale -- attachment chips use 10 px horizontal padding
              <div className={cn("flex h-14 min-w-0 items-center gap-2 rounded-lg border bg-surface-sunken px-2.5", border, uploading && "opacity-60")}>
                <ReadFileIcon aria-hidden className="size-4 shrink-0 text-secondary" />
                <div className="min-w-0 max-w-40 pr-3">
                  <div className="truncate text-sm text-text">{file.name}</div>
                  <div className="text-xs text-secondary">{byteSize(file.size) || "0 B"}</div>
                </div>
              </div>
            )}
            {uploading || (failed && onRetry) ? (
              <div className="pointer-events-none absolute inset-0 flex items-center justify-center">
                {uploading ? <Spinner label={`正在上传 ${file.name}`} /> : (
                  <div className="pointer-events-auto">
                    <IconButton icon={RetryIcon} variant="secondary" size="sm" shape="round" label={`重新上传 ${file.name}`} onClick={() => onRetry?.(file.id)} />
                  </div>
                )}
              </div>
            ) : null}
            {onRemove ? (
              <div className="absolute top-0 right-0">
                <IconButton icon={CloseIcon} variant="secondary" size="compact" shape="round" label={`移除 ${file.name}`} onClick={() => onRemove(file.id)} />
              </div>
            ) : null}
          </div>
        );
      })}
      <Lightbox open={Boolean(preview?.previewUrl)} onOpenChange={(open) => { if (!open) setPreviewId(undefined); }} src={preview?.previewUrl} title={preview?.name ?? ""} />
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
      <IconButton icon={AttachIcon} label={imagesOnly ? "添加图片" : "添加图片或文件"} onClick={() => input.current?.click()} />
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

export function useComposerField(value: string, onChange: (value: string) => void, maxHeight = 200) {
  const field = useRef<HTMLTextAreaElement>(null);
  const pendingCaret = useRef<number>(undefined);
  useLayoutEffect(() => {
    const element = field.current;
    if (!element) return;
    // Grow with the text up to the height limit.
    element.style.height = "auto";
    element.style.height = `${Math.min(element.scrollHeight, maxHeight)}px`;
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
