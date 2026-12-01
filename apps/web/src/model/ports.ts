import { createContext } from "react";
import type { HubSnapshot, SessionView } from "./types";

export interface PortOpener {
  title(machineId: string, envId: string, port: number): Promise<string | null>;
  open(machineId: string, envId: string, port: number, path: string): Promise<void>;
}

export const PortOpenerContext = createContext<PortOpener | null>(null);

export function canForwardPorts(session: SessionView, snapshot: HubSnapshot): boolean {
  return snapshot.hub.role === "owner" && snapshot.envs.some((env) =>
    session.id.startsWith(`${env.machineId}/${env.envId}/`) &&
    (env.hostKind === "" || env.hostKind === "herdr" || env.caps.includes("tunnel")),
  );
}

export function namedPorts(text: string): { port: number; path: string }[] {
  if (!text.includes(":")) return [];
  const namedPort = /(?:https?:\/\/)?(?:localhost|127\.0\.0\.1|0\.0\.0\.0|\[::1\]):(\d{2,5})(\/[^\s)\]>'"`*，。）]*)?/giu;
  const ports: { port: number; path: string }[] = [];
  for (const match of text.matchAll(namedPort)) {
    const port = Number(match[1]);
    if (port < 1 || port > 65535 || ports.some((entry) => entry.port === port)) continue;
    const path = match[2]?.replace(/[.,;:]+$/u, "") || "/";
    ports.push({ port, path });
    if (ports.length === 3) break;
  }
  return ports;
}
