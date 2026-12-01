import { hasFileDrag } from "@/model/composerFiles";

function prevent(event: DragEvent): void {
  if (hasFileDrag(event)) event.preventDefault();
}

/** Chromium otherwise opens an OS file dropped outside a session. */
export function preventWindowFileDrop(): void {
  window.addEventListener("dragover", prevent);
  window.addEventListener("drop", prevent);
}
