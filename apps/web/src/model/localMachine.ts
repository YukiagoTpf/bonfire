import { createContext, use } from "react";

import type { HubSnapshot } from "./types";

export const LocalMachine = createContext<{ machineId?: string; label: string; open(): void } | null>(null);

export function useLocalMachine() {
  return use(LocalMachine);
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
