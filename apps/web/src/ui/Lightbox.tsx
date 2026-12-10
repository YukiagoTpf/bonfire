import { CloseIcon, UpdateIcon } from "./icons";
import { IconButton } from "./IconButton";
import { useOpenFile } from "./openActions";
import { OverlayClose, OverlayDialog, OverlayTitle } from "./Overlay";

/**
 * Full-size image preview overlay built on the unified Overlay system
 * (ui-guidelines 6.3, 8.1): Escape or clicking the backdrop closes it;
 * offers a safe download when `src` is provided.
 */
export function Lightbox({
  open,
  onOpenChange,
  src,
  title,
  downloadName,
  downloadFile,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  src?: string;
  title: string;
  downloadName?: string;
  downloadFile?: { path?: string; type: string };
}) {
  const openFile = useOpenFile(downloadFile?.path, downloadName || title || "image", downloadFile?.type);
  const downloadLabel = `${openFile ? "打开" : "下载"} ${downloadName || title || "图片"}`;
  return (
    <OverlayDialog open={open} onOpenChange={onOpenChange} variant="lightbox">
      <div className="pointer-events-auto flex w-full shrink-0 items-center justify-between gap-3">
        <OverlayTitle className="min-w-0 truncate rounded-full bg-overlay/50 px-3 py-1.5 text-xs font-medium text-on-badge">
          {title}
        </OverlayTitle>
        <div className="flex shrink-0 items-center gap-1 rounded-full bg-overlay/50 p-1 [&_a]:text-on-badge [&_a]:hover:bg-on-badge/15 [&_a]:hover:text-on-badge [&_a]:active:bg-on-badge/25 [&_button]:text-on-badge [&_button]:hover:bg-on-badge/15 [&_button]:hover:text-on-badge [&_button]:active:bg-on-badge/25">
          {src ? (
            <IconButton
              icon={UpdateIcon}
              label={downloadLabel}
              size="sm"
              shape="round"
              render={
                <a
                  href={src}
                  onClick={openFile}
                  download={downloadName || title || "image"}
                  rel="noopener noreferrer"
                  aria-label={downloadLabel}
                />
              }
            />
          ) : null}
          <OverlayClose render={<IconButton icon={CloseIcon} label="关闭图片预览" size="sm" shape="round" noTooltip />} />
        </div>
      </div>
      <div className="flex min-h-0 w-full flex-1 items-center justify-center py-4">
        {src ? <img src={src} alt={title} className="pointer-events-auto max-h-full max-w-full rounded-lg object-contain shadow-dialog" /> : null}
      </div>
    </OverlayDialog>
  );
}
