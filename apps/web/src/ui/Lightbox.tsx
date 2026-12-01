import { Dialog as Base } from "@base-ui/react/dialog";

import { useBackHandler } from "./back";
import { CloseIcon, UpdateIcon } from "./icons";
import { IconButton } from "./IconButton";
import { useOpenFile } from "./openActions";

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
  downloadFile,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  src?: string;
  title: string;
  downloadName?: string;
  downloadFile?: { path?: string; type: string };
}) {
  useBackHandler(open, () => { onOpenChange(false); return true; });
  const openFile = useOpenFile(downloadFile?.path, downloadName || title || "image", downloadFile?.type);
  const downloadLabel = `${openFile ? "打开" : "下载"} ${downloadName || title || "图片"}`;
  return (
    <Base.Root open={open} onOpenChange={onOpenChange}>
      <Base.Portal>
        <Base.Backdrop className="fixed inset-0 z-50 bg-overlay/80 motion-scrim" />
        <Base.Popup className="pointer-events-none fixed inset-4 z-50 mx-auto flex max-w-5xl flex-col items-center outline-none motion-dialog">
          <div className="pointer-events-auto flex w-full shrink-0 items-center justify-between gap-3">
            <Base.Title className="min-w-0 truncate rounded-full bg-overlay/50 px-3 py-1.5 text-xs font-medium text-on-badge">
              {title}
            </Base.Title>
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
              <Base.Close render={<IconButton icon={CloseIcon} label="关闭图片预览" size="sm" shape="round" noTooltip />} />
            </div>
          </div>
          <div className="flex min-h-0 w-full flex-1 items-center justify-center py-4">
            {src ? <img src={src} alt={title} className="pointer-events-auto max-h-full max-w-full rounded-lg object-contain shadow-dialog" /> : null}
          </div>
        </Base.Popup>
      </Base.Portal>
    </Base.Root>
  );
}
