import { createContext, type ReactNode } from "react";

/** Settings and status supplied by a native host. */
export const PlatformSettings = createContext<{ section: ReactNode; rootNotice: ReactNode } | null>(null);
