import { useHub } from "@/model/hub";
import { NAMES } from "@/model/names";
import { BonfireMark } from "@/ui/BonfireMark";
import { cn } from "@/ui/cn";
import { ComputerIcon, SettingsIcon } from "@/ui/icons";
import { StatusDot } from "@/ui/StatusDot";
import { Tooltip } from "@/ui/Tooltip";

import { askSpoken } from "../layoutH/useAsks";
import { repoAskCount, repoState, reposByMachine, runningLeaders } from "./model";
import { StateMark, STATE_WORDS } from "./StateMark";
import { MOD } from "./keys";

/** Which thing the main area shows. */
export type View = { kind: "fire-keeper" } | { kind: "repo"; key: string } | { kind: "settings" };

/**
 * Layout I's sidebar, 224 px (docs/layout.md 12.5): the Fire Keeper
 * first; the repos by computer, one 28 px row each with the state rolled
 * up from its Smith, Leaders and Workers, the name, and how many Leaders
 * run; settings at the bottom. No list of agents: they are the repo's tabs.
 */
export function RepoSidebar({ view, onView }: { view: View; onView: (view: View) => void }) {
  const hub = useHub();
  const groups = reposByMachine(hub);
  return (
    <nav aria-label={`${NAMES.superAgent}、仓库和设置`} className="flex w-56 shrink-0 flex-col border-r border-border bg-surface-sunken">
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
            <BonfireMark ember />
            <span className="min-w-0 flex-1 truncate">{NAMES.superAgent}</span>
          </button>
        </Tooltip>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto pb-2">
        {groups.map((g) => (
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
            <ul className="flex flex-col px-2">
              {g.repos.map((repo) => {
                const state = repoState(hub, repo);
                const count = runningLeaders(repo);
                const asking = state === "asks" ? repoAskCount(hub, repo) : 0;
                const current = view.kind === "repo" && view.key === repo.key;
                return (
                  <li key={repo.key}>
                    <button
                      type="button"
                      data-repo={repo.key}
                      aria-current={current ? "page" : undefined}
                      aria-label={[
                        repo.where ? `${repo.project} · ${repo.where}` : repo.project,
                        state === "asks" ? askSpoken(Math.max(asking, 1)) : state === "idle" ? "" : STATE_WORDS[state],
                        count ? `${count} 个 Leader` : "",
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
                      <span className={cn("min-w-0 flex-1 truncate", state === "unseen" && "font-medium")}>
                        {repo.project}
                      </span>
                      {/* What tells two checkouts of one project apart is never cut (7.7): the name gives way first. */}
                      {repo.where ? <span className="shrink-0 text-xs text-secondary">{repo.where}</span> : null}
                      {count ? <span className="shrink-0 text-xs text-secondary tabular-nums">{count}</span> : null}
                    </button>
                  </li>
                );
              })}
            </ul>
          </section>
        ))}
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
