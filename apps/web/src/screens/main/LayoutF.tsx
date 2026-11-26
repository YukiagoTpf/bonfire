import { FoldLayout } from "./layoutF/Fold";
import { PcLayout } from "./layoutF/Pc";
import { PhoneLayout } from "./layoutF/Phone";
import { useForm } from "./layoutF/useForm";

/**
 * F「快」 (docs/web-ui.md section 5; 19-pick 布局 F with agy notes 2, 4, 6):
 * the fewest steps to dispatch and to answer.
 *
 * - Phone (under 600 px): no tab bar; 等你 stacked, a pulse card per
 *   Keeper, 「跟 Keeper 说」 always at the foot; the SuperAgent is the page
 *   to the right (layoutF/Phone.tsx).
 * - Fold open (600–1100 px): the home in two columns (what needs you,
 *   what runs); a session is 544 + a 272 context rail; the SuperAgent
 *   comes over the right as a 420 panel (layoutF/Fold.tsx).
 * - Desktop (from 1100 px): one screen, 184 + 716 + 540: filters, every
 *   Leader in two lines by Keeper with its buttons, the selected session;
 *   keys J/K, Enter, I, ., A; ⌘J for the SuperAgent (layoutF/Pc.tsx).
 *
 * `LayoutF` is the main screen; `LayoutFSession` opens straight on a
 * session, for /dev/frame/session/<state>. On a Fold the home opens first
 * whatever the gallery picks: its home is the two columns.
 */
export function LayoutF({ initialSession }: { initialSession?: string }) {
  const form = useForm();
  if (form === "phone") return <PhoneLayout key="phone" initialSession={initialSession} />;
  if (form === "fold") return <FoldLayout key="fold" />;
  return <PcLayout key="pc" initialSession={initialSession} />;
}

export function LayoutFSession({ sessionId }: { sessionId: string }) {
  const form = useForm();
  if (form === "phone") return <PhoneLayout key="phone" initialSession={sessionId} />;
  if (form === "fold") return <FoldLayout key="fold" initialSession={sessionId} />;
  return <PcLayout key="pc" initialSession={sessionId} />;
}
