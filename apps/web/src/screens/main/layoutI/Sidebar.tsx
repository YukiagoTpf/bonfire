import { useHub } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { NAMES } from "@/model/names";
import { SpaceSwitcher } from "@/spaces";
import { ProjectAvatar } from "@/ui/Avatar";
import { cn } from "@/ui/cn";
import { FireKeeperAvatar } from "@/ui/FireKeeperAvatar";
import { AddIcon, ComputerIcon, SettingsIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { ScrollArea } from "@/ui/ScrollArea";
import { Separator } from "@/ui/Separator";
import { StatusDot } from "@/ui/StatusDot";
import { Tooltip } from "@/ui/Tooltip";

import { askSpoken } from "../layoutH/useAsks";
import { repoAskCount, repoState, reposByMachine, reposOf, runningLeaders, type Repo } from "./model";
import { StateMark, STATE_WORDS } from "./StateMark";
import { MOD } from "./keys";

/** Which thing the main area shows. */
export type View = { kind: "fire-keeper" } | { kind: "repo"; key: string } | { kind: "settings" };

const navRow =
  "mx-2 flex min-h-ctl-row min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md px-2 text-left text-base text-text outline-none select-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus";

/**
 * Layout I's sidebar, 224 px (docs/layout.md 12.5, 12.7):
 * - On an L1+ hub (`caps.ledger`): the Fire Keeper first, then canonical Projects
 *   (multi-machine locations merged into one row), the bottom 「独行」 bucket for
 *   sessions without `project_id`, and settings at the bottom.
 * - On a legacy hub: repos grouped by computer as in §12.5.
 */
export function RepoSidebar({ view, onView, onNewSession }: { view: View; onView: (view: View) => void; onNewSession?: () => void }) {
  const hub = useHub();
  const local = useLocalMachine();
  const hasLedger = hub.hub.caps.ledger;

  const renderRepoRow = (repo: Repo) => {
    const state = repoState(hub, repo);
    const count = repo.isSolo ? repo.solo.filter((s) => !s.ended).length + runningLeaders(repo) : runningLeaders(repo);
    const asking = state === "asks" ? repoAskCount(hub, repo) : 0;
    const current = view.kind === "repo" && view.key === repo.key;
    const countSpoken = count ? (repo.isSolo ? `${count} 个会话` : `${count} 个 Leader`) : "";
    return (
      <li key={repo.key} className="flex">
        <button
          type="button"
          data-repo={repo.key}
          aria-current={current ? "page" : undefined}
          aria-label={[
            repo.where ? `${repo.project} · ${repo.where}` : repo.project,
            hasLedger && repo.machine ? repo.machine : "",
            state === "asks" ? askSpoken(Math.max(asking, 1)) : state === "idle" ? "" : STATE_WORDS[state],
            countSpoken,
          ]
            .filter(Boolean)
            .join("，")}
          onClick={() => onView({ kind: "repo", key: repo.key })}
          className={cn(navRow, current ? "bg-selected" : "hover:bg-hover active:bg-selected")}
        >
          <StateMark state={state} />
          {!repo.isSolo ? <ProjectAvatar project={repo.project} projectId={repo.projectId} size="xs" /> : null}
          <span className={cn("min-w-0 flex-1 truncate", state === "unseen" && "font-medium")}>{repo.project}</span>
          {/* What tells two checkouts of one project apart is never cut (7.7): the name gives way first. */}
          {repo.where ? <span className="shrink-0 text-xs text-tertiary">{repo.where}</span> : null}
          {count ? <span className="shrink-0 text-xs text-tertiary tabular-nums">{count}</span> : null}
        </button>
      </li>
    );
  };

  const canonical = hasLedger ? reposOf(hub, local?.machineId) : [];
  const projectRepos = canonical.filter((r) => !r.isSolo);
  const soloRepo = canonical.find((r) => r.isSolo);
  const legacyGroups = hasLedger ? [] : reposByMachine(hub, local?.machineId);

  return (
    <nav aria-label={hasLedger ? `${NAMES.superAgent}、项目和设置` : `${NAMES.superAgent}、仓库和设置`} className="flex h-full w-56 shrink-0 flex-col border-r border-border bg-surface-sunken">
      <SpaceSwitcher variant="rail" />
      <div className="flex h-11 shrink-0 items-center gap-1 pr-2">
        <Tooltip label={`${NAMES.superAgent}（${MOD}J 来回切）`}>
          <button
            type="button"
            aria-current={view.kind === "fire-keeper" ? "page" : undefined}
            onClick={() => onView({ kind: "fire-keeper" })}
            className={cn(
              "ml-2 flex min-h-ctl-row min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md px-2 text-left text-base text-text outline-none select-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus",
              view.kind === "fire-keeper" ? "bg-selected" : "hover:bg-hover active:bg-selected",
            )}
          >
            <FireKeeperAvatar size="sm" />
            <span className="min-w-0 flex-1 truncate">{NAMES.superAgent}</span>
          </button>
        </Tooltip>
        {/* A session of your own on any computer (owner): what the phone's 「新建会话」 does. */}
        {onNewSession ? <IconButton icon={AddIcon} size="sm" variant="ghost" label="新建会话" onClick={onNewSession} /> : null}
      </div>
      <ScrollArea aria-label={hasLedger ? "项目列表" : "仓库列表"} className="min-h-0 flex-1" edgeFade fadeFrom="sunken">
        <div className="pb-3">
          {hasLedger ? (
            <>
              <section aria-label="项目">
                <h2 className="px-3 pt-4 pb-1 text-xs font-medium text-secondary">项目</h2>
                {projectRepos.length > 0 ? (
                  <ul className="flex flex-col gap-0.5">{projectRepos.map(renderRepoRow)}</ul>
                ) : (
                  <p className="px-3 py-1 text-xs text-tertiary">还没有项目</p>
                )}
              </section>
              {soloRepo ? (
                <section aria-label="独行" className="pt-2">
                  <div className="px-3 pb-2">
                    <Separator />
                  </div>
                  <ul className="flex flex-col gap-0.5">{renderRepoRow(soloRepo)}</ul>
                </section>
              ) : null}
            </>
          ) : (
            legacyGroups.map((g) => (
              <section key={g.machine} aria-label={`电脑 ${g.machine}${g.online ? "" : "，离线"}`}>
                <h2 className="flex items-center gap-1.5 px-3 pt-4 pb-1 text-xs font-medium text-secondary">
                  <ComputerIcon aria-hidden className="size-3.5 shrink-0" />
                  <span className="min-w-0 flex-1 truncate">{g.machine}</span>
                  {g.online ? null : (
                    <span className="inline-flex shrink-0 items-center gap-1 font-normal">
                      <StatusDot tone="offline" />
                      离线
                    </span>
                  )}
                </h2>
                <ul className="flex flex-col gap-0.5">{g.repos.map(renderRepoRow)}</ul>
              </section>
            ))
          )}
        </div>
      </ScrollArea>
      <div className="flex shrink-0 border-t border-border py-2">
        <button
          type="button"
          aria-current={view.kind === "settings" ? "page" : undefined}
          onClick={() => onView({ kind: "settings" })}
          className={cn(navRow, view.kind === "settings" ? "bg-selected" : "hover:bg-hover active:bg-selected")}
        >
          <SettingsIcon aria-hidden className="size-4 shrink-0 text-secondary" />
          <span className="min-w-0 flex-1 truncate">设置</span>
        </button>
      </div>
    </nav>
  );
}
