import { createContext, use, useEffect, useRef } from "react";

export interface DesktopToolbarBridge {
  /** Opens the Electron 「本机」 status drawer when inside `DesktopFrame`. */
  openLocal?: () => void;
  /** Registers layout I's ⌘K palette opener so the title bar search button drives it. */
  registerSearch?: (opener: (() => void) | null) => void;
}

export const DesktopToolbarContext = createContext<DesktopToolbarBridge | null>(null);

export function useDesktopToolbar(): DesktopToolbarBridge | null {
  return use(DesktopToolbarContext);
}

export function useRegisterDesktopSearch(opener: () => void) {
  const toolbar = use(DesktopToolbarContext);
  const register = toolbar?.registerSearch;
  const openerRef = useRef(opener);
  useEffect(() => {
    openerRef.current = opener;
  });
  useEffect(() => {
    if (!register) return;
    register(() => openerRef.current());
    return () => register(null);
  }, [register]);
}
