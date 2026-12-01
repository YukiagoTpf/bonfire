import { describe, expect, it } from "vitest";

import { mentionIn, withTarget } from "../screens/session/ChatExtras";
import { chatItems, dayLabel, doingNow, isWide, toolLine } from "./chat";
import type { ProcessBlock } from "./process";
import type { TurnView } from "./types";

const NOW = new Date(2026, 10, 24, 14, 30).getTime();
const at = (day: number, h: number, m: number) => new Date(2026, 10, day, h, m).getTime();

function turn(id: string, startedAt: number, blocks: TurnView["blocks"] = [], extra: Partial<TurnView> = {}): TurnView {
  return { id, cause: "you", prompt: `prompt ${id}`, startedAt, endedAt: startedAt + 60_000, state: "done", blocks, ...extra };
}

describe("dayLabel", () => {
  it("says today, yesterday, then the date and weekday", () => {
    expect(dayLabel(at(24, 9, 0), NOW)).toBe("今天");
    expect(dayLabel(at(23, 23, 59), NOW)).toBe("昨天");
    expect(dayLabel(at(21, 10, 0), NOW)).toBe("11/21 周六");
  });
});

describe("chatItems", () => {
  it("puts a day line at each new day and a time line after 15 minutes", () => {
    const items = chatItems([turn("a", at(23, 10, 0)), turn("b", at(24, 9, 0)), turn("c", at(24, 9, 10)), turn("d", at(24, 9, 40))], NOW);
    expect(items.filter((i) => i.kind === "line").map((i) => (i.kind === "line" ? i.text : ""))).toEqual(["昨天", "今天", "09:40"]);
  });

  it("drops thinking, sends tools to the tool line, keeps words and cards in order", () => {
    const [, , reply] = chatItems(
      [
        turn("a", at(24, 9, 0), [
          { kind: "thinking", id: "th", text: "…", seconds: 1 },
          { kind: "tools", id: "tl", calls: [{ id: "r", kind: "read", summary: "notes.md" }] },
          { kind: "text", id: "t1", text: "写好了：" },
          { kind: "handoff", id: "h", project: "acme-api", machine: "my-mac", text: "做这个" },
        ]),
      ],
      NOW,
    );
    expect(reply?.kind).toBe("reply");
    if (reply?.kind !== "reply") return;
    expect(reply.parts.map((p) => p.kind)).toEqual(["bubble", "card"]);
    expect(reply.steps).toHaveLength(1);
  });

  it("marks an interrupted reply with when it stopped", () => {
    const [, , reply] = chatItems([turn("a", at(24, 9, 0), [], { state: "interrupted", endedAt: at(24, 9, 2) })], NOW);
    expect(reply?.kind === "reply" && reply.interruptedAt).toBe(at(24, 9, 2));
  });

  it("interleaves hub handoffs into the timeline ordered by createdAt", () => {
    const items = chatItems(
      [turn("t1", at(24, 9, 0)), turn("t2", at(24, 9, 25))],
      NOW,
      [
        { id: "h-early", projectId: "p1", text: "first", state: "sent", createdAt: at(24, 9, 5) },
        { id: "h-late", projectId: "p1", text: "second", state: "draft", createdAt: at(24, 9, 30) },
      ],
    );
    const seq = items.filter((i) => i.kind !== "line").map((i) => (i.kind === "handoff" ? `handoff:${i.handoff.id}` : `${i.kind}:${i.id}`));
    expect(seq).toEqual(["you:you-t1", "reply:reply-t1", "handoff:h-early", "you:you-t2", "reply:reply-t2", "handoff:h-late"]);
  });
});

describe("isWide", () => {
  it("widens for code, tables and images, not for plain words", () => {
    expect(isWide("看这个：\n\n```ts\nconst a = 1;\n```")).toBe(true);
    expect(isWide("| a | b |\n| --- | --- |\n| 1 | 2 |")).toBe(true);
    expect(isWide("![图](https://example.com/a.png)")).toBe(true);
    expect(isWide("记下了，`async` 那条也放进去了。")).toBe(false);
  });
});

const tools = (...kinds: Array<[string, boolean?]>): ProcessBlock[] => [
  { kind: "tools", id: "t", calls: kinds.map(([kind, failed], i) => ({ id: `c${i}`, kind: kind as never, summary: "x", failed })) },
];

describe("toolLine", () => {

  it("uses the finished-turn fold words shared with Timeline", () => {
    expect(toolLine(tools(["read"], ["read"], ["read"], ["edit"]))).toEqual({
      header: "已处理",
      parts: ["查看 3 个文件", "修改 1 个文件"],
      text: "已处理 · 查看 3 个文件 · 修改 1 个文件",
      failed: 0,
    });
    expect(toolLine(tools(["read"], ["edit"], ["web"], ["search"], ["search"]), 130_000)?.text).toBe(
      "已处理 2 分 10 秒 · 查看 1 个文件 · 修改 1 个文件 · 查 1 个网页 · 搜索 2 次",
    );
  });

  it("counts failed steps and is absent without tools", () => {
    expect(toolLine(tools(["web", true], ["read"]))?.failed).toBe(1);
    expect(toolLine([{ kind: "thinking", id: "th", text: "…", seconds: 1 }])).toBeUndefined();
  });
});

describe("doingNow", () => {
  it("says thinking, a running step, then writing", () => {
    expect(doingNow(turn("a", NOW, [{ kind: "thinking", id: "th", text: "…", seconds: 1, streaming: true }])).text).toBe("在想");
    expect(doingNow(turn("a", NOW, [{ kind: "tools", id: "t", calls: [{ id: "c", kind: "read", summary: "x", running: true, startedAt: NOW }] }]))).toEqual({ text: "在查", since: NOW });
    expect(doingNow(turn("a", NOW, [{ kind: "text", id: "t", text: "三个", streaming: true }])).text).toBe("正在写");
  });
});

describe("the chat's input", () => {
  it("finds a mention being typed at the end", () => {
    expect(mentionIn("交给 @acm")).toBe("acm");
    expect(mentionIn("@")).toBe("");
    expect(mentionIn("mail@example.com")).toBeNull();
    expect(mentionIn("没有")).toBeNull();
  });

  it("says where a message is handed", () => {
    expect(withTarget("加「记住我」", "acme-api")).toBe("交给 acme-api：加「记住我」");
    expect(withTarget("随手记", null)).toBe("随手记");
  });
});
