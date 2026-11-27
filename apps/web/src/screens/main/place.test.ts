import { describe, expect, it } from "vitest";

import { reportedPlace } from "./place";

// docs/layout.md 12.2: the place goes along when the window crosses a breakpoint.
describe("reportedPlace", () => {
  it("keeps a session the form was given but does not show", () => {
    expect(reportedPlace({ page: "fire-keeper" }, "claude:l-login")).toEqual({ page: "fire-keeper", session: "claude:l-login" });
  });
  it("takes the form's own session first", () => {
    expect(reportedPlace({ page: "agents", session: "grok:l-ci" }, "claude:l-login")).toEqual({ page: "agents", session: "grok:l-ci" });
  });
});
