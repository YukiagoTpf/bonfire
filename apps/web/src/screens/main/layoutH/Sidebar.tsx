import { useHub } from "@/model/hub";
import type { HubSnapshot } from "@/model/types";
import { ProjectAvatar } from "@/ui/Avatar";
import { BonfireMark } from "@/ui/BonfireMark";
import { cn } from "@/ui/cn";
import { ComputerIcon, HomeRulesIcon, type Icon } from "@/ui/icons";
import { ListRow } from "@/ui/ListRow";
import { SectionHeader } from "@/ui/SectionHeader";
import { StateLabel } from "@/ui/StatusDot";
import { DECK_SHORTCUT_HINT } from "@/ui/SwipeDeck";
import { Tooltip } from "@/ui/Tooltip";

import { H_NAMES } from "./names";
import { AskDot } from "./rows";
import { asksUser, askSpoken } from "./useAsks";

/** Where the sidebar leads on a phone or a Fold: a page pushed over the strip. */
export type Route = { kind: "project"; id: string } | { kind: "machine"; name: string } | { kind: "solo" } | { kind: "manage" };

/** How many things a project has for the user to answer. */
export function projectAsks(hub: HubSnapshot, project: string): number {
  return hub.sessions.filter((s) => s.project === project && asksUser(s)).length;
}

/**
 * The strip's sidebar on a phone and a Fold (layout H; layout F's drawer):
 * 项目, 电脑 and 管理, each row to its page. No counts: a project with
 * something to answer has a red dot (discussion 20).
 */
export function NavSidebar({ onRoute }: { onRoute: (route: Route) => void }) {
  const hub = useHub();
  return (
    <div className="flex h-full min-h-0 flex-col bg-surface">
      <div className="flex min-h-14 items-center gap-2 px-4 py-2">
        <BonfireMark />
        <h2 className="text-base font-medium text-text">Bonfire</h2>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto pb-6">
        <SectionHeader title="项目" />
        <ul>
          {hub.projects.map((p) => {
            const dot = projectAsks(hub, p.id);
            return (
              <li key={p.id}>
                <ListRow
                  avatar={<ProjectAvatar project={p.name} size="sm" />}
                  title={p.name}
                  meta={dot > 0 ? <AskDot /> : undefined}
                  chevron
                  label={`项目 ${p.name}${dot ? `，${askSpoken(dot)}` : ""}`}
                  onOpen={() => onRoute({ kind: "project", id: p.id })}
                />
              </li>
            );
          })}
        </ul>
        <SectionHeader title="电脑" />
        <ul>
          {hub.machines.map((m) => (
            <li key={m.id}>
              <ListRow
                avatar={<Glyph icon={ComputerIcon} />}
                title={m.name}
                meta={
                  <span className="text-xs">
                    <StateLabel tone={m.online ? "new" : "offline"}>{m.online ? "在线" : "离线"}</StateLabel>
                  </span>
                }
                chevron
                label={`电脑 ${m.name}，${m.online ? "在线" : "离线"}`}
                onOpen={() => onRoute({ kind: "machine", name: m.name })}
              />
            </li>
          ))}
        </ul>
        <SectionHeader title="管理" />
        <ul>
          <li>
            <ListRow avatar={<Glyph icon={HomeRulesIcon} />} title="管理" subtitle="Agents 规则、添加电脑、添加设备" chevron label="管理" onOpen={() => onRoute({ kind: "manage" })} />
          </li>
        </ul>
      </div>
    </div>
  );
}

export function Glyph({ icon: IconGlyph }: { icon: Icon }) {
  return (
    <span aria-hidden className="flex size-6 items-center justify-center rounded-lg bg-surface-sunken text-secondary">
      <IconGlyph className="size-3.5" />
    </span>
  );
}

/**
 * The desktop's sidebar, 184 px (layout H; layout F's left column): the
 * Fire Keeper, the home filtered by project, computers. A project with
 * something to answer has a red dot; no counts.
 */
export function PcSidebar({
  page,
  filter,
  onFireKeeper,
  onFilter,
}: {
  /** 0: the Fire Keeper shows; 1: the home. */
  page: number;
  filter: string | null;
  onFireKeeper: () => void;
  onFilter: (project: string | null) => void;
}) {
  const hub = useHub();
  const anyAsks = hub.sessions.filter(asksUser).length;
  return (
    <nav aria-label={`${H_NAMES.superAgent}、项目和电脑`} className="flex w-46 shrink-0 flex-col overflow-y-auto border-r border-border bg-surface-sunken pb-4">
      <div className="p-2">
        <Tooltip label={`${H_NAMES.superAgent}（${DECK_SHORTCUT_HINT}）`}>
          <button
            type="button"
            aria-current={page === 0 ? "page" : undefined}
            onClick={onFireKeeper}
            className={cn(
              "flex min-h-11 w-full cursor-pointer items-center gap-2 rounded-lg px-2 py-1.5 text-left text-sm text-text transition-colors duration-fast outline-none focus-visible:outline-2 focus-visible:outline-focus",
              page === 0 ? "bg-selected" : "hover:bg-hover",
            )}
          >
            <BonfireMark ember />
            <span className="min-w-0 flex-1 truncate">{H_NAMES.superAgent}</span>
          </button>
        </Tooltip>
      </div>
      <h2 className="px-4 pt-2 pb-1 text-xs text-secondary">仓库</h2>
      <ul className="flex flex-col px-2">
        <li>
          <FilterRow active={page === 1 && filter === null} label="全部" dot={anyAsks} onClick={() => onFilter(null)} />
        </li>
        {hub.projects.map((p) => (
          <li key={p.id}>
            <FilterRow active={page === 1 && filter === p.id} label={p.name} dot={projectAsks(hub, p.id)} onClick={() => onFilter(filter === p.id && page === 1 ? null : p.id)} />
          </li>
        ))}
      </ul>
      <h2 className="px-4 pt-4 pb-1 text-xs text-secondary">电脑</h2>
      <ul className="flex flex-col px-2">
        {hub.machines.map((m) => (
          <li key={m.id} className="flex min-h-9 items-center gap-2 px-2 text-sm text-text">
            <ComputerIcon aria-hidden className="size-4 shrink-0 text-secondary" />
            <span className="min-w-0 flex-1 truncate">{m.name}</span>
            <span className="shrink-0 text-xs">
              <StateLabel tone={m.online ? "new" : "offline"}>{m.online ? "在线" : "离线"}</StateLabel>
            </span>
          </li>
        ))}
      </ul>
    </nav>
  );
}

/** A filter: the project, a red dot when something there waits for an answer; pressed while it filters. */
function FilterRow({ active, label, dot, onClick }: { active: boolean; label: string; dot: number; onClick: () => void }) {
  return (
    <button
      type="button"
      aria-pressed={active}
      aria-label={`${label}${dot ? `，${askSpoken(dot)}` : ""}`}
      onClick={onClick}
      className={cn(
        "flex min-h-9 w-full cursor-pointer items-center gap-2 rounded-lg px-2 text-left text-sm transition-colors duration-fast outline-none focus-visible:outline-2 focus-visible:outline-focus",
        active ? "bg-selected text-text" : "text-text hover:bg-hover",
      )}
    >
      <span className="min-w-0 flex-1 truncate">{label}</span>
      {dot > 0 ? <AskDot /> : null}
    </button>
  );
}
