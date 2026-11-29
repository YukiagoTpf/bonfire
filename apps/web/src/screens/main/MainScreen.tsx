import { useState } from "react";

import type { SessionView } from "@/model/types";
import { lazyComponent } from "@/ui/lazyComponent";
import { PageChunkError } from "@/ui/PageChunkError";

import { TerminalDockProvider, TerminalOverlay } from "../terminal/TerminalOverlay";
import type { Place } from "./parts";
import { DispatchDraftProvider } from "./place";
import { useForm, type Form } from "./useForm";

/** Static layout frame while the viewport's layout chunk loads: no animation, no layout jump (ui-guidelines 5.3, 9.1). */
function LayoutSkeleton({ form }: { form: Form }) {
  if (form === "pc") {
    return (
      <div data-loading-chunk="layout" className="flex h-dvh min-h-0 bg-bg">
        <div aria-hidden className="w-56 shrink-0 border-r border-border bg-surface" />
        <div className="min-w-0 flex-1 bg-bg" />
        <output className="sr-only">正在打开界面</output>
      </div>
    );
  }
  return (
    <div data-loading-chunk="layout" className="flex h-dvh min-h-0 flex-col bg-bg">
      <div aria-hidden className="h-14 shrink-0 border-b border-border bg-surface" />
      <div className="min-w-0 flex-1 bg-bg" />
      <output className="sr-only">正在打开界面</output>
    </div>
  );
}

const pcLayout = lazyComponent<{ initial?: Place; onPlace?: (place: Place) => void }>(
  () => import("./layoutI/PcI").then((m) => ({ default: m.PcI })),
  () => <LayoutSkeleton form="pc" />,
  () => <PageChunkError />,
);

const mobileLayout = lazyComponent<{ form: "phone" | "fold"; initial?: Place; onPlace?: (place: Place) => void }>(
  () => import("./layoutH/LayoutH").then((m) => ({ default: m.LayoutH })),
  ({ form }) => <LayoutSkeleton form={form} />,
  () => <PageChunkError />,
);

export const preloadMainLayouts = () => Promise.all([pcLayout.preload(), mobileLayout.preload()]);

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
 * Each form is lazy-loaded so phones never download layout I and desktops
 * never download layout H. The place (which page, which session) goes along
 * when the window crosses a breakpoint, so the open session stays open, and
 * so does the 「派活」 draft (place.ts).
 */
export function MainScreen({ initial, initialTerminal }: { initial?: Place; initialTerminal?: SessionView }) {
  const form = useForm();
  const [place, setPlace] = useState<Place>(initial ?? { page: "fire-keeper" });
  const Pc = pcLayout.Component;
  const Mobile = mobileLayout.Component;
  const screen = form === "pc" ? <Pc key="pc" initial={place} onPlace={setPlace} /> : <Mobile form={form} initial={place} onPlace={setPlace} />;
  return (
    <DispatchDraftProvider>
      {form === "pc" ? <TerminalDockProvider initial={initialTerminal}>{screen}</TerminalDockProvider>
        : <TerminalOverlay initial={initialTerminal}>{screen}</TerminalOverlay>}
    </DispatchDraftProvider>
  );
}
