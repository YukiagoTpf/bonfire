import { describe, expect, it } from "vitest";

import { preferMachine, runsOnMachine } from "./localMachine";
import type { HubSnapshot, SessionView } from "./types";

describe("desktop machine ordering", () => {
  it("puts only the confirmed local machine first and preserves the order among remote records", () => {
    const sessions = ["other/native/one", "this-extra/native/two", "this/wsl/three", "this/runtime/four"]
      .map((id) => ({ id }) as SessionView);
    const snapshot: HubSnapshot = {
      hub: { name: "Firelink", connected: true, role: "owner", canEditPersonas: true, caps: { ledger: true, teams: true, runtime: true, terminal: true, plugins: true, hubPlugins: false } },
      now: 0,
      machines: [{ id: "other", name: "Other" }, { id: "this", name: "Local" }].map((machine) => ({
        ...machine, online: true, build: 0, latestBuild: 0, updatesItself: false, behind: false, canUpdate: false, setupProblems: 0,
      })),
      boards: [],
      envs: [], projects: [], tasks: [], sessions, details: {}, ledgers: {}, plugins: {},
    };
    expect(runsOnMachine(sessions[1]!.id, "this")).toBe(false);
    expect(preferMachine(snapshot, "missing")).toBe(snapshot);
    expect(preferMachine(snapshot, "this").sessions.map((session) => session.id)).toEqual([
      "this/wsl/three", "this/runtime/four", "other/native/one", "this-extra/native/two",
    ]);
    expect(snapshot.sessions).toBe(sessions);
  });
});
