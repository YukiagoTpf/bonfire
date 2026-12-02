import { askData, askLine } from "@/screens/main/layoutH/useAsks";
import { sessionProjectKey } from "@/model/selectors";
import type { BoardColumnView, BoardLaneView, BoardView, HubSnapshot, SessionView } from "@/model/types";
import { ATTENTION_WORD } from "@/model/words";

export const STRAY_LANE_KEY = "__stray__";

export function laneTabValue(columnId: string): string {
  return columnId || STRAY_LANE_KEY;
}

/**
 * Target columns a card in `currentColumnId` may move to: excludes non-droppable
 * columns, the synthetic stray bucket (`""`), and the column it is already in.
 */
export function droppableTargets(board: BoardView, currentColumnId: string): BoardColumnView[] {
  return board.columns.filter((col) => col.droppable && col.id !== "" && col.id !== currentColumnId);
}

/**
 * Opening column on a phone board: first column with waiting cards, else first
 * non-empty column, else index 0.
 */
export function initialLaneIndex(lanes: readonly BoardLaneView[]): number {
  const waitingIdx = lanes.findIndex((lane) => lane.waiting > 0);
  if (waitingIdx >= 0) return waitingIdx;
  const nonEmptyIdx = lanes.findIndex((lane) => lane.cards.length > 0);
  return nonEmptyIdx >= 0 ? nonEmptyIdx : 0;
}

export function filterBoardLanes(lanes: readonly BoardLaneView[], group: string | null): BoardLaneView[] {
  if (!group) return [...lanes];
  return lanes.map((lane) => {
    const cards = lane.cards.filter((card) => (card.group?.trim() ?? "") === group);
    return {
      column: lane.column,
      cards,
      waiting: cards.filter((card) => card.attention === "waiting").length,
    };
  });
}

export function boardsWaitingTotal(boards: readonly Pick<BoardView, "waiting">[]): number {
  return boards.reduce((sum, board) => sum + board.waiting, 0);
}

export function boardEntryTitle(board: Pick<BoardView, "name" | "waiting">): string {
  return board.waiting > 0 ? `${board.name}：${board.waiting} 件等你` : `${board.name}：看板`;
}

/** Boards whose env or cards belong to a given project. */
export function boardsForProject(hub: HubSnapshot, projectId: string | undefined, projectName: string): BoardView[] {
  if (hub.boards.length === 0) return [];
  const project = projectId ? hub.projects.find((p) => p.id === projectId) : undefined;
  const locKeys = new Set((project?.locations ?? []).map((loc) => `${loc.machineId}/${loc.envId}`));
  const normalizedName = projectName.trim().toLowerCase();

  return hub.boards.filter((board) => {
    if (locKeys.has(board.id)) return true;
    if (normalizedName && board.name.trim().toLowerCase() === normalizedName) return true;
    return board.lanes.some((lane) =>
      lane.cards.some(
        (card) =>
          (projectId && sessionProjectKey(hub, card) === projectId) ||
          (normalizedName && card.project.trim().toLowerCase() === normalizedName),
      ),
    );
  });
}

export function boardCardSummary(hub: HubSnapshot, card: SessionView): string {
  if (card.attention === "waiting") {
    const raw = askLine(askData(hub, card)).trim();
    if (raw && !raw.endsWith("：")) return raw;
    return card.escalation?.text || card.brief?.ask || card.brief?.now || "要你回答";
  }
  return card.brief?.now || card.brief?.outcome || ATTENTION_WORD[card.attention];
}
