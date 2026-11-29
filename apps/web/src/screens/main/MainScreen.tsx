import { useState } from "react";

import type { SessionView } from "@/model/types";

import { TerminalDockProvider, TerminalOverlay } from "../terminal/TerminalOverlay";
import { FoldH } from "./layoutH/FoldH";
import { PhoneH } from "./layoutH/PhoneH";
import { PcI } from "./layoutI/PcI";
import type { Place } from "./parts";
import { DispatchDraftProvider } from "./place";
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
 * stays open, and so does the 「派活」 draft (place.ts). The rest (an open
 * sidebar page, expanded answers, splits) starts over in the new form.
 */
export function MainScreen({ initial, initialTerminal }: { initial?: Place; initialTerminal?: SessionView }) {
  const form = useForm();
  const [place, setPlace] = useState<Place>(initial ?? { page: "fire-keeper" });
  const screen = form === "pc" ? <PcI key="pc" initial={place} onPlace={setPlace} /> : form === "fold" ? <FoldH key="fold" initial={place} onPlace={setPlace} /> : <PhoneH key="phone" initial={place} onPlace={setPlace} />;
  return (
    <DispatchDraftProvider>
      {form === "pc" ? <TerminalDockProvider initial={initialTerminal}>{screen}</TerminalDockProvider>
        : <TerminalOverlay initial={initialTerminal}>{screen}</TerminalOverlay>}
    </DispatchDraftProvider>
  );
}
