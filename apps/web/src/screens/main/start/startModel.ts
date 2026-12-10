import { normalizePathKey } from "@/model/addProject";
import { machineScopeKey, machineScopeLabel, runtimeForScope, scopeForLocation } from "@/model/machine";
import { sessionProjectKey } from "@/model/selectors";
import { isLiveOrUserTroubled } from "@/model/trouble";
import type { LauncherOption, ModelOption } from "@/model/transport";
import type { AgentKind, HubSnapshot, ProjectView, SessionView } from "@/model/types";
import { agentName } from "@/model/words";

/** Permission modes styled with warning tone (matching SessionView.tsx). */
export const DANGEROUS_PERMISSION_MODES = new Set([
  "auto",
  "full access",
  "bypassPermissions",
  "always-approve",
  "never",
  "danger-full-access",
]);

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
  /** True when the project's machine/filesystem has an attached runtime environment. */
  hasRuntime: boolean;
  /** Capabilities reported by the target environment (e.g. "worktrees", "folders"). */
  envCaps: string[];
  /** Per-agent permission modes reported by Env.agents when available. */
  agentPermissionModes?: Record<string, string[]>;
  /** Per-agent sandbox modes reported by Env.agents when available. */
  agentSandboxModes?: Record<string, string[]>;
  dir: string;
  repoAvatar?: string;
  /** Best-effort initial git guess before BrowseFolders resolves live folder metadata. */
  isGit: boolean;
  /** Initial branch hint when known from fixtures; live check updates this. */
  branch: string;
  defaultWorktreeOff?: boolean;
  online: boolean;
  /** Most recent activity timestamp for sorting recent projects first. */
  latestAt: number;
}

/** Fallback permission modes per agent when Env.agents did not report AgentCaps (matches session page). */
const FALLBACK_PERMISSION_MODES: Record<AgentKind, string[]> = {
  claude: ["default", "acceptEdits", "plan", "auto", "dontAsk", "bypassPermissions"],
  codex: ["on-request:workspace-write", "on-request:workspace-write:auto_review", "on-request:read-only"],
  agy: ["default", "accept-edits", "auto", "plan"],
  grok: ["default", "auto", "always-approve"],
  pi: [],
};

/** Fallback effort levels when ListModels does not list per-model efforts (matches mapping.ts effortLevels). */
export function fallbackEffortsForAgent(agent: AgentKind): string[] {
  if (agent === "pi") return ["off", "minimal", "low", "medium", "high", "xhigh", "max"];
  return ["low", "medium", "high", "xhigh", "max"];
}

/** Resolves the effort levels offered for the picked model (model list first, else agent defaults). */
export function effortsForStartModel(agent: AgentKind, modelOption?: ModelOption): string[] {
  if (modelOption?.efforts && modelOption.efforts.length > 0) {
    return modelOption.efforts;
  }
  return fallbackEffortsForAgent(agent);
}

/** Resolves the permission modes offered for an agent on the selected environment. */
export function permissionModesForStartAgent(
  target: Pick<StartProjectTarget, "agentPermissionModes"> | undefined,
  agent: AgentKind,
): string[] {
  const reported = target?.agentPermissionModes?.[agent];
  if (reported) return reported;
  return FALLBACK_PERMISSION_MODES[agent] ?? [];
}

export function normalizeAgentKind(raw: string | undefined): AgentKind {
  const lower = (raw ?? "").toLowerCase();
  if (lower.includes("codex")) return "codex";
  if (lower.includes("agy")) return "agy";
  if (lower.includes("grok")) return "grok";
  if (lower === "pi" || lower.startsWith("pi-")) return "pi";
  return "claude";
}

export function launcherDisplayName(option: LauncherOption): string {
  if (option.description && option.description.trim()) {
    return option.description.trim();
  }
  const kind = normalizeAgentKind(option.agent || option.name);
  return agentName(kind);
}

/**
 * Resolves all selectable `电脑·项目` entries from the current HubSnapshot.
 * Each project location becomes a target with its runtime env, caps, and recency.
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
      const exactEnv = hub.envs.find((e) => e.machineId === loc.machineId && e.envId === loc.envId);
      const resolvedEnv = runtime ?? exactEnv;
      const envId = resolvedEnv?.envId ?? loc.envId;
      const machine = hub.machines.find((m) => m.id === loc.machineId || m.name === loc.machineName);
      const online = resolvedEnv ? resolvedEnv.online : (machine?.online ?? false);
      const multipleWsl = (distrosByMachine.get(scope.machineId)?.size ?? 0) > 1;
      const baseLabel = machineScopeLabel(scope, multipleWsl);
      const local = Boolean(localMachineId && !scope.wsl && scope.machineId === localMachineId);
      const latestSessionAt = projectSessions
        .filter((s) => s.machine === scope.machineName || s.machineId === scope.machineId)
        .reduce((max, s) => Math.max(max, s.updatedAt, s.startedAt), 0);

      const isGit = project.git ?? Boolean(project.remote);
      const branch = project.branch ?? "";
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
        hasRuntime: Boolean(runtime),
        envCaps: resolvedEnv?.caps ?? [],
        ...(resolvedEnv?.agentPermissionModes ? { agentPermissionModes: resolvedEnv.agentPermissionModes } : {}),
        ...(resolvedEnv?.agentSandboxModes ? { agentSandboxModes: resolvedEnv.agentSandboxModes } : {}),
        dir: loc.dir,
        repoAvatar: project.repoAvatar,
        isGit,
        branch,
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
 * `.claude/worktrees/`). Used for the inline warning above the composer.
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
    if (s.worktree && s.worktree.state === "active") return false;
    if (!s.cwd) return true;
    const cwd = normalizePathKey(s.cwd);
    if (cwd.includes("/.bonfire/worktrees/") || cwd.includes("/.claude/worktrees/")) return false;
    return !mainDir || cwd === mainDir;
  });
}

/** Synthesize a StartProjectTarget for a recent folder (native, WSL, or project worktree). */
export function buildFolderTarget(
  hub: HubSnapshot,
  folder: {
    projectId?: string;
    machineId?: string;
    envId?: string;
    dir: string;
    name?: string;
    branch?: string;
  },
  localMachineId?: string,
): StartProjectTarget | undefined {
  const dir = folder.dir.trim();
  if (!dir) return undefined;
  // When an explicit machineId is provided, never silently fall back to a different computer.
  const machine = folder.machineId
    ? hub.machines.find((m) => m.id === folder.machineId || m.name === folder.machineId)
    : (localMachineId ? hub.machines.find((m) => m.id === localMachineId) : undefined)
      ?? hub.machines.find((m) => m.online)
      ?? hub.machines[0];
  if (!machine) return undefined;

  const envIdHint = folder.envId ?? "native";
  const scope = scopeForLocation({
    machineId: machine.id,
    machineName: machine.name,
    envId: envIdHint,
    dir,
  });
  const runtime = runtimeForScope(hub.envs, scope);
  const exactEnv = hub.envs.find((e) => e.machineId === machine.id && e.envId === envIdHint);
  const resolvedEnv = runtime ?? exactEnv;
  const envId = resolvedEnv?.envId ?? envIdHint;

  const wslDistros = new Set<string>();
  for (const env of hub.envs) {
    if (env.machineId !== machine.id) continue;
    const envScope = scopeForLocation({ machineId: env.machineId, machineName: env.machineName, envId: env.envId, dir: "" });
    if (envScope.wsl) wslDistros.add(envScope.wsl);
  }
  const baseLabel = machineScopeLabel(scope, wslDistros.size > 1);
  const online = resolvedEnv ? resolvedEnv.online : machine.online;
  const cleanDir = dir.replace(/[\\/]+$/u, "");
  const fallbackName = cleanDir.split(/[\\/]/u).at(-1) || dir;
  const projectId = folder.projectId?.trim() ?? "";
  const canonical = projectId ? hub.projects.find((p) => p.id === projectId) : undefined;

  return {
    key: `folder:${scope.key}:${normalizePathKey(dir)}`,
    projectId: canonical?.id ?? projectId,
    projectName: folder.name?.trim() || canonical?.name || fallbackName,
    machineId: scope.machineId,
    machineName: scope.machineName,
    machineKey: scope.key,
    machineLabel: baseLabel,
    local: Boolean(localMachineId && !scope.wsl && scope.machineId === localMachineId),
    ...(scope.wsl ? { wsl: scope.wsl } : {}),
    envId,
    hasRuntime: Boolean(runtime),
    envCaps: resolvedEnv?.caps ?? [],
    ...(resolvedEnv?.agentPermissionModes ? { agentPermissionModes: resolvedEnv.agentPermissionModes } : {}),
    ...(resolvedEnv?.agentSandboxModes ? { agentSandboxModes: resolvedEnv.agentSandboxModes } : {}),
    dir,
    ...(canonical?.repoAvatar ? { repoAvatar: canonical.repoAvatar } : {}),
    isGit: Boolean(folder.branch || canonical?.git || canonical?.remote),
    branch: folder.branch ?? canonical?.branch ?? "",
    ...(canonical?.defaultWorktreeOff !== undefined ? { defaultWorktreeOff: canonical.defaultWorktreeOff } : {}),
    online,
    latestAt: hub.now,
  };
}

export function pickInitialTarget(
  targets: readonly StartProjectTarget[],
  opts: {
    projectId?: string;
    machineId?: string;
    envId?: string;
    dir?: string;
    lastProjectKey?: string;
    recentProjects?: readonly string[];
  },
): StartProjectTarget | undefined {
  const matchesMachine = (t: StartProjectTarget): boolean => {
    if (!opts.machineId) return true;
    return (
      t.machineId === opts.machineId
      || t.machineName === opts.machineId
      || t.machineKey === opts.machineId
      || machineScopeKey(t.machineId, t.envId) === opts.machineId
    );
  };
  const matchesEnv = (t: StartProjectTarget): boolean => {
    if (!opts.envId) return true;
    if (t.envId === opts.envId) return true;
    return machineScopeKey(t.machineId, t.envId) === machineScopeKey(opts.machineId || t.machineId, opts.envId);
  };

  if (opts.dir) {
    const wantedDir = normalizePathKey(opts.dir);
    const exactDir =
      targets.find((t) => normalizePathKey(t.dir) === wantedDir && matchesMachine(t) && matchesEnv(t))
      ?? targets.find((t) => normalizePathKey(t.dir) === wantedDir && matchesMachine(t))
      ?? targets.find((t) => normalizePathKey(t.dir) === wantedDir);
    if (exactDir) return exactDir;
  }
  if (opts.projectId) {
    const exact =
      (opts.machineId || opts.envId
        ? targets.find(
            (t) => (t.key === opts.projectId || t.projectId === opts.projectId) && matchesMachine(t) && matchesEnv(t),
          )
        : undefined)
      ?? targets.find((t) => t.key === opts.projectId || t.projectId === opts.projectId);
    if (exact) return exact;
  }
  if (opts.machineId) {
    const byMachine =
      (opts.envId ? targets.find((t) => matchesMachine(t) && matchesEnv(t)) : undefined)
      ?? targets.find((t) => matchesMachine(t));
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
