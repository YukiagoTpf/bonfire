function copySelection(text: string): boolean {
  if (typeof document.execCommand !== "function") return false;

  const active = document.activeElement;
  const field = active instanceof HTMLInputElement || active instanceof HTMLTextAreaElement ? active : null;
  const start = field?.selectionStart;
  const end = field?.selectionEnd;
  const direction = field?.selectionDirection;
  const selection = document.getSelection();
  const ranges = selection ? Array.from({ length: selection.rangeCount }, (_, i) => selection.getRangeAt(i).cloneRange()) : [];
  const anchor = selection?.anchorNode;
  const anchorOffset = selection?.anchorOffset ?? 0;
  const focus = selection?.focusNode;
  const focusOffset = selection?.focusOffset ?? 0;

  const area = document.createElement("textarea");
  area.value = text;
  area.readOnly = true;
  area.tabIndex = -1;
  area.style.cssText = "position:fixed;top:0;left:-9999px";
  // Keep focus inside the current dialog, including sheets with a focus trap.
  const container = active?.closest('dialog, [role="dialog"], [role="alertdialog"]') ?? document.body;
  try {
    container.append(area);
    area.focus({ preventScroll: true });
    if (document.activeElement !== area) return false;
    area.select();
    return document.execCommand("copy") === true;
  } finally {
    area.remove();
    if (active instanceof HTMLElement || active instanceof SVGElement) active.focus({ preventScroll: true });
    if (selection) {
      selection.removeAllRanges();
      if (ranges.length === 1 && anchor && focus && typeof selection.setBaseAndExtent === "function") {
        selection.setBaseAndExtent(anchor, anchorOffset, focus, focusOffset);
      } else {
        for (const range of ranges) selection.addRange(range);
      }
    }
    if (field && start != null && end != null) field.setSelectionRange(start, end, direction ?? undefined);
  }
}

/** Copies plain text, falling back when a clipboard API is missing or refuses the write. */
export async function copyText(text: string): Promise<boolean> {
  try {
    const desktop = window.bonfireDesktop;
    if (desktop?.copyText && (await desktop.copyText(text)) === true) return true;
  } catch { /* Try the browser clipboard. */ }
  try {
    if (window.isSecureContext && navigator.clipboard?.writeText) {
      if ((await navigator.clipboard.writeText(text)) === undefined) return true;
    }
  } catch { /* Try copying a selection. */ }
  try {
    return copySelection(text);
  } catch {
    return false;
  }
}
