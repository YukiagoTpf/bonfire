import { pinnedStorageKeyForSpace } from "@/net/HubTransport";
import type { DeviceRole } from "@/model/types";

import {
  SERVING_SPACE_ID,
  SPACE_COLORS,
  SPACE_ICONS,
  type ExtraSpaceRecord,
  type SpaceAppearance,
  type SpaceColor,
  type SpaceIcon,
} from "./types";

const EXTRA_SPACES_KEY = "bonfire.spaces.v1";
const SERVING_APPEARANCE_KEY = "bonfire.space.serving.v1";
const ACTIVE_SPACE_KEY = "bonfire.activeSpace.v1";
const MACHINE_EXPANSION_PREFIX = "bonfire.machineGroups.expanded.v1:";

export function machineExpansionStorageKey(spaceId: string): string {
  return `${MACHINE_EXPANSION_PREFIX}${spaceId}`;
}

export type StorageLike = Pick<Storage, "getItem" | "setItem" | "removeItem">;

const VALID_ICONS = new Set<string>(SPACE_ICONS.map((i) => i.id));
const VALID_COLORS = new Set<string>(SPACE_COLORS.map((c) => c.id));
const VALID_ROLES = new Set<string>(["owner", "limited", "readonly"]);

export const DEFAULT_SERVING_APPEARANCE: SpaceAppearance = { icon: "home", color: "slate" };
export const DEFAULT_EXTRA_APPEARANCE: SpaceAppearance = { icon: "work", color: "blue" };

function defaultStorage(): StorageLike | null {
  try {
    return typeof window !== "undefined" ? window.localStorage : null;
  } catch {
    return null;
  }
}

function asIcon(v: unknown, fallback: SpaceIcon): SpaceIcon {
  return typeof v === "string" && VALID_ICONS.has(v) ? (v as SpaceIcon) : fallback;
}

function asColor(v: unknown, fallback: SpaceColor): SpaceColor {
  return typeof v === "string" && VALID_COLORS.has(v) ? (v as SpaceColor) : fallback;
}

function asRole(v: unknown): DeviceRole {
  return typeof v === "string" && VALID_ROLES.has(v) ? (v as DeviceRole) : "limited";
}

function isExtraSpaceRecord(v: unknown): v is ExtraSpaceRecord {
  if (!v || typeof v !== "object") return false;
  const r = v as Record<string, unknown>;
  return (
    typeof r.id === "string" &&
    r.id !== "" &&
    r.id !== SERVING_SPACE_ID &&
    typeof r.url === "string" &&
    r.url !== "" &&
    typeof r.hubId === "string" &&
    typeof r.hubName === "string" &&
    typeof r.deviceId === "string" &&
    r.deviceId !== "" &&
    typeof r.token === "string" &&
    r.token !== ""
  );
}

export function loadExtraSpaces(storage: StorageLike | null = defaultStorage()): ExtraSpaceRecord[] {
  if (!storage) return [];
  try {
    const raw = storage.getItem(EXTRA_SPACES_KEY);
    if (!raw) return [];
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    const out: ExtraSpaceRecord[] = [];
    const seen = new Set<string>();
    for (const item of parsed) {
      if (!isExtraSpaceRecord(item) || seen.has(item.id)) continue;
      seen.add(item.id);
      out.push({
        id: item.id,
        url: item.url,
        hubId: item.hubId,
        hubName: item.hubName,
        deviceId: item.deviceId,
        role: asRole(item.role),
        token: item.token,
        icon: asIcon(item.icon, DEFAULT_EXTRA_APPEARANCE.icon),
        color: asColor(item.color, DEFAULT_EXTRA_APPEARANCE.color),
      });
    }
    return out;
  } catch {
    return [];
  }
}

export function saveExtraSpaces(spaces: readonly ExtraSpaceRecord[], storage: StorageLike | null = defaultStorage()): void {
  if (!storage) return;
  try {
    storage.setItem(EXTRA_SPACES_KEY, JSON.stringify(spaces));
  } catch {
    // Ignore private mode / quota errors.
  }
}

export function loadServingAppearance(storage: StorageLike | null = defaultStorage()): SpaceAppearance {
  if (!storage) return DEFAULT_SERVING_APPEARANCE;
  try {
    const raw = storage.getItem(SERVING_APPEARANCE_KEY);
    if (!raw) return DEFAULT_SERVING_APPEARANCE;
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object") return DEFAULT_SERVING_APPEARANCE;
    const rec = parsed as Record<string, unknown>;
    return {
      icon: asIcon(rec.icon, DEFAULT_SERVING_APPEARANCE.icon),
      color: asColor(rec.color, DEFAULT_SERVING_APPEARANCE.color),
    };
  } catch {
    return DEFAULT_SERVING_APPEARANCE;
  }
}

export function saveServingAppearance(appearance: SpaceAppearance, storage: StorageLike | null = defaultStorage()): void {
  if (!storage) return;
  try {
    storage.setItem(SERVING_APPEARANCE_KEY, JSON.stringify(appearance));
  } catch {
    // Ignore storage errors.
  }
}

export function loadActiveSpaceId(storage: StorageLike | null = defaultStorage()): string {
  if (!storage) return SERVING_SPACE_ID;
  try {
    const id = storage.getItem(ACTIVE_SPACE_KEY);
    return id && id.trim() !== "" ? id : SERVING_SPACE_ID;
  } catch {
    return SERVING_SPACE_ID;
  }
}

export function saveActiveSpaceId(id: string, storage: StorageLike | null = defaultStorage()): void {
  if (!storage) return;
  try {
    storage.setItem(ACTIVE_SPACE_KEY, id);
  } catch {
    // Ignore storage errors.
  }
}

/** Clears local per-space data (e.g. pinned project overrides) when removing an extra space. */
export function clearSpaceLocalData(spaceId: string, storage: StorageLike | null = defaultStorage()): void {
  if (!storage || spaceId === SERVING_SPACE_ID) return;
  try {
    storage.removeItem(pinnedStorageKeyForSpace(spaceId));
    storage.removeItem(machineExpansionStorageKey(spaceId));
  } catch {
    // Ignore storage errors.
  }
}

/** Builds a stable local space ID for a newly paired extra hub. */
export function spaceIdForExtra(hubId: string, origin: string): string {
  const cleanHub = hubId.trim().replace(/[^A-Za-z0-9._-]/gu, "");
  if (cleanHub) return `hub-${cleanHub}`;
  return `origin-${origin.replace(/[^A-Za-z0-9._-]/gu, "_")}`;
}

/** Formats an extra space's URL as a concise host[:port] label for settings. */
export function hostLabelOf(origin: string): string {
  try {
    return new URL(origin).host;
  } catch {
    return origin;
  }
}
