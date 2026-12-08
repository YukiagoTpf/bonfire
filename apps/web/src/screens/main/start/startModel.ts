import { normalizePathKey } from "@/model/addProject";
import { machineScopeKey, machineScopeLabel, runtimeForScope, scopeForLocation } from "@/model/machine";
import { sessionProjectKey } from "@/model/selectors";
import { isLiveOrUserTroubled } from "@/model/trouble";
import type { LauncherOption } from "@/model/transport";
import type { AgentKind, HubSnapshot, ProjectView, SessionView } from "@/model/types";
import { agentName } from "@/model/words";

import { DEFAULT_BASE_BRANCH } from "./worktreeSlug";

/** Permission modes styled with warning tone (matching SessionView.tsx). */
export const DANGEROUS_PERMISSION_MODES = new Set(["auto", "full access", "bypassPermissions"]);

export interface StartProjectTarget {
  /** Stable key for preferences & drafts: canonical projectId (or projectId@machineKey when multi-machine). */
  key: string;
  projectId: string;
  projectName: string;
  machineId: string;
  machineName: string;
  machineKey: string;
  machineLabel: string;
  local: boolean;
  wsl?: string;
  envId: string;
  dir: string;
  repoAvatar?: string;
  isGit: boolean;
  branch: string;
  branches: string[];
  defaultWorktreeOff?: boolean;
  online: boolean;
  /** Most recent activity timestamp for sorting recent projects first. */
  latestAt: number;
}

export interface StartAgentSpec {
  agent: AgentKind;
  models: string[];
  efforts: string[];
  permissionModes: string[];
}

const AGENT_CATALOG: Record<AgentKind, StartAgentSpec> = {
  claude: {
    agent: "claude",
    models: ["Opus 5.5", "Sonnet 5.5", "Haiku 5.5"],
    efforts: ["low", "medium", "high", "xhigh", "max"],
    permissionModes: ["default", "acceptEdits", "plan", "auto", "dontAsk", "bypassPermissions"],
  },
  codex: {
    agent: "codex",
    models: ["gpt-5.5", "gpt-5.5-mini"],
    efforts: ["low", "medium", "high"],
    permissionModes: ["read-only", "auto", "full access"],
  },
  agy: {
    agent: "agy",
    models: ["gemini-3-pro", "gemini-3-flash"],
    efforts: ["low", "medium", "high"],
    permissionModes: ["review", "auto"],
  },
  grok: {
    agent: "grok",
    models: ["grok-5", "grok-5-fast"],
    efforts: ["low", "high"],
    permissionModes: ["ask", "auto"],
  },
  pi: {
    agent: "pi",
    models: ["deepseek-v4-pro", "deepseek-v4"],
    efforts: ["off", "low", "medium", "high"],
    permissionModes: [],
  },
};

export function normalizeAgentKind(raw: string | undefined): AgentKind {
  const lower = (raw ?? "").toLowerCase();
  if (lower.includes("codex")) return "codex";
  if (lower.includes("agy")) return "agy";
  if (lower.includes("grok")) return "grok";
  if (lower === "pi" || lower.startsWith("pi-")) return "pi";
  return "claude";
}

export function startAgentSpec(agent: AgentKind): StartAgentSpec {
  return AGENT_CATALOG[agent] ?? AGENT_CATALOG.claude;
}

export function launcherDisplayName(option: LauncherOption): string {
  const kind = normalizeAgentKind(option.agent || option.name);
  if (option.description && (option.description === "Claude Code" || option.description === "Codex" || option.description === "Agy")) {
    return option.description;
  }
  return agentName(kind);
}

/**
 * Resolves all selectable `电脑·项目` entries from the current HubSnapshot.
 * Each project location becomes a target with git metadata, runtime env, and recency.
 */
export function startProjectTargets(hub: HubSnapshot, localMachineId?: string): StartProjectTarget[] {
  const distrosByMachine = new Map<string, Set<string>>();
  for (const env of hub.envs) {
    const scope = scopeForLocation({ machineId: env.machineId, machineName: env.machineName, envId: env.envId, dir: "" });
    if (!scope.wsl) continue;
    const set = distrosByMachine.get(env.machineId) ?? new Set<string>();
    set.add(scope.wsl);
    distrosByMachine.set(env.machineId, set);
  }

  const out: StartProjectTarget[] = [];
  for (const project of hub.projects) {
    const locations = project.locations.length > 0
      ? project.locations
      : project.dirs.map((dir) => {
          const ref = project.machines[0] ?? "";
          const machine = hub.machines.find((m) => m.id === ref || m.name === ref);
          return {
            machineId: machine?.id ?? ref,
            machineName: machine?.name ?? ref,
            envId: "native",
            dir,
          };
        });

    const projectSessions = hub.sessions.filter((s) => sessionProjectKey(hub, s) === project.id);

    for (const [index, loc] of locations.entries()) {
      const scope = scopeForLocation(loc);
      const runtime = runtimeForScope(hub.envs, scope);
      const envId = runtime?.envId ?? loc.envId;
      const machine = hub.machines.find((m) => m.id === loc.machineId || m.name === loc.machineName);
      const online = runtime ? runtime.online : (machine?.online ?? false);
      const multipleWsl = (distrosByMachine.get(scope.machineId)?.size ?? 0) > 1;
      const baseLabel = machineScopeLabel(scope, multipleWsl);
      const local = Boolean(localMachineId && !scope.wsl && scope.machineId === localMachineId);
      const latestSessionAt = projectSessions
        .filter((s) => s.machine === scope.machineName || s.machineId === scope.machineId)
        .reduce((max, s) => Math.max(max, s.updatedAt, s.startedAt), 0);

      const isGit = project.git ?? Boolean(project.remote);
      const branch = project.branch || DEFAULT_BASE_BRANCH;
      const branches = project.branches?.length ? project.branches : [branch];
      const key = locations.length > 1 && index > 0 ? `${project.id}@${scope.key}` : project.id;

      out.push({
        key,
        projectId: project.id,
        projectName: project.name,
        machineId: scope.machineId,
        machineName: scope.machineName,
        machineKey: scope.key,
        machineLabel: baseLabel,
        local,
        ...(scope.wsl ? { wsl: scope.wsl } : {}),
        envId,
        dir: loc.dir,
        repoAvatar: project.repoAvatar,
        isGit,
        branch,
        branches,
        defaultWorktreeOff: project.defaultWorktreeOff,
        online,
        latestAt: Math.max(latestSessionAt, project.createdAt),
      });
    }
  }

  return out.sort((a, b) =>
    Number(b.online) - Number(a.online)
      || b.latestAt - a.latestAt
      || a.projectName.localeCompare(b.projectName),
  );
}

/**
 * Checks whether the project already has a running Leader working directly in
 * the main checkout directory (i.e. not isolated inside `.bonfire/worktrees/` or
 * `.claude/worktrees/`). Used for decision 9's inline warning above the composer.
 */
export function runningMainCheckoutLeader(
  hub: HubSnapshot,
  target: Pick<StartProjectTarget, "projectId" | "dir" | "machineId" | "machineName">,
): SessionView | undefined {
  const mainDir = normalizePathKey(target.dir);
  return hub.sessions.find((s) => {
    if (s.role !== "leader" || !isLiveOrUserTroubled(hub, s)) return false;
    if (sessionProjectKey(hub, s) !== target.projectId) return false;
    if (s.machineId && s.machineId !== target.machineId) return false;
    if (!s.machineId && s.machine && s.machine !== target.machineName) return false;
    if (!s.cwd) return true;
    const cwd = normalizePathKey(s.cwd);
    if (cwd.includes("/.bonfire/worktrees/") || cwd.includes("/.claude/worktrees/")) return false;
    return !mainDir || cwd === mainDir;
  });
}

export function pickInitialTarget(
  targets: readonly StartProjectTarget[],
  opts: {
    projectId?: string;
    machineId?: string;
    lastProjectKey?: string;
    recentProjects?: readonly string[];
  },
): StartProjectTarget | undefined {
  if (opts.projectId) {
    const exact = targets.find((t) => t.key === opts.projectId || t.projectId === opts.projectId);
    if (exact) return exact;
  }
  if (opts.machineId) {
    const byMachine = targets.find(
      (t) =>
        t.machineId === opts.machineId
        || t.machineName === opts.machineId
        || t.machineKey === opts.machineId
        || machineScopeKey(t.machineId, t.envId) === opts.machineId,
    );
    if (byMachine) return byMachine;
  }
  if (opts.lastProjectKey) {
    const remembered = targets.find((t) => t.key === opts.lastProjectKey || t.projectId === opts.lastProjectKey);
    if (remembered) return remembered;
  }
  for (const key of opts.recentProjects ?? []) {
    const match = targets.find((t) => t.key === key || t.projectId === key);
    if (match) return match;
  }
  return targets.find((t) => t.online) ?? targets[0];
}

export function projectSubtitleForMode(project: ProjectView | StartProjectTarget | undefined, role: "leader" | "session"): string {
  if (role === "session") return "普通会话，不进队伍";
  const name = project ? ("projectName" in project ? project.projectName : project.name) : "项目";
  return `挂在 ${name} Keeper 下，由你直接指挥，可叫 Worker 帮忙`;
}
