import { describe, expect, it } from "vitest";

import { baseSnapshot } from "@/dev/fixtures/base";

import {
  isPluginEnv,
  isWslHostEnvId,
  machineScopeKey,
  machineTargets,
  RUNTIME_DISABLED_MESSAGE,
  runtimeForScope,
  scopeForSession,
  targetByKey,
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

  it("puts a distro's runtime in the distro's filesystem, not a new machine", () => {
    const envs = [
      env({ machineId: "m-1", envId: "native", hostKind: "herdr" }),
      env({ machineId: "m-1", envId: "runtime", hostKind: "runtime" }),
      env({ machineId: "m-1", envId: "wsl:Ubuntu", hostKind: "herdr" }),
      env({ machineId: "m-1", envId: "wsl:Ubuntu:runtime", hostKind: "runtime" }),
    ];
    const targets = machineTargets(envs);
    expect(targets.map((t) => t.key)).toEqual(["machine:m-1/native", "machine:m-1/wsl:Ubuntu"]);
    expect(targets[1]?.env?.envId).toBe("wsl:Ubuntu:runtime");
    expect(targets[1]?.blocked).toBeUndefined();
    expect(wslDistro("wsl:Ubuntu:runtime")).toBe("Ubuntu");
    expect(isWslHostEnvId("wsl:Ubuntu")).toBe(true);
    expect(isWslHostEnvId("wsl:Ubuntu:runtime")).toBe(false);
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
  it("prefers the canonical runtime env id when several runtimes exist", () => {
    const envs = [
      env({ machineId: "m-1", envId: "runtime-lab", hostKind: "runtime" }),
      env({ machineId: "m-1", envId: "runtime", hostKind: "runtime" }),
    ];
    const scope = { key: "m-1/native", machineId: "m-1" };
    expect(runtimeForScope(envs, scope)?.envId).toBe("runtime");
  });

  it("detects live plugins by env id or custom host kind and keeps their online state", () => {
    const envs = [
      env({ machineId: "m-1", envId: "runtime", hostKind: "runtime" }),
      env({ machineId: "m-1", envId: "plugin:echo", hostKind: "echo", online: true }),
      env({ machineId: "m-1", envId: "plugin:sleeping", hostKind: "plugin", online: false }),
    ];
    expect(isPluginEnv(envs[1]!)).toBe(true);
    expect(isPluginEnv(envs[0]!)).toBe(false);
    const targets = machineTargets(envs, [], { includePlugins: true, includeOfflineMachines: true });
    const plugins = targets.filter((target) => target.kind === "plugin");
    expect(plugins).toHaveLength(2);
    expect(plugins.find((target) => target.env?.envId === "plugin:echo")?.blocked).toBeUndefined();
    expect(plugins.find((target) => target.env?.envId === "plugin:sleeping")?.blocked).toBe("offline");
    expect(targets.find((target) => target.kind === "machine")?.envKeys).toEqual(["m-1/runtime"]);
  });

  it("does not re-add offline envs when offline machines are excluded", () => {
    const offline = env({ machineId: "m-3", machineName: "quiet-box", envId: "native", hostKind: "herdr", online: false });
    expect(machineTargets([offline])).toHaveLength(0);
    expect(machineTargets([offline], [], { includeOfflineMachines: true })[0]?.blocked).toBe("offline");
  });

  it("accepts a raw machine scope as an initial target key", () => {
    const targets = machineTargets([env({ machineId: "m-1", envId: "runtime", hostKind: "runtime" })]);
    expect(targetByKey(targets, "m-1/native")?.key).toBe("machine:m-1/native");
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
