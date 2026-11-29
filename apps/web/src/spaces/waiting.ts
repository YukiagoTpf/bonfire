import type { HubSnapshot } from "@/model/types";
import { asking } from "@/screens/main/layoutH/useAsks";

/**
 * Whether a space currently has anything waiting on the user.
 * Drives ONLY a red dot on inactive space switcher icons (docs/spaces.md §3.1):
 * never exposes session names, projects, or counts across spaces.
 */
export function spaceHasWaiting(snapshot: HubSnapshot): boolean {
  return asking(snapshot).length > 0;
}
