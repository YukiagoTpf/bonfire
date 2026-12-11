// @vitest-environment jsdom
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import type { TurnView } from "@/model/types";

import { ChatTimeline } from "./ChatTimeline";
import { Timeline } from "./Timeline";

const tools = (id: string) => ({
  kind: "tools" as const,
  id,
  calls: [{ id: `${id}-c`, kind: "run" as const, summary: "npm test" }],
});

const turn = (id: string, cause: TurnView["cause"], extra: Partial<TurnView> = {}): TurnView => ({
  id,
  cause,
  prompt: `${id} 的问题`,
  startedAt: 1_000,
  endedAt: 61_000,
  state: "done",
  blocks: [
    { kind: "thinking", id: `${id}-think`, text: `${id} 想了想`, seconds: 3 },
    tools(`${id}-tools`),
    { kind: "text", id: `${id}-between`, text: `${id} 中间的话` },
    tools(`${id}-tools2`),
    { kind: "text", id: `${id}-final`, text: `${id} 的回答` },
  ],
  ...extra,
});

/** What a reader sees: the document without closed (hidden) panels. */
function visible(turns: TurnView[], live = false): Document {
  const html = renderToStaticMarkup(<Timeline turns={turns} live={live} now={100_000} onRespond={async () => {}} />);
  const doc = new DOMParser().parseFromString(html, "text/html");
  for (const el of doc.querySelectorAll("[hidden], style")) el.remove();
  return doc;
}

function render(turns: TurnView[], live = false): string {
  return visible(turns, live).body.textContent ?? "";
}

// docs/layout.md 11.3: earlier turns are never folded; only a finished turn's steps fold into 已处理.
describe("Timeline shows every turn", () => {
  it("keeps every earlier question and reply visible, with no per-thing grouping", () => {
    const doc = visible([turn("a", "you"), turn("b", "background"), turn("c", "you"), turn("d", "continue"), turn("e", "you")]);
    const shown = [...doc.querySelectorAll("article")].map((a) => a.textContent ?? "");
    expect(shown).toHaveLength(5);
    ["a", "b", "c", "d", "e"].forEach((id, i) => {
      expect(shown[i]).toContain(`${id} 的问题`);
      expect(shown[i]).toContain(`${id} 的回答`);
    });
    expect(doc.body.textContent).not.toContain("还有");
  });

  it("folds a finished turn's thinking, tools and in-between prose into one 已处理 line", () => {
    const html = render([turn("a", "you"), turn("b", "you")]);
    expect(html.match(/已处理/gu)?.length).toBe(2);
    expect(html).not.toContain("a 中间的话");
    expect(html).not.toContain("a 想了想");
    expect(html).toContain("a 的回答");
  });

  it("shows the final reply when a notice and an empty files block follow it", () => {
    const sample = turn("a", "you");
    sample.blocks.push(
      { kind: "notice", id: "task", tone: "info", text: "后台检查已完成" },
      { kind: "files", id: "empty", files: [] },
    );
    const shown = visible([sample]);
    expect(shown.querySelector("button[aria-expanded=false]")?.textContent).toContain("已处理");
    expect(shown.body.textContent).toContain("a 的回答");
    expect(shown.body.textContent).toContain("后台检查已完成");
    expect(shown.body.textContent).not.toContain("a 中间的话");
  });

  it("shows the running turn live, unfolded", () => {
    const running = turn("r", "you", { state: "running", endedAt: undefined });
    const html = render([turn("a", "you"), running], true);
    expect(html.match(/已处理/gu)?.length).toBe(1);
    expect(html).toContain("r 中间的话");
    expect(html).toContain("r 的回答");
  });
});

const stale = () => turn("old", "you", { state: "running", endedAt: undefined });
const fresh = () => turn("new", "you", { state: "running", endedAt: undefined, startedAt: 50_000 });

// design-system 6: one live line per conversation, at the newest running turn, even when an older turn never got its end.
describe("only the newest running turn is live", () => {
  it("Timeline draws one live line, in the last running turn", () => {
    const doc = visible([stale(), fresh()], true);
    const lines = doc.querySelectorAll('[data-thinking-line="live"]');
    expect(lines).toHaveLength(1);
    const articles = [...doc.querySelectorAll("article")];
    expect(articles.at(-1)?.querySelector('[data-thinking-line="live"]')).not.toBeNull();
  });

  it("ChatTimeline draws one live line, in the last running turn", () => {
    const html = renderToStaticMarkup(
      <ChatTimeline turns={[stale(), fresh()]} live now={100_000} onRespond={async () => {}} />,
    );
    const doc = new DOMParser().parseFromString(html, "text/html");
    expect(doc.querySelectorAll('[data-thinking-line="live"]')).toHaveLength(1);
    const items = [...doc.querySelectorAll("li")];
    expect(items.at(-1)?.querySelector('[data-thinking-line="live"]')).not.toBeNull();
  });

  it("no live line when the agent is not working", () => {
    const doc = visible([stale(), fresh()], false);
    expect(doc.querySelectorAll('[data-thinking-line="live"]')).toHaveLength(0);
  });
});
