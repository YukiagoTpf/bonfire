import { createContext, use } from "react";

import type { LocalMachineIdentity } from "@/desktop/bridge";
import type { HubSnapshot } from "./types";

export const LocalMachine = createContext<{
  spaceId: string;
  machineId?: string;
  identity?: LocalMachineIdentity;
  /** True inside the Electron desktop shell (even when viewing another space or while the daemon is unknown). */
  inDesktop?: boolean;
} | undefined>(undefined);

export function useLocalMachine() {
  return use(LocalMachine);
}

/**
 * The local daemon's pairing as the desktop state reports it: its home
 * Firelink and machine ID, or undefined while the daemon is unknown,
 * not installed or not paired.
 */
export function desktopLocalIdentity(
  local: { state?: string; machineId?: string } | undefined,
  homeHub: string | null | undefined,
): LocalMachineIdentity | undefined {
  if (!local || (local.state !== "running" && local.state !== "stopped")) return undefined;
  if (!homeHub || !local.machineId) return undefined;
  return { hubId: homeHub, machineId: local.machineId };
}

export function runsOnMachine(sessionId: string, machineId: string) {
  return sessionId.startsWith(`${machineId}/`);
}

export function preferMachine(hub: HubSnapshot, machineId?: string): HubSnapshot {
  if (!machineId || !hub.machines.some((machine) => machine.id === machineId && !machine.chained)) return hub;
  return {
    ...hub,
    machines: localFirst(hub.machines, (machine) => machine.id === machineId),
    envs: localFirst(hub.envs, (env) => env.machineId === machineId && !env.chained),
    sessions: localFirst(hub.sessions, (session) => runsOnMachine(session.id, machineId)),
    projects: localFirst(hub.projects, (project) => project.locations.some((location) => location.machineId === machineId)),
  };
}

function localFirst<T>(items: T[], isLocal: (item: T) => boolean): T[] {
  const local: T[] = [];
  const others: T[] = [];
  for (const item of items) (isLocal(item) ? local : others).push(item);
  return local.length ? [...local, ...others] : items;
}
