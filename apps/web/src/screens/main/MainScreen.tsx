import { useState } from "react";

import { FoldH } from "./layoutH/FoldH";
import { PhoneH } from "./layoutH/PhoneH";
import { PcI } from "./layoutI/PcI";
import type { Place } from "./parts";
import { useForm } from "./useForm";

/**
 * The main screen (docs/layout.md section 12), one layout chosen by the
 * window's width (ui-guidelines 8.7):
 *
 * - Under 600 px (PhoneH) and from 600 to 1100 (FoldH): layout H, one
 *   strip, sidebar | Fire Keeper | Agents, opening on the Fire Keeper.
 * - From 1100 (PcI): layout I, the repo workspace: a sidebar of repos by
 *   computer, a repo's tabs (its Smith, one per Leader) and splits, the
 *   inspector with ⌘I, the Fire Keeper with ⌘J.
 *
 * Each form keeps its own state; the place (which page, which session)
 * goes along when the window crosses a breakpoint, so the open session
 * stays open.
 */
export function MainScreen({ initial }: { initial?: Place }) {
  const form = useForm();
  const [place, setPlace] = useState<Place>(initial ?? { page: "fire-keeper" });
  if (form === "pc") return <PcI key="pc" initial={place} onPlace={setPlace} />;
  if (form === "fold") return <FoldH key="fold" initial={place} onPlace={setPlace} />;
  return <PhoneH key="phone" initial={place} onPlace={setPlace} />;
}
