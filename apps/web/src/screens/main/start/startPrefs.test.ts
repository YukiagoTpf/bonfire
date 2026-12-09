import { describe, expect, it } from "vitest";

import type { StorageLike } from "@/spaces";

import {
  agentMachineKey,
  emptyStartPrefs,
  initialWorktreeForProject,
  loadStartPrefs,
  recordRecentProject,
  rememberAgentChoice,
  rememberProjectRole,
  rememberProjectWorktree,
  saveStartPrefs,
  worktreeAfterRoleSwitch,
} from "./startPrefs";

function memoryStorage(): StorageLike {
  const map = new Map<string, string>();
  return {
    getItem: (key) => map.get(key) ?? null,
    setItem: (key, value) => {
      map.set(key, value);
    },
    removeItem: (key) => {
      map.delete(key);
    },
  };
}

describe("startPrefs", () => {
  it("persists role per project, model/effort per agent+computer, worktree per project, and isolates by space", () => {
    const storage = memoryStorage();
    let prefs = emptyStartPrefs();
    prefs = recordRecentProject(prefs, "web-shop");
    prefs = recordRecentProject(prefs, "acme-api");
    prefs = rememberProjectRole(prefs, "acme-api", "leader");
    prefs = rememberProjectRole(prefs, "notes", "session");
    prefs = rememberProjectWorktree(prefs, "game-client", false);
    prefs = rememberProjectWorktree(prefs, "web-shop", true);
    prefs = rememberAgentChoice(
      prefs,
      "m-1/native",
      "claude",
      { model: "Sonnet 5.5", effort: "high", permissionMode: "acceptEdits" },
      "claude-code",
    );
    prefs = rememberAgentChoice(
      prefs,
      "m-2/native",
      "claude",
      { model: "Opus 5.5", effort: "xhigh" },
      "claude-code",
    );

    saveStartPrefs("space-personal", prefs, storage);

    const loaded = loadStartPrefs("space-personal", storage);
    expect(loaded.lastProjectKey).toBe("acme-api");
    expect(loaded.recentProjects).toEqual(["acme-api", "web-shop"]);
    expect(loaded.roleByProject).toEqual({ "acme-api": "leader", notes: "session" });
    expect(loaded.worktreeByProject).toEqual({ "game-client": false, "web-shop": true });
    expect(loaded.launcherByMachine).toEqual({ "m-1/native": "claude-code", "m-2/native": "claude-code" });
    expect(loaded.agentByMachine[agentMachineKey("m-1/native", "claude")]).toEqual({
      model: "Sonnet 5.5",
      effort: "high",
      permissionMode: "acceptEdits",
    });
    expect(loaded.agentByMachine[agentMachineKey("m-2/native", "claude")]).toEqual({
      model: "Opus 5.5",
      effort: "xhigh",
    });

    // Different space starts fresh.
    expect(loadStartPrefs("space-work", storage)).toEqual(emptyStartPrefs());
  });

  it("handles corrupt or partial JSON gracefully", () => {
    const storage = memoryStorage();
    storage.setItem("bonfire.start.prefs.v1:broken", "{not-json");
    expect(loadStartPrefs("broken", storage)).toEqual(emptyStartPrefs());

    storage.setItem(
      "bonfire.start.prefs.v1:partial",
      JSON.stringify({ roleByProject: { a: "leader", b: "invalid" }, worktreeByProject: { a: false, c: "yes" } }),
    );
    const loaded = loadStartPrefs("partial", storage);
    expect(loaded.roleByProject).toEqual({ a: "leader" });
    expect(loaded.worktreeByProject).toEqual({ a: false });
  });

  it("resolves worktree defaults and role switches properly", () => {
    expect(initialWorktreeForProject({ role: "leader" })).toBe(true);
    expect(initialWorktreeForProject({ role: "session" })).toBe(false);
    expect(initialWorktreeForProject({ role: "session", remembered: true })).toBe(true);

    expect(worktreeAfterRoleSwitch({ nextRole: "session", remembered: true })).toBe(false);
    expect(worktreeAfterRoleSwitch({ nextRole: "leader" })).toBe(true);

    expect(initialWorktreeForProject({ role: "leader", remembered: false })).toBe(false);
    expect(worktreeAfterRoleSwitch({ nextRole: "leader", remembered: false })).toBe(false);
    expect(initialWorktreeForProject({ role: "leader", defaultOff: true })).toBe(false);
  });
});
