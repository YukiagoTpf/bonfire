import type { Attention, SessionView } from "./types";
import { ATTENTION_WORD, SUPERAGENT_NAME } from "./words";

/**
 * What the screens call the user's own agent and a project's Keeper
 * (docs/layout.md section 12, ui-guidelines 11.8): 「Fire Keeper」 in every
 * language, a project's Keeper 「acme-api Keeper」. Leader and Worker keep
 * theirs. A session waiting on the user is a red dot and 「要你回答」, never
 * 「等你」. Only the words on screen: code, fields and the protocol keep
 * `super` and `keeper`.
 */
export interface Names {
  superAgent: string;
  /** 「acme-api Keeper」. */
  keeper: (project: string) => string;
  /** The role alone: 「Keeper 开的任务」. */
  keeperWord: string;
  /** The state word of a session waiting on the user: 「待回答」. */
  waiting: string;
  /**
   * The line above the input when a card waiting on the user is out of
   * view (ui-guidelines 8.14); `plan` is also the plan card's title.
   */
  pending: Readonly<Record<"permission" | "question" | "plan" | "dialog" | "form", string>>;
}

export const NAMES: Names = {
  superAgent: SUPERAGENT_NAME,
  keeper: (project) => (project ? `${project} Keeper` : "Keeper"),
  keeperWord: "Keeper",
  waiting: ATTENTION_WORD.waiting,
  pending: {
    permission: "有一个命令待批准",
    question: "有一个提问待回答",
    plan: "计划待批",
    dialog: "有一道选择题待回答",
    form: "有一个表单待回答",
  },
};

export interface NamesInUse extends Names {
  /** A session's name on screen: as `sessionName`, with these words for the Fire Keeper and a Keeper. */
  session: (s: SessionView) => string;
  /** A state's word with these names. */
  attention: (a: Attention) => string;
}

const IN_USE: NamesInUse = {
  ...NAMES,
  session: (s) => {
    if (s.role === "super") return NAMES.superAgent;
    if (s.role === "keeper") return s.project ? NAMES.keeper(s.project) : s.titleByUser ? s.title : s.brief?.goal || s.title || NAMES.keeper("");
    return s.titleByUser ? s.title : s.brief?.goal || s.title;
  },
  attention: (a) => ATTENTION_WORD[a],
};

/** The names, for components (the same everywhere). */
export function useNames(): NamesInUse {
  return IN_USE;
}
