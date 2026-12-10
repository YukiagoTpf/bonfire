import { describe, expect, it } from "vitest";

import { GALLERY } from "./gallery/registry";
import { readReviewQuery, REVIEW_SECTIONS } from "./gallery/ReviewIndex";
import { frameHref, galleryHref, parseDevRoute, reviewHref } from "./routes";

describe("dev/preview/review routing", () => {
  it("parses pathname routes for preview and dev builds", () => {
    expect(parseDevRoute("/dev/review", "?theme=dark", "")).toEqual({ kind: "review", search: "?theme=dark" });
    expect(parseDevRoute("/dev/gallery/motion/all", "?width=360", "")).toEqual({
      kind: "gallery",
      screen: "motion",
      state: "all",
      search: "?width=360",
    });
    expect(parseDevRoute("/dev/frame/motion/reduced", "?theme=dark", "")).toEqual({
      kind: "frame",
      screen: "motion",
      state: "reduced",
      search: "?theme=dark",
    });
    expect(parseDevRoute("/app", "", "", { dev: true })).toEqual({ kind: "app" });
    expect(parseDevRoute("/app", "", "", { dev: false })).toEqual({
      kind: "gallery",
      screen: "main",
      state: "default",
      search: "",
    });
  });

  it("parses hash routes and defaults static review builds at any sub-path to the review index", () => {
    expect(parseDevRoute("/nested/ui-review/", "", "", { reviewBuild: true })).toEqual({
      kind: "review",
      search: "",
    });
    expect(parseDevRoute("/nested/ui-review/index.html", "", "#/review?theme=dark&widths=402,816", { reviewBuild: true })).toEqual({
      kind: "review",
      search: "?theme=dark&widths=402,816",
    });
    expect(parseDevRoute("/nested/ui-review/", "", "#/gallery/motion/all?theme=dark", { reviewBuild: true })).toEqual({
      kind: "gallery",
      screen: "motion",
      state: "all",
      search: "?theme=dark",
    });
    expect(parseDevRoute("/nested/ui-review/", "", "#/frame/main/default?theme=light&text=100", { reviewBuild: true })).toEqual({
      kind: "frame",
      screen: "main",
      state: "default",
      search: "?theme=light&text=100",
    });
  });

  it("builds pathname URLs in preview mode and sub-path-safe hash URLs in review mode", () => {
    expect(reviewHref("theme=dark", false)).toBe("/dev/review?theme=dark");
    expect(galleryHref("motion", "all", "theme=light", false)).toBe("/dev/gallery/motion/all?theme=light");
    expect(frameHref("motion", "all", "theme=light", false, "/dev/review")).toBe("/dev/frame/motion/all?theme=light");

    expect(reviewHref("theme=dark", true)).toBe("#/review?theme=dark");
    expect(galleryHref("motion", "all", "theme=light", true)).toBe("#/gallery/motion/all?theme=light");
    expect(frameHref("motion", "all", "theme=light", true, "/team/review/")).toBe("/team/review/#/frame/motion/all?theme=light");
    expect(frameHref("motion", "all", "theme=light", true, "/team/review/index.html")).toBe(
      "/team/review/index.html#/frame/motion/all?theme=light",
    );
  });

  it("parses review query parameters with safe defaults and validates every curated section target", () => {
    expect(readReviewQuery("")).toEqual({
      theme: "light",
      screen: "main",
      state: "default",
      widths: ["402", "816", "1440"],
    });
    expect(readReviewQuery("?theme=dark&screen=motion&state=all&widths=402,1440")).toEqual({
      theme: "dark",
      screen: "motion",
      state: "all",
      widths: ["402", "1440"],
    });
    expect(readReviewQuery("?screen=unknown&state=nope&widths=999")).toEqual({
      theme: "light",
      screen: "main",
      state: "default",
      widths: ["402", "816", "1440"],
    });

    expect(REVIEW_SECTIONS.map((s) => s.id)).toEqual(["controls", "agent", "cards", "start", "pages", "render", "desktop", "android", "motion"]);
    for (const section of REVIEW_SECTIONS) {
      expect(section.items.length).toBeGreaterThan(0);
      for (const item of section.items) {
        expect(GALLERY[item.screen]?.states[item.state], `${item.screen}/${item.state}`).toBeDefined();
      }
    }
  });

  it("registers all Agent Components states in the gallery and review index", () => {
    const states = ["work", "team", "activity", "decisions", "live"];
    expect(Object.keys(GALLERY.agent?.states ?? {})).toEqual(states);
    expect(REVIEW_SECTIONS.find((s) => s.id === "agent")?.items.map((item) => item.state)).toEqual(states);
    for (const state of states) expect(readReviewQuery(`?screen=agent&state=${state}`)).toMatchObject({ screen: "agent", state });
  });

  it("registers all render fixtures in the gallery and in the review index", () => {
    const states = ["claude", "codex", "pi", "agy", "grok", "elements", "streaming-claude", "streaming-codex", "gaps"];
    expect(Object.keys(GALLERY.render?.states ?? {})).toEqual(states);
    expect(REVIEW_SECTIONS.find((s) => s.id === "render")?.items.map((item) => [item.screen, item.state]))
      .toEqual(states.map((state) => ["render", state]));
    for (const state of states) {
      expect(readReviewQuery(`?screen=render&state=${state}`)).toMatchObject({ screen: "render", state });
      const url = new URL(frameHref("render", state, "theme=dark", false), "https://example.com");
      expect(parseDevRoute(url.pathname, url.search, url.hash)).toEqual({
        kind: "frame", screen: "render", state, search: "?theme=dark",
      });
    }
  });

  it("exposes all Android previews in the gallery and static review", () => {
    const states = ["pairing", "settings", "update"];
    expect(Object.keys(GALLERY.android?.states ?? {})).toEqual(states);
    expect(REVIEW_SECTIONS.find((section) => section.id === "android")?.items.map((item) => item.state)).toEqual(states);
    for (const state of states) expect(readReviewQuery(`?screen=android&state=${state}`)).toMatchObject({ screen: "android", state });
  });

  it("exposes all start-page and worktree previews in the gallery and static review", () => {
    const startStates = ["leader-worktree", "session", "pick-project", "leader-running", "starting"];
    expect(Object.keys(GALLERY.start?.states ?? {})).toEqual(startStates);
    expect(
      REVIEW_SECTIONS.find((section) => section.id === "start")?.items.map((item) => `${item.screen}/${item.state}`),
    ).toEqual([
      ...startStates.map((state) => `start/${state}`),
      "session/worktree-ask",
      "session/worktree-delete-confirm",
    ]);
    for (const state of startStates) expect(readReviewQuery(`?screen=start&state=${state}`)).toMatchObject({ screen: "start", state });
    expect(readReviewQuery("?screen=session&state=worktree-ask")).toMatchObject({ screen: "session", state: "worktree-ask" });
    expect(readReviewQuery("?screen=session&state=worktree-delete-confirm")).toMatchObject({ screen: "session", state: "worktree-delete-confirm" });
  });
});
