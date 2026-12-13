import { describe, expect, it } from "vitest";

import { baseSnapshot } from "@/dev/fixtures/base";
import { SCENARIOS } from "@/dev/fixtures/scenarios";

import { keyAction } from "./keys";
import {
  findRepo,
  machineGroupsOf,
  projectTreeAskCount,
  projectTreeState,
  repoAskCount,
  repoOfSession,
  repoState,
  reposOf,
  sessionState,
  SOLO_REPO_KEY,
  soloSessionsOf,
  treeReposOf,
} from "./model";

const hub = baseSnapshot();
const legacyHub = { ...hub, hub: { ...hub.hub, caps: { ...hub.hub.caps, ledger: false } } };

function machineGroupList(snap = baseSnapshot(), local?: string) {
  return machineGroupsOf(snap, treeReposOf(snap), soloSessionsOf(snap), local);
}
const legacyAcme = reposOf(legacyHub).find((r) => r.project === "acme-api");
const canonicalAcme = reposOf(hub).find((r) => r.projectId === "acme-api");

describe("layout I: canonical projects and IA-1 project tree", () => {
  it("merges multi-machine locations into one canonical project row and places all live solo sessions in 「其他会话」", () => {
    const repos = reposOf(hub);
    expect(canonicalAcme?.key).toBe("acme-api");
    expect(canonicalAcme?.projectId).toBe("acme-api");
    expect(canonicalAcme?.machine).toBe("my-mac · dev-box");
    expect(canonicalAcme?.leaders.map((l) => l.id)).toEqual(expect.arrayContaining(["claude:l-login", "grok:l-ci", "claude:l-index"]));
    const solo = repos.at(-1);
    expect(solo?.key).toBe(SOLO_REPO_KEY);
    expect(solo?.isSolo).toBe(true);
    expect(solo?.project).toBe("其他会话");
    expect(solo?.solo.map((s) => s.id)).toContain("claude:s-scratch");

    // In the IA-1 project tree, project branches own Keeper + Leaders only; all live solo sessions sit in the bottom 独行 section.
    const tree = treeReposOf(hub);
    expect(tree.some((r) => r.isSolo)).toBe(false);
    const treeAcme = tree.find((r) => r.key === "acme-api");
    expect(treeAcme?.solo).toEqual([]);
    const solos = soloSessionsOf(hub);
    expect(solos.map((s) => s.id)).toEqual(expect.arrayContaining(["claude:s-plan", "claude:s-slog", "claude:s-scratch"]));
  });

  it("computes project tree state and ask count from Keeper, live Leaders, and Workers", () => {
    const treeAcme = treeReposOf(hub).find((r) => r.key === "acme-api");
    if (!treeAcme) throw new Error("fixture changed: no acme-api in treeReposOf");
    expect(projectTreeState(hub, treeAcme)).toBe("asks");
    expect(projectTreeAskCount(hub, treeAcme)).toBeGreaterThanOrEqual(2);
  });

  it("tells same-named canonical projects apart by machine name and folder", () => {
    const snap = baseSnapshot();
    snap.projects.push(
      {
        id: "dir:m-2:native:/home/me/web-shop",
        name: "web-shop",
        keys: ["dir:m-2:native:/home/me/web-shop"],
        locations: [{ machineId: "m-2", machineName: "dev-box", envId: "native", dir: "/home/me/other/web-shop" }],
        machines: ["dev-box"],
        dirs: ["/home/me/other/web-shop"],
        createdAt: snap.now,
        rev: 1,
      },
      {
        id: "dir:m-1:native:/home/me/notes-2",
        name: "notes",
        keys: ["dir:m-1:native:/home/me/notes-2"],
        locations: [{ machineId: "m-1", machineName: "my-mac", envId: "native", dir: "/home/me/work/notes" }],
        machines: ["my-mac"],
        dirs: ["/home/me/work/notes"],
        createdAt: snap.now,
        rev: 1,
      },
    );
    const tree = treeReposOf(snap);
    expect(tree.find((r) => r.key === "acme-api")?.where).toBeUndefined();
    // Both web-shop entries are on dev-box -> distinguish by short folder path
    expect(tree.find((r) => r.key === "web-shop")?.where).toBe("me/web-shop");
    expect(tree.find((r) => r.key === "dir:m-2:native:/home/me/web-shop")?.where).toBe("other/web-shop");
    // notes duplicates on my-mac -> distinguish by folder
    expect(tree.find((r) => r.key === "notes")?.where).toBe("me/notes");
    expect(tree.find((r) => r.key === "dir:m-1:native:/home/me/notes-2")?.where).toBe("work/notes");
  });
});

// The desktop could neither start a Keeper for a project without one nor open
// one that had ended.
describe("layout I: projects without a running Keeper", () => {
  const noSmith = SCENARIOS["no-smith"].snapshot();
  const repos = treeReposOf(noSmith);
  const notes = repos.find((r) => r.projectId === "notes");
  const shop = repos.find((r) => r.projectId === "web-shop");

  it("keeps a tree entry for a project that never had a Keeper", () => {
    if (!notes) throw new Error("fixture changed: no notes");
    expect(notes.smiths).toEqual([]);
    expect(notes.lastSmith).toBeUndefined();
    // Fixture keeps notes's live Leader (grok:l-reading) with unseen progress.
    expect(projectTreeState(noSmith, notes)).toBe("unseen");
  });

  it("keeps the last ended Keeper so opening the project lands on it", () => {
    if (!shop) throw new Error("fixture changed: no web-shop");
    expect(shop.smiths).toEqual([]);
    expect(shop.lastSmith?.id).toBe("codex:k-shop");
    expect(repoOfSession(noSmith, repos, "codex:k-shop")?.key).toBe(shop.key);
    expect(sessionState(noSmith, shop.lastSmith!)).toBe("ended");
  });

  it("drops the ended Keeper once a new one runs", () => {
    const ended = noSmith.sessions.find((s) => s.id === "codex:k-shop")!;
    const fresh = { ...ended, id: "codex:k-shop-2", ended: false, startedAt: ended.startedAt + 1 };
    const again = treeReposOf({ ...noSmith, sessions: [...noSmith.sessions, fresh] }).find((r) => r.projectId === "web-shop");
    expect(again?.smith?.id).toBe("codex:k-shop-2");
    expect(again?.lastSmith).toBeUndefined();
  });

  it("finds an ended Keeper's repo on a legacy hub too", () => {
    const legacy = { ...noSmith, hub: { ...noSmith.hub, caps: { ...noSmith.hub.caps, ledger: false } } };
    const legacyRepos = treeReposOf(legacy);
    const repo = repoOfSession(legacy, legacyRepos, "codex:k-shop");
    expect(repo?.project).toBe("web-shop");
    expect(repo?.lastSmith?.id).toBe("codex:k-shop");
  });
});

describe("layout I: legacy repos (without ledger cap)", () => {
  it("lists a project once per computer its Keeper runs on, with that Keeper's Leaders", () => {
    expect(legacyAcme?.machine).toBe("my-mac");
    expect(legacyAcme?.smith?.id).toBe("claude:k-acme");
    // grok:l-ci runs on dev-box but its Keeper is on my-mac: it stays with its Keeper.
    expect(legacyAcme?.leaders.map((l) => l.id)).toEqual(expect.arrayContaining(["claude:l-login", "grok:l-ci", "claude:l-index"]));
  });

  it("gives two Smiths of one project on one computer a repo each, with different keys", () => {
    const smith = legacyHub.sessions.find((s) => s.id === "claude:k-acme");
    if (!smith) throw new Error("fixture changed: no claude:k-acme");
    const twin = { ...smith, id: "claude:k-acme-2", startedAt: smith.startedAt + 1 };
    const repos = reposOf({ ...legacyHub, sessions: [...legacyHub.sessions, twin] }).filter((r) => r.project === "acme-api" && r.machine === smith.machine);
    expect(repos.map((r) => r.smith?.id)).toEqual(["claude:k-acme", "claude:k-acme-2"]);
    expect(new Set(repos.map((r) => r.key)).size).toBe(2);
  });

  it("keeps a repo's key while its Keeper stops, restarts, or a twin comes and goes", () => {
    const smith = legacyHub.sessions.find((s) => s.id === "claude:k-acme");
    if (!smith) throw new Error("fixture changed: no claude:k-acme");
    const reposAt = (sessions: typeof legacyHub.sessions) => reposOf({ ...legacyHub, sessions }).filter((r) => r.project === "acme-api" && r.machine === smith.machine);
    const open = reposAt(legacyHub.sessions)[0];
    expect(open?.key).toBe("acme-api@my-mac");
    // Stopped: the repo stays where it was, Leaders and all.
    const stopped = reposAt(legacyHub.sessions.map((s) => (s.id === smith.id ? { ...s, ended: true } : s)));
    expect(stopped.map((r) => r.key)).toEqual([open?.key]);
    expect(stopped[0]?.leaders.map((l) => l.id)).toEqual(open?.leaders.map((l) => l.id));
    // Back with a new id.
    const back = reposAt(legacyHub.sessions.map((s) => (s.id === smith.id ? { ...s, id: "claude:k-acme-new" } : s)));
    expect(back[0]?.key).toBe(open?.key);
  });

  it("names a second checkout by its directory and keeps that key across restarts", () => {
    const smith = legacyHub.sessions.find((s) => s.id === "claude:k-acme");
    if (!smith) throw new Error("fixture changed: no claude:k-acme");
    const twin = { ...smith, id: "claude:k-acme-2", cwd: "/home/me/acme-api-hotfix/", startedAt: smith.startedAt + 1 };
    const pick = (sessions: typeof legacyHub.sessions) => reposOf({ ...legacyHub, sessions }).filter((r) => r.project === "acme-api" && r.machine === smith.machine);
    const both = pick([...legacyHub.sessions, twin]);
    expect(both.map((r) => r.where)).toEqual(["#1", "acme-api-hotfix"]);
    const restarted = pick([...legacyHub.sessions, { ...twin, id: "claude:k-acme-3" }]);
    expect(restarted[1]?.key).toBe(both[1]?.key);
    // Alone again: no name added.
    expect(pick(legacyHub.sessions)[0]?.where).toBeUndefined();
  });

  it("finds an open repo again after its key moved", () => {
    const smith = legacyHub.sessions.find((s) => s.id === "claude:k-acme");
    if (!smith) throw new Error("fixture changed: no claude:k-acme");
    const twin = { ...smith, id: "claude:k-acme-2", startedAt: smith.startedAt + 1 };
    const twinKey = reposOf({ ...legacyHub, sessions: [...legacyHub.sessions, twin] })[1]?.key;
    // The first Keeper ends; the twin is the only one there now and takes project@computer.
    const repos = reposOf({ ...legacyHub, sessions: [...legacyHub.sessions.map((s) => (s.id === smith.id ? { ...s, ended: true } : s)), twin] });
    expect(findRepo(repos, twinKey)?.smith?.id).toBe("claude:k-acme-2");
    expect(findRepo(repos, "nowhere@my-mac")).toBeUndefined();
  });

  it("rolls a Worker's question up to its Leader and the repo", () => {
    const login = legacyHub.sessions.find((s) => s.id === "claude:l-login");
    expect(login?.attention).toBe("working");
    expect(login && sessionState(legacyHub, login)).toBe("asks");
    expect(login && sessionState(legacyHub, login, true)).toBe("working");
    expect(legacyAcme && repoState(legacyHub, legacyAcme)).toBe("asks");
    expect(legacyAcme && repoAskCount(legacyHub, legacyAcme)).toBeGreaterThanOrEqual(3);
  });
});

describe("layout I: machine-first groups", () => {
  it("separates normal and WSL project rows and includes that machine's solo sessions", () => {
    const list = machineGroupList();
    expect(list.map((g) => g.key)).toEqual(expect.arrayContaining(["m-1/native", "m-2/native", "m-2/wsl:Ubuntu"]));
    const mac = list.find((g) => g.key === "m-1/native")!;
    expect(mac.repos.map((r) => r.projectId)).toContain("notes");
    expect(mac.solo.length).toBeGreaterThan(0);
    expect(mac.projectCount).toBe(mac.repos.length);
    expect(mac.waitingCount).toBeGreaterThan(0);
    expect(list.find((g) => g.key === "m-2/wsl:Ubuntu")?.repos.map((r) => r.projectId)).toEqual(["acme-api"]);
  });

  it("puts the local machine first among online machines", () => {
    const list = machineGroupList(baseSnapshot(), "m-2");
    expect(list.filter((g) => g.online)[0]?.machineId).toBe("m-2");
    expect(list.find((g) => g.key === "m-2/native")?.local).toBe(true);
    expect(list.find((g) => g.key === "m-2/wsl:Ubuntu")?.local).toBe(false);
  });

  it("sorts offline machines last and marks them offline for dimming", () => {
    const snap = baseSnapshot();
    snap.machines.find((m) => m.id === "m-1")!.online = false;
    const list = machineGroupList(snap, "m-1");
    expect(list.at(-1)?.key).toBe("m-1/native");
    expect(list.at(-1)?.online).toBe(false);
  });
});

const key = (code: string, mods: Partial<{ metaKey: boolean; ctrlKey: boolean; altKey: boolean; shiftKey: boolean }> = {}, k = "") => ({
  key: k,
  code,
  metaKey: false,
  ctrlKey: false,
  altKey: false,
  shiftKey: false,
  ...mods,
});

describe("layout I: keys", () => {
  it("supports kept IA-1 shortcuts on a Mac and drops tab/split shortcuts", () => {
    expect(keyAction(key("KeyJ", { metaKey: true }), true)).toEqual({ kind: "fire-keeper" });
    expect(keyAction(key("KeyK", { metaKey: true }), true)).toEqual({ kind: "palette" });
    expect(keyAction(key("KeyN", { metaKey: true }), true)).toEqual({ kind: "new-start" });
    expect(keyAction(key("KeyB", { metaKey: true }), true)).toEqual({ kind: "sidebar" });
    expect(keyAction(key("KeyI", { metaKey: true }), true)).toEqual({ kind: "inspector" });
    expect(keyAction(key("KeyO", { ctrlKey: true }), true)).toEqual({ kind: "next-ask" });
    expect(keyAction(key("BracketRight", { ctrlKey: true, shiftKey: true }), true)).toEqual({ kind: "repo-step", by: 1 });
    expect(keyAction(key("BracketLeft", { ctrlKey: true, shiftKey: true }), true)).toEqual({ kind: "repo-step", by: -1 });
    // Dropped tab / split / focus / zoom shortcuts.
    expect(keyAction(key("Digit3", { ctrlKey: true }), true)).toBeNull();
    expect(keyAction(key("BracketRight", { ctrlKey: true }), true)).toBeNull();
    expect(keyAction(key("Backslash", { metaKey: true }), true)).toBeNull();
    expect(keyAction(key("Backslash", { metaKey: true, shiftKey: true }), true)).toBeNull();
    expect(keyAction(key("ArrowLeft", { ctrlKey: true, altKey: true }, "ArrowLeft"), true)).toBeNull();
    expect(keyAction(key("Enter", { metaKey: true, shiftKey: true }), true)).toBeNull();
  });

  it("has no single-letter key, and nothing while the input method composes", () => {
    expect(keyAction(key("KeyJ"), true)).toBeNull();
    expect(keyAction(key("KeyO"), true)).toBeNull();
    expect(keyAction({ ...key("KeyJ", { metaKey: true }), isComposing: true }, true)).toBeNull();
  });

  it("uses Ctrl for ⌘ elsewhere", () => {
    expect(keyAction(key("KeyJ", { ctrlKey: true }), false)).toEqual({ kind: "fire-keeper" });
    expect(keyAction(key("KeyN", { ctrlKey: true }), false)).toEqual({ kind: "new-start" });
    expect(keyAction(key("KeyJ", { metaKey: true }), false)).toBeNull();
  });
});
