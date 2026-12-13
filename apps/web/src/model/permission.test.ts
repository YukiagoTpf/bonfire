import { describe, expect, it } from "vitest";

import { allowNeedsConfirm, destructiveConfirm, destructiveLine, scopesOffered } from "./permission";
import type { InteractionView } from "./types";

type Permission = Extract<InteractionView, { kind: "permission" }>;
const base: Permission = { kind: "permission", id: "p", tool: "shell", summary: "npm test", scopes: ["once", "session", "always"], alwaysNote: "以 npm 开头的命令", state: "pending" };

// ui-guidelines 6.4
describe("scopesOffered", () => {
  it("offers once first, then what the agent allows", () => {
    expect(scopesOffered(base).map((s) => s.scope)).toEqual(["once", "session", "always"]);
    expect(scopesOffered({ ...base, scopes: ["once"] }).map((s) => s.scope)).toEqual(["once"]);
  });
  it("only 允许这一次 for a destructive action", () => {
    expect(scopesOffered({ ...base, destructive: true }).map((s) => s.scope)).toEqual(["once"]);
    expect(scopesOffered({ ...base, destructive: true, scopes: ["session", "always"] })).toEqual([]);
  });
  it("marks allowing for good with its note and the warning colour", () => {
    expect(scopesOffered(base).at(-1)).toEqual({ scope: "always", detail: "以 npm 开头的命令", warning: true });
  });
});

describe("review fixes", () => {
  // H2: a runtime card may not allow just this once; it offers only what it has.
  it("offers only the scopes the card has, once included", () => {
    expect(scopesOffered({ ...base, scopes: ["session"] }).map((s) => s.scope)).toEqual(["session"]);
    expect(scopesOffered({ ...base, scopes: [] })).toEqual([]);
  });
  // L5: allowing what cannot be undone takes a yes first, as on iOS (6.1, 6.4).
  it("asks before allowing what cannot be undone", () => {
    expect(allowNeedsConfirm({ ...base, destructive: true })).toBe(true);
    expect(allowNeedsConfirm(base)).toBe(false);
  });
});

describe("destructiveLine", () => {
  it("says why when the daemon does, without extra filler", () => {
    expect(destructiveLine("会递归或强制删除文件")).toBe("改不回来：会递归或强制删除文件");
    expect(destructiveLine("  会删除表 sessions_legacy  ")).toBe("改不回来：会删除表 sessions_legacy");
    expect(destructiveLine()).toBe("改不回来");
    expect(destructiveLine("   ")).toBe("改不回来");
  });
});

describe("destructiveConfirm", () => {
  it("names the command the daemon found, else the summary", () => {
    expect(destructiveConfirm({ ...base, summary: "cd out", destructive: true, destructiveReason: "「rm -rf out」会递归或强制删除文件" })).toBe(
      "「rm -rf out」会递归或强制删除文件，做了就改不回来。",
    );
    expect(destructiveConfirm({ ...base, destructive: true })).toBe("「npm test」做了就改不回来。");
  });
});
