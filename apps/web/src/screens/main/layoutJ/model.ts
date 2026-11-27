import { isListed, workersOf } from "@/model/selectors";
import type { Block, HubSnapshot, SessionView as Session } from "@/model/types";

import { leaderGroups } from "../layoutH/Home";
import { asksUser } from "../layoutH/useAsks";

/**
 * A session's state as layout J marks it (discussion 22, section 7), the
 * most pressing first: something to answer (a red dot), an error (a red
 * 「!」), working (a breathing dot), done and not seen yet (a solid dot and
 * a bold name), and nothing at all when idle.
 */
export type WallState = "asks" | "error" | "working" | "unseen" | "idle";

export const WALL_STATE_RANK: Record<WallState, number> = { asks: 0, error: 1, working: 2, unseen: 3, idle: 4 };

/** The words a state is read out with, and shown with where a row has room (4.3). */
export const WALL_STATE_WORD: Record<WallState, string> = {
  asks: "要你回答",
  error: "出错",
  working: "工作中",
  unseen: "做完了，还没看",
  idle: "空闲",
};

function lastNotice(hub: HubSnapshot, id: string): Extract<Block, { kind: "notice" }> | undefined {
  const turn = hub.details[id]?.turns.at(-1);
  const found = turn?.blocks.findLast((b) => b.kind === "notice");
  return found?.kind === "notice" ? found : undefined;
}

export function wallState(hub: HubSnapshot, s: Session): WallState {
  // A Worker asks through its Leader; its own dot still says it waits.
  if (asksUser(s) || (s.role === "worker" && s.attention === "waiting" && !s.ended)) return "asks";
  if (!s.ended && ((s.workers?.failed ?? 0) > 0 || lastNotice(hub, s.id)?.tone === "error")) return "error";
  if (s.ended) return "idle";
  if (s.attention === "working") return "working";
  if (s.attention === "new") return "unseen";
  return "idle";
}

/** The most pressing state among these: a collapsed repo's mark. */
export function rollUp(states: WallState[]): WallState {
  return states.reduce<WallState>((best, s) => (WALL_STATE_RANK[s] < WALL_STATE_RANK[best] ? s : best), "idle");
}

/** What 「全部」 shows unpinned: Leaders that work, ask, or finished unseen; idle and seen ones leave it. */
export function onAllWall(hub: HubSnapshot, s: Session): boolean {
  if (s.role !== "leader" || s.ended) return false;
  const state = wallState(hub, s);
  return state !== "idle";
}

/** Every live Leader, by project and then by when it started, so a tile stays where it first was (7.10). */
export function wallLeaders(hub: HubSnapshot, project?: string): Session[] {
  return leaderGroups(hub, project ?? null)
    .flatMap((g) => g.leaders)
    .filter((l) => !l.ended);
}

/**
 * The tiles of a wall: 「全部」 (every project; Leaders that work, ask or
 * finished unseen) or one project's (all its live Leaders), plus what
 * the user pinned there. A pinned tile keeps its place when its Leader
 * finishes, and stays even once it ends; pinned sessions that are not
 * Leaders (a Smith, a solo one) come after, in the order they were
 * pinned. `kept`: tiles already on
 * show, which stay put while the wall is open even when their Leader
 * goes idle (7.10: a tile does not vanish under the user's hand when
 * they stop it or it is seen); they leave the next time the wall opens.
 */
export function wallTiles(hub: HubSnapshot, pinned: readonly string[], project?: string, kept: ReadonlySet<string> = new Set()): Session[] {
  const pins = new Set(pinned);
  const leaders = wallLeaders(hub, project).filter((l) => (project ? true : onAllWall(hub, l)) || pins.has(l.id) || kept.has(l.id));
  const shown = new Set(leaders.map((l) => l.id));
  const extra = pinned
    .map((id) => hub.sessions.find((s) => s.id === id))
    .filter((s): s is Session => Boolean(s && !shown.has(s.id) && (s.ended || isListed(s)) && s.role !== "super" && s.role !== "worker" && (!project || s.project === project)));
  return [...leaders, ...extra];
}

/** One line of a tile's live output: a tool step in mono, the agent's words, or what the user said. */
export interface LiveLine {
  key: string;
  kind: "step" | "words" | "you" | "error";
  text: string;
  running?: boolean;
}

const MARKS = /[*`#>_]/gu;

const STEP_VERB: Record<string, string> = {
  read: "读",
  edit: "改",
  run: "$",
  search: "搜",
  web: "网页",
  agent: "Worker",
  tasks: "待办",
  other: "·",
};

/**
 * The last few lines of what a session did (a tile's body): its latest
 * turn as one line per step, sentence or interjection, the newest last.
 * Without the turn (a summary only), its recent steps and what it is on.
 */
export function liveLines(hub: HubSnapshot, s: Session, max = 8): LiveLine[] {
  const turn = hub.details[s.id]?.turns.at(-1);
  const out: LiveLine[] = [];
  if (turn) {
    if (turn.cause === "you" && turn.prompt) out.push({ key: `${turn.id}:p`, kind: "you", text: turn.prompt.split("\n", 1)[0] ?? "" });
    for (const b of turn.blocks) {
      switch (b.kind) {
        case "text":
          b.text
            .split("\n")
            .map((line) => line.replace(MARKS, "").trim())
            .filter((line) => line && !line.startsWith("|") && !/^-{3,}$/u.test(line))
            .forEach((line, i) => out.push({ key: `${b.id}:${i}`, kind: "words", text: line.replace(/^[-+] /u, "· ") }));
          break;
        case "tools":
          for (const c of b.calls) out.push({ key: c.id, kind: c.failed ? "error" : "step", text: `${STEP_VERB[c.kind] ?? "·"} ${c.summary}`, running: c.running });
          break;
        case "subagent":
          out.push({ key: b.id, kind: b.state === "failed" ? "error" : "step", text: `Worker ${b.name}：${b.task}`, running: b.state === "running" });
          break;
        case "interjection":
          out.push({ key: b.id, kind: "you", text: b.text });
          break;
        case "notice":
          out.push({ key: b.id, kind: b.tone === "error" ? "error" : "words", text: b.text });
          break;
        case "workflow": {
          const step = b.steps.find((x) => x.state === "running") ?? b.steps.at(-1);
          out.push({ key: b.id, kind: "step", text: `${b.name}${step ? `：${step.label}` : ""}`, running: step?.state === "running" });
          break;
        }
        default:
          break;
      }
    }
  }
  if (out.length === 0) {
    (s.recent ?? []).forEach((r, i) => out.push({ key: `r${i}`, kind: "step", text: r }));
    const now = s.attention === "working" ? s.activity : undefined;
    if (now && now !== s.recent?.at(-1)) out.push({ key: "now", kind: "step", text: now, running: true });
    if (out.length === 0 && s.brief?.now) out.push({ key: "brief", kind: "words", text: s.brief.now });
  }
  return out.slice(-max);
}

/** A Leader's Workers, with their state for the dots. */
export function tileWorkers(hub: HubSnapshot, s: Session): Session[] {
  return s.role === "leader" ? workersOf(hub, s.id) : [];
}
