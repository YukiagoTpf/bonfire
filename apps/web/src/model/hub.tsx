import { createContext, use, useEffect, useSyncExternalStore, type ReactNode } from "react";

import type { Transport } from "./transport";
import type { HubSnapshot } from "./types";

const TransportContext = createContext<Transport | null>(null);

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
  return useSyncExternalStore(
    (listener) => transport.subscribe(listener),
    () => transport.getSnapshot(),
  );
}

/** This page shows the session: its turns come while it is mounted (Transport.watch). */
export function useWatch(sessionId: string | undefined): void {
  const transport = useTransport();
  useEffect(() => (sessionId ? transport.watch(sessionId) : undefined), [transport, sessionId]);
}
