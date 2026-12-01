import { createContext, use, useEffect, useMemo, useState, useSyncExternalStore, type ReactNode } from "react";

import { isModelPersonaFamily, pickProjectRepoAvatar } from "./personas";
import type { Transport } from "./transport";
import type { FireKeeperAvatarView, HubSnapshot } from "./types";
import { preferMachine, useLocalMachine } from "./localMachine";

const TransportContext = createContext<Transport | null>(null);
const NOOP_SUBSCRIBE = () => () => undefined;
const NO_AVATAR = () => undefined;

function findProjectRepoAvatar(snap: HubSnapshot, project: string, projectId?: string): string | undefined {
  if (projectId) {
    const byId = snap.projects.find((p) => p.id === projectId);
    if (byId) {
      if (byId.repoAvatar) return byId.repoAvatar;
      return pickProjectRepoAvatar(snap.sessions.filter((s) => s.projectId === projectId));
    }
  }
  if (!project) return undefined;
  const byName = snap.projects.find((p) => p.id === project || p.name === project);
  if (byName?.repoAvatar) return byName.repoAvatar;
  return pickProjectRepoAvatar(snap.sessions.filter((s) => (projectId ? s.projectId === projectId : s.project === project)));
}

export function TransportProvider({ transport, children }: { transport: Transport; children: ReactNode }) {
  return <TransportContext value={transport}>{children}</TransportContext>;
}

export function useTransport(): Transport {
  const transport = use(TransportContext);
  if (!transport) throw new Error("useTransport outside TransportProvider");
  return transport;
}

/** Optional transport lookup that returns null inside standalone showcases without TransportProvider. */
export function useOptionalTransport(): Transport | null {
  return use(TransportContext);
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

/** Synced persona image URL for a model family; undefined outside TransportProvider or for `fire_keeper`. */
export function usePersonaUrl(family: string | undefined): string | undefined {
  const transport = use(TransportContext);
  const validFamily = family && isModelPersonaFamily(family) ? family : undefined;
  return useSyncExternalStore(
    transport && validFamily ? (listener) => transport.subscribe(listener) : NOOP_SUBSCRIBE,
    transport && validFamily ? () => transport.getSnapshot().personas?.[validFamily]?.url : NO_AVATAR,
    transport && validFamily ? () => transport.getSnapshot().personas?.[validFamily]?.url : NO_AVATAR,
  );
}

/** Synced repo avatar URL for a project when inside a TransportProvider; undefined in standalone showcases. */
export function useProjectRepoAvatar(project: string, projectId?: string): string | undefined {
  const transport = use(TransportContext);
  return useSyncExternalStore(
    transport ? (listener) => transport.subscribe(listener) : NOOP_SUBSCRIBE,
    transport ? () => findProjectRepoAvatar(transport.getSnapshot(), project, projectId) : NO_AVATAR,
    transport ? () => findProjectRepoAvatar(transport.getSnapshot(), project, projectId) : NO_AVATAR,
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

/**
 * Resolves a hub media URL (`/v1/blobs/...` or `/v1/personas/...`) for the active
 * space. Same-origin spaces and fixtures return the URL directly; cross-origin
 * spaces fetch with Authorization and return a local `blob:` URL.
 */
export function useMediaUrl(rawUrl: string | undefined, attempt = 0): { url: string | undefined; failed: boolean } {
  const transport = use(TransportContext);
  const needsAuthFetch = Boolean(
    rawUrl &&
      transport?.crossOrigin &&
      transport.resolveMediaUrl &&
      (rawUrl.startsWith("/v1/blobs/") || rawUrl.startsWith("/v1/personas/")),
  );
  const key = needsAuthFetch && rawUrl ? `${rawUrl}#${attempt}` : "";
  const [resolved, setResolved] = useState<{ key: string; url: string | undefined; failed: boolean } | null>(null);

  useEffect(() => {
    if (!needsAuthFetch || !rawUrl || !transport?.resolveMediaUrl) return;
    const ctrl = new AbortController();
    let active = true;
    void transport.resolveMediaUrl(rawUrl, ctrl.signal).then(
      (url) => {
        if (!active) return;
        setResolved({ key, url, failed: url === undefined });
      },
      () => {
        if (!active) return;
        setResolved({ key, url: undefined, failed: true });
      },
    );
    return () => {
      active = false;
      ctrl.abort();
    };
  }, [needsAuthFetch, rawUrl, transport, key]);

  if (!needsAuthFetch) return { url: rawUrl, failed: false };
  if (resolved && resolved.key === key) return { url: resolved.url, failed: resolved.failed };
  return { url: undefined, failed: false };
}
