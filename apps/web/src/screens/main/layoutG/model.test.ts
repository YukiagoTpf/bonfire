import { describe, expect, it } from "vitest";

import { baseSnapshot } from "@/dev/fixtures/base";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { keeperHome } from "@/model/selectors";

import { elsewhere, pageOf, repoPages } from "./model";

describe("repoPages", () => {
  it("gives each Keeper a page, in a fixed order, and puts every 等你 on exactly one", () => {
    const snap = baseSnapshot();
    const pages = repoPages(snap);
    expect(pages.map((p) => p.project)).toEqual(["acme-api", "notes", "web-shop"]);
    const placed = pages.flatMap((p) => p.waiting.map((s) => s.id)).sort();
    expect(placed).toEqual(keeperHome(snap).waiting.map((s) => s.id).sort());
  });

  it("lists a waiting Leader under 等你, not again under Leaders (ui-guidelines 0.4)", () => {
    const acme = repoPages(baseSnapshot()).find((p) => p.project === "acme-api");
    const waiting = new Set(acme?.waiting.map((s) => s.id));
    expect(acme?.leaders.some((l) => waiting.has(l.id))).toBe(false);
    expect(acme?.leaders.every((l) => l.role === "leader")).toBe(true);
  });

  it("keeps twelve repos apart in the many scenario", () => {
    const pages = repoPages(SCENARIOS.many.snapshot());
    expect(pages).toHaveLength(12);
    expect(new Set(pages.map((p) => p.key)).size).toBe(12);
  });
});

describe("elsewhere", () => {
  it("counts what waits on other pages and finds the next one, wrapping round", () => {
    const pages = repoPages(baseSnapshot());
    const counts = pages.map((p) => p.waiting.length);
    const total = counts.reduce((a, b) => a + b, 0);
    for (let i = 0; i < pages.length; i++) {
      const other = elsewhere(pages, i);
      expect(other.count).toBe(total - (counts[i] ?? 0));
      if (other.next !== undefined) {
        expect(other.next).not.toBe(i);
        expect(counts[other.next]).toBeGreaterThan(0);
      }
    }
  });

  it("has nothing to jump to when nothing waits", () => {
    const pages = repoPages(SCENARIOS.calm.snapshot());
    expect(elsewhere(pages, 0)).toEqual({ count: 0, next: undefined });
  });
});

describe("pageOf", () => {
  it("finds a Leader on its Keeper's page and a solo session on its project's", () => {
    const snap = baseSnapshot();
    const pages = repoPages(snap);
    const leader = snap.sessions.find((s) => s.id === "agy:l-checkout");
    const solo = snap.sessions.find((s) => s.id === "pi:s-notes");
    expect(pages[pageOf(pages, leader)]?.project).toBe("web-shop");
    expect(pages[pageOf(pages, solo)]?.project).toBe("notes");
    expect(pageOf(pages, undefined)).toBe(-1);
  });
});
