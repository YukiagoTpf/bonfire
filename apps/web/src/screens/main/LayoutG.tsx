import { Cockpit } from "./layoutG/Cockpit";
import { Mobile } from "./layoutG/Mobile";
import { useForm } from "./layoutG/useForm";

/**
 * G「微操」 (19-pick, layout G with agy notes 1 and 5): one page per
 * Keeper, paged through the repos, on phones; the Keeper page beside the
 * session along a Fold's hinge; a multi-pane cockpit on a PC. The form
 * follows the window's width: under 600 px, 600 to 1100, from 1100
 * (layoutG/useForm.ts). `LayoutGSession` is its session page, for
 * /dev/frame/session/<state>: on a phone that session pushed over the
 * repo pages, on a Fold on the right half, on a PC in one pane.
 */
export function LayoutG({ initialSession }: { initialSession?: string }) {
  const form = useForm();
  if (form === "pc") return <Cockpit initialSession={initialSession} />;
  return <Mobile key={form} form={form} initialSession={initialSession} />;
}

export function LayoutGSession({ sessionId }: { sessionId: string }) {
  const form = useForm();
  if (form === "pc") return <Cockpit initialSession={sessionId} startMode="single" />;
  return <Mobile key={form} form={form} initialSession={sessionId} />;
}
