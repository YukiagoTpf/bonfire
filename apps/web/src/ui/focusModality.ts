/**
 * Tracks whether the user is currently navigating by pointer or keyboard so
 * mouse-closed popups/menus do not flash a keyboard focus ring or trigger a
 * focus-opened tooltip on the returning trigger element.
 */

let installed = false;
let lastModality: "pointer" | "keyboard" = "keyboard";

function setModality(next: "pointer" | "keyboard") {
  lastModality = next;
  if (typeof document !== "undefined") {
    document.documentElement.dataset.inputModality = next;
  }
}

export function installFocusModalityTracker(): void {
  if (installed || typeof document === "undefined") return;
  installed = true;

  document.addEventListener(
    "pointerdown",
    () => {
      setModality("pointer");
    },
    { capture: true, passive: true },
  );

  document.addEventListener(
    "keydown",
    (event) => {
      if (event.metaKey || event.ctrlKey || event.altKey) return;
      if (
        event.key === "Tab" ||
        event.key === "ArrowUp" ||
        event.key === "ArrowDown" ||
        event.key === "ArrowLeft" ||
        event.key === "ArrowRight" ||
        event.key === "Enter" ||
        event.key === " " ||
        event.key === "Escape" ||
        event.key === "Home" ||
        event.key === "End"
      ) {
        setModality("keyboard");
      }
    },
    { capture: true, passive: true },
  );
}

export function isPointerModality(): boolean {
  return lastModality === "pointer";
}
