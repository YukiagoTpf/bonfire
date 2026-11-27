import { createContext, useCallback, useContext, useRef, useState, type ReactNode } from "react";

const Announce = createContext<(text: string) => void>(() => {});

/**
 * One hidden region for the whole app that screen readers read out
 * (ui-guidelines 10.5): a new 「要你回答」, an answer that went through. Say a
 * thing once (5.9); the callers decide what is new. Two regions take turns
 * so the same words said twice are read twice.
 */
export function LiveRegionProvider({ children }: { children: ReactNode }) {
  const [said, setSaid] = useState<[string, string]>(["", ""]);
  const turn = useRef(0);
  const announce = useCallback((text: string) => {
    turn.current = 1 - turn.current;
    const at = turn.current;
    setSaid(() => (at === 0 ? [text, ""] : ["", text]));
  }, []);
  return (
    <Announce.Provider value={announce}>
      {children}
      <div className="sr-only">
        <output aria-live="polite" aria-atomic="true">
          {said[0]}
        </output>
        <output aria-live="polite" aria-atomic="true">
          {said[1]}
        </output>
      </div>
    </Announce.Provider>
  );
}

/** Says something to screen readers once. Without a provider it does nothing. */
export function useAnnounce(): (text: string) => void {
  return useContext(Announce);
}
