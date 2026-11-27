import { NamesProvider } from "@/model/names";

import { useForm } from "./layoutE/useForm";
import { LayoutH, LayoutHSession } from "./LayoutH";
import { H_NAMES } from "./layoutH/names";
import { PcI } from "./layoutI/PcI";

/**
 * I (discussion 22, 方案一「仓库工作区」): layout H everywhere, except on a
 * desktop (from 1100 px), which works like herdr: a sidebar of repos by
 * computer (the Fire Keeper first, settings last, no list of agents);
 * a repo's main area has a tab for its Smith and one per Leader, splits
 * up to 2×2 by dragging a tab to an edge, a Worker beside its Leader, and
 * the inspector with ⌘I. Under 1100 px it is exactly layout H.
 */
export function LayoutI({ initialSession }: { initialSession?: string }) {
  const form = useForm();
  if (form !== "pc") return <LayoutH initialSession={initialSession} />;
  // The desktop opens on the Fire Keeper, as layout H does; a session given (the gallery's wide frames) waits for a click.
  return (
    <NamesProvider names={H_NAMES}>
      <PcI key="pc" />
    </NamesProvider>
  );
}

/** Layout I with this session open (/dev/frame/session/<state>?variant=I): on a desktop in its repo, else layout H's. */
export function LayoutISession({ sessionId }: { sessionId: string }) {
  const form = useForm();
  if (form !== "pc") return <LayoutHSession sessionId={sessionId} />;
  return (
    <NamesProvider names={H_NAMES}>
      <PcI key="pc" initialSession={sessionId} />
    </NamesProvider>
  );
}
