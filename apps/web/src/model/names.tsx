import { createContext, use, type ReactNode } from "react";

import type { Attention, SessionView } from "./types";
import { ATTENTION_WORD, SUPERAGENT_NAME } from "./words";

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
  /** The state word of a session waiting on the user: 「等你」. */
  waiting: string;
  /**
   * The line above the input when a card waiting on the user is out of
   * view (ui-guidelines 8.14); `plan` is also the plan card's title.
   */
  pending: Readonly<Record<"permission" | "question" | "plan" | "dialog", string>>;
}

export const DEFAULT_NAMES: Names = {
  superAgent: SUPERAGENT_NAME,
  keeper: (project) => `${project} Keeper`,
  keeperWord: "Keeper",
  waiting: ATTENTION_WORD.waiting,
  pending: {
    permission: "有一个权限要你定",
    question: "有一个提问等你回答",
    plan: "计划等你批",
    dialog: "有一个选择等你定",
  },
};

const NamesContext = createContext<Names>(DEFAULT_NAMES);

export function NamesProvider({ names, children }: { names: Names; children: ReactNode }) {
  return <NamesContext value={names}>{children}</NamesContext>;
}

export interface NamesInUse extends Names {
  /** A session's name on screen: as `sessionName`, with these words for the SuperAgent and a Keeper. */
  session: (s: SessionView) => string;
  /** A state's word with these names: 「等你」 is `waiting`. */
  attention: (a: Attention) => string;
}

export function useNames(): NamesInUse {
  const names = use(NamesContext);
  return {
    ...names,
    session: (s) => (s.role === "super" ? names.superAgent : s.role === "keeper" ? names.keeper(s.project) : s.brief?.goal || s.title),
    attention: (a) => (a === "waiting" ? names.waiting : ATTENTION_WORD[a]),
  };
}
