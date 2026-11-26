import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { SwipeDeck, useDeckPaneVisible } from "./SwipeDeck";

function Seen({ name }: { name: string }) {
  return <span>{`${name}:${useDeckPaneVisible() ? "shown" : "hidden"}`}</span>;
}

const sections = (html: string) => [...html.matchAll(/<section([^>]*)>/gu)].map((m) => m[1] ?? "");

describe("SwipeDeck", () => {
  it("keeps both pages mounted; the hidden one is inert and aria-hidden", () => {
    const closed = renderToStaticMarkup(<SwipeDeck main={<Seen name="main" />} aside={<Seen name="aside" />} shortcut={false} />);
    expect(closed).toContain("main:shown");
    expect(closed).toContain("aside:hidden");
    const [mainAttrs, asideAttrs] = sections(closed);
    expect(mainAttrs).not.toContain("inert");
    expect(asideAttrs).toContain("inert");
    expect(asideAttrs).toContain('aria-hidden="true"');

    const open = renderToStaticMarkup(<SwipeDeck open main={<Seen name="main" />} aside={<Seen name="aside" />} shortcut={false} />);
    expect(open).toContain("main:hidden");
    expect(open).toContain("aside:shown");
    const [mainOpen, asideOpen] = sections(open);
    expect(mainOpen).toContain("inert");
    expect(asideOpen).not.toContain("inert");
  });

  it("as a drawer the page stays usable while the aside shows", () => {
    const html = renderToStaticMarkup(<SwipeDeck mode="drawer" open main={<Seen name="main" />} aside={<Seen name="aside" />} shortcut={false} />);
    expect(html).toContain("main:shown");
    expect(html).toContain("aside:shown");
    expect(sections(html)[0]).not.toContain("inert");
  });
});
