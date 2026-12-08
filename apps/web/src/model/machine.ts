import type { EnvView, HubSnapshot, MachineView, ProjectLocationView, SessionView } from "./types";

/** Shown when a machine has no headless runtime to start in (R3). */
export const RUNTIME_DISABLED_MESSAGE =
  "这台电脑还没有启用无界面运行时。请在 ~/.bonfire/config.toml 的 [runtime] 中设置 enabled = true，然后重启 bonfire；不会改用 herdr 开会话。";

/** Shown when the selected project location has a runtime that is offline. */
export const RUNTIME_OFFLINE_MESSAGE =
  "这台电脑的运行时现在不在线，等它上线后再开 Keeper；不会改用 herdr。";

export interface MachineScope {
  /** Stable filesystem scope: `<machineId>/native` or `<machineId>/wsl:<distro>`. */
  key: string;
  machineId: string;
  machineName: string;
  wsl?: string;
}

export interface MachineTarget extends MachineScope {
  /** Select value: a filesystem scope, or a plugin environment key. */
  key: string;
  kind: "machine" | "plugin";
  /** Runtime for a filesystem scope; the plugin env itself for a plugin target. */
  env?: EnvView;
  /** Every env belonging to this target, used to resolve old saved selections. */
  envKeys: string[];
  online: boolean;
  blocked?: "offline" | "runtime-missing" | "folders-unsupported";
}

export function envKey(env: Pick<EnvView, "machineId" | "envId">): string {
  return `${env.machineId}/${env.envId}`;
}

/** Live plugins report their own host name; `plugin` is only the sleeping placeholder. */
export function isPluginEnv(env: Pick<EnvView, "envId" | "hostKind">): boolean {
  return env.envId.startsWith("plugin:")
    || Boolean(env.hostKind && env.hostKind !== "herdr" && env.hostKind !== "runtime");
}

/**
 * WSL environments are separate filesystems and therefore separate machine rows.
 * The distro's headless runtime is `wsl:<distro>:<runtime id>` and shares the
 * distro's filesystem; distro names contain neither ":" nor "/".
 */
export function wslDistro(envId: string | undefined): string | undefined {
  if (!envId?.startsWith("wsl:")) return undefined;
  return envId.slice(4).split(/[:/]/u, 1)[0] || undefined;
}

/** The distro's own (herdr) environment, not its runtime beside it. */
export function isWslHostEnvId(envId: string): boolean {
  return /^wsl:[^:/]+$/u.test(envId);
}

export function machineScopeKey(machineId: string, envId: string | undefined): string {
  const wsl = wslDistro(envId);
  return wsl ? `${machineId}/wsl:${wsl}` : `${machineId}/native`;
}

export function scopeForEnv(env: Pick<EnvView, "machineId" | "envId">): MachineScope {
  const wsl = wslDistro(env.envId);
  return {
    key: machineScopeKey(env.machineId, env.envId),
    machineId: env.machineId,
    machineName: env.machineId,
    ...(wsl ? { wsl } : {}),
  };
}

export function scopeForLocation(location: ProjectLocationView): MachineScope {
  const wsl = wslDistro(location.envId);
  return {
    key: machineScopeKey(location.machineId, location.envId),
    machineId: location.machineId,
    machineName: location.machineName || location.machineId,
    ...(wsl ? { wsl } : {}),
  };
}

function parseSessionRef(id: string): { machineId: string; envId: string } | undefined {
  const first = id.indexOf("/");
  if (first <= 0) return undefined;
  const second = id.indexOf("/", first + 1);
  if (second <= first + 1) return undefined;
  return { machineId: id.slice(0, first), envId: id.slice(first + 1, second) };
}

function locationMatchesCwd(location: ProjectLocationView, cwd: string | undefined): boolean {
  if (!cwd) return false;
  const root = location.dir.replace(/[\\/]+$/u, "").toLowerCase();
  const dir = cwd.replace(/[\\/]+$/u, "").toLowerCase();
  return dir === root || dir.startsWith(`${root}/`) || dir.startsWith(`${root}\\`);
}

/**
 * Resolves the filesystem a session belongs to. Real session ids carry
 * machine/env; fixture ids and older view objects may only carry a display
 * machine name, so project locations and cwd disambiguate WSL.
 */
export function scopeForSession(hub: HubSnapshot, session: SessionView): MachineScope {
  const parsed = parseSessionRef(session.id);
  const knownMachine = hub.machines.find((m) => m.id === session.machineId)
    ?? hub.machines.find((m) => m.id === parsed?.machineId)
    ?? hub.machines.find((m) => m.name === session.machine);
  const machineId = session.machineId || parsed?.machineId || knownMachine?.id || session.machine;
  const machineName = session.machine || knownMachine?.name || machineId;
  let envId = session.envId || parsed?.envId;

  if (!envId) {
    const projectKey = hub.hub.caps.ledger ? session.projectId : (session.project || undefined);
    const project = hub.projects.find((p) => p.id === projectKey)
      ?? hub.projects.find((p) => p.name === session.project);
    const locations = project?.locations.filter((l) => l.machineId === machineId) ?? [];
    const cwdMatch = locations.find((l) => locationMatchesCwd(l, session.cwd));
    const location = cwdMatch ?? (locations.length === 1 ? locations[0] : undefined);
    if (location) envId = location.envId;
    else {
      const machineEnvs = hub.envs.filter((e) => e.machineId === machineId && !isPluginEnv(e));
      const wslEnvs = machineEnvs.filter((e) => wslDistro(e.envId));
      if (wslEnvs.length > 0 && wslEnvs.length === machineEnvs.length) envId = wslEnvs[0]?.envId;
    }
  }

  const wsl = wslDistro(envId);
  return {
    key: machineScopeKey(machineId, envId),
    machineId,
    machineName,
    ...(wsl ? { wsl } : {}),
  };
}

export function machineScopeLabel(scope: Pick<MachineScope, "machineName" | "wsl">, multipleWsl = false): string {
  if (!scope.wsl) return scope.machineName;
  return multipleWsl ? `${scope.machineName} · WSL (${scope.wsl})` : `${scope.machineName} · WSL`;
}

function compareRuntime(a: EnvView, b: EnvView): number {
  return Number(b.online) - Number(a.online)
    || Number(b.envId === "runtime") - Number(a.envId === "runtime")
    || a.envId.localeCompare(b.envId);
}

/** The runtime that shares this filesystem; never fall back to a herdr env. */
export function runtimeForScope(envs: readonly EnvView[], scope: Pick<MachineScope, "machineId" | "key">): EnvView | undefined {
  return envs
    .filter((env) => env.hostKind === "runtime" && machineScopeKey(env.machineId, env.envId) === scope.key)
    .sort(compareRuntime)[0];
}

/**
 * Machine-first launch targets. Physical machines and WSL distros are separate;
 * plugin envs are optional targets because they do not share the normal filesystem.
 */
export function machineTargets(
  envs: readonly EnvView[],
  machines: readonly MachineView[] = [],
  options: { includePlugins?: boolean; includeOfflineMachines?: boolean } = {},
): MachineTarget[] {
  const byScope = new Map<string, { scope: MachineScope; envKeys: Set<string>; anyOnline: boolean }>();
  const ensure = (scope: MachineScope, online: boolean) => {
    const current = byScope.get(scope.key);
    if (current) {
      current.anyOnline ||= online;
      if (!current.scope.machineName || current.scope.machineName === current.scope.machineId) {
        current.scope.machineName = scope.machineName;
      }
      return current;
    }
    const next = { scope: { ...scope }, envKeys: new Set<string>(), anyOnline: online };
    byScope.set(scope.key, next);
    return next;
  };

  for (const machine of machines) {
    if (!options.includeOfflineMachines && !machine.online) continue;
    ensure({ key: machineScopeKey(machine.id, undefined), machineId: machine.id, machineName: machine.name }, machine.online);
  }

  const plugins: MachineTarget[] = [];
  for (const env of envs) {
    const machine = machines.find((m) => m.id === env.machineId);
    if (!options.includeOfflineMachines && !env.online) continue;
    if (isPluginEnv(env)) {
      if (options.includePlugins) {
        plugins.push({
          ...scopeForEnv(env),
          key: `env:${envKey(env)}`,
          kind: "plugin",
          env,
          envKeys: [envKey(env)],
          online: env.online,
          ...(env.online ? {} : { blocked: "offline" }),
        });
      }
      continue;
    }
    const online = env.online || Boolean(machine?.online);
    const scope = scopeForEnv(env);
    scope.machineName = env.machineName || machine?.name || env.machineId;
    const entry = ensure(scope, online);
    entry.envKeys.add(envKey(env));
  }

  const targets = [...byScope.values()].map(({ scope, envKeys, anyOnline }) => {
    const runtime = runtimeForScope(envs, scope);
    const online = anyOnline || Boolean(runtime?.online);
    const blocked = !online ? "offline" as const : !runtime ? "runtime-missing" as const : !runtime.online ? "offline" as const : undefined;
    return {
      ...scope,
      key: `machine:${scope.key}`,
      kind: "machine" as const,
      ...(runtime ? { env: runtime } : {}),
      envKeys: [...envKeys],
      online,
      ...(blocked ? { blocked } : {}),
    };
  });

  return [...targets, ...plugins].sort((a, b) =>
    Number(b.online) - Number(a.online)
      || a.machineName.localeCompare(b.machineName)
      || (a.wsl ?? "").localeCompare(b.wsl ?? "")
      || a.key.localeCompare(b.key));
}

export function targetByKey(targets: readonly MachineTarget[], key: string | undefined): MachineTarget | undefined {
  if (!key) return undefined;
  return targets.find((target) => target.key === key || target.key === `machine:${key}` || target.envKeys.includes(key));
}

export function locationForTarget(
  locations: readonly ProjectLocationView[],
  target: MachineTarget | undefined,
): ProjectLocationView | undefined {
  if (!target) return undefined;
  if (target.kind === "plugin") {
    return locations.find((location) => target.env && location.machineId === target.env.machineId && location.envId === target.env.envId);
  }
  return locations.find((location) => machineScopeKey(location.machineId, location.envId) === target.key.slice("machine:".length));
}

export function isLocalMachineTarget(target: MachineTarget | undefined, localMachineId: string | undefined): boolean {
  return Boolean(target && localMachineId && target.machineId === localMachineId && target.kind === "machine" && !target.wsl);
}
