import { NAMES } from "@/model/names";
import { keeperWhere } from "@/model/selectors";
import type { HubSnapshot, SessionView } from "@/model/types";

/** The page with the Smiths and Leaders: 「Agents」 in every language, not 「首页」 (the user, 2026-11-27). */
export const AGENTS_PAGE = "Agents";

/** 「acme-api Keeper」, with where it runs when the project has more than one (「· my-mac」, 7.7). */
export function smithName(hub: HubSnapshot, keeper: SessionView): string {
  const where = keeperWhere(hub, keeper);
  return where ? `${NAMES.keeper(keeper.project)} · ${where}` : NAMES.keeper(keeper.project);
}

/** A session's name on screen. */
export function nameOf(s: SessionView): string {
  if (s.role === "super") return NAMES.superAgent;
  if (s.role === "keeper") return NAMES.keeper(s.project);
  return s.titleByUser ? s.title : s.brief?.goal || s.title;
}
