import { describe, expect, it } from "vitest";

import { baseSnapshot } from "@/dev/fixtures/base";

import { middleTruncate } from "./format";
import { isListed, keeperHome, keeperState, lastWords, leadersOf, projectRuntimeIssue, projectTargetScope } from "./selectors";

// The Keeper-first home (docs/layout.md 11.2): Workers never show, a waiting
// Leader is listed once, the SuperAgent is its own card.
describe("keeperHome", () => {
  const snapshot = baseSnapshot();
  const home = keeperHome(snapshot);
  const everyone = [...home.waiting, ...home.keepers, ...home.leaderGroups.flatMap((g) => g.leaders), ...home.solo];

  it("never lists a Worker", () => {
    expect(everyone.some((s) => s.role === "worker")).toBe(false);
  });

  it("lists a waiting Leader among those that ask only", () => {
    const ids = everyone.map((s) => s.id).filter((id) => id !== "codex:k-shop");
    expect(new Set(ids).size).toBe(ids.length);
    expect(home.waiting.map((s) => s.id)).toContain("claude:l-index");
    expect(home.leaderGroups.flatMap((g) => g.leaders).some((s) => s.attention === "waiting")).toBe(false);
  });

  it("puts the team's questions before solo sessions, the longest waiting first", () => {
    const roles = home.waiting.map((s) => s.role);
    expect(roles.indexOf("solo")).toBeGreaterThan(roles.lastIndexOf("leader"));
    expect(roles.indexOf("solo")).toBeGreaterThan(roles.lastIndexOf("keeper"));
    const team = home.waiting.filter((s) => s.role !== "solo").map((s) => s.escalation?.at ?? 0);
    expect(team).toEqual([...team].sort((a, b) => a - b));
  });

  it("keeps the SuperAgent out of every list", () => {
    expect(home.superAgent?.role).toBe("super");
    expect(everyone.some((s) => s.role === "super")).toBe(false);
    expect(snapshot.sessions.filter(isListed).some((s) => s.role === "super")).toBe(false);
  });

  it("orders Keepers by project, the pinned first, never by state (ui-guidelines 7.10)", () => {
    expect(home.keepers.map((k) => k.project)).toEqual(["acme-api", "notes", "web-shop"]);
    const flipped = baseSnapshot();
    for (const s of flipped.sessions) if (s.role === "keeper") s.attention = s.attention === "waiting" ? "quiet" : "waiting";
    expect(keeperHome(flipped).keepers.map((k) => k.id)).toEqual(home.keepers.map((k) => k.id));
  });

  it("groups running Leaders by project", () => {
    for (const group of home.leaderGroups) expect(group.leaders.every((l) => l.project === group.project && l.role === "leader")).toBe(true);
  });
});

describe("Keeper helpers", () => {
  const snapshot = baseSnapshot();
  it("lists a Keeper's live Leaders, waiting first", () => {
    const leaders = leadersOf(snapshot, "claude:k-acme");
    expect(leaders.map((l) => l.role)).toEqual(leaders.map(() => "leader"));
    expect(leaders[0]?.attention).toBe("waiting");
  });
  it("says a Keeper's state, the most pressing first (layout 11.2)", () => {
    const get = (id: string) => snapshot.sessions.find((s) => s.id === id)!;
    expect(keeperState(snapshot, get("codex:k-shop"))).toEqual({ tone: "waiting", text: "待回答 · 1 个 Leader 工作中" });
    expect(keeperState(snapshot, get("claude:k-acme"))).toEqual({ tone: "working", text: "1 个 Leader 工作中" });
    expect(keeperState(snapshot, { ...get("claude:k-notes"), attention: "working" })).toEqual({ tone: "working", text: "工作中" });
    expect(keeperState(snapshot, get("claude:k-notes"))).toEqual({ tone: "idle", text: "空闲" });
  });
  it("uses the project's own location and the selected machine scope, not the latest session env", () => {
    const snap = baseSnapshot();
    expect(projectTargetScope(snap, "acme-api")?.key).toBe("m-1/native");
    expect(projectTargetScope(snap, "acme-api", "m-2/wsl:Ubuntu")?.key).toBe("m-2/wsl:Ubuntu");
    expect(projectRuntimeIssue(snap, "acme-api")).toBeUndefined();

    for (const env of snap.envs) if (env.machineId === "m-1" && env.hostKind === "runtime") env.online = false;
    expect(projectRuntimeIssue(snap, "acme-api")).toBe("offline");

    snap.envs = snap.envs.filter((env) => !(env.machineId === "m-1" && env.hostKind === "runtime"));
    expect(projectRuntimeIssue(snap, "acme-api")).toBe("missing");
  });

  it("cuts a path in the middle so its end stays", () => {
    expect(middleTruncate("src/server/auth/session/refresh.ts", 24)).toBe("src/…/session/refresh.ts");
    expect(middleTruncate("short.ts", 24)).toBe("short.ts");
  });
  it("reads a session's latest words without Markdown", () => {
    expect(lastWords(snapshot, "claude:super")).toBe("记下了，周五 10:00 提醒你。");
  });
});
