import type { HubSnapshot } from "./types";

export function canInvite(hub: HubSnapshot["hub"]): boolean {
  return hub.role === "owner" && hub.caps.invites === true;
}

export function validInviteName(name: string): boolean {
  const clean = name.trim();
  if (!clean || new TextEncoder().encode(clean).length > 64) return false;
  return [...clean].every((char) => char.charCodeAt(0) >= 32 && char.charCodeAt(0) !== 127);
}
