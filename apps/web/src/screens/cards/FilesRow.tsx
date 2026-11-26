import type { FileData } from "@/model/cards";
import { AttachIcon, ImageIcon } from "@/ui/icons";

/** Files a question came with (docs/layout.md 11.2), one small label each. */
export function FilesRow({ files }: { files: readonly FileData[] }) {
  if (files.length === 0) return null;
  return (
    <ul aria-label="附件" className="flex flex-wrap gap-1.5">
      {files.map((file) => (
        <li key={file.name} className="flex min-w-0 items-center gap-1 rounded-md border border-border bg-surface-sunken px-2 py-0.5 text-xs text-secondary">
          {file.kind === "image" ? <ImageIcon aria-hidden className="size-3.5 shrink-0" /> : <AttachIcon aria-hidden className="size-3.5 shrink-0" />}
          <span className="max-w-40 truncate">{file.name}</span>
        </li>
      ))}
    </ul>
  );
}
