import { NamesProvider } from "@/model/names";

import { useForm } from "./layoutE/useForm";
import { FoldH } from "./layoutH/FoldH";
import { H_NAMES } from "./layoutH/names";
import { PcH } from "./layoutH/PcH";
import { PhoneH } from "./layoutH/PhoneH";

/**
 * H (discussion 20, the user's pick of 2026-11-27): layout E's home with
 * layout F's sidebar, in one strip like an assistant app's shell:
 * sidebar | Fire Keeper | home, opening on the Fire Keeper.
 *
 * - Under 600 px (PhoneH): the strip by swipes and the bar; the home is
 *   the Smiths with 「派活」, the running Leaders by project, 独行.
 * - 600 to 1100 (FoldH): the same strip; the home is the tree and the
 *   session side by side.
 * - From 1100 (PcH): the 184 px sidebar stays; the rest is the two pages,
 *   ⌘J or a trackpad swipe between them; the home is the Smith cards and
 *   the Leader monitor.
 *
 * No 「等你」 anywhere: what asks has a red dot on its own row and opens
 * in place. The user's agent is called Fire Keeper, a project's Keeper
 * 「<project> Smith」, on screen only (H_NAMES; code keeps super, keeper).
 */
export function LayoutH({ initialSession }: { initialSession?: string }) {
  const form = useForm();
  return (
    <NamesProvider names={H_NAMES}>
      {/* The desktop opens on the Fire Keeper; a session given (the gallery's wide frames) waits for a click. */}
      {form === "pc" ? <PcH key="pc" /> : form === "fold" ? <FoldH key="fold" initialSession={initialSession} /> : <PhoneH key="phone" initialSession={initialSession} />}
    </NamesProvider>
  );
}

/** Layout H with this session open, in whichever form the window takes (/dev/frame/session/<state>?variant=H). */
export function LayoutHSession({ sessionId }: { sessionId: string }) {
  const form = useForm();
  return (
    <NamesProvider names={H_NAMES}>
      {form === "pc" ? <PcH key="pc" initialSession={sessionId} /> : form === "fold" ? <FoldH key="fold" initialSession={sessionId} /> : <PhoneH key="phone" initialSession={sessionId} />}
    </NamesProvider>
  );
}
