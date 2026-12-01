import { describe, expect, it } from "vitest";

import { routePlace } from "./routes";

const sessions = [{ id: "machine/wsl:linux/work/a" }];
const projects = [{ id: "project-id", name: "示例项目" }];

describe("Android routes", () => {
  it("matches protocol session keys after the fleet arrives, including slashes in the session id", () => {
    const route = { kind: "session", key: "machine/wsl:linux/work/a" } as const;
    expect(routePlace(route, [], projects)).toBeUndefined();
    expect(routePlace(route, sessions, projects)).toEqual({ page: "agents", session: route.key });
    expect(routePlace({ kind: "session", key: "machine//work/a" }, sessions, projects)).toBeUndefined();
  });

  it("opens the root, needs-you list, project, and manage page", () => {
    expect(routePlace({ kind: "home" }, sessions, projects)).toEqual({ page: "fire-keeper", rootFocus: "top" });
    expect(routePlace({ kind: "needs_you" }, sessions, projects)).toEqual({ page: "fire-keeper", rootFocus: "needs-you" });
    expect(routePlace({ kind: "space" }, sessions, projects)).toEqual({ page: "fire-keeper", manage: true });
    expect(routePlace({ kind: "project", name: "示例项目" }, sessions, projects)).toEqual({ page: "agents", project: "project-id" });
  });

  it("opens Fire Keeper in its conversation view", () => {
    const id = "machine/env/keeper";
    expect(routePlace({ kind: "session", key: id }, [{ id, role: "super" }], []))
      .toEqual({ page: "fire-keeper", openFireKeeper: true });
  });
});
