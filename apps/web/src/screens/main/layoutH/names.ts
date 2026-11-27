import type { Names } from "@/model/names";
import { keeperWhere } from "@/model/selectors";
import type { HubSnapshot, SessionView } from "@/model/types";

/**
 * Layout H's words (discussion 20): the user's own agent is 「Fire Keeper」
 * in every language; a project's Keeper is 「acme-api Smith」. Leader and
 * Worker keep theirs. Only the screen changes: code and the protocol keep
 * `super` and `keeper`.
 */
export const H_NAMES: Names = {
  superAgent: "Fire Keeper",
  keeper: (project) => `${project} Smith`,
  keeperWord: "Smith",
};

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
