import { IconButton } from "@/ui/IconButton";
import { Notice } from "@/ui/Notice";
import { COPY_FAILED, copyIconProps, useCopy } from "@/ui/useCopy";

/**
 * Monospace command line with a copy button that flips to a check for 1.5 s
 * (ui-guidelines 2.2, 3.3). Shared by Firelink update and SetupList.
 */
export function CopyableCommand({ command, label = "命令" }: { command: string; label?: string }) {
  const { state, copy } = useCopy();
  const copiedLabel = `已复制${label}`;

  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex items-center gap-2 rounded-md bg-surface-sunken px-3 py-2">
        <code className="min-w-0 flex-1 select-all break-all font-mono text-sm text-text">{command}</code>
        <IconButton
          {...copyIconProps(state, `复制${label}`, copiedLabel)}
          size="sm"
          variant="ghost"
          noTooltip
          onClick={() => void copy(command, copiedLabel)}
        />
      </div>
      {state === "failed" ? <Notice tone="error" live={false}>{COPY_FAILED}</Notice> : null}
    </div>
  );
}
