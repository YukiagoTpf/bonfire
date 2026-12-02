import { createContext, use, useEffect, useState } from "react";

import type { DesktopBridge, LocalMachineIdentity } from "@/desktop/bridge";
import type { HubSnapshot } from "./types";

export const LocalMachine = createContext<{
  spaceId: string;
  machineId?: string;
  identity?: LocalMachineIdentity;
} | undefined>(undefined);

export function useLocalMachine() {
  return use(LocalMachine);
}

/** Fetch once per local daemon identity reported in the desktop state. */
export function useDesktopLocalMachine(
  bridge: Pick<DesktopBridge, "getLocalMachine"> | undefined,
  hubId: string | null | undefined,
  machineId: string | undefined,
): LocalMachineIdentity | undefined {
  const [identity, setIdentity] = useState<LocalMachineIdentity>();
  useEffect(() => {
    if (!hubId || !machineId || !bridge?.getLocalMachine) return;
    let live = true;
    void bridge.getLocalMachine().then(
      (next) => { if (live) setIdentity(next); },
      () => { if (live) setIdentity(undefined); },
    );
    return () => { live = false; };
  }, [bridge, hubId, machineId]);
  return identity && identity.hubId === hubId && identity.machineId === machineId ? identity : undefined;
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
