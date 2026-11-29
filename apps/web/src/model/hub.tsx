import { createContext, use, useEffect, useMemo, useSyncExternalStore, type ReactNode } from "react";

import type { Transport } from "./transport";
import type { FireKeeperAvatarView, HubSnapshot } from "./types";
import { preferMachine, useLocalMachine } from "./localMachine";

const TransportContext = createContext<Transport | null>(null);
const NOOP_SUBSCRIBE = () => () => undefined;
const NO_AVATAR = () => undefined;

export function TransportProvider({ transport, children }: { transport: Transport; children: ReactNode }) {
  return <TransportContext value={transport}>{children}</TransportContext>;
}

export function useTransport(): Transport {
  const transport = use(TransportContext);
  if (!transport) throw new Error("useTransport outside TransportProvider");
  return transport;
}

/** The hub's state; re-renders when it changes. */
export function useHub(): HubSnapshot {
  const transport = useTransport();
  const machineId = useLocalMachine()?.machineId;
  const snapshot = useSyncExternalStore(
    (listener) => transport.subscribe(listener),
    () => transport.getSnapshot(),
    () => transport.getSnapshot(),
  );
  return useMemo(() => preferMachine(snapshot, machineId), [snapshot, machineId]);
}

/** Synced Fire Keeper avatar when inside a TransportProvider; undefined in standalone showcases. */
export function useFireKeeperAvatar(): FireKeeperAvatarView | undefined {
  const transport = use(TransportContext);
  return useSyncExternalStore(
    transport ? (listener) => transport.subscribe(listener) : NOOP_SUBSCRIBE,
    transport ? () => transport.getSnapshot().fireKeeperAvatar : NO_AVATAR,
    transport ? () => transport.getSnapshot().fireKeeperAvatar : NO_AVATAR,
  );
}

/** This page shows the session: its turns come while it is mounted (Transport.watch). */
export function useWatch(sessionId: string | undefined): void {
  const transport = useTransport();
  useEffect(() => (sessionId ? transport.watch(sessionId) : undefined), [transport, sessionId]);
}

/** This page shows a project's ledger: subscribes ledger/<projectId> and fetches while mounted (docs/layout.md 12.7). */
export function useWatchLedger(projectId: string | undefined): void {
  const transport = useTransport();
  useEffect(() => (projectId ? transport.watchLedger(projectId) : undefined), [transport, projectId]);
}

/** This page shows machine plugins: subscribes the owner-only `plugins` topic while mounted (docs/layout.md 12.8). */
export function useWatchPlugins(enabled: boolean): void {
  const transport = useTransport();
  useEffect(() => (enabled ? transport.watchPlugins() : undefined), [transport, enabled]);
}
