import type { Transport } from "@/model/transport";
import { CLOSE } from "@/net/closeCodes";
import { normalizeSpaceOrigin, pairExtraSpace } from "@/net/pairing";
import type { Place } from "@/screens/main/parts";

import {
  clearSpaceLocalData,
  DEFAULT_SERVING_APPEARANCE,
  loadActiveSpaceId,
  loadExtraSpaces,
  loadServingAppearance,
  saveActiveSpaceId,
  saveExtraSpaces,
  saveServingAppearance,
  spaceIdForExtra,
  type StorageLike,
} from "./storage";
import {
  SERVING_SPACE_ID,
  type AddSpaceInput,
  type ExtraSpaceRecord,
  type SpaceAppearance,
  type SpaceReachability,
  type SpacesSnapshot,
  type SpaceSummary,
  type SpaceTransportFactory,
  type SpaceTransportHandle,
} from "./types";
import { spaceHasWaiting } from "./waiting";

/** Periodic reachability re-check for extra spaces (2 minutes; docs/spaces.md §2.3). */
export const REACHABILITY_CHECK_MS = 2 * 60_000;
/** How long one reachability probe waits before considering an extra space unreachable. */
export const PROBE_TIMEOUT_MS = 10_000;

export interface SpaceManagerOptions {
  /** Initial display name for the serving space before Welcome updates it. */
  servingName: string;
  servingTransport: Transport;
  /** Factory creating one independent Transport per extra space. */
  createTransport: SpaceTransportFactory;
  /** Optional custom pairing function (defaults to cross-origin `pairExtraSpace`). */
  pairSpace?: (input: AddSpaceInput) => Promise<ExtraSpaceRecord>;
  /** Injectable storage for persistence (defaults to `localStorage`; pass null for ephemeral gallery demos). */
  storage?: StorageLike | null;
  /** Optional initial extra spaces (overrides storage load when provided, used by gallery/tests). */
  initialExtra?: readonly ExtraSpaceRecord[];
  /** Optional initial serving appearance (used by gallery/tests). */
  initialServingAppearance?: SpaceAppearance;
  /** Optional initial active space ID (used by gallery/tests). */
  initialActiveId?: string;
  /** Current page origin (used to prevent adding the serving hub as an extra space). */
  servingOrigin?: string;
  /** Periodic reachability check interval in ms (defaults to 2 minutes). */
  reachabilityIntervalMs?: number;
  /** Probe timeout in ms (defaults to 10 s). */
  probeTimeoutMs?: number;
}

interface ExtraEntry {
  record: ExtraSpaceRecord;
  handle: SpaceTransportHandle;
  unsub: () => void;
  reachability: SpaceReachability;
  wasConnected: boolean;
  /** True when this space dropped while active: stays visible with its cache until next check. */
  droppedWhileActive: boolean;
  authError?: string;
  probeTimer?: ReturnType<typeof setTimeout>;
}

function rejectedReason(code: number): string {
  switch (code) {
    case CLOSE.revoked:
      return "这个浏览器已在该空间被移除，移除后重新添加";
    case CLOSE.version:
      return "该空间版本不兼容";
    default:
      return "配对已失效，移除后重新添加";
  }
}

/**
 * Manages the serving hub space plus any cross-origin extra spaces.
 *
 * Guarantees (docs/spaces.md):
 * - Serving hub is always first and always visible (cookie auth unchanged).
 * - Each space owns its own Transport (connection, caps, role, fleet, ledger, plugins).
 * - Unreachable extra spaces stay hidden from the switcher and show 「现在连不上」 in settings.
 * - If the active extra space drops, its cached view stays shown until the next reachability
 *   check; if still down past that check, active space falls back to the serving hub.
 * - Drafts, scroll positions, and last visited places are isolated per spaceId and cleared
 *   when a space is removed.
 * - Inactive spaces expose ONLY a `hasWaiting` red-dot boolean, never content.
 */
export class SpaceManager {
  private readonly opts: SpaceManagerOptions;
  private readonly storage: StorageLike | null;
  private readonly reachabilityIntervalMs: number;
  private readonly probeTimeoutMs: number;
  private readonly extras = new Map<string, ExtraEntry>();
  private servingAppearance: SpaceAppearance;
  private activeId: string = SERVING_SPACE_ID;
  private desiredInitialActiveId: string | null = null;
  private snapshot: SpacesSnapshot;
  private readonly listeners = new Set<() => void>();
  private readonly offs: Array<() => void> = [];
  private reachabilityTimer?: ReturnType<typeof setInterval>;
  private started = false;
  private stopped = false;

  // Per-space local UI state (drafts, scroll positions, last visited place).
  private readonly drafts = new Map<string, Map<string, string>>();
  private readonly scrolls = new Map<string, Map<string, number>>();
  private readonly places = new Map<string, Place>();

  constructor(opts: SpaceManagerOptions) {
    this.opts = opts;
    this.storage = opts.storage === undefined ? defaultLocalStorage() : opts.storage;
    this.reachabilityIntervalMs = opts.reachabilityIntervalMs ?? REACHABILITY_CHECK_MS;
    this.probeTimeoutMs = opts.probeTimeoutMs ?? PROBE_TIMEOUT_MS;
    this.servingAppearance = opts.initialServingAppearance ?? loadServingAppearance(this.storage);
    const savedActive = opts.initialActiveId ?? loadActiveSpaceId(this.storage);
    const initialExtra = opts.initialExtra ?? loadExtraSpaces(this.storage);

    for (const record of initialExtra) {
      this.mountExtra(record);
    }

    if (savedActive !== SERVING_SPACE_ID && this.extras.has(savedActive)) {
      const entry = this.extras.get(savedActive);
      if (entry && entry.reachability === "reachable") {
        this.activeId = savedActive;
      } else {
        // Wait for initial probe; if reachable before the user switches, activate it.
        this.desiredInitialActiveId = savedActive;
        this.activeId = SERVING_SPACE_ID;
      }
    }

    this.snapshot = this.buildSnapshot();
  }

  start(): void {
    if (this.started || this.stopped) return;
    this.started = true;
    const unsubServing = this.opts.servingTransport.subscribe(() => this.emit());
    this.offs.push(unsubServing);

    for (const entry of this.extras.values()) {
      if (entry.reachability === "checking") {
        this.armProbeTimeout(entry);
      }
    }

    this.reachabilityTimer = setInterval(() => this.checkReachability(), this.reachabilityIntervalMs);
    if (typeof window !== "undefined") {
      const onOnline = () => this.checkReachability();
      window.addEventListener("online", onOnline);
      this.offs.push(() => window.removeEventListener("online", onOnline));
    }
    this.emit();
  }

  stop(): void {
    if (this.stopped) return;
    this.stopped = true;
    clearInterval(this.reachabilityTimer);
    for (const off of this.offs) off();
    this.offs.length = 0;
    for (const entry of this.extras.values()) {
      clearTimeout(entry.probeTimer);
      entry.unsub();
      entry.handle.stop();
    }
    this.extras.clear();
  }

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  };

  getSnapshot = (): SpacesSnapshot => this.snapshot;

  /** Switches active space if it is the serving hub or currently visible. */
  selectSpace = (id: string): void => {
    this.desiredInitialActiveId = null;
    if (id === this.activeId) return;
    if (id !== SERVING_SPACE_ID) {
      const entry = this.extras.get(id);
      if (!entry || (entry.reachability !== "reachable" && !entry.droppedWhileActive)) return;
    }
    this.activeId = id;
    saveActiveSpaceId(id, this.storage);
    this.emit();
  };

  /** Pairs and adds a new cross-origin extra space from Settings → 「添加空间」. */
  pairAndAddSpace = async (input: AddSpaceInput): Promise<ExtraSpaceRecord> => {
    let record: ExtraSpaceRecord;
    if (this.opts.pairSpace) {
      record = await this.opts.pairSpace(input);
    } else {
      const origin = normalizeSpaceOrigin(input.url);
      const currentOrigin = this.opts.servingOrigin ?? (typeof window !== "undefined" ? window.location.origin : "");
      if (currentOrigin && origin === currentOrigin) {
        throw new Error("这就是当前打开的主空间，不需要重复添加");
      }
      for (const existing of this.extras.values()) {
        if (existing.record.url === origin) {
          throw new Error("这个空间已经添加过了");
        }
      }
      const paired = await pairExtraSpace(origin, input.code);
      record = {
        id: spaceIdForExtra(paired.hub_id, origin),
        url: origin,
        hubId: paired.hub_id,
        hubName: paired.hub_name || origin,
        deviceId: paired.device_id,
        role: paired.role === "owner" || paired.role === "limited" ? paired.role : "limited",
        token: paired.token,
        icon: input.icon,
        color: input.color,
      };
    }
    this.addSpace(record);
    return record;
  };

  /** Registers a pre-paired extra space record, persists it, and begins connecting. */
  addSpace = (record: ExtraSpaceRecord): void => {
    if (record.id === SERVING_SPACE_ID) return;
    const existing = this.extras.get(record.id);
    if (existing) {
      clearTimeout(existing.probeTimer);
      existing.unsub();
      existing.handle.stop();
      this.extras.delete(record.id);
    }
    const entry = this.mountExtra(record);
    this.persistExtras();
    if (this.started && entry.reachability === "checking") {
      this.armProbeTimeout(entry);
    }
    this.emit();
  };

  /** Removes an extra space locally (never affects the serving hub or remote server). */
  removeSpace = (id: string): void => {
    if (id === SERVING_SPACE_ID) return;
    const entry = this.extras.get(id);
    if (!entry) return;
    clearTimeout(entry.probeTimer);
    entry.unsub();
    entry.handle.stop();
    this.extras.delete(id);
    this.drafts.delete(id);
    this.scrolls.delete(id);
    this.places.delete(id);
    clearSpaceLocalData(id, this.storage);
    this.persistExtras();
    if (this.activeId === id) {
      this.activeId = SERVING_SPACE_ID;
      saveActiveSpaceId(SERVING_SPACE_ID, this.storage);
    }
    if (this.desiredInitialActiveId === id) {
      this.desiredInitialActiveId = null;
    }
    this.emit();
  };

  /** Updates user-chosen icon/color for any space (serving or extra). */
  updateAppearance = (id: string, appearance: SpaceAppearance): void => {
    if (id === SERVING_SPACE_ID) {
      this.servingAppearance = appearance;
      saveServingAppearance(appearance, this.storage);
      this.emit();
      return;
    }
    const entry = this.extras.get(id);
    if (!entry) return;
    entry.record = { ...entry.record, icon: appearance.icon, color: appearance.color };
    this.persistExtras();
    this.emit();
  };

  /** Probes every currently disconnected extra space (ticket + WebSocket). */
  checkReachability = (): void => {
    if (this.stopped) return;
    let changed = false;
    for (const entry of this.extras.values()) {
      if (entry.authError) continue;
      const connected = entry.handle.transport.getSnapshot().hub.connected;
      if (connected) continue;
      if (!entry.droppedWhileActive && entry.reachability === "unreachable") {
        entry.reachability = "checking";
        changed = true;
      }
      entry.handle.transport.reconnect();
      this.armProbeTimeout(entry);
    }
    if (changed) this.emit();
  };

  // --- Per-space drafts, scroll positions & visited places -------------------

  getDraft = (spaceId: string, key: string): string => this.drafts.get(spaceId)?.get(key) ?? "";

  setDraft = (spaceId: string, key: string, value: string): void => {
    let map = this.drafts.get(spaceId);
    if (!map) {
      map = new Map();
      this.drafts.set(spaceId, map);
    }
    if (value === "") map.delete(key);
    else map.set(key, value);
  };

  getScroll = (spaceId: string, key: string): number | undefined => this.scrolls.get(spaceId)?.get(key);

  setScroll = (spaceId: string, key: string, top: number): void => {
    let map = this.scrolls.get(spaceId);
    if (!map) {
      map = new Map();
      this.scrolls.set(spaceId, map);
    }
    map.set(key, top);
  };

  getPlace = (spaceId: string): Place | undefined => this.places.get(spaceId);

  setPlace = (spaceId: string, place: Place): void => {
    this.places.set(spaceId, place);
  };

  // --- internals -------------------------------------------------------------

  private mountExtra(record: ExtraSpaceRecord): ExtraEntry {
    let entryRef: ExtraEntry | null = null;
    const handle = this.opts.createTransport(record, {
      onRejected: (code) => {
        if (!entryRef || this.stopped) return;
        this.handleExtraRejected(entryRef, code);
      },
    });
    const initiallyConnected = handle.transport.getSnapshot().hub.connected;
    const entry: ExtraEntry = {
      record,
      handle,
      unsub: () => undefined,
      reachability: initiallyConnected ? "reachable" : "checking",
      wasConnected: initiallyConnected,
      droppedWhileActive: false,
    };
    entryRef = entry;
    entry.unsub = handle.transport.subscribe(() => this.onExtraSnapshot(entry));
    this.extras.set(record.id, entry);
    return entry;
  }

  private onExtraSnapshot(entry: ExtraEntry): void {
    if (this.stopped || this.extras.get(entry.record.id) !== entry) return;
    const snap = entry.handle.transport.getSnapshot();
    const connected = snap.hub.connected;

    if (snap.hub.name && snap.hub.name !== entry.record.hubName && snap.hub.name !== "Firelink") {
      entry.record = { ...entry.record, hubName: snap.hub.name };
      this.persistExtras();
    }

    if (connected) {
      clearTimeout(entry.probeTimer);
      entry.probeTimer = undefined;
      entry.wasConnected = true;
      entry.droppedWhileActive = false;
      entry.authError = undefined;
      entry.reachability = "reachable";
      if (this.desiredInitialActiveId === entry.record.id) {
        this.activeId = entry.record.id;
        this.desiredInitialActiveId = null;
      }
    } else if (entry.wasConnected) {
      // Previously connected and now dropped.
      entry.wasConnected = false;
      if (this.activeId === entry.record.id) {
        // Keep showing cached view until the next reachability check settles.
        entry.droppedWhileActive = true;
      } else {
        entry.reachability = "unreachable";
      }
    }
    this.emit();
  }

  private handleExtraRejected(entry: ExtraEntry, code: number): void {
    if (this.extras.get(entry.record.id) !== entry) return;
    clearTimeout(entry.probeTimer);
    entry.probeTimer = undefined;
    entry.wasConnected = false;
    entry.droppedWhileActive = false;
    entry.reachability = "unreachable";
    entry.authError = rejectedReason(code);
    entry.handle.stop();
    if (this.activeId === entry.record.id) {
      this.activeId = SERVING_SPACE_ID;
      saveActiveSpaceId(SERVING_SPACE_ID, this.storage);
    }
    if (this.desiredInitialActiveId === entry.record.id) {
      this.desiredInitialActiveId = null;
    }
    this.emit();
  }

  private armProbeTimeout(entry: ExtraEntry): void {
    clearTimeout(entry.probeTimer);
    entry.probeTimer = setTimeout(() => {
      entry.probeTimer = undefined;
      if (this.stopped || this.extras.get(entry.record.id) !== entry) return;
      if (entry.handle.transport.getSnapshot().hub.connected) return;
      entry.reachability = "unreachable";
      if (entry.droppedWhileActive && this.activeId === entry.record.id) {
        entry.droppedWhileActive = false;
        this.activeId = SERVING_SPACE_ID;
        saveActiveSpaceId(SERVING_SPACE_ID, this.storage);
      } else {
        entry.droppedWhileActive = false;
      }
      this.emit();
    }, this.probeTimeoutMs);
  }

  private persistExtras(): void {
    saveExtraSpaces(
      [...this.extras.values()].map((e) => e.record),
      this.storage,
    );
  }

  private buildSnapshot(): SpacesSnapshot {
    const servingSnap = this.opts.servingTransport.getSnapshot();
    const servingName =
      servingSnap.hub.name && servingSnap.hub.name !== "Firelink"
        ? servingSnap.hub.name
        : this.opts.servingName || servingSnap.hub.name || "Firelink";
    const servingSummary: SpaceSummary = {
      id: SERVING_SPACE_ID,
      isServing: true,
      name: servingName,
      icon: this.servingAppearance.icon,
      color: this.servingAppearance.color,
      reachability: servingSnap.hub.connected ? "reachable" : "unreachable",
      hasWaiting: spaceHasWaiting(servingSnap),
    };

    const all: SpaceSummary[] = [servingSummary];
    const visible: SpaceSummary[] = [servingSummary];

    for (const entry of this.extras.values()) {
      const snap = entry.handle.transport.getSnapshot();
      const summary: SpaceSummary = {
        id: entry.record.id,
        isServing: false,
        name: entry.record.hubName || snap.hub.name || entry.record.url,
        url: entry.record.url,
        icon: entry.record.icon,
        color: entry.record.color,
        reachability: entry.reachability,
        hasWaiting: entry.reachability === "reachable" && spaceHasWaiting(snap),
        authError: entry.authError,
      };
      all.push(summary);
      if (entry.reachability === "reachable" || (entry.droppedWhileActive && this.activeId === entry.record.id)) {
        visible.push(summary);
      }
    }

    const activeExtra = this.activeId === SERVING_SPACE_ID ? undefined : this.extras.get(this.activeId);
    const active = all.find((s) => s.id === this.activeId) ?? servingSummary;
    const activeTransport = activeExtra ? activeExtra.handle.transport : this.opts.servingTransport;

    return {
      all,
      visible,
      activeId: active.id,
      active,
      activeTransport,
    };
  }

  private emit(): void {
    this.snapshot = this.buildSnapshot();
    for (const listener of this.listeners) listener();
  }
}

function defaultLocalStorage(): StorageLike | null {
  try {
    return typeof window !== "undefined" ? window.localStorage : null;
  } catch {
    return null;
  }
}

export { DEFAULT_SERVING_APPEARANCE };
