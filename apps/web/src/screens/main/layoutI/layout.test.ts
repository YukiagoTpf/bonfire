import { describe, expect, it } from "vitest";

import { baseSnapshot } from "@/dev/fixtures/base";

import { keyAction } from "./keys";
import { canSplit, closeTab, findPane, initialLayout, moveFocus, paneCount, showTab, SMITH_TAB, splitWith, tabsOf } from "./layout";
import { findRepo, repoAskCount, repoState, reposOf, sessionState } from "./model";

const hub = baseSnapshot();
const acme = reposOf(hub).find((r) => r.project === "acme-api");

describe("layout I: repos", () => {
  it("lists a project once per computer its Smith runs on, with that Smith's Leaders", () => {
    expect(acme?.machine).toBe("my-mac");
    expect(acme?.smith?.id).toBe("claude:k-acme");
    // grok:l-ci runs on dev-box but its Smith is on my-mac: it stays with its Smith.
    expect(acme?.leaders.map((l) => l.id)).toEqual(expect.arrayContaining(["claude:l-login", "grok:l-ci", "claude:l-index"]));
  });

  it("gives two Smiths of one project on one computer a repo each, with different keys", () => {
    const smith = hub.sessions.find((s) => s.id === "claude:k-acme");
    if (!smith) throw new Error("fixture changed: no claude:k-acme");
    const twin = { ...smith, id: "claude:k-acme-2", startedAt: smith.startedAt + 1 };
    const repos = reposOf({ ...hub, sessions: [...hub.sessions, twin] }).filter((r) => r.project === "acme-api" && r.machine === smith.machine);
    expect(repos.map((r) => r.smith?.id)).toEqual(["claude:k-acme", "claude:k-acme-2"]);
    expect(new Set(repos.map((r) => r.key)).size).toBe(2);
  });

  it("keeps a repo's key while its Smith stops, restarts, or a twin comes and goes", () => {
    const smith = hub.sessions.find((s) => s.id === "claude:k-acme");
    if (!smith) throw new Error("fixture changed: no claude:k-acme");
    const reposAt = (sessions: typeof hub.sessions) => reposOf({ ...hub, sessions }).filter((r) => r.project === "acme-api" && r.machine === smith.machine);
    const open = reposAt(hub.sessions)[0];
    expect(open?.key).toBe("acme-api@my-mac");
    // Stopped: the repo stays where it was, Leaders and all.
    const stopped = reposAt(hub.sessions.map((s) => (s.id === smith.id ? { ...s, ended: true } : s)));
    expect(stopped.map((r) => r.key)).toEqual([open?.key]);
    expect(stopped[0]?.leaders.map((l) => l.id)).toEqual(open?.leaders.map((l) => l.id));
    // Back with a new id.
    const back = reposAt(hub.sessions.map((s) => (s.id === smith.id ? { ...s, id: "claude:k-acme-new" } : s)));
    expect(back[0]?.key).toBe(open?.key);
  });

  it("names a second checkout by its directory and keeps that key across restarts", () => {
    const smith = hub.sessions.find((s) => s.id === "claude:k-acme");
    if (!smith) throw new Error("fixture changed: no claude:k-acme");
    const twin = { ...smith, id: "claude:k-acme-2", cwd: "/home/me/acme-api-hotfix/", startedAt: smith.startedAt + 1 };
    const pick = (sessions: typeof hub.sessions) => reposOf({ ...hub, sessions }).filter((r) => r.project === "acme-api" && r.machine === smith.machine);
    const both = pick([...hub.sessions, twin]);
    expect(both.map((r) => r.where)).toEqual(["#1", "acme-api-hotfix"]);
    const restarted = pick([...hub.sessions, { ...twin, id: "claude:k-acme-3" }]);
    expect(restarted[1]?.key).toBe(both[1]?.key);
    // Alone again: no name added.
    expect(pick(hub.sessions)[0]?.where).toBeUndefined();
  });

  it("finds an open repo again after its key moved", () => {
    const smith = hub.sessions.find((s) => s.id === "claude:k-acme");
    if (!smith) throw new Error("fixture changed: no claude:k-acme");
    const twin = { ...smith, id: "claude:k-acme-2", startedAt: smith.startedAt + 1 };
    const twinKey = reposOf({ ...hub, sessions: [...hub.sessions, twin] })[1]?.key;
    // The first Smith ends; the twin is the only one there now and takes project@computer.
    const repos = reposOf({ ...hub, sessions: [...hub.sessions.map((s) => (s.id === smith.id ? { ...s, ended: true } : s)), twin] });
    expect(findRepo(repos, twinKey)?.smith?.id).toBe("claude:k-acme-2");
    expect(findRepo(repos, "nowhere@my-mac")).toBeUndefined();
  });

  it("rolls a Worker's question up to its Leader and the repo", () => {
    const login = hub.sessions.find((s) => s.id === "claude:l-login");
    expect(login?.attention).toBe("working");
    expect(login && sessionState(hub, login)).toBe("asks");
    expect(login && sessionState(hub, login, true)).toBe("working");
    expect(acme && repoState(hub, acme)).toBe("asks");
    expect(acme && repoAskCount(hub, acme)).toBeGreaterThanOrEqual(3);
  });
});

describe("layout I: tabs and splits", () => {
  const repo = acme;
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
