import { createContext, use, useEffect, useState } from "react";

import type { Place } from "./parts";

/**
 * What a form says its place is when the window crosses a breakpoint
 * (docs/layout.md 12.2): its own page and session; a session it was
 * given but does not show (the phone's Fire Keeper side, the desktop's
 * Fire Keeper) goes on with it until the form opens one of its own.
 */
export function reportedPlace(own: Place, carried: string | undefined): Place {
  return { page: own.page, session: own.session ?? carried };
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
  const { page, session } = reportedPlace(own, carried);
  useEffect(() => onPlace?.({ page, session }), [page, session, onPlace]);
}

/** The 「派活」 sheet's draft, kept by MainScreen so it survives the window crossing a breakpoint. */
export const DispatchDraft = createContext<readonly [string, (draft: string) => void] | null>(null);

/** The dispatch draft: MainScreen's when there is one, else the sheet's own. */
export function useDispatchDraft(): readonly [string, (draft: string) => void] {
  const shared = use(DispatchDraft);
  const own = useState("");
  return shared ?? own;
}
