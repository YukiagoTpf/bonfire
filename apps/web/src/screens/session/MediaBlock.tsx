import { useEffect, useRef, useState } from "react";

import { attachmentKind, byteSize, safeMediaUrl } from "@/model/attachments";
import { useMediaUrl } from "@/model/hub";
import type { AttachmentView } from "@/model/types";
import { cn } from "@/ui/cn";
import { AttachIcon, ImageIcon, ReadFileIcon, RetryIcon, UpdateIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Lightbox } from "@/ui/Lightbox";
import { useOpenFile } from "@/ui/openActions";

type Preview = { src: string; title: string; name: string; path?: string; type: string };

const isTextLike = (mime: string, name: string) =>
  mime.startsWith("text/") || mime === "application/pdf" || mime === "application/json" || /\.(?:html?|pdf|md|txt|json|csv|ya?ml)$/iu.test(name);

/**
 * Images, videos and downloadable files attached to a turn or shared by the
 * agent (docs/protocol.md §3.4, §6.1). Bytes load over same-origin
 * GET /v1/blobs/{id}?session=... using the browser's cookie; attachments are
 * never rendered as HTML or inline SVG.
 */
export function MediaBlock({ files, align = "start" }: { files: readonly AttachmentView[]; align?: "start" | "end" }) {
  const [preview, setPreview] = useState<Preview | null>(null);
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const focusTimer = useRef<number | undefined>(undefined);
  useEffect(
    () => () => {
      window.clearTimeout(focusTimer.current);
    },
    [],
  );
  if (files.length === 0) return null;

  const openPreview = (target: Preview, trigger: HTMLButtonElement) => {
    window.clearTimeout(focusTimer.current);
    triggerRef.current = trigger;
    setPreview(target);
  };

  const images: AttachmentView[] = [];
  const videos: AttachmentView[] = [];
  const docs: AttachmentView[] = [];
  for (const file of files) {
    const kind = attachmentKind(file.mime, file.name);
    if (kind === "image") images.push(file);
    else if (kind === "video") videos.push(file);
    else docs.push(file);
  }

  const end = align === "end";
  return (
    <div className={cn("flex flex-col gap-2", end ? "items-end" : "items-start")}>
      {images.length > 0 ? (
        <div className={cn("flex max-w-full flex-wrap gap-2", end ? "justify-end" : "justify-start")}>
          {images.map((img) => (
            <ImageThumb key={img.id} file={img} agent={!end} onPreview={openPreview} />
          ))}
        </div>
      ) : null}
      {videos.map((video) => (
        <VideoItem key={video.id} file={video} />
      ))}
      {docs.length > 0 ? (
        <ul aria-label="文件" className={cn("flex max-w-full flex-wrap gap-2", end ? "justify-end" : "justify-start")}>
          {docs.map((doc) => (
            <li key={doc.id} className="max-w-full">
              <FileCard file={doc} />
            </li>
          ))}
        </ul>
      ) : null}
      <Lightbox
        open={preview !== null}
        onOpenChange={(open) => {
          if (!open) {
            setPreview(null);
            const trigger = triggerRef.current;
            triggerRef.current = null;
            if (trigger) {
              window.clearTimeout(focusTimer.current);
              // Base UI restores focus after its 160 ms dialog exit; cover backdrop-click / Safari fallback to body.
              focusTimer.current = window.setTimeout(() => {
                if (trigger.isConnected && (document.activeElement === null || document.activeElement === document.body)) {
                  trigger.focus();
                }
              }, 220);
            }
          }
        }}
        src={preview?.src}
        title={preview?.title ?? "图片"}
        downloadName={preview?.name}
        downloadFile={preview ?? undefined}
      />
    </div>
  );
}

function ImageThumb({
  file,
  agent,
  onPreview,
}: {
  file: AttachmentView;
  agent: boolean;
  onPreview: (target: Preview, trigger: HTMLButtonElement) => void;
}) {
  const [failed, setFailed] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const rawUrl = safeMediaUrl(file.url);
  const resolved = useMediaUrl(rawUrl, attempt);
  const url = resolved.url;
  const label = file.name || "图片";

  if (!rawUrl || failed || resolved.failed) {
    return (
      <div className="flex items-center gap-2 rounded-lg border border-border bg-surface px-3 py-2 text-xs text-secondary">
        <ImageIcon aria-hidden className="size-4 shrink-0 text-tertiary" />
        <span className="max-w-44 truncate">{failed || resolved.failed ? "图片没加载出来" : label}</span>
        {rawUrl && (failed || resolved.failed) ? (
          <IconButton
            icon={RetryIcon}
            size="sm"
            variant="ghost"
            label={`重试加载${label}`}
            onClick={() => {
              setFailed(false);
              setAttempt((n) => n + 1);
            }}
          />
        ) : null}
      </div>
    );
  }

  if (!url) {
    return (
      <div className="flex items-center gap-2 rounded-lg border border-border bg-surface px-3 py-2 text-xs text-secondary">
        <ImageIcon aria-hidden className="size-4 shrink-0 text-tertiary" />
        <span className="max-w-44 truncate">{label}</span>
      </div>
    );
  }

  return (
    <button
      type="button"
      aria-label={`查看图片 ${label}`}
      onClick={(event) => onPreview({ src: url, title: label, name: file.name || "image.png", path: rawUrl, type: file.mime }, event.currentTarget)}
      className={cn(
        "press cursor-pointer overflow-hidden rounded-lg border border-border bg-surface p-0 outline-none hover:border-border-strong focus-visible:ring-2 focus-visible:ring-focus/45 focus-visible:ring-offset-2 focus-visible:ring-offset-bg",
        agent && "inline-flex max-w-full items-start",
      )}
    >
      <img
        key={attempt}
        src={url}
        alt={label}
        loading="lazy"
        onError={() => setFailed(true)}
        className={agent ? "block min-w-0 max-h-80 max-w-112 object-cover motion-fade" : "block max-h-40 max-w-60 object-cover"}
      />
    </button>
  );
}

function VideoItem({ file }: { file: AttachmentView }) {
  const [failed, setFailed] = useState(false);
  const resolved = useMediaUrl(safeMediaUrl(file.url));
  const url = resolved.url;
  const openFile = useOpenFile(file.url, file.name || "video.mp4", file.mime);
  if (!url || failed || resolved.failed) return <FileCard file={file} />;
  const label = file.name || "视频";
  const size = byteSize(file.size);
  return (
    <div className="flex w-full max-w-sm flex-col gap-1.5 rounded-lg border border-border bg-surface p-2">
      {/* Agent-shared clips carry no separate caption track; controls allow playback or download. */}
      {/* oxlint-disable-next-line jsx-a11y/media-has-caption -- user/agent recorded video clips have no caption track */}
      <video controls preload="metadata" src={url} aria-label={label} onError={() => setFailed(true)} className="max-h-60 w-full rounded-md bg-bg" />
      <div className="flex items-center gap-2 px-1 text-xs text-secondary">
        <span className="min-w-0 flex-1 truncate text-text">{label}</span>
        {size ? <span className="shrink-0 tabular-nums">{size}</span> : null}
        <a
          href={url}
          onClick={openFile}
          download={file.name || "video.mp4"}
          rel="noopener noreferrer"
          aria-label={`${openFile ? "打开" : "下载"} ${label}`}
          className="press press-icon relative inline-flex size-ctl-sm shrink-0 items-center justify-center rounded-md text-secondary outline-none hover:bg-hover hover:text-text active:bg-selected focus-visible:ring-2 focus-visible:ring-focus/45 focus-visible:ring-offset-2 focus-visible:ring-offset-bg pointer-coarse:after:absolute pointer-coarse:after:-inset-1"
        >
          <UpdateIcon aria-hidden className="size-4" />
        </a>
      </div>
    </div>
  );
}

/**
 * A downloadable file card (ui-guidelines 1.1, 1.4, 2.3): whole row opens
 * the download, trailing icon hints the action. HTML and SVG files always
 * use this card and are never rendered as HTML.
 */
function FileCard({ file }: { file: AttachmentView }) {
  const resolved = useMediaUrl(safeMediaUrl(file.url));
  const url = resolved.failed ? undefined : resolved.url;
  const name = file.name || "文件";
  const openFile = useOpenFile(file.url, name, file.mime);
  const size = byteSize(file.size);
  const html = file.mime.toLowerCase().startsWith("text/html") || /\.html?$/iu.test(name);
  const meta = [html ? "HTML" : "", size].filter(Boolean).join(" · ");
  const Icon = isTextLike(file.mime, name) ? ReadFileIcon : AttachIcon;

  const content = (
    <>
      <Icon aria-hidden className="size-4 shrink-0 text-tertiary" />
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="truncate text-sm font-medium text-text">{name}</span>
        {meta ? <span className="truncate text-xs text-secondary tabular-nums">{meta}</span> : null}
      </span>
      {url ? <UpdateIcon aria-hidden className="size-4 shrink-0 text-tertiary" /> : null}
    </>
  );

  if (!url) {
    return <div className="flex min-h-ctl-row max-w-72 items-center gap-2 rounded-lg border border-border bg-surface px-3 py-2">{content}</div>;
  }

  return (
    <a
      href={url}
      onClick={openFile}
      download={name}
      rel="noopener noreferrer"
      aria-label={`${openFile ? "打开" : "下载"} ${name}`}
      className="press flex min-h-ctl-row max-w-72 items-center gap-2 rounded-lg border border-border bg-surface px-3 py-2 outline-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
    >
      {content}
    </a>
  );
}
