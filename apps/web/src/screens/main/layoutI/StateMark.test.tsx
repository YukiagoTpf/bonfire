import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { LeaderStatusLine } from "../../cards/LeaderStatusLine";
import { StateMark } from "./StateMark";

// How states look (docs/layout.md 12.1): the red ring means 要你回答 and
// nothing else; an error is the danger triangle (ui-guidelines 5.10); the
// working dot is amber and still (4.3, 9.1).

const mark = (state: Parameters<typeof StateMark>[0]["state"]) => renderToStaticMarkup(<StateMark state={state} />);

describe("StateMark", () => {
  it("draws an error as the danger triangle, never as a dot or a 「!」", () => {
    const html = mark("error");
    expect(html).toContain("text-danger");
    expect(html).toContain("<svg");
    expect(html).not.toContain("rounded-full");
    expect(html).not.toContain("!");
  });

  it("keeps red for 要你回答 only, as a ring: a shape of its own, not one more filled dot (4.3)", () => {
    const html = mark("asks");
    expect(html).toContain("border-needs");
    expect(html).not.toMatch(/bg-needs|bg-waiting|bg-ember|bg-working|bg-ink/u);
    for (const state of ["error", "working", "unseen", "idle", "ended"] as const) expect(mark(state)).not.toMatch(/(bg|border)-(needs|waiting)/u);
  });

  it("draws work as a still amber dot", () => {
    const html = mark("working");
    expect(html).toContain("bg-ember");
    expect(html).not.toMatch(/animate-|bg-new/u);
  });

  it("says every mark's words on hover (a tooltip; the row's label says them to screen readers)", () => {
    for (const state of ["asks", "error", "working", "unseen", "ended"] as const) expect(mark(state)).toContain("data-base-ui-tooltip-trigger");
  });

  it("gives every mark the same slot, so names line up", () => {
    for (const state of ["asks", "error", "working", "unseen", "idle", "ended"] as const) expect(mark(state)).toContain("size-4");
  });
});

describe("LeaderStatusLine", () => {
  it("puts the danger triangle before failed Workers", () => {
    const html = renderToStaticMarkup(<LeaderStatusLine status={{ doing: "", time: { text: "5 分钟" }, workers: { total: 2, failed: 1 } }} parts={["workers"]} />);
    expect(html).toMatch(/text-danger[^>]*><svg/u);
    expect(html).toContain("1 错");
  });
});
