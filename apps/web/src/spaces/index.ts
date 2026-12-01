// Shared multi-space module designed for both apps/web and apps/desktop reuse.
export { SpacesProvider, useActiveSpace, useSpaceDraft, useSpaceManager, useSpaces, useSpaceStore } from "./context";
export { SpaceBadge, spaceColorClass, SpaceGlyph } from "./SpaceBadge";
export { PROBE_TIMEOUT_MS, REACHABILITY_CHECK_MS, SpaceManager, type SpaceManagerOptions } from "./SpaceManager";
export { SpaceSettingsCard } from "./SpaceSettingsCard";
export { SpaceSwitcher } from "./SpaceSwitcher";
export {
  clearSpaceLocalData,
  DEFAULT_EXTRA_APPEARANCE,
  DEFAULT_SERVING_APPEARANCE,
  hostLabelOf,
  loadActiveSpaceId,
  loadExtraSpaces,
  loadServingAppearance,
  saveActiveSpaceId,
  saveExtraSpaces,
  saveServingAppearance,
  spaceIdForExtra,
  type StorageLike,
} from "./storage";
export {
  SERVING_SPACE_ID,
  SPACE_COLORS,
  SPACE_ICONS,
  type AddSpaceInput,
  type ExtraSpaceRecord,
  type SpaceAppearance,
  type SpaceColor,
  type SpaceIcon,
  type SpacePlaceStore,
  type SpaceReachability,
  type SpacesSnapshot,
  type SpaceSummary,
  type SpaceTransportFactory,
  type SpaceTransportHandle,
} from "./types";
export { spaceHasWaiting } from "./waiting";
