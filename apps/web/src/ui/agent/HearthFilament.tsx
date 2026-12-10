import { cn } from "../cn";

export type HearthFilamentState = "idle" | "working" | "needs";

export interface HearthFilamentProps {
  state: HearthFilamentState;
  /** Optional horizontal inset override; defaults to `inset-x-4`. */
  inset?: "md" | "sm";
}

/**
 * Top-edge hearth filament signature (design-system 5.3):
 * - `working`: 1.5 px ember hairline breathing on a 3.2 s cadence (static under reduced motion)
 * - `needs`: steady red hairline (no animation)
 * - `idle`: faded out
 *
 * Place inside any `relative` container (Composer shell, phone home Fire Keeper row).
 */
export function HearthFilament({ state, inset = "md" }: HearthFilamentProps) {
  return (
    <span
      aria-hidden
      data-hearth-filament=""
      data-filament-state={state}
      className={cn(
        "pointer-events-none absolute top-0 motion-filament",
        inset === "sm" ? "inset-x-3" : "inset-x-4",
      )}
    />
  );
}
