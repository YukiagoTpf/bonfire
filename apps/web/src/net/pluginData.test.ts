import { describe, expect, it } from "vitest";

import type { HubSnapshot, PluginApprovalView, PluginMachineStateView } from "@/model/types";

import {
  addedPermissions,
  applyPluginState,
  canManageHubPlugins,
  canManagePlugins,
  formatPluginError,
  HUB_PLUGIN_KEY,
  isApprovalExpired,
  pluginAuditActionLabel,
  pluginRequestTarget,
  pluginRoleLabel,
  pluginSourceLabel,
  shortCommit,
  validatePluginSecretInput,
  validateSettingValue,
  validateSourceInput,
  wipeBytes,
} from "./pluginData";

function hubMeta(overrides: Partial<HubSnapshot["hub"]> = {}): HubSnapshot["hub"] {
  return {
    name: "Firelink",
    connected: true,
    canEditPersonas: true,
    role: "owner",
    caps: { ledger: true, teams: true, runtime: true, terminal: true, plugins: true, hubPlugins: true },
    ...overrides,
  };
}

describe("canManageHubPlugins (protocol §11.14)", () => {
  it("requires owner, plugins, and hub_plugins", () => {
    expect(canManageHubPlugins(hubMeta())).toBe(true);
    expect(canManageHubPlugins(hubMeta({ caps: { ledger: true, teams: true, runtime: true, terminal: true, plugins: true, hubPlugins: false } }))).toBe(false);
    expect(canManageHubPlugins(hubMeta({ role: "limited" }))).toBe(false);
  });

  it("addresses Firelink with hub=true and an empty machine_id", () => {
    expect(pluginRequestTarget(HUB_PLUGIN_KEY)).toEqual({ machineId: "", hub: true });
    expect(pluginRequestTarget("m-1")).toEqual({ machineId: "m-1", hub: false });
    expect(pluginSourceLabel(true, "", "my-mac")).toBe("Firelink");
    expect(pluginSourceLabel(false, "m-1", "my-mac")).toBe("my-mac");
  });
});

describe("canManagePlugins (ui-guidelines 1.11)", () => {
  it("allows owner devices on hubs advertising the plugins capability", () => {
    expect(canManagePlugins(hubMeta({ role: "owner", caps: { ledger: false, teams: false, runtime: false, terminal: false, plugins: true, hubPlugins: false } }))).toBe(true);
  });

  it("hides plugins for non-owner devices even when hub advertises plugins", () => {
    expect(canManagePlugins(hubMeta({ role: "limited" }))).toBe(false);
    expect(canManagePlugins(hubMeta({ role: "readonly" }))).toBe(false);
  });

  it("hides plugins for owner devices when hub lacks plugins capability", () => {
    expect(canManagePlugins(hubMeta({ role: "owner", caps: { ledger: true, teams: true, runtime: true, terminal: true, plugins: false, hubPlugins: false } }))).toBe(false);
  });
});

function makeMachineState(machineId: string, revision: number, installedCount: number): PluginMachineStateView {
  return {
    machineId,
    revision,
    online: true,
    supported: true,
    sources: [],
    installed: Array.from({ length: installedCount }, (_, i) => ({
      manifest: {
        pluginId: `plug-${i}`,
        version: "0.1.0",
        source: "internal",
        commit: "1234567890abcdef1234567890abcdef12345678",
        provides: ["agent_tools"],
        permissions: [],
        mcpServers: [],
        description: "",
      },
      config: [],
      secrets: [],
      problems: [],
    })),
    problems: [],
  };
}

describe("applyPluginState revision ordering", () => {
  it("accepts newer revisions and drops stale older revisions for the same machine", () => {
    let map: Record<string, PluginMachineStateView> = {};
    map = applyPluginState(map, makeMachineState("m-1", 5, 2));
    expect(map["m-1"]?.revision).toBe(5);
    expect(map["m-1"]?.installed).toHaveLength(2);

    // Stale revision 4 must be discarded.
    const afterStale = applyPluginState(map, makeMachineState("m-1", 4, 0));
    expect(afterStale).toBe(map);
    expect(afterStale["m-1"]?.revision).toBe(5);
    expect(afterStale["m-1"]?.installed).toHaveLength(2);

    // Newer revision 6 replaces the catalog.
    const afterNewer = applyPluginState(afterStale, makeMachineState("m-1", 6, 1));
    expect(afterNewer["m-1"]?.revision).toBe(6);
    expect(afterNewer["m-1"]?.installed).toHaveLength(1);
  });

  it("tracks revisions independently per machine", () => {
    let map: Record<string, PluginMachineStateView> = {};
    map = applyPluginState(map, makeMachineState("m-1", 10, 1));
    map = applyPluginState(map, makeMachineState("m-2", 2, 1));
    expect(map["m-1"]?.revision).toBe(10);
    expect(map["m-2"]?.revision).toBe(2);
  });

  it("keeps Firelink catalog snapshots keyed at @hub even when machine_id is empty (protocol §11.14)", () => {
    const incoming: PluginMachineStateView = {
      ...makeMachineState("", 3, 1),
      hub: true,
    };
    const map = applyPluginState({}, incoming);
    expect(map["@hub"]?.revision).toBe(3);
    expect(map["@hub"]?.installed).toHaveLength(1);
    expect(map[""]).toBeUndefined();
  });
});

describe("approval preview diff and expiry", () => {
  const approval: PluginApprovalView = {
    token: "ABCDEFGHIJKLMNOPQRSTUVWXYZ",
    expiresAtMs: 1_700_000_120_000,
    before: {
      pluginId: "work-im",
      version: "0.1.0",
      source: "internal",
      commit: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
      provides: ["agent_tools"],
      permissions: ["fleet.read"],
      mcpServers: [{ name: "work-im", roles: ["fire_keeper"] }],
      description: "",
    },
    after: {
      pluginId: "work-im",
      version: "0.2.0",
      source: "internal",
      commit: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
      provides: ["agent_tools", "notify"],
      permissions: ["fleet.read", "notify", "network:im.example.com"],
      mcpServers: [{ name: "work-im", roles: ["fire_keeper", "keeper"] }],
      description: "",
    },
    manifestSha256: "11112222333344445555666677778888",
    packageSha256: "9999aaaabbbbccccddddeeeeffff0000",
  };

  it("identifies newly added permissions on upgrade and all permissions on install", () => {
    expect([...addedPermissions(approval)]).toEqual(["notify", "network:im.example.com"]);
    const installOnly: PluginApprovalView = { ...approval, before: undefined };
    expect([...addedPermissions(installOnly)]).toEqual(["fleet.read", "notify", "network:im.example.com"]);
  });

  it("detects token expiry accurately against expiresAtMs", () => {
    expect(isApprovalExpired(approval, 1_700_000_119_999)).toBe(false);
    expect(isApprovalExpired(approval, 1_700_000_120_000)).toBe(true);
    expect(isApprovalExpired(approval, 1_700_000_180_000)).toBe(true);
  });

  it("shortens commits cleanly", () => {
    expect(shortCommit("abcdef1234567890abcdef1234567890abcdef12")).toBe("abcdef12");
    expect(shortCommit("")).toBe("");
  });
});

describe("config validation (string, path, bool, int)", () => {
  it("validates string, path, bool, and int matching daemon rules", () => {
    expect(validateSettingValue("string", "hello")).toEqual({ ok: true, value: "hello" });
    expect(validateSettingValue("string", "bad\0val").ok).toBe(false);

    expect(validateSettingValue("path", "/opt/plugins/work-im")).toEqual({ ok: true, value: "/opt/plugins/work-im" });
    expect(validateSettingValue("path", "relative/path").ok).toBe(false);

    expect(validateSettingValue("bool", "true")).toEqual({ ok: true, value: "true" });
    expect(validateSettingValue("bool", "false")).toEqual({ ok: true, value: "false" });
    expect(validateSettingValue("bool", "yes").ok).toBe(false);

    expect(validateSettingValue("int", "42")).toEqual({ ok: true, value: "42" });
    expect(validateSettingValue("int", "-10")).toEqual({ ok: true, value: "-10" });
    expect(validateSettingValue("int", "3.14").ok).toBe(false);
    expect(validateSettingValue("int", "99999999999999999999999999").ok).toBe(false);
  });
});

describe("secret validation, memory wiping, and TLS errors", () => {
  it("validates non-empty UTF-8 secrets without NUL and wipes bytes to zero", () => {
    const empty = validatePluginSecretInput("");
    expect(empty.ok).toBe(false);

    const nul = validatePluginSecretInput("abc\0def");
    expect(nul.ok).toBe(false);

    const tooLarge = validatePluginSecretInput("x".repeat(64 * 1024 + 1));
    expect(tooLarge.ok).toBe(false);

    const res = validatePluginSecretInput("top-secret-token\n");
    expect(res.ok).toBe(true);
    if (res.ok) {
      expect(new TextDecoder().decode(res.bytes)).toBe("top-secret-token");
      wipeBytes(res.bytes);
      expect([...res.bytes].every((b) => b === 0)).toBe(true);
    }
  });

  it("maps TLS-required hub errors clearly", () => {
    const msg = formatPluginError("forbidden", "both plugin secret connections must use TLS");
    expect(msg).toContain("TLS");
    expect(msg).not.toContain("top-secret");
  });
});

describe("source validation and display helpers", () => {
  it("validates git and dir sources matching daemon Source.Validated", () => {
    expect(
      validateSourceInput({
        name: "internal",
        kind: "git",
        url: "https://git.example.com/team/bonfire-extensions.git",
        path: "",
        ref: "main",
        trust: "ask",
        commits: [],
      }),
    ).toBeNull();

    expect(
      validateSourceInput({
        name: "Bad Name!",
        kind: "git",
        url: "https://git.example.com/team/repo.git",
        path: "",
        ref: "main",
        trust: "ask",
        commits: [],
      }),
    ).not.toBeNull();

    expect(
      validateSourceInput({
        name: "pinned-src",
        kind: "git",
        url: "https://git.example.com/team/repo.git",
        path: "",
        ref: "main",
        trust: "pinned",
        commits: [],
      }),
    ).not.toBeNull();

    expect(
      validateSourceInput({
        name: "pinned-src",
        kind: "git",
        url: "https://git.example.com/team/repo.git",
        path: "",
        ref: "main",
        trust: "pinned",
        commits: ["abcdef1234567890abcdef1234567890abcdef12"],
      }),
    ).toBeNull();

    expect(
      validateSourceInput({
        name: "local-dev",
        kind: "dir",
        url: "",
        path: "relative/dir",
        ref: "",
        trust: "ask",
        commits: [],
      }),
    ).not.toBeNull();

    expect(
      validateSourceInput({
        name: "local-dev",
        kind: "dir",
        url: "",
        path: "/opt/local-plugins",
        ref: "",
        trust: "ask",
        commits: [],
      }),
    ).toBeNull();
  });

  it("formats roles and audit actions in Chinese", () => {
    expect(pluginRoleLabel("fire_keeper")).toBe("Fire Keeper");
    expect(pluginRoleLabel("keeper")).toBe("Keeper");
    expect(pluginAuditActionLabel("set_secret")).toBe("设置密钥");
    expect(pluginAuditActionLabel("install")).toBe("安装");
  });
});
