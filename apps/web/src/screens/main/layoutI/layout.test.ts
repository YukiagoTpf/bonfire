import { describe, expect, it } from "vitest";

import { baseSnapshot } from "@/dev/fixtures/base";

import { keyAction } from "./keys";
import {
  canSplit,
  closeTab,
  defaultTabOf,
  findPane,
  initialLayout,
  moveFocus,
  paneCount,
  PROJECT_TAB,
  showTab,
  SMITH_TAB,
  smithTabId,
  splitWith,
  tabsOf,
} from "./layout";
import { SCENARIOS } from "@/dev/fixtures/scenarios";

import { findRepo, repoAskCount, repoOfSession, repoState, reposOf, sessionState, SOLO_REPO_KEY } from "./model";

const hub = baseSnapshot();
const legacyHub = { ...hub, hub: { ...hub.hub, caps: { ...hub.hub.caps, ledger: false } } };
const legacyAcme = reposOf(legacyHub).find((r) => r.project === "acme-api");
const canonicalAcme = reposOf(hub).find((r) => r.projectId === "acme-api");

describe("layout I: canonical projects (ledger cap)", () => {
  it("merges multi-machine locations into one canonical project row and places empty-projectId solo sessions in 「独行」", () => {
    const repos = reposOf(hub);
    expect(canonicalAcme?.key).toBe("acme-api");
    expect(canonicalAcme?.projectId).toBe("acme-api");
    expect(canonicalAcme?.machine).toBe("my-mac · dev-box");
    expect(canonicalAcme?.leaders.map((l) => l.id)).toEqual(expect.arrayContaining(["claude:l-login", "grok:l-ci", "claude:l-index"]));
    const solo = repos.at(-1);
    expect(solo?.key).toBe(SOLO_REPO_KEY);
    expect(solo?.isSolo).toBe(true);
    expect(solo?.project).toBe("独行");
    expect(solo?.solo.map((s) => s.id)).toContain("claude:s-scratch");
  });

  it("places fixed 「项目」 tab next to Smith(s), and allows 2x2 splits", () => {
    if (!canonicalAcme) throw new Error("fixture changed: no acme-api");
    expect(tabsOf(initialLayout(), canonicalAcme, true).slice(0, 2)).toEqual([SMITH_TAB, PROJECT_TAB]);
    expect(closeTab(initialLayout(PROJECT_TAB), PROJECT_TAB, PROJECT_TAB).grid).toEqual([[PROJECT_TAB]]);
    const split = splitWith(initialLayout(), PROJECT_TAB, "right");
    expect(split?.grid).toEqual([[SMITH_TAB], [PROJECT_TAB]]);

    // No live Smith: 「项目」 opens first, but the Smith tab stays first in the strip: it is where one is started.
    const noSmithRepo = { ...canonicalAcme, smith: undefined, smiths: [] };
    expect(defaultTabOf(noSmithRepo, true)).toBe(PROJECT_TAB);
    expect(tabsOf(initialLayout(PROJECT_TAB), noSmithRepo, true).slice(0, 2)).toEqual([SMITH_TAB, PROJECT_TAB]);

    // Two Smiths on different machines share one project with distinct Smith tabs.
    const s1 = canonicalAcme.smith!;
    const s2 = { ...s1, id: "codex:k-acme-dev", machine: "dev-box", startedAt: s1.startedAt + 1 };
    const multiRepo = { ...canonicalAcme, smiths: [s1, s2] };
    expect(tabsOf(initialLayout(), multiRepo, true).slice(0, 3)).toEqual([SMITH_TAB, smithTabId("codex:k-acme-dev"), PROJECT_TAB]);
  });
});

// The desktop could neither start a Smith for a project without one nor open
// one that had ended: no Smith tab, no 「派活」, and opening it found no repo.
describe("layout I: projects without a running Smith", () => {
  const noSmith = SCENARIOS["no-smith"].snapshot();
  const repos = reposOf(noSmith);
  const notes = repos.find((r) => r.projectId === "notes");
  const shop = repos.find((r) => r.projectId === "web-shop");

  it("keeps the Smith tab for a project that never had a Smith", () => {
    if (!notes) throw new Error("fixture changed: no notes");
    expect(notes.smiths).toEqual([]);
    expect(notes.lastSmith).toBeUndefined();
    expect(tabsOf(initialLayout(defaultTabOf(notes, true)), notes, true)[0]).toBe(SMITH_TAB);
  });

  it("keeps the last ended Smith, so opening it lands in its project's Smith tab", () => {
    if (!shop) throw new Error("fixture changed: no web-shop");
    expect(shop.smiths).toEqual([]);
    expect(shop.lastSmith?.id).toBe("codex:k-shop");
    expect(repoOfSession(noSmith, repos, "codex:k-shop")?.key).toBe(shop.key);
    expect(tabsOf(initialLayout(), shop, true)[0]).toBe(SMITH_TAB);
    expect(sessionState(noSmith, shop.lastSmith!)).toBe("ended");
  });

  it("drops the ended Smith once a new one runs", () => {
    const ended = noSmith.sessions.find((s) => s.id === "codex:k-shop")!;
    const fresh = { ...ended, id: "codex:k-shop-2", ended: false, startedAt: ended.startedAt + 1 };
    const again = reposOf({ ...noSmith, sessions: [...noSmith.sessions, fresh] }).find((r) => r.projectId === "web-shop");
    expect(again?.smith?.id).toBe("codex:k-shop-2");
    expect(again?.lastSmith).toBeUndefined();
  });

  it("finds an ended Smith's repo on a legacy hub too", () => {
    const legacy = { ...noSmith, hub: { ...noSmith.hub, caps: { ...noSmith.hub.caps, ledger: false } } };
    const legacyRepos = reposOf(legacy);
    const repo = repoOfSession(legacy, legacyRepos, "codex:k-shop");
    expect(repo?.project).toBe("web-shop");
    expect(repo?.lastSmith?.id).toBe("codex:k-shop");
  });
});

describe("layout I: legacy repos (without ledger cap)", () => {
  it("lists a project once per computer its Smith runs on, with that Smith's Leaders", () => {
    expect(legacyAcme?.machine).toBe("my-mac");
    expect(legacyAcme?.smith?.id).toBe("claude:k-acme");
    // grok:l-ci runs on dev-box but its Smith is on my-mac: it stays with its Smith.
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

  it("keeps a repo's key while its Smith stops, restarts, or a twin comes and goes", () => {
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
    // The first Smith ends; the twin is the only one there now and takes project@computer.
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

describe("layout I: tabs and splits", () => {
  const repo = legacyAcme;
  if (!repo) throw new Error("fixture changed: no acme-api");

  it("puts the Smith first, then the Leaders", () => {
    expect(tabsOf(initialLayout(), repo)[0]).toBe(SMITH_TAB);
    expect(tabsOf(initialLayout(), repo)).toContain("claude:l-login");
  });

  it("closing a tab hides it without touching the Leader; showing it again brings it back", () => {
    const closed = closeTab(initialLayout(), "claude:l-login");
    expect(tabsOf(closed, repo)).not.toContain("claude:l-login");
    expect(tabsOf(showTab(closed, "claude:l-login"), repo)).toContain("claude:l-login");
  });

  it("splits up to 2×2 and no further", () => {
    let l = initialLayout();
    l = splitWith(l, "claude:l-login", "right") ?? l;
    expect(l.grid).toEqual([[SMITH_TAB], ["claude:l-login"]]);
    l = splitWith(l, "grok:l-ci", "down", 0) ?? l;
    l = splitWith(l, "claude:l-index", "down", 1) ?? l;
    expect(paneCount(l)).toBe(4);
    expect(canSplit(l, "right")).toBe(false);
    expect(canSplit(l, "down", 0)).toBe(false);
    expect(splitWith(l, "claude:s-plan", "right")).toBeNull();
  });

  it("moves a tab that is already showing instead of showing it twice", () => {
    let l = splitWith(initialLayout(), "claude:l-login", "right") ?? initialLayout();
    l = splitWith(l, "claude:l-login", "down", 0) ?? l;
    expect(l.grid).toEqual([[SMITH_TAB, "claude:l-login"]]);
    expect(findPane(l, "claude:l-login")).toEqual({ col: 0, row: 1 });
  });

  it("closing a tab shown in a split removes its pane", () => {
    const l = splitWith(initialLayout(), "claude:l-login", "right");
    expect(l && paneCount(closeTab(l, "claude:l-login"))).toBe(1);
  });

  it("moves the focus between panes", () => {
    const l = splitWith(initialLayout(), "claude:l-login", "right");
    expect(l && moveFocus(l, "left").focus).toEqual({ col: 0, row: 0 });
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
  it("reads the keys table of docs/layout.md 12.5 on a Mac", () => {
    expect(keyAction(key("KeyJ", { metaKey: true }), true)).toEqual({ kind: "fire-keeper" });
    expect(keyAction(key("KeyI", { metaKey: true }), true)).toEqual({ kind: "inspector" });
    expect(keyAction(key("Digit3", { ctrlKey: true }), true)).toEqual({ kind: "tab", index: 2 });
    expect(keyAction(key("BracketRight", { ctrlKey: true, shiftKey: true }), true)).toEqual({ kind: "repo-step", by: 1 });
    expect(keyAction(key("Backslash", { metaKey: true, shiftKey: true }), true)).toEqual({ kind: "split", to: "down" });
    expect(keyAction(key("ArrowLeft", { ctrlKey: true, altKey: true }, "ArrowLeft"), true)).toEqual({ kind: "focus", to: "left" });
  });

  it("has no single-letter key, and nothing while the input method composes", () => {
    expect(keyAction(key("KeyJ"), true)).toBeNull();
    expect(keyAction(key("KeyO"), true)).toBeNull();
    expect(keyAction({ ...key("KeyJ", { metaKey: true }), isComposing: true }, true)).toBeNull();
  });

  it("uses Ctrl for ⌘ elsewhere", () => {
    expect(keyAction(key("KeyJ", { ctrlKey: true }), false)).toEqual({ kind: "fire-keeper" });
    expect(keyAction(key("KeyJ", { metaKey: true }), false)).toBeNull();
  });
});
