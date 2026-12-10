import type { StorageLike } from "@/spaces";

export type StartRole = "leader" | "session";

export interface StartAgentPrefs {
  model?: string;
  effort?: string;
  permissionMode?: string;
}

/**
 * Remembered start-page choices, persisted per space in localStorage:
 * - role per project
 * - model / effort / permissionMode per agent + computer
 * - worktree on/off per project
 * - recent project order for the 电脑·项目 picker
 */
export interface StartPrefs {
  lastProjectKey?: string;
  lastKeeperKey?: string;
  recentProjects: string[];
  roleByProject: Record<string, StartRole>;
  worktreeByProject: Record<string, boolean>;
  launcherByMachine: Record<string, string>;
  agentByMachine: Record<string, StartAgentPrefs>;
}

const STORAGE_PREFIX = "bonfire.start.prefs.v1:";
const MAX_RECENT_PROJECTS = 20;

export function emptyStartPrefs(): StartPrefs {
  return {
    recentProjects: [],
    roleByProject: {},
    worktreeByProject: {},
    launcherByMachine: {},
    agentByMachine: {},
  };
}

export function startPrefsStorageKey(spaceId: string): string {
  return `${STORAGE_PREFIX}${spaceId || "default"}`;
}

export function agentMachineKey(machineKey: string, agent: string): string {
  return `${machineKey}|${agent}`;
}

function defaultStorage(): StorageLike | undefined {
  try {
    return typeof window !== "undefined" ? window.localStorage : undefined;
  } catch {
    return undefined;
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

export function loadStartPrefs(spaceId: string, storage: StorageLike | undefined = defaultStorage()): StartPrefs {
  if (!storage) return emptyStartPrefs();
  try {
    const raw = storage.getItem(startPrefsStorageKey(spaceId));
    if (!raw) return emptyStartPrefs();
    const parsed: unknown = JSON.parse(raw);
    if (!isRecord(parsed)) return emptyStartPrefs();

    const recentProjects = Array.isArray(parsed.recentProjects)
      ? parsed.recentProjects.filter((item): item is string => typeof item === "string" && item.length > 0).slice(0, MAX_RECENT_PROJECTS)
      : [];

    const roleByProject: Record<string, StartRole> = {};
    if (isRecord(parsed.roleByProject)) {
      for (const [k, v] of Object.entries(parsed.roleByProject)) {
        if (v === "leader" || v === "session") roleByProject[k] = v;
      }
    }

    const worktreeByProject: Record<string, boolean> = {};
    if (isRecord(parsed.worktreeByProject)) {
      for (const [k, v] of Object.entries(parsed.worktreeByProject)) {
        if (typeof v === "boolean") worktreeByProject[k] = v;
      }
    }

    const launcherByMachine: Record<string, string> = {};
    if (isRecord(parsed.launcherByMachine)) {
      for (const [k, v] of Object.entries(parsed.launcherByMachine)) {
        if (typeof v === "string" && v.length > 0) launcherByMachine[k] = v;
      }
    }

    const agentByMachine: Record<string, StartAgentPrefs> = {};
    if (isRecord(parsed.agentByMachine)) {
      for (const [k, v] of Object.entries(parsed.agentByMachine)) {
        if (!isRecord(v)) continue;
        const entry: StartAgentPrefs = {};
        if (typeof v.model === "string" && v.model.length > 0) entry.model = v.model;
        if (typeof v.effort === "string" && v.effort.length > 0) entry.effort = v.effort;
        if (typeof v.permissionMode === "string" && v.permissionMode.length > 0) entry.permissionMode = v.permissionMode;
        if (entry.model || entry.effort || entry.permissionMode) agentByMachine[k] = entry;
      }
    }

    return {
      ...(typeof parsed.lastProjectKey === "string" && parsed.lastProjectKey ? { lastProjectKey: parsed.lastProjectKey } : {}),
      ...(typeof parsed.lastKeeperKey === "string" && parsed.lastKeeperKey ? { lastKeeperKey: parsed.lastKeeperKey } : {}),
      recentProjects,
      roleByProject,
      worktreeByProject,
      launcherByMachine,
      agentByMachine,
    };
  } catch {
    return emptyStartPrefs();
  }
}

export function saveStartPrefs(spaceId: string, prefs: StartPrefs, storage: StorageLike | undefined = defaultStorage()): void {
  if (!storage) return;
  try {
    storage.setItem(startPrefsStorageKey(spaceId), JSON.stringify(prefs));
  } catch {
    // Ignore storage quota or private-browsing failures.
  }
}

export function rememberProjectRole(prefs: StartPrefs, projectKey: string, role: StartRole): StartPrefs {
  if (!projectKey) return prefs;
  return {
    ...prefs,
    roleByProject: { ...prefs.roleByProject, [projectKey]: role },
  };
}

export function rememberProjectWorktree(prefs: StartPrefs, projectKey: string, enabled: boolean): StartPrefs {
  if (!projectKey) return prefs;
  return {
    ...prefs,
    worktreeByProject: { ...prefs.worktreeByProject, [projectKey]: enabled },
  };
}

export function rememberAgentChoice(
  prefs: StartPrefs,
  machineKey: string,
  agent: string,
  patch: StartAgentPrefs,
  launcher?: string,
): StartPrefs {
  if (!machineKey || !agent) return prefs;
  const key = agentMachineKey(machineKey, agent);
  const current = prefs.agentByMachine[key] ?? {};
  const nextEntry: StartAgentPrefs = { ...current, ...patch };
  return {
    ...prefs,
    launcherByMachine: launcher ? { ...prefs.launcherByMachine, [machineKey]: launcher } : prefs.launcherByMachine,
    agentByMachine: { ...prefs.agentByMachine, [key]: nextEntry },
  };
}

export function recordRecentProject(prefs: StartPrefs, projectKey: string): StartPrefs {
  if (!projectKey) return prefs;
  const recentProjects = [projectKey, ...prefs.recentProjects.filter((k) => k !== projectKey)].slice(0, MAX_RECENT_PROJECTS);
  return {
    ...prefs,
    lastProjectKey: projectKey,
    recentProjects,
  };
}

export function rememberLastKeeper(prefs: StartPrefs, projectKey: string): StartPrefs {
  if (!projectKey) return prefs;
  const recentProjects = [projectKey, ...prefs.recentProjects.filter((k) => k !== projectKey)].slice(0, MAX_RECENT_PROJECTS);
  return {
    ...prefs,
    lastKeeperKey: projectKey,
    recentProjects,
  };
}

/**
 * Initial worktree preference when selecting or opening a project.
 * Git detection and environment capability determine whether it can apply.
 * - Uses the project's remembered on/off preference when set (e.g. big game repos stay off).
 * - Otherwise defaults ON for Leader and OFF for plain sessions.
 */
export function initialWorktreeForProject(opts: {
  role: StartRole;
  remembered?: boolean;
  defaultOff?: boolean;
}): boolean {
  if (opts.remembered !== undefined) return opts.remembered;
  if (opts.defaultOff) return false;
  return opts.role === "leader";
}

/**
 * Worktree preference when the user toggles role on the start page:
 * - Switching to 会话 flips worktree OFF.
 * - Switching to Leader flips worktree ON, unless this project explicitly remembered OFF.
 */
export function worktreeAfterRoleSwitch(opts: {
  nextRole: StartRole;
  remembered?: boolean;
  defaultOff?: boolean;
}): boolean {
  if (opts.nextRole === "session") return false;
  if (opts.remembered !== undefined) return opts.remembered;
  return !opts.defaultOff;
}
