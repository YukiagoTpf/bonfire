import { useHub } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { NAMES } from "@/model/names";
import { SpaceSwitcher } from "@/spaces";
import { ProjectAvatar } from "@/ui/Avatar";
import { cn } from "@/ui/cn";
import { FireKeeperAvatar } from "@/ui/FireKeeperAvatar";
import { ComputerIcon, SettingsIcon } from "@/ui/icons";
import { StatusDot } from "@/ui/StatusDot";
import { Tooltip } from "@/ui/Tooltip";

import { askSpoken } from "../layoutH/useAsks";
import { repoAskCount, repoState, reposByMachine, reposOf, runningLeaders, type Repo } from "./model";
import { StateMark, STATE_WORDS } from "./StateMark";
import { MOD } from "./keys";

/** Which thing the main area shows. */
export type View = { kind: "fire-keeper" } | { kind: "repo"; key: string } | { kind: "settings" };

/**
 * Layout I's sidebar, 224 px (docs/layout.md 12.5, 12.7):
 * - On an L1+ hub (`caps.ledger`): the Fire Keeper first, then canonical Projects
 *   (multi-machine locations merged into one row), the bottom 「独行」 bucket for
 *   sessions without `project_id`, and settings at the bottom.
 * - On a legacy hub: repos grouped by computer as in §12.5.
 */
export function RepoSidebar({ view, onView }: { view: View; onView: (view: View) => void }) {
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
      <li key={repo.key}>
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
          className={cn(
            "flex h-7 w-full cursor-pointer items-center gap-2 rounded-md px-2 text-left text-sm transition-colors duration-fast outline-none focus-visible:outline-2 focus-visible:outline-focus",
            current ? "bg-selected text-text" : "text-text hover:bg-hover",
          )}
        >
          <StateMark state={state} />
          {!repo.isSolo ? <ProjectAvatar project={repo.project} projectId={repo.projectId} size="xs" /> : null}
          <span className={cn("min-w-0 flex-1 truncate", state === "unseen" && "font-medium")}>{repo.project}</span>
          {/* What tells two checkouts of one project apart is never cut (7.7): the name gives way first. */}
          {repo.where ? <span className="shrink-0 text-xs text-secondary">{repo.where}</span> : null}
          {count ? <span className="shrink-0 text-xs text-secondary tabular-nums">{count}</span> : null}
        </button>
      </li>
    );
  };

  const canonical = hasLedger ? reposOf(hub, local?.machineId) : [];
  const projectRepos = canonical.filter((r) => !r.isSolo);
  const soloRepo = canonical.find((r) => r.isSolo);
  const legacyGroups = hasLedger ? [] : reposByMachine(hub, local?.machineId);

  return (
    <nav aria-label={hasLedger ? `${NAMES.superAgent}、项目和设置` : `${NAMES.superAgent}、仓库和设置`} className="flex w-56 shrink-0 flex-col border-r border-border bg-surface-sunken">
      <SpaceSwitcher variant="rail" />
      {local && <div data-desktop-local-sidebar="" className="shrink-0 px-2 pt-2">
        <button type="button" onClick={local.open}
          className="flex h-8 w-full items-center gap-2 rounded-md px-2 text-left text-sm hover:bg-hover focus-visible:outline-2 focus-visible:outline-focus">
          <ComputerIcon aria-hidden className="size-4 shrink-0 text-secondary" />
          <span className="flex-1">本机</span><span className="text-xs text-secondary">{local.label}</span>
        </button>
      </div>}
      <div className="flex h-10 shrink-0 items-center px-2">
        <Tooltip label={`${NAMES.superAgent}（${MOD}J 来回切）`}>
          <button
            type="button"
            aria-current={view.kind === "fire-keeper" ? "page" : undefined}
            onClick={() => onView({ kind: "fire-keeper" })}
            className={cn(
              "flex h-8 w-full cursor-pointer items-center gap-2 rounded-md px-2 text-left text-sm text-text transition-colors duration-fast outline-none focus-visible:outline-2 focus-visible:outline-focus",
              view.kind === "fire-keeper" ? "bg-selected" : "hover:bg-hover",
            )}
          >
            <FireKeeperAvatar size="sm" />
            <span className="min-w-0 flex-1 truncate">{NAMES.superAgent}</span>
          </button>
        </Tooltip>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto pb-2">
        {hasLedger ? (
          <>
            <section aria-label="项目" className="pt-2">
              <h2 className="flex h-7 items-center px-4 text-xs text-secondary">项目</h2>
              {projectRepos.length > 0 ? (
                <ul className="flex flex-col px-2">{projectRepos.map(renderRepoRow)}</ul>
              ) : (
                <p className="px-4 py-1 text-xs text-secondary">还没有项目</p>
              )}
            </section>
            {soloRepo ? (
              <section aria-label="独行" className="mt-2 border-t border-border pt-2">
                <ul className="flex flex-col px-2">{renderRepoRow(soloRepo)}</ul>
              </section>
            ) : null}
          </>
        ) : (
          legacyGroups.map((g) => (
            <section key={g.machine} aria-label={`电脑 ${g.machine}${g.online ? "" : "，离线"}`} className="pt-2">
              <h2 className="flex h-7 items-center gap-1.5 px-4 text-xs text-secondary">
                <ComputerIcon aria-hidden className="size-3.5 shrink-0" />
                <span className="min-w-0 flex-1 truncate">{g.machine}</span>
                {g.online ? null : (
                  <span className="inline-flex shrink-0 items-center gap-1">
                    <StatusDot tone="offline" />
                    离线
                  </span>
                )}
              </h2>
              <ul className="flex flex-col px-2">{g.repos.map(renderRepoRow)}</ul>
            </section>
          ))
        )}
      </div>
      <div className="shrink-0 border-t border-border p-2">
        <button
          type="button"
          aria-current={view.kind === "settings" ? "page" : undefined}
          onClick={() => onView({ kind: "settings" })}
          className={cn(
            "flex h-7 w-full cursor-pointer items-center gap-2 rounded-md px-2 text-left text-sm text-text transition-colors duration-fast outline-none focus-visible:outline-2 focus-visible:outline-focus",
            view.kind === "settings" ? "bg-selected" : "hover:bg-hover",
          )}
        >
          <SettingsIcon aria-hidden className="size-4 shrink-0 text-secondary" />
          <span className="min-w-0 flex-1 truncate">设置</span>
        </button>
      </div>
    </nav>
  );
}
