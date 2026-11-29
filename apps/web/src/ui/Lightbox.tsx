import { Dialog as Base } from "@base-ui/react/dialog";

import { CloseIcon, UpdateIcon } from "./icons";
import { IconButton } from "./IconButton";

/**
 * Full-size image preview overlay (ui-guidelines 6.3, 8.1): Escape or
 * clicking the backdrop closes it; offers a safe download when `downloadUrl`
 * is provided.
 */
export function Lightbox({
  open,
  onOpenChange,
  src,
  title,
  downloadName,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  src?: string;
  title: string;
  downloadName?: string;
}) {
  return (
    <Base.Root open={open} onOpenChange={onOpenChange}>
      <Base.Portal>
        <Base.Backdrop className="fixed inset-0 z-50 bg-overlay/70 transition-opacity duration-base data-[ending-style]:opacity-0 data-[starting-style]:opacity-0" />
        <Base.Popup className="fixed top-1/2 left-1/2 z-50 flex max-h-[90dvh] w-[min(64rem,calc(100vw-2rem))] -translate-x-1/2 -translate-y-1/2 flex-col overflow-hidden rounded-xl border border-border bg-surface-raised shadow-lg outline-none transition-opacity duration-base data-[ending-style]:opacity-0 data-[starting-style]:opacity-0">
          <div className="flex items-center gap-2 border-b border-border py-2 pr-2 pl-4">
            <Base.Title className="min-w-0 flex-1 truncate text-sm font-medium text-text">{title}</Base.Title>
            {src ? (
              <a
                href={src}
                download={downloadName || title || "image"}
                rel="noopener noreferrer"
                aria-label={`下载 ${downloadName || title || "图片"}`}
                className="inline-flex size-8 items-center justify-center rounded-lg text-secondary outline-none hover:bg-hover hover:text-text focus-visible:outline-2 focus-visible:outline-focus pointer-coarse:size-11"
              >
                <UpdateIcon aria-hidden className="size-4" />
              </a>
            ) : null}
            <Base.Close render={<IconButton icon={CloseIcon} label="关闭图片预览" noTooltip />} />
          </div>
          <div className="flex min-h-0 flex-1 items-center justify-center overflow-auto bg-surface-sunken p-4">
            {src ? <img src={src} alt={title} className="max-h-[75dvh] max-w-full rounded-lg object-contain" /> : null}
          </div>
        </Base.Popup>
      </Base.Portal>
    </Base.Root>
  );
}
