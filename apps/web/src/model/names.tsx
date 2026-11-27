import { createContext, use, type ReactNode } from "react";

import type { SessionView } from "./types";
import { SUPERAGENT_NAME } from "./words";

/**
 * What the screens call the user's own agent and a project's Keeper. Only
 * the words on screen change: code, fields and the protocol keep `super`
 * and `keeper`. The default is what every layout said so far; a layout
 * that tries other words (layout H: 「Fire Keeper」, 「acme-api Smith」)
 * wraps itself in a NamesProvider, so the others keep theirs.
 */
export interface Names {
  superAgent: string;
  /** 「acme-api Keeper」. */
  keeper: (project: string) => string;
  /** The role alone: 「Keeper 派的任务」. */
  keeperWord: string;
}

export const DEFAULT_NAMES: Names = {
  superAgent: SUPERAGENT_NAME,
  keeper: (project) => `${project} Keeper`,
  keeperWord: "Keeper",
};

const NamesContext = createContext<Names>(DEFAULT_NAMES);

export function NamesProvider({ names, children }: { names: Names; children: ReactNode }) {
  return <NamesContext value={names}>{children}</NamesContext>;
}

export interface NamesInUse extends Names {
  /** A session's name on screen: as `sessionName`, with these words for the SuperAgent and a Keeper. */
  session: (s: SessionView) => string;
}

export function useNames(): NamesInUse {
  const names = use(NamesContext);
  return {
    ...names,
    session: (s) => (s.role === "super" ? names.superAgent : s.role === "keeper" ? names.keeper(s.project) : s.brief?.goal || s.title),
  };
}
