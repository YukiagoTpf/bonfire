import { createContext, use } from "react";

/** Whether the page this is in shows: false on a ShellPager's hidden pages, true outside any strip. */
export const PaneVisible = createContext(true);
export const WorkspaceVisible = createContext(true);

/**
 * Inside a strip's page: false while the page is hidden. Pages hold back
 * what only counts when seen (marking a session seen) until it is true.
 */
export function usePaneVisible(): boolean {
  const pane = use(PaneVisible);
  const workspace = use(WorkspaceVisible);
  return pane && workspace;
}
