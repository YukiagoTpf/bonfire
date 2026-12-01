import { useHub } from "@/model/hub";
import { sessionProjectKey } from "@/model/selectors";
import type { HubSnapshot } from "@/model/types";
import { canManagePlugins } from "@/net/pluginData";
import { SpaceSwitcher } from "@/spaces";
import { ProjectAvatar } from "@/ui/Avatar";
import { BonfireMark } from "@/ui/BonfireMark";
import { ComputerIcon, SettingsIcon } from "@/ui/icons";
import { ListRow } from "@/ui/ListRow";
import { SectionHeader } from "@/ui/SectionHeader";
import { Separator } from "@/ui/Separator";
import { StateLabel } from "@/ui/StatusDot";

import type { PluginsInitial } from "../../plugins/PluginsPage";
import type { ProjectSegment } from "../../project/ProjectPage";
import { AskDot } from "./rows";
import { asksUser, askSpoken } from "./useAsks";

/** Where the sidebar leads on a phone or a Fold: a page pushed over the strip (or Fold right pane for project). */
export type Route =
  | { kind: "project"; id: string; tab?: ProjectSegment; conflictNoteId?: string; sheet?: "rename" | "merge" }
  | { kind: "machine"; name: string }
  | { kind: "solo" }
  | { kind: "manage"; plugins?: PluginsInitial | true; addSpaceSheet?: boolean };

/** How many things a project has for the user to answer. Unreviewed notes/evidence never raise a red dot (4.3). */
export function projectAsks(hub: HubSnapshot, projectId: string): number {
  return hub.sessions.filter((s) => sessionProjectKey(hub, s) === projectId && asksUser(hub, s)).length;
}

/**
 * The strip's sidebar on a phone and a Fold (layout H): 项目, 电脑 and
 * 管理, each row to its page. No counts: a project with something to
 * answer has a red dot (docs/layout.md 12.3, 12.7). Multi-machine projects
 * list their machine names as subtitle (e.g. `my-mac · dev-box`).
 */
export function NavSidebar({ onRoute }: { onRoute: (route: Route) => void }) {
  const hub = useHub();
  return (
    <div className="flex h-full min-h-0 flex-col bg-surface-sunken">
      <SpaceSwitcher
        variant="drawer"
        fallback={
          <div className="flex h-11 shrink-0 items-center gap-2 px-4">
            <BonfireMark />
            <h2 className="text-base font-medium text-text">Bonfire</h2>
          </div>
        }
      />
      <div className="min-h-0 flex-1 overflow-y-auto px-1 pb-4">
        <SectionHeader title="项目" />
        <ul className="flex flex-col gap-0.5">
          {hub.projects.map((p) => {
            const dot = projectAsks(hub, p.id);
            const machines = p.machines.length > 1 ? p.machines.join(" · ") : undefined;
            return (
              <li key={p.id}>
                <ListRow
                  avatar={<ProjectAvatar project={p.name} projectId={p.id} repoAvatar={p.repoAvatar} size="sm" />}
                  title={p.name}
                  subtitle={machines ? <span className="text-tertiary">{machines}</span> : undefined}
                  aside={dot > 0 ? <AskDot /> : undefined}
                  chevron
                  label={[`项目 ${p.name}`, machines ?? "", dot ? askSpoken(dot) : ""].filter(Boolean).join("，")}
                  onOpen={() => onRoute({ kind: "project", id: p.id })}
                />
              </li>
            );
          })}
        </ul>
        <SectionHeader title="电脑" />
        <ul className="flex flex-col gap-0.5">
          {hub.machines.map((m) => (
            <li key={m.id}>
              <ListRow
                avatar={
                  <span aria-hidden className="flex size-6 items-center justify-center text-secondary">
                    <ComputerIcon className="size-4" />
                  </span>
                }
                title={m.name}
                subtitle={<StateLabel tone={m.online ? "new" : "offline"}>{m.online ? "在线" : "离线"}</StateLabel>}
                chevron
                label={`电脑 ${m.name}，${m.online ? "在线" : "离线"}`}
                onOpen={() => onRoute({ kind: "machine", name: m.name })}
              />
            </li>
          ))}
        </ul>
      </div>
      <Separator />
      <div className="shrink-0 px-1 py-2">
        <ListRow
          avatar={
            <span aria-hidden className="flex size-6 items-center justify-center text-secondary">
              <SettingsIcon className="size-4" />
            </span>
          }
          title="管理"
          subtitle={<span className="text-tertiary">{canManagePlugins(hub.hub) ? "插件、Agents 规则、添加电脑、添加设备" : "Agents 规则、添加电脑、添加设备"}</span>}
          chevron
          label="管理"
          onOpen={() => onRoute({ kind: "manage" })}
        />
      </div>
    </div>
  );
}
