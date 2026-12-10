import { useCallback, useEffect, useRef, useState } from "react";

import type { SessionView } from "@/model/types";
import { lazyComponent } from "@/ui/lazyComponent";
import { PageChunkError } from "@/ui/PageChunkError";

import { TerminalDockProvider, TerminalOverlay } from "../terminal/TerminalOverlay";
import { PairRequestProvider, usePairRequestRoutes, type PairRequestRoutes } from "./PairRequests";
import type { Place } from "./parts";
import { DispatchDraftProvider } from "./place";
import { useForm, type Form } from "./useForm";

/** Static layout frame while the viewport's layout chunk loads: no animation, no layout jump (ui-guidelines 5.3, 9.1). */
function LayoutSkeleton({ form }: { form: Form }) {
  if (form === "pc") {
    return (
      <div data-loading-chunk="layout" className="flex h-dvh min-h-0 gap-2 bg-tray p-2">
        <div aria-hidden className="w-62 shrink-0 rounded-lg border-hairline border-border bg-surface" />
        <div className="min-w-0 flex-1 rounded-lg border-hairline border-border bg-bg" />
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
 * - Under 600 px (PhoneH) and from 600 to 1100 (FoldH): layout H, a root
 *   list (Fire Keeper, 需要你, projects, 独行) with push navigation; the
 *   Fold shows the list beside the open conversation.
 * - From 1100 (PcI): layout I, a project tree sidebar (需要你, projects
 *   with their Leaders, 独行), one conversation at a time, the context
 *   inspector with ⌘I, the Fire Keeper with ⌘J.
 *
 * Each form is lazy-loaded so phones never download layout I and desktops
 * never download layout H. The place (which page, which session) goes along
 * when the window crosses a breakpoint, so the open session stays open, and
 * so does the 「派活」 draft (place.ts).
 */
export function MainScreen({
  initial,
  initialTerminal,
  onPlace,
  pairRequestRoutes,
}: {
  initial?: Place;
  initialTerminal?: SessionView;
  onPlace?: (place: Place) => void;
  pairRequestRoutes?: PairRequestRoutes;
}) {
  const form = useForm();
  const localPairRequestRoutes = usePairRequestRoutes();
  const [place, setPlace] = useState<Place>(initial ?? { page: form === "pc" ? "local" : "fire-keeper" });
  const onPlaceRef = useRef(onPlace);
  useEffect(() => {
    onPlaceRef.current = onPlace;
  }, [onPlace]);
  const handlePlace = useCallback((next: Place) => {
    setPlace((prev) => (prev.page === next.page && prev.session === next.session && prev.start === next.start ? prev : next));
    onPlaceRef.current?.(next);
  }, []);
  const Pc = pcLayout.Component;
  const Mobile = mobileLayout.Component;
  const screen = form === "pc" ? <Pc key="pc" initial={place} onPlace={handlePlace} /> : <Mobile form={form} initial={place} onPlace={handlePlace} />;
  return (
    <PairRequestProvider routes={pairRequestRoutes ?? localPairRequestRoutes}>
      <DispatchDraftProvider>
        {form === "pc" ? <TerminalDockProvider initial={initialTerminal}>{screen}</TerminalDockProvider>
          : <TerminalOverlay initial={initialTerminal}>{screen}</TerminalOverlay>}
      </DispatchDraftProvider>
    </PairRequestProvider>
  );
}
