import { describe, expect, it } from "vitest";

import { scopesOffered } from "./permission";
import type { InteractionView } from "./types";

type Permission = Extract<InteractionView, { kind: "permission" }>;
const base: Permission = { kind: "permission", id: "p", tool: "shell", summary: "npm test", scopes: ["once", "session", "always"], alwaysNote: "以 npm 开头的命令", state: "pending" };

// ui-guidelines 6.4
describe("scopesOffered", () => {
  it("offers once first, then what the agent allows", () => {
    expect(scopesOffered(base).map((s) => s.scope)).toEqual(["once", "session", "always"]);
    expect(scopesOffered({ ...base, scopes: ["once"] }).map((s) => s.scope)).toEqual(["once"]);
  });
  it("never 以后都允许 for a destructive action", () => {
    expect(scopesOffered({ ...base, destructive: true }).map((s) => s.scope)).toEqual(["once", "session"]);
  });
  it("marks allowing for good with its note and the warning colour", () => {
    expect(scopesOffered(base).at(-1)).toEqual({ scope: "always", detail: "以 npm 开头的命令", warning: true });
  });
});
