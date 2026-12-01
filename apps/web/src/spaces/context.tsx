import { createContext, use, useCallback, useState, useSyncExternalStore, type ReactNode } from "react";

import type { SpaceManager } from "./SpaceManager";
import type { SpacesSnapshot, SpaceSummary } from "./types";

const SpacesContext = createContext<SpaceManager | null>(null);
type SpaceStore = Pick<SpaceManager, "getDraft" | "setDraft" | "getScroll" | "setScroll">;
interface NativeSpaces {
  snapshot: SpacesSnapshot;
  selectSpace(id: string): void;
  store: SpaceStore;
}
export const NativeSpacesContext = createContext<NativeSpaces | null>(null);
const NOOP_SUBSCRIBE = () => () => undefined;
const NULL_SNAPSHOT = () => null;

export function SpacesProvider({ manager, children }: { manager: SpaceManager; children: ReactNode }) {
  return <SpacesContext value={manager}>{children}</SpacesContext>;
}

/** Returns the SpaceManager when multi-space is active, or null in standalone showcases. */
export function useSpaceManager(): SpaceManager | null {
  return use(SpacesContext);
}

export function useSpaceStore(): SpaceStore | null {
  const native = use(NativeSpacesContext);
  const web = use(SpacesContext);
  return native?.store ?? web;
}

export function useSelectSpace() {
  const native = use(NativeSpacesContext);
  const web = use(SpacesContext);
  return native?.selectSpace ?? web?.selectSpace;
}

/** Subscribes to the live SpacesSnapshot; null outside SpacesProvider. */
export function useSpaces(): SpacesSnapshot | null {
  const manager = use(SpacesContext);
  const native = use(NativeSpacesContext);
  const web = useSyncExternalStore(
    manager ? manager.subscribe : NOOP_SUBSCRIBE,
    manager ? manager.getSnapshot : NULL_SNAPSHOT,
    manager ? manager.getSnapshot : NULL_SNAPSHOT,
  );
  return native?.snapshot ?? web;
}

/** Active SpaceSummary when inside SpacesProvider; null otherwise. */
export function useActiveSpace(): SpaceSummary | null {
  return useSpaces()?.active ?? null;
}

/**
 * Per-space draft state keyed by `(activeSpaceId, key)`.
 * Survives space switches and never mixes between spaces even when two spaces
 * share the same session or project ID. Falls back to local state outside SpacesProvider.
 */
export function useSpaceDraft(key: string): readonly [string, (next: string | ((cur: string) => string)) => void] {
  const manager = useSpaceStore();
  const activeSpace = useActiveSpace();
  const spaceId = activeSpace?.id ?? "default";
  const storageKey = `${spaceId}\0${key}`;
  const [local, setLocal] = useState<Record<string, string>>({});

  const current = manager ? manager.getDraft(spaceId, key) : (local[storageKey] ?? "");

  const setDraft = useCallback(
    (next: string | ((cur: string) => string)) => {
      if (manager) {
        const base = manager.getDraft(spaceId, key);
        const val = typeof next === "function" ? next(base) : next;
        if (val === base) return;
        manager.setDraft(spaceId, key, val);
        setLocal((prev) => ({ ...prev, [storageKey]: val }));
        return;
      }
      setLocal((prev) => {
        const base = prev[storageKey] ?? "";
        const val = typeof next === "function" ? next(base) : next;
        return val === base ? prev : { ...prev, [storageKey]: val };
      });
    },
    [manager, spaceId, key, storageKey],
  );

  return [current, setDraft] as const;
}
