import { FoldE } from "./layoutE/FoldE";
import { PcE } from "./layoutE/PcE";
import { PhoneE } from "./layoutE/PhoneE";
import { useForm } from "./layoutE/useForm";

/**
 * E「稳」 (19-pick: 19-agy M1 + F1 + P1), by the window's width
 * (ui-guidelines 8.7):
 *
 * - under 600 px, a phone (PhoneE): the bottom tabs 现在 / 项目 / 电脑;
 *   等你 as a strip of cards, the Keepers with a dispatch button, the
 *   running Leaders in two lines;
 * - 600 to 1100, a Fold's inner screen (FoldE): a 52 px rail, a 264 px
 *   tree, the session;
 * - from 1100, a desktop (PcE): the 「态势台」 home (等你 band, Keeper
 *   cards with a line to dispatch, the Leader table with 插话 and 中断 in
 *   each row), and three columns for a session.
 *
 * The SuperAgent is to the right everywhere: a page on the phone, the
 * session's column on the Fold, a 420 px drawer (⌘J) on the desktop.
 * The pieces are in ./layoutE/.
 */
export function LayoutE({ initialSession }: { initialSession?: string }) {
  const form = useForm();
  // The desktop opens on its home; a session given (the gallery's wide frames) waits for a click there.
  if (form === "pc") return <PcE key="pc" />;
  if (form === "fold") return <FoldE key="fold" initialSession={initialSession} />;
  return <PhoneE key="phone" initialSession={initialSession} />;
}

/** Layout E with this session open, in whichever form the window takes (/dev/frame/session/<state>?variant=E). */
export function LayoutESession({ sessionId }: { sessionId: string }) {
  const form = useForm();
  if (form === "pc") return <PcE key="pc" initialSession={sessionId} />;
  if (form === "fold") return <FoldE key="fold" initialSession={sessionId} />;
  return <PhoneE key="phone" initialSession={sessionId} />;
}
