import { useHub } from "@/model/hub";
import type { BoardView } from "@/model/types";
import { StateMark } from "@/screens/main/layoutI/StateMark";
import { Glyph } from "@/screens/main/SubPage";
import { BoardIcon } from "@/ui/icons";
import { ListRow } from "@/ui/ListRow";

import { boardEntryTitle } from "./boardState";

/** Shared inset row linking to a plugin board (`「<env>：N 件等你 ›」` / `「<env>：看板 ›」`). */
export function BoardEntryRow({
  board,
  onOpen,
  showMachine = false,
  selected = false,
  size = "md",
}: {
  board: BoardView;
  onOpen: (boardId: string) => void;
  showMachine?: boolean;
  selected?: boolean;
  size?: "md" | "lg";
}) {
  const hub = useHub();
  const title = boardEntryTitle(board);
  const machineName = showMachine
    ? (hub.machines.find((m) => m.id === board.machineId)?.name ??
      hub.envs.find((e) => e.machineId === board.machineId && e.envId === board.envId)?.machineName)
    : undefined;
  return (
    <ListRow
      look="inset"
      size={size}
      avatar={<Glyph icon={BoardIcon} />}
      title={title}
      subtitle={machineName || undefined}
      meta={board.waiting > 0 ? <StateMark state="asks" slot={false} /> : undefined}
      chevron
      selected={selected}
      label={machineName ? `${title}，${machineName}` : title}
      onOpen={() => onOpen(board.id)}
    />
  );
}
