import { useCallback, useState } from "react";

import { useActiveSpace } from "./context";
import { machineExpansionStorageKey } from "./storage";

type ExpansionMap = Record<string, boolean>;

function readOverrides(spaceId: string): ExpansionMap {
  try {
    const raw = window.localStorage.getItem(machineExpansionStorageKey(spaceId));
    if (!raw) return {};
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return {};
    return Object.fromEntries(Object.entries(parsed).filter((entry): entry is [string, boolean] => typeof entry[1] === "boolean"));
  } catch {
    return {};
  }
}

/** Explicit machine-group expansion choices, isolated and persisted per space (R4). */
export function useMachineExpansion(spaceId?: string) {
  const activeSpace = useActiveSpace();
  const id = spaceId ?? activeSpace?.id ?? "default";
  const [stored, setStored] = useState<{ spaceId: string; overrides: ExpansionMap }>(() => ({ spaceId: id, overrides: readOverrides(id) }));

  // Derive a new space's choices during render instead of an effect after the switch.
  if (stored.spaceId !== id) setStored({ spaceId: id, overrides: readOverrides(id) });
  const overrides = stored.spaceId === id ? stored.overrides : readOverrides(id);

  const toggle = useCallback((key: string, fallback: boolean) => {
    setStored((current) => {
      const next = { ...current.overrides, [key]: !(current.overrides[key] ?? fallback) };
      try {
        window.localStorage.setItem(machineExpansionStorageKey(current.spaceId), JSON.stringify(next));
      } catch {
        // Keep the in-memory state when storage is unavailable.
      }
      return { ...current, overrides: next };
    });
  }, []);

  const isExpanded = useCallback((key: string, fallback: boolean) => overrides[key] ?? fallback, [overrides]);
  return { isExpanded, toggle };
}
