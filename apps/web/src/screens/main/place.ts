import { createContext, createElement, use, useEffect, useMemo, useState, type ReactNode } from "react";

import { useSpaceDraft } from "@/spaces";

import type { Place } from "./parts";

/**
 * What a form says its place is when the window crosses a breakpoint
 * (docs/layout.md 12.2): its own page and session; a session it was
 * given but does not show (the phone's Fire Keeper side, the desktop's
 * Fire Keeper) goes on with it until the form opens one of its own.
 */
export function reportedPlace(own: Place, carried: string | undefined): Place {
  return {
    page: own.page,
    session: own.session ?? carried,
    ...(own.board ? { board: own.board } : {}),
    ...(own.start ? { start: own.start } : {}),
  };
}

/**
 * Reports a form's place to MainScreen. Not on mount with only what the
 * form shows: the place it was handed keeps the session it carries, so a
 * session selected on a Fold's Fire Keeper side is still there after the
 * phone and back.
 */
export function useReportPlace(own: Place, initial: Place | undefined, onPlace: ((place: Place) => void) | undefined) {
  const [carried, setCarried] = useState(() => (own.session === undefined ? initial?.session : undefined));
  // The form opened a session of its own: that is the place from now on.
  if (carried !== undefined && own.session !== undefined) setCarried(undefined);
  const { page, session, board, start } = reportedPlace(own, carried);
  useEffect(() => onPlace?.({ page, session, ...(board ? { board } : {}), ...(start ? { start } : {}) }), [page, session, board, start, onPlace]);
}

const DispatchDraft = createContext<readonly [string, (draft: string) => void] | null>(null);

/**
 * Keeps the 「派活」 sheet's draft above the forms, so it survives the
 * window crossing a breakpoint. Its own component: a keystroke re-renders
 * only the sheet that reads it, not the form around it (`children` are
 * the same elements each time).
 */
export function DispatchDraftProvider({ children }: { children: ReactNode }) {
  const [draft, setDraft] = useSpaceDraft("dispatch");
  const value = useMemo(() => [draft, (next: string) => setDraft(next)] as const, [draft, setDraft]);
  return createElement(DispatchDraft, { value }, children);
}

/** The dispatch draft: MainScreen's when there is one, else the sheet's own. */
export function useDispatchDraft(): readonly [string, (draft: string) => void] {
  const shared = use(DispatchDraft);
  const own = useState("");
  return shared ?? own;
}
