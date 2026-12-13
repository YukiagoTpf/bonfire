import { useMemo, useState } from "react";

import { sessionById } from "@/model/selectors";
import { taskSessionTitle, type TaskEntry } from "@/model/tasks";
import type { HubSnapshot } from "@/model/types";
import { StatusMark } from "@/ui/agent";
import { ProjectAvatar } from "@/ui/Avatar";
import { CloseIcon, SearchIcon, SoloIcon, SuperAgentIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Input } from "@/ui/Input";
import { ListRow } from "@/ui/ListRow";
import { OverlaySheet, OverlaySheetClose, OverlaySheetTitle } from "@/ui/Overlay";

import { allPhoneProjects, type PhoneHomeModel } from "./phoneModel";

interface SearchHit {
  key: string;
  title: string;
  subtitle: string;
  kind: "task" | "project" | "other" | "fire-keeper";
  task?: TaskEntry;
  projectId?: string;
  machineId?: string;
  sessionId?: string;
  done?: boolean;
}

/**
 * Phone top-bar search sheet (docs/layout.md 14.1): searches across tasks,
 * projects, other sessions, and Fire Keeper across all computers.
 */
export function PhoneSearchSheet({
  open,
  onOpenChange,
  hub,
  model,
  onOpenTask,
  onOpenProject,
  onOpenSession,
  onOpenFireKeeper,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  hub: HubSnapshot;
  model: PhoneHomeModel;
  onOpenTask: (task: TaskEntry) => void;
  onOpenProject: (machineId: string, projectId: string) => void;
  onOpenSession: (sessionId: string) => void;
  onOpenFireKeeper: () => void;
}) {
  const [query, setQuery] = useState("");
  const needle = query.trim().toLowerCase();

  const hits = useMemo<SearchHit[]>(() => {
    if (!open) return [];
    const list: SearchHit[] = [];
    const machineNames = new Map(model.machines.map((m) => [m.id, m.name]));

    list.push({
      key: "fk",
      kind: "fire-keeper",
      title: "Fire Keeper",
      subtitle: model.fireKeeper.state === "working" ? "工作中" : "空闲",
    });

    for (const task of model.tasks) {
      const mName = task.machineId ? (machineNames.get(task.machineId) ?? task.machineId) : "";
      const sub = [mName, task.projectName, task.previewLine].filter(Boolean).join(" · ");
      list.push({
        key: `task:${task.id}`,
        kind: "task",
        title: task.title,
        subtitle: sub,
        task,
      });
    }

    for (const machine of model.machines) {
      for (const proj of allPhoneProjects(machine)) {
        list.push({
          key: `proj:${machine.id}:${proj.id}`,
          kind: "project",
          title: proj.name,
          subtitle: machine.name,
          projectId: proj.id,
          machineId: machine.id,
        });
      }
      for (const sid of machine.otherSessionIds) {
        const s = sessionById(hub, sid);
        if (!s) continue;
        list.push({
          key: `other:${sid}`,
          kind: "other",
          title: taskSessionTitle(s),
          subtitle: `${machine.name} · 其他会话`,
          sessionId: sid,
        });
      }
    }

    for (const task of model.doneTasks) {
      const mName = task.machineId ? (machineNames.get(task.machineId) ?? task.machineId) : "";
      const sub = [mName, task.projectName, "已完成"].filter(Boolean).join(" · ");
      list.push({
        key: `done:${task.id}`,
        kind: "task",
        title: task.title,
        subtitle: sub,
        task,
        done: true,
      });
    }

    if (!needle) return list.slice(0, 20);
    return list
      .filter((h) => h.title.toLowerCase().includes(needle) || h.subtitle.toLowerCase().includes(needle))
      .slice(0, 30);
  }, [hub, model, needle, open]);

  const closeAnd = (fn: () => void) => {
    setQuery("");
    onOpenChange(false);
    fn();
  };

  return (
    <OverlaySheet
      open={open}
      onOpenChange={(next) => {
        if (!next) setQuery("");
        onOpenChange(next);
      }}
      side="auto"
      layout="fill"
      header={
        <div className="flex h-12 shrink-0 items-center gap-2 border-b-hairline border-border px-4">
          <OverlaySheetTitle className="min-w-0 flex-1">搜索</OverlaySheetTitle>
          <OverlaySheetClose
            render={<IconButton icon={CloseIcon} label="关闭搜索" size="sm" shape="round" variant="ghost" noTooltip />}
          />
        </div>
      }
    >
      <div data-phone-search="" className="flex min-h-0 flex-1 flex-col gap-3 px-4 pt-3 pb-4">
        <Input
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="搜索任务、项目、电脑"
          leading={<SearchIcon aria-hidden className="size-4 text-tertiary" />}
          aria-label="搜索任务、项目、电脑"
        />
        <div className="min-h-0 flex-1 overflow-y-auto">
          {hits.length === 0 ? (
            <p className="px-2 py-6 text-center text-sm text-secondary">没有匹配的结果</p>
          ) : (
            <ul aria-label="搜索结果" className="flex flex-col divide-y divide-border rounded-lg border-hairline border-border bg-surface">
              {hits.map((hit) => (
                <li key={hit.key}>
                  <ListRow
                    look="bleed"
                    leadingSlot="mark"
                    leading={
                      hit.kind === "fire-keeper" ? (
                        <SuperAgentIcon aria-hidden className="size-4 text-text" />
                      ) : hit.kind === "project" ? (
                        <ProjectAvatar project={hit.title} projectId={hit.projectId} size="xs" />
                      ) : hit.kind === "other" ? (
                        <SoloIcon aria-hidden className="size-4 text-tertiary" />
                      ) : (
                        <StatusMark
                          state={
                            hit.done
                              ? "done"
                              : hit.task?.state === "error"
                                ? "error"
                                : hit.task?.state === "needs"
                                  ? "needs"
                                  : hit.task?.state === "working"
                                    ? "working"
                                    : hit.task?.state === "new"
                                      ? "unread"
                                      : "idle"
                          }
                          slot={false}
                        />
                      )
                    }
                    title={hit.title}
                    subtitle={hit.subtitle}
                    label={hit.subtitle ? `${hit.title}，${hit.subtitle}` : hit.title}
                    chevron
                    onOpen={() => {
                      if (hit.kind === "fire-keeper") closeAnd(onOpenFireKeeper);
                      else if (hit.kind === "task" && hit.task) closeAnd(() => onOpenTask(hit.task!));
                      else if (hit.kind === "project" && hit.machineId && hit.projectId) {
                        closeAnd(() => onOpenProject(hit.machineId!, hit.projectId!));
                      } else if (hit.kind === "other" && hit.sessionId) {
                        closeAnd(() => onOpenSession(hit.sessionId!));
                      }
                    }}
                  />
                </li>
              ))}
            </ul>
          )}
        </div>
      </div>
    </OverlaySheet>
  );
}
