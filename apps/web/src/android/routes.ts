import { refParts } from "@/net/fleet";
import type { Place } from "@/screens/main/parts";

import type { AndroidRoute } from "./bridge";

/** Session IDs on screen are the same three-part keys the transport uses. */
export function routePlace(
  route: AndroidRoute,
  sessions: readonly { id: string; role?: string }[],
  projects: readonly { id: string; name: string }[],
): Place | undefined {
  switch (route.kind) {
    case "session": {
      if (typeof route.key !== "string") return;
      const { machineId, envId, sessionId } = refParts(route.key);
      if (!machineId || !envId || !sessionId) return;
      const session = sessions.find(({ id }) => id === route.key);
      if (session?.role === "super") return { page: "fire-keeper", openFireKeeper: true };
      if (session) return { page: "agents", session: session.id };
      return;
    }
    case "project": {
      const project = projects.find(({ id }) => id === route.name) ?? projects.find(({ name }) => name === route.name);
      return project ? { page: "agents", project: project.id } : undefined;
    }
    case "home": return { page: "fire-keeper", rootFocus: "top" };
    case "needs_you": return { page: "fire-keeper", rootFocus: "needs-you" };
    case "space": return { page: "fire-keeper", manage: true };
    default: return;
  }
}
