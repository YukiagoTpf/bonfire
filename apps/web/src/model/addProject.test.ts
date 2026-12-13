import { describe, expect, it } from "vitest";

import {
  addProjectEnvLabel,
  addProjectFailureText,
  addProjectTargets,
  canAddProject,
  canAddProjectEnv,
  defaultAddProjectEnv,
  defaultAddProjectTarget,
  duplicateRemotesOf,
  findEnclosingCheckout,
  folderInputPrefix,
  formatHomePath,
  groupFolderSuggestions,
  isLocalProjectTarget,
  isPathQuery,
  mapAddProjectHubError,
  mapBrowseFoldersHubError,
  parentPathWithSep,
} from "./addProject";
import { MaybeDoneError } from "./transport";
import type { EnvView, FolderEntryView, HubSnapshot, ProjectView } from "./types";

const ENV_LOCAL_NATIVE: EnvView = {
  machineId: "m-1",
  machineName: "my-mac",
  envId: "native",
  name: "本机",
  online: true,
  hostState: "ready",
  launchable: true,
  hostKind: "runtime",
  caps: ["folders"],
};

const ENV_LOCAL_WSL: EnvView = {
  machineId: "m-1",
  machineName: "my-mac",
  envId: "wsl:Ubuntu",
  name: "Ubuntu",
  online: true,
  hostState: "ready",
  launchable: true,
  hostKind: "runtime",
  caps: ["folders"],
};

const ENV_LOCAL_HERDR: EnvView = {
  machineId: "m-1",
  machineName: "my-mac",
  envId: "herdr",
  name: "herdr",
  online: true,
  hostState: "ready",
  launchable: true,
  hostKind: "herdr",
  caps: ["folders"],
};

const ENV_REMOTE_NATIVE: EnvView = {
  machineId: "m-2",
  machineName: "dev-box",
  envId: "native",
  name: "本机",
  online: true,
  hostState: "ready",
  launchable: true,
  hostKind: "runtime",
  caps: ["folders"],
};

const ENV_PLUGIN_NO_FOLDERS: EnvView = {
  machineId: "m-2",
  machineName: "dev-box",
  envId: "plugin:jira",
  name: "Jira",
  online: true,
  hostState: "ready",
  launchable: false,
  hostKind: "plugin",
  caps: ["board"],
};

describe("addProject helpers", () => {
  it("detects typed paths vs suggestion filter queries", () => {
    expect(isPathQuery("/Users/me")).toBe(true);
    expect(isPathQuery("~/code")).toBe(true);
    expect(isPathQuery("~")).toBe(true);
    expect(isPathQuery("\\\\wsl$\\Ubuntu\\home")).toBe(true);
    expect(isPathQuery("C:")).toBe(true);
    expect(isPathQuery("c:\\projects\\app")).toBe(true);
    expect(isPathQuery("  /tmp")).toBe(true);

    expect(isPathQuery("")).toBe(false);
    expect(isPathQuery("   ")).toBe(false);
    expect(isPathQuery("acme-api")).toBe(false);
    expect(isPathQuery("ui kit")).toBe(false);
    expect(isPathQuery("my~dir")).toBe(false);
  });

  it("gates add-project visibility on hub cap, owner role, connected state, and online env with folders", () => {
    const baseHub: HubSnapshot["hub"] = {
      name: "Firelink",
      connected: true,
      role: "owner",
      canEditPersonas: true,
      caps: { ledger: true, teams: true, runtime: true, terminal: true, plugins: true, hubPlugins: true, addProject: true },
    };
    expect(canAddProject(baseHub, [ENV_LOCAL_NATIVE])).toBe(true);
    expect(canAddProject({ ...baseHub, role: "limited" }, [ENV_LOCAL_NATIVE])).toBe(false);
    expect(canAddProject({ ...baseHub, role: "readonly" }, [ENV_LOCAL_NATIVE])).toBe(false);
    expect(canAddProject({ ...baseHub, connected: false }, [ENV_LOCAL_NATIVE])).toBe(false);
    expect(canAddProject({ ...baseHub, caps: { ...baseHub.caps, addProject: false } }, [ENV_LOCAL_NATIVE])).toBe(false);
    expect(canAddProject(baseHub, [{ ...ENV_LOCAL_NATIVE, online: false }])).toBe(false);
    expect(canAddProject(baseHub, [ENV_PLUGIN_NO_FOLDERS])).toBe(false);
    expect(canAddProjectEnv(ENV_LOCAL_HERDR)).toBe(true);
    expect(canAddProjectEnv({ ...ENV_LOCAL_HERDR, online: false })).toBe(false);
  });

  it("identifies the desktop local normal filesystem target (not WSL, plugin, or remote)", () => {
    const targets = addProjectTargets([ENV_LOCAL_NATIVE, ENV_LOCAL_WSL, ENV_LOCAL_HERDR, ENV_REMOTE_NATIVE]);
    const local = targets.find((t) => t.machineId === "m-1" && !t.wsl);
    const wsl = targets.find((t) => t.wsl);
    const remote = targets.find((t) => t.machineId === "m-2");
    expect(isLocalProjectTarget(local, "m-1")).toBe(true);
    expect(isLocalProjectTarget(wsl, "m-1")).toBe(false);
    expect(isLocalProjectTarget(remote, "m-1")).toBe(false);
    expect(isLocalProjectTarget(local, undefined)).toBe(false);
  });

  it("picks a machine target preferring desktop local, then last-used, then an unblocked machine", () => {
    const envs = [ENV_LOCAL_HERDR, ENV_REMOTE_NATIVE, ENV_LOCAL_WSL, ENV_LOCAL_NATIVE];
    const targets = addProjectTargets(envs);
    expect(defaultAddProjectTarget(targets, "m-1")?.machineId).toBe("m-1");
    expect(defaultAddProjectTarget(targets, "m-1")?.wsl).toBeUndefined();
    expect(defaultAddProjectTarget(targets, undefined, "m-2/native")?.machineId).toBe("m-2");
    expect(defaultAddProjectEnv([ENV_LOCAL_HERDR, ENV_REMOTE_NATIVE], undefined)?.machineId).toBe("m-2");
    expect(defaultAddProjectEnv([ENV_LOCAL_HERDR], undefined)).toBeUndefined();
    expect(addProjectEnvLabel(ENV_LOCAL_NATIVE)).toBe("my-mac");
    expect(addProjectEnvLabel(ENV_LOCAL_WSL)).toBe("my-mac · WSL (Ubuntu)");
    expect(addProjectEnvLabel(ENV_LOCAL_HERDR)).toBe("my-mac");
  });

  it("blocks a runtime that lacks folders instead of browsing through herdr", () => {
    const runtimeWithoutFolders = { ...ENV_LOCAL_NATIVE, caps: [] };
    const targets = addProjectTargets([ENV_LOCAL_HERDR, runtimeWithoutFolders]);
    expect(targets).toHaveLength(1);
    expect(targets[0]?.env?.envId).toBe("native");
    expect(targets[0]?.blocked).toBe("folders-unsupported");
  });

  it("does not reuse a blocked last-used machine when an unblocked target exists", () => {
    const targets = addProjectTargets([ENV_LOCAL_HERDR, ENV_REMOTE_NATIVE]);
    const picked = defaultAddProjectTarget(targets, undefined, "m-1/native");
    expect(picked?.machineId).toBe("m-2");
    expect(picked?.blocked).toBeUndefined();
  });

  it("shortens paths relative to home and computes parent/child prefixes", () => {
    expect(formatHomePath("/home/me/code/app", "/home/me")).toBe("~/code/app");
    expect(formatHomePath("/home/me", "/home/me/")).toBe("~");
    expect(formatHomePath("/home/me-other/app", "/home/me")).toBe("/home/me-other/app");
    expect(formatHomePath("C:\\Users\\Me\\code\\app", "c:\\users\\me")).toBe("~\\code\\app");
    expect(parentPathWithSep("/home/me/code/")).toBe("/home/me/");
    expect(parentPathWithSep("/")).toBeUndefined();
    expect(folderInputPrefix("/home/me/code")).toBe("/home/me/code/");
    expect(folderInputPrefix("C:\\repo\\")).toBe("C:\\repo\\");
  });

  it("groups suggestions in priority order, finds enclosing checkouts, and spots shared remotes", () => {
    const entries: FolderEntryView[] = [
      { path: "/home/me/a", name: "a", git: true, source: "scan", remote: "github.com/acme/shared" },
      { path: "/home/me/b", name: "b", git: true, source: "scan", remote: "github.com/acme/shared" },
      { path: "/home/me/r", name: "r", git: false, source: "recent", usedAt: 10 },
      { path: "/home/me/ws", name: "ws", git: true, source: "workspace", branch: "feat" },
      { path: "/home/me/run", name: "run", git: true, source: "running", agent: "claude", remote: "github.com/acme/run" },
      { path: "/home/me/mono", name: "mono", git: true, source: "scan", branch: "main", remote: "github.com/acme/mono" },
    ];
    const groups = groupFolderSuggestions(entries);
    expect(groups.map((g) => [g.key, g.label])).toEqual([
      ["running", "工作中的 agent"],
      ["workspace", "herdr 工作区"],
      ["recent", "最近"],
      ["scan", "其他检出"],
    ]);
    const existing: ProjectView[] = [
      {
        id: "p1",
        name: "run",
        keys: ["dir:m-1:native:/home/me/run"],
        remote: "github.com/acme/run",
        locations: [{ machineId: "m-1", machineName: "my-mac", envId: "native", dir: "/home/me/run" }],
        machines: ["my-mac"],
        dirs: ["/home/me/run"],
        createdAt: 0,
        rev: 1,
      },
    ];
    const shared = duplicateRemotesOf(entries, existing);
    expect(shared.has("github.com/acme/shared")).toBe(true);
    expect(shared.has("github.com/acme/run")).toBe(true);
    expect(shared.has("github.com/acme/mono")).toBe(false);

    expect(findEnclosingCheckout("/home/me/mono/apps/web", entries)?.name).toBe("mono");
    expect(findEnclosingCheckout("/home/me/mono", entries)).toBeUndefined();
  });

  it("maps addProject and browseFolders errors into exact one-line copy", () => {
    expect(mapAddProjectHubError("not_found")).toBe("找不到这个文件夹");
    expect(mapAddProjectHubError("forbidden")).toBe("这台电脑的设置不允许用这个文件夹");
    expect(mapAddProjectHubError("env_offline")).toBe("这台电脑现在不在线");
    expect(mapAddProjectHubError("invalid", "不是文件夹")).toBe("没加成：不是文件夹");
    expect(addProjectFailureText(new Error("找不到这个文件夹"))).toBe("找不到这个文件夹");
    expect(addProjectFailureText(new Error("这台电脑的设置不允许用这个文件夹"))).toBe("这台电脑的设置不允许用这个文件夹");
    expect(addProjectFailureText(new Error("这台电脑现在不在线"))).toBe("这台电脑现在不在线");
    expect(addProjectFailureText(new Error("目录权限不足"))).toBe("没加成：目录权限不足");
    expect(addProjectFailureText(new MaybeDoneError("可能已经加上了，看看项目列表"))).toBe("可能已经加上了，看看项目列表");
    expect(mapBrowseFoldersHubError("not_found")).toBe("找不到这个文件夹");
    expect(mapBrowseFoldersHubError("env_offline")).toBe("这台电脑现在不在线");
  });
});
