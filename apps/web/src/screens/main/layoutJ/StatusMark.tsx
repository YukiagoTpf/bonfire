import { cn } from "@/ui/cn";

import type { WallState } from "./model";

/**
 * A session's state as one small mark (discussion 22, section 7), never
 * the only thing that says it (4.3): the row's or tile's label says the
 * word too, and the hover label shows it.
 *
 * - 要你回答: the red dot (the user's pick; the state tokens' red).
 * - 出错: a red 「!」, a different shape from the dot.
 * - 工作中: the working dot, breathing; still under reduced motion.
 * - 做完没看: the new-progress dot, solid; the name beside it goes bold.
 * - 空闲: nothing, the space kept so names line up.
 *
 * The colours are Bonfire's state tokens (ui-guidelines 4.3: waiting
 * red, working amber, new green), not the green and ink of the reference
 * apps, so the same state looks the same across the app.
 */
export function StatusMark({ state, size = "md" }: { state: WallState; size?: "sm" | "md" }) {
  const box = size === "sm" ? "size-3" : "size-4";
  if (state === "error")
    return (
      <span aria-hidden className={cn("inline-flex shrink-0 items-center justify-center text-xs leading-none font-medium text-danger", box)}>
        !
      </span>
    );
  return (
    <span aria-hidden className={cn("inline-flex shrink-0 items-center justify-center", box)}>
      {state === "asks" ? <span className="size-2 rounded-full bg-waiting transition duration-slow ease-spring starting:scale-0 starting:opacity-0" /> : null}
      {state === "working" ? (
        // oxlint-disable-next-line bonfire/no-decorative-animation -- discussion 22 section 7 asks for a breathing working dot; it shows real work like the spinner, and stops under reduced motion
        <span className="size-2 animate-breathe rounded-full bg-working" />
      ) : null}
      {state === "unseen" ? <span className="size-2 rounded-full bg-new" /> : null}
    </span>
  );
}

/**
 * A name's classes, bold while done and unseen. Written out whole, not
 * through cn(): tailwind-merge takes text-row (a size) for a colour and
 * drops it beside text-text.
 */
export function unseenName(unseen: boolean): string {
  return unseen ? "min-w-0 truncate text-row font-medium text-text" : "min-w-0 truncate text-row text-text";
}
