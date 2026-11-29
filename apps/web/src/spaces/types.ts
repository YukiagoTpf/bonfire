import type { Transport } from "@/model/transport";
import type { DeviceRole } from "@/model/types";
import type { Place } from "@/screens/main/parts";

/** Fixed ID for the hub that serves the web app (always first, same-origin cookie auth). */
export const SERVING_SPACE_ID = "serving";

export type SpaceIcon = "home" | "work" | "laptop" | "globe" | "team" | "folder";
export type SpaceColor = "slate" | "blue" | "teal" | "indigo" | "violet" | "magenta";
export type SpaceReachability = "reachable" | "checking" | "unreachable";

export const SPACE_ICONS: ReadonlyArray<{ id: SpaceIcon; label: string }> = [
  { id: "home", label: "个人" },
  { id: "work", label: "公司" },
  { id: "laptop", label: "电脑" },
  { id: "globe", label: "远端" },
  { id: "team", label: "团队" },
  { id: "folder", label: "项目" },
];

export const SPACE_COLORS: ReadonlyArray<{ id: SpaceColor; label: string }> = [
  { id: "slate", label: "深灰" },
  { id: "blue", label: "蓝色" },
  { id: "teal", label: "青色" },
  { id: "indigo", label: "靛蓝" },
  { id: "violet", label: "紫色" },
  { id: "magenta", label: "品红" },
];

export interface SpaceAppearance {
  icon: SpaceIcon;
  color: SpaceColor;
}

/**
 * Persisted cross-origin extra space (localStorage).
 * The serving hub is never stored here: its credential stays in the HttpOnly cookie.
 */
export interface ExtraSpaceRecord {
  id: string;
  /** Normalized hub origin, e.g. `https://work.example.com:8443`. */
  url: string;
  hubId: string;
  hubName: string;
  deviceId: string;
  role: DeviceRole;
  /** Cross-origin web device token (sent only in Authorization header, never in URLs). */
  token: string;
  icon: SpaceIcon;
  color: SpaceColor;
}

/**
 * UI-safe summary of one space. Inactive spaces expose ONLY metadata and a
 * waiting boolean (`hasWaiting`) — never session titles, projects or content.
 */
export interface SpaceSummary {
  id: string;
  isServing: boolean;
  name: string;
  /** Normalized hub origin for extra spaces; undefined for the serving hub. */
  url?: string;
  icon: SpaceIcon;
  color: SpaceColor;
  reachability: SpaceReachability;
  /** True when something waits on the user in this space (drives a red dot only). */
  hasWaiting: boolean;
  /** Non-empty when an extra space's credential was revoked or rejected (4401/4410). */
  authError?: string;
}

export interface SpacesSnapshot {
  /** Every configured space (serving hub always first), for settings. */
  all: readonly SpaceSummary[];
  /** Spaces shown in the sidebar switcher (serving hub + reachable extra spaces, plus active extra space while showing drop cache). */
  visible: readonly SpaceSummary[];
  activeId: string;
  active: SpaceSummary;
  activeTransport: Transport;
}

export interface AddSpaceInput {
  url: string;
  code: string;
  icon: SpaceIcon;
  color: SpaceColor;
}

export interface SpaceTransportHandle {
  transport: Transport;
  stop: () => void;
}

export type SpaceTransportFactory = (
  record: ExtraSpaceRecord,
  hooks: { onRejected: (code: number) => void },
) => SpaceTransportHandle;

export interface SpacePlaceStore {
  getPlace: (spaceId: string) => Place | undefined;
  setPlace: (spaceId: string, place: Place) => void;
}
