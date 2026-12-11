import type { BoardColumnView, BoardLaneView, BoardView, EnvView, HubSnapshot, SessionView } from "./types";

const STRAY: BoardColumnView = { id: "", name: "没分列", terminal: false, droppable: false, confirm: false };

function sessionEnv(id: string): string {
  const first = id.indexOf("/");
  const second = first < 0 ? -1 : id.indexOf("/", first + 1);
  return second < 0 ? "" : id.slice(0, second);
}

export function homeSessions(snapshot: HubSnapshot): SessionView[] {
  const visible = snapshot.sessions.filter((s) => !s.paneUnverified);
  if (snapshot.boards.length === 0) return visible;
  const boardEnvs = new Set(snapshot.boards.map((board) => board.id));
  return visible.filter((s) => !boardEnvs.has(sessionEnv(s.id)));
}

const waiting = (s: SessionView) => s.attention === "waiting";
export function boardsOf(
  envs: readonly EnvView[], sessions: readonly SessionView[], updatedAt = (session: SessionView) => session.updatedAt,
): BoardView[] {
  const boards = new Map<string, BoardView>();
  const lanes = new Map<string, Map<string, BoardLaneView>>();
  for (const env of envs) {
    if (!env.caps.includes("board") || !env.boardColumns?.length) continue;
    const id = `${env.machineId}/${env.envId}`;
    const boardLanes = env.boardColumns.map((column) => ({ column, cards: [], waiting: 0 }));
    boards.set(id, {
      id, machineId: env.machineId, envId: env.envId, name: env.name || env.envId.replace(/^plugin:/u, ""),
      columns: env.boardColumns, lanes: boardLanes, groups: [], total: 0, waiting: 0,
    });
    lanes.set(id, new Map(boardLanes.map((lane) => [lane.column.id, lane])));
  }
  const groups = new Map<string, Set<string>>();
  for (const session of sessions) {
    if (session.paneUnverified) continue;
    const id = sessionEnv(session.id);
    const board = boards.get(id);
    if (!board) continue;
    const byColumn = lanes.get(id)!;
    let lane = byColumn.get(session.boardColumn ?? "") ?? byColumn.get(STRAY.id);
    if (!lane) {
      lane = { column: STRAY, cards: [], waiting: 0 };
      board.lanes.push(lane);
      byColumn.set(STRAY.id, lane);
    }
    lane.cards.push(session);
    board.total++;
    if (waiting(session)) {
      lane.waiting++;
      board.waiting++;
    }
    const group = session.group?.trim();
    if (group) {
      let values = groups.get(id);
      if (!values) groups.set(id, values = new Set());
      values.add(group);
    }
  }
  for (const board of boards.values()) {
    board.groups = [...(groups.get(board.id) ?? [])].sort();
    for (const lane of board.lanes) lane.cards.sort((a, b) =>
      Number(waiting(b)) - Number(waiting(a)) || updatedAt(b) - updatedAt(a) || a.id.localeCompare(b.id));
  }
  return [...boards.values()].sort((a, b) => a.name.localeCompare(b.name) || a.id.localeCompare(b.id));
}

export function boardForSession(snapshot: HubSnapshot, session: SessionView): BoardView | undefined {
  return snapshot.boards.find((board) => board.id === sessionEnv(session.id));
}
