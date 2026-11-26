import { describe, expect, it } from "vitest";

import { permissionModeName } from "./words";

describe("permissionModeName", () => {
  it("names Claude's mode ids", () => {
    expect(permissionModeName("acceptEdits")).toBe("accept edits");
    expect(permissionModeName("dontAsk")).toBe("don't ask");
    expect(permissionModeName("bypassPermissions")).toBe("bypass permissions");
  });

  it("shows an id with no name as it is", () => {
    expect(permissionModeName("default")).toBe("default");
    expect(permissionModeName("plan")).toBe("plan");
    expect(permissionModeName("read-only")).toBe("read-only");
  });
});
