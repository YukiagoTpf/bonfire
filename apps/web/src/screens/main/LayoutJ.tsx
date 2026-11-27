import { NamesProvider } from "@/model/names";

import { useForm } from "./layoutE/useForm";
import { LayoutH, LayoutHSession } from "./LayoutH";
import { H_NAMES } from "./layoutH/names";
import { PcJ } from "./layoutJ/PcJ";

/**
 * J (discussion 22, 方案二「监看墙」): layout H everywhere but the desktop.
 * From 1100 px the desktop is a monitor wall: a 240 px sidebar (search;
 * computer → repo → Smith and Leaders), tabs over the main area (「全部」,
 * one per repo, 改动), and the Fire Keeper docked on the right, ⌘J to fold
 * it. Each tile of the wall reads, interjects, stops and answers without
 * opening the session. Under 1100 px it is layout H as it is.
 */
export function LayoutJ({ initialSession }: { initialSession?: string }) {
  const form = useForm();
  if (form !== "pc") return <LayoutH initialSession={initialSession} />;
  return (
    <NamesProvider names={H_NAMES}>
      {/* Like H, the desktop opens on the wall; a session given (the gallery's wide frames) waits for a click. */}
      <PcJ key="pc" />
    </NamesProvider>
  );
}

/** Layout J with this session open (/dev/frame/session/<state>?variant=J): on the desktop it fills the wall. */
export function LayoutJSession({ sessionId }: { sessionId: string }) {
  const form = useForm();
  if (form !== "pc") return <LayoutHSession sessionId={sessionId} />;
  return (
    <NamesProvider names={H_NAMES}>
      <PcJ key="pc" initialSession={sessionId} />
    </NamesProvider>
  );
}
