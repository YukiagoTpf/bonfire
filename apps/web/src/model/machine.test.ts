import { describe, expect, it } from "vitest";

import { baseSnapshot } from "@/dev/fixtures/base";

import {
  machineScopeKey,
  machineTargets,
  RUNTIME_DISABLED_MESSAGE,
  runtimeForScope,
  scopeForSession,
  wslDistro,
} from "./machine";
import type { EnvView } from "./types";

function env(patch: Partial<EnvView> & Pick<EnvView, "machineId" | "envId" | "hostKind">): EnvView {
  return {
    machineName: patch.machineId === "m-1" ? "my-mac" : "dev-box",
    name: patch.envId,
    online: true,
    hostState: "ready",
    launchable: true,
    caps: ["folders"],
    ...patch,
  };
}

describe("machine launch targets", () => {
  it("keeps Windows and WSL filesystems as separate machine entries", () => {
    const envs = [
      env({ machineId: "m-1", envId: "native", hostKind: "herdr" }),
      env({ machineId: "m-1", envId: "runtime", hostKind: "runtime" }),
      env({ machineId: "m-1", envId: "wsl:Ubuntu", hostKind: "herdr" }),
    ];
    const targets = machineTargets(envs);
    expect(targets.map((t) => t.key)).toEqual(["machine:m-1/native", "machine:m-1/wsl:Ubuntu"]);
    expect(targets[0]?.env?.envId).toBe("runtime");
    expect(targets[1]?.blocked).toBe("runtime-missing");
    expect(wslDistro("wsl:Ubuntu")).toBe("Ubuntu");
    expect(wslDistro("runtime")).toBeUndefined();
  });

  it("never selects herdr as the runtime fallback", () => {
    const envs = [env({ machineId: "m-1", envId: "native", hostKind: "herdr" })];
    const scope = { key: machineScopeKey("m-1", "native"), machineId: "m-1" };
    expect(runtimeForScope(envs, scope)).toBeUndefined();
    expect(machineTargets(envs)[0]?.blocked).toBe("runtime-missing");
    expect(RUNTIME_DISABLED_MESSAGE).toContain("enabled = true");
  });

  it("selects a runtime only from the same filesystem scope", () => {
    const envs = [
      env({ machineId: "m-1", envId: "runtime", hostKind: "runtime" }),
      env({ machineId: "m-1", envId: "wsl:Ubuntu", hostKind: "runtime" }),
    ];
    expect(runtimeForScope(envs, { key: "m-1/native", machineId: "m-1" })?.envId).toBe("runtime");
    expect(runtimeForScope(envs, { key: "m-1/wsl:Ubuntu", machineId: "m-1" })?.envId).toBe("wsl:Ubuntu");
    expect(runtimeForScope(envs, { key: "m-2/native", machineId: "m-2" })).toBeUndefined();
  });
});

describe("session machine scope", () => {
  it("parses real session ids and infers WSL from a project location and cwd", () => {
    const hub = baseSnapshot();
    expect(scopeForSession(hub, { ...hub.sessions[0]!, id: "m-2/wsl:Ubuntu/claude:x" }).wsl).toBe("Ubuntu");

    const leader = hub.sessions.find((s) => s.id === "grok:l-ci")!;
    const wsl = scopeForSession(hub, {
      ...leader,
      id: "fixture-leader",
      machineId: undefined,
      envId: undefined,
      projectId: "acme-api",
      cwd: "/home/me/work/acme-api",
    });
    expect(wsl.key).toBe("m-2/wsl:Ubuntu");
  });
});
