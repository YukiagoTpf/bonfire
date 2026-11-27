import { DEFAULT_NAMES, type Names } from "@/model/names";
import { keeperWhere } from "@/model/selectors";
import type { HubSnapshot, SessionView } from "@/model/types";

/**
 * Layout H's words (discussion 20): the user's own agent is 「Fire Keeper」
 * in every language; a project's Keeper is 「acme-api Smith」. Leader and
 * Worker keep theirs. No 「等你」 anywhere, the session screens included:
 * where a word is needed it is a red dot and 「要你回答」. Only the screen
 * changes: code and the protocol keep `super` and `keeper`.
 */
export const H_NAMES: Names = {
  ...DEFAULT_NAMES,
  superAgent: "Fire Keeper",
  keeper: (project) => `${project} Smith`,
  keeperWord: "Smith",
  waiting: "要你回答",
  pending: {
    permission: "有一个权限要你定",
    question: "有一个提问要你回答",
    plan: "计划要你批",
    dialog: "有一个选择要你定",
  },
};

/** The page with the Smiths and Leaders: 「Agents」 in every language, not 「首页」 (the user, 2026-11-27). */
export const AGENTS_PAGE = "Agents";

/** 「acme-api Smith」, with where it runs when the project has more than one (「· my-mac」, 7.7). */
export function smithName(hub: HubSnapshot, keeper: SessionView): string {
  const where = keeperWhere(hub, keeper);
  return where ? `${H_NAMES.keeper(keeper.project)} · ${where}` : H_NAMES.keeper(keeper.project);
}

/** A session's name in layout H. */
export function nameOf(s: SessionView): string {
  if (s.role === "super") return H_NAMES.superAgent;
  if (s.role === "keeper") return H_NAMES.keeper(s.project);
  return s.brief?.goal || s.title;
}
