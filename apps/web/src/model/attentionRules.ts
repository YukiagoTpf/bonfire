import type { AttentionRulesView, HubSnapshot } from "./types";

export function canEditAttentionRules(hub: HubSnapshot["hub"]): boolean {
  return hub.role === "owner" && hub.caps.teams;
}

export function validAttentionRules({ archiveIdleHours, escalateAfterMinutes }: AttentionRulesView): boolean {
  return inRange(archiveIdleHours, 8760) && inRange(escalateAfterMinutes, 10080);
}

function inRange(value: number, max: number) {
  return Number.isInteger(value) && value >= 0 && value <= max;
}
