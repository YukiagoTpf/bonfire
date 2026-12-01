import { useEffect, useState } from "react";

import { CopyIcon, DoneIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Notice } from "@/ui/Notice";

const COPIED_MS = 1500;

/**
 * Monospace command line with a copy button that flips to a check for 1.5 s
 * (ui-guidelines 2.2, 3.3). Shared by Firelink update and SetupList.
 */
export function CopyableCommand({ command, label = "命令" }: { command: string; label?: string }) {
  const [copied, setCopied] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!copied) return;
    const timer = setTimeout(() => setCopied(false), COPIED_MS);
    return () => clearTimeout(timer);
  }, [copied]);

  async function onCopy() {
    setError(null);
    try {
      await navigator.clipboard.writeText(command);
      setCopied(true);
    } catch {
      setCopied(false);
      setError("没复制成功，可以选中命令手动复制");
    }
  }

  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex items-center gap-2 rounded-md bg-surface-sunken px-3 py-2">
        <code className="min-w-0 flex-1 select-all break-all font-mono text-sm text-text">{command}</code>
        <IconButton
          icon={copied ? DoneIcon : CopyIcon}
          label={copied ? `已复制${label}` : `复制${label}`}
          size="sm"
          variant="ghost"
          noTooltip
          onClick={() => void onCopy()}
        />
      </div>
      {error ? (
        <Notice tone="error" onDismiss={() => setError(null)}>
          {error}
        </Notice>
      ) : null}
    </div>
  );
}
