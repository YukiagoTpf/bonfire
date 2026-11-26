import type { KeeperRowData } from "@/model/cards";
import { ProjectAvatar, SessionAvatar } from "@/ui/Avatar";
import { ListRow } from "@/ui/ListRow";

import { FilesRow } from "./FilesRow";
import { StateText } from "./StateText";

/**
 * One Keeper (docs/layout.md 11.2): the project's avatar, its name and,
 * with several in a project, where it runs (never cut, ui-guidelines 7.7);
 * a dot and a sentence (「等你 · 2 个 Leader 在干」, then 「来自 Leader …」);
 * its question while it waits, else what it is on, in two lines at most,
 * and the files it came with; on the right the faces of the Leaders at
 * work. A row: the page puts rows together in one card.
 */
export function KeeperRow({ data, selected = false, onOpen }: { data: KeeperRowData; selected?: boolean; onOpen: () => void }) {
  return (
    <ListRow
      size="lg"
      avatar={<ProjectAvatar project={data.project} />}
      title={data.name}
      qualifier={data.where}
      subtitle={<StateText state={data.state} />}
      detail={data.words || undefined}
      below={data.files.length ? <FilesRow files={data.files} /> : undefined}
      aside={
        data.faces.length ? (
          <span className="flex items-center gap-1">
            {data.faces.map((face) => (
              <SessionAvatar key={face.id} project={face.project} agent={face.agent} emoji={face.emoji} size="xs" badge={false} />
            ))}
            {data.moreFaces ? <span className="text-xs text-secondary">+{data.moreFaces}</span> : null}
          </span>
        ) : undefined
      }
      selected={selected}
      label={`${data.name}${data.where ? ` · ${data.where}` : ""}，${data.state.text}${data.state.detail ? `，${data.state.detail}` : ""}`}
      onOpen={onOpen}
    />
  );
}
