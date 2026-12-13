import type { HubSnapshot } from "@/model/types";

import { CAPS } from "./caps";

/** Gallery examples for the two quiet states in layout 13.1: completed work and an empty project. */
export function withQuietProjects(snapshot: HubSnapshot): HubSnapshot {
  const at = snapshot.now - 24 * 60 * 60_000;
  const projects = ["docs-site", "event-tools"].map((name) => {
    const dir = `/home/me/${name}`;
    return {
      id: name, name, keys: [`path:m-1/native${dir}`], dirs: [dir], machines: ["my-mac"],
      locations: [{ machineId: "m-1", machineName: "my-mac", envId: "native", dir }],
      createdAt: at - 60_000, rev: 1,
    };
  });
  return {
    ...snapshot,
    projects: [...snapshot.projects, ...projects],
    sessions: [...snapshot.sessions, {
      id: "m-1/native/claude:docs", title: "更新部署说明", project: "docs-site", projectId: "docs-site",
      machineId: "m-1", machine: "my-mac", envId: "native", role: "leader", agent: "claude",
      model: "Sonnet 5.5", models: ["Sonnet 5.5"], efforts: [], caps: CAPS.claude, busyDefault: "after_turn",
      attention: "archived", ended: true, finishedAt: at, startedAt: at - 60_000, updatedAt: at,
    }, {
      // A terminal session in the project folder still belongs to Other Sessions.
      id: "m-1/native/claude:links", title: "检查文档链接", project: "docs-site", projectId: "docs-site",
      machineId: "m-1", machine: "my-mac", envId: "native", role: "solo", agent: "claude",
      model: "Sonnet 5.5", models: ["Sonnet 5.5"], efforts: [], caps: CAPS.claude, busyDefault: "after_turn",
      attention: "working", cwd: "/home/me/docs-site", startedAt: snapshot.now - 120_000, updatedAt: snapshot.now - 60_000,
    }],
  };
}
