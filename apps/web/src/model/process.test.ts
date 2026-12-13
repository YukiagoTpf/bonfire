import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

import {
  batchToolCalls,
  blocksToRhythm,
  mergeAdjacentTools,
  processSummary,
  relativeToCwd,
  splitFinishedTurn,
  stepTime,
  turnFileEdits,
} from "./process";
import type { Block, ToolCall } from "./types";

const text = (id: string): Block => ({ kind: "text", id, text: id });
const thinking = (id: string, seconds: number): Block => ({ kind: "thinking", id, text: "先排查", seconds });
const files = (id: string): Block => ({
  kind: "files",
  id,
  files: [{ id: `f-${id}`, name: "out.png", mime: "image/png" }],
});

describe("batchToolCalls", () => {
  it("batches consecutive explore, run, and edit calls when 2+ and leaves singletons and mixed other tools alone", () => {
    const calls: ToolCall[] = [
      { id: "r1", kind: "read", summary: "a.ts" },
      { id: "r2", kind: "read", summary: "b.ts" },
      { id: "r3", kind: "read", summary: "c.ts" },
      { id: "r4", kind: "read", summary: "d.ts" },
      { id: "s1", kind: "search", summary: "foo" },
      { id: "s2", kind: "search", summary: "bar" },
      { id: "t1", kind: "tasks", summary: "更新待办" },
      { id: "o1", kind: "other", summary: "mcp_a" },
      { id: "o2", kind: "other", summary: "mcp_b" },
      { id: "c1", kind: "run", summary: "npm test" },
      { id: "c2", kind: "run", summary: "npm run lint" },
      { id: "c3", kind: "run", summary: "npm run build" },
      { id: "e1", kind: "edit", summary: "a.ts", added: 5, removed: 2 },
      { id: "e2", kind: "edit", summary: "b.ts", added: 3, removed: 1 },
      { id: "r5", kind: "read", summary: "solo.ts" },
    ];
    const groups = batchToolCalls(calls);
    expect(groups.map((g) => (g.kind === "batch" ? `B(${g.family}:${g.label})` : `S(${g.call.id})`))).toEqual([
      "B(explore:查看了 4 个文件，搜索 2 次)",
      "S(t1)",
      "S(o1)",
      "S(o2)",
      "B(run:运行了 3 条命令)",
      "B(edit:修改了 2 个文件)",
      "S(r5)",
    ]);
    const editBatch = groups[5];
    expect(editBatch?.kind === "batch" && { added: editBatch.added, removed: editBatch.removed }).toEqual({ added: 8, removed: 3 });
  });

  it("formats standalone search, web, and combined explore batches cleanly and deduplicates repeated edit paths", () => {
    const webOnly = batchToolCalls([
      { id: "w1", kind: "web", summary: "https://a.example" },
      { id: "w2", kind: "web", summary: "https://b.example" },
    ]);
    expect(webOnly.map((g) => (g.kind === "batch" ? g.label : g.call.id))).toEqual(["查了 2 个网页"]);

    const searchOnly = batchToolCalls([
      { id: "s1", kind: "search", summary: "q1" },
      { id: "s2", kind: "search", summary: "q2" },
    ]);
    expect(searchOnly.map((g) => (g.kind === "batch" ? g.label : g.call.id))).toEqual(["搜索了 2 次"]);

    const webAndSearch = batchToolCalls([
      { id: "w1", kind: "web", summary: "https://a.example" },
      { id: "s1", kind: "search", summary: "q1" },
    ]);
    expect(webAndSearch.map((g) => (g.kind === "batch" ? g.label : g.call.id))).toEqual(["搜索了 1 次，查了 1 个网页"]);

    const sameFileEdits = batchToolCalls([
      { id: "e1", kind: "edit", summary: "src/app.ts", added: 2, removed: 0 },
      { id: "e2", kind: "edit", summary: "src/app.ts", added: 4, removed: 1 },
    ]);
    expect(sameFileEdits[0]?.kind === "batch" && sameFileEdits[0].label).toBe("修改了 1 个文件");
  });
});

describe("relativeToCwd", () => {
  it("strips cwd cleanly including trailing slashes and returns dot for exact match", () => {
    expect(relativeToCwd("/home/me/acme-api/internal/session/store.go", "/home/me/acme-api")).toBe("internal/session/store.go");
    expect(relativeToCwd("/home/me/acme-api/internal/session/store.go", "/home/me/acme-api/")).toBe("internal/session/store.go");
    expect(relativeToCwd("/home/me/acme-api/internal/session/store.go", "/home/me/acme-api///")).toBe("internal/session/store.go");
    expect(relativeToCwd("/home/me/acme-api", "/home/me/acme-api")).toBe(".");
    expect(relativeToCwd("/home/me/acme-api/", "/home/me/acme-api")).toBe(".");
    expect(relativeToCwd("/home/me/acme-api", "/home/me/acme-api/")).toBe(".");
    expect(relativeToCwd("/etc/hosts", "/")).toBe("etc/hosts");
    expect(relativeToCwd("/", "/")).toBe(".");
  });

  it("handles Windows backslashes, mixed separators, and drive case", () => {
    expect(relativeToCwd("C:\\Users\\me\\acme-api\\internal\\store.go", "C:\\Users\\me\\acme-api")).toBe("internal/store.go");
    expect(relativeToCwd("C:\\Users\\me\\acme-api\\internal\\store.go", "C:\\Users\\me\\acme-api\\")).toBe("internal/store.go");
    expect(relativeToCwd("c:/Users/me/acme-api/src/index.ts", "C:\\Users\\me\\acme-api")).toBe("src/index.ts");
    expect(relativeToCwd("C:\\Users\\me\\acme-api", "c:\\users\\me\\acme-api\\")).toBe(".");
    expect(relativeToCwd("D:\\code\\main.go", "D:\\")).toBe("code/main.go");
    expect(relativeToCwd("D:\\", "D:\\")).toBe(".");
  });

  it("never strips sibling prefixes, non-paths, or when cwd is absent", () => {
    expect(relativeToCwd("/home/me/acme-api2/foo.go", "/home/me/acme-api")).toBe("/home/me/acme-api2/foo.go");
    expect(relativeToCwd("C:\\Users\\me\\acme-api2\\foo.go", "C:\\Users\\me\\acme-api")).toBe("C:\\Users\\me\\acme-api2\\foo.go");
    expect(relativeToCwd("sed -n '1,100p' /home/me/acme-api/store.go", "/home/me/acme-api")).toBe(
      "sed -n '1,100p' /home/me/acme-api/store.go",
    );
    expect(relativeToCwd("go test ./...", "/home/me/acme-api")).toBe("go test ./...");
    expect(relativeToCwd("/home/me/acme-api/a.go", undefined)).toBe("/home/me/acme-api/a.go");
    expect(relativeToCwd("/home/me/acme-api/a.go", "")).toBe("/home/me/acme-api/a.go");
  });
});

describe("processSummary", () => {
  it("formats header with turn duration (including thinking time) and batch-style tallies without a separate thinking part", () => {
    const summary = processSummary(
      [
        thinking("th", 3),
        {
          kind: "tools",
          id: "t",
          calls: [
            { id: "1", kind: "run", summary: "npm test", failed: true, startedAt: 0, endedAt: 60_000 },
            { id: "2", kind: "read", summary: "a.ts" },
            { id: "3", kind: "read", summary: "b.ts" },
            { id: "4", kind: "search", summary: "foo" },
            { id: "5", kind: "edit", summary: "a.ts", added: 3, removed: 1 },
            { id: "6", kind: "edit", summary: "a.ts", added: 2, removed: 0 },
            { id: "7", kind: "run", summary: "npm run lint" },
          ],
        },
      ],
      130_000,
    );
    expect(summary.header).toBe("已处理 2 分 10 秒");
    expect(summary.parts).toEqual(["运行 2 条命令", "查看 2 个文件", "搜索 1 次", "修改 1 个文件 +5 −1"]);
    expect(summary.failed).toBe(1);
    expect(summary.ms).toBe(130_000);
  });

  it("falls back to step + thinking durations when turn duration is omitted and omits time under 1 s", () => {
    const withSteps = processSummary([thinking("th", 3), { kind: "tools", id: "t", calls: [{ id: "1", kind: "run", summary: "x", startedAt: 0, endedAt: 60_000 }] }]);
    expect(withSteps.header).toBe("已处理 1 分 3 秒");
    expect(withSteps.parts).toEqual(["运行 1 条命令"]);

    const thinkingOnly = processSummary([thinking("th", 5)]);
    expect(thinkingOnly.header).toBe("已处理 5 秒");
    expect(thinkingOnly.parts).toEqual([]);

    const instant = processSummary([{ kind: "tools", id: "t", calls: [{ id: "1", kind: "read", summary: "a.ts" }] }]);
    expect(instant.header).toBe("已处理");
    expect(instant.parts).toEqual(["查看 1 个文件"]);
  });

  it("writes a step's time only from a second up", () => {
    expect(stepTime(400)).toBe("");
    expect(stepTime(63_000)).toBe("1 分 3 秒");
  });
});

describe("splitFinishedTurn", () => {
  it("folds everything before trailing text/files into one row and keeps final answer outside", () => {
    const blocks: Block[] = [
      thinking("th1", 2),
      { kind: "tools", id: "tools1", calls: [{ id: "r", kind: "run", summary: "npm test" }] },
      text("mid"),
      { kind: "tools", id: "tools2", calls: [{ id: "x", kind: "read", summary: "a.ts" }] },
      text("final"),
      files("img1"),
    ];
    const pieces = splitFinishedTurn(blocks);
    expect(pieces.map((p) => (p.kind === "fold" ? `F(${p.blocks.map((b) => b.id).join(",")},open=${p.autoOpen})` : p.block.id))).toEqual([
      "F(th1,tools1,mid,tools2,open=false)",
      "final",
      "img1",
    ]);
  });

  it("opens fold automatically when a step failed or when there is no final answer", () => {
    const failedTurn = splitFinishedTurn([
      { kind: "tools", id: "t1", calls: [{ id: "c1", kind: "run", summary: "npm test", failed: true }] },
      text("final"),
    ]);
    expect(failedTurn[0]).toMatchObject({ kind: "fold", autoOpen: true });

    const noAnswerTurn = splitFinishedTurn([{ kind: "tools", id: "t1", calls: [{ id: "c1", kind: "run", summary: "npm test" }] }]);
    expect(noAnswerTurn[0]).toMatchObject({ kind: "fold", autoOpen: true });
  });

  const command: Block = { kind: "tools", id: "run", calls: [{ id: "check", kind: "run", summary: "make check" }] };
  const emptyFiles: Block = { kind: "files", id: "empty-files", files: [] };
  const blankText: Block = { kind: "text", id: "blank", text: " \n\t" };
  const taskNotice: Block = { kind: "notice", id: "task", tone: "info", text: "Background check completed." };
  const metadataCases: { agent: string; trailing: Block[]; visible: string[] }[] = [
    { agent: "Claude", trailing: [taskNotice, emptyFiles], visible: ["answer", "task"] },
    { agent: "Codex", trailing: [files("report"), taskNotice], visible: ["answer", "report", "task"] },
    {
      agent: "Pi",
      trailing: [{ kind: "notice", id: "compaction", tone: "info", text: "Context compacted." }],
      visible: ["answer", "compaction"],
    },
    {
      agent: "Antigravity",
      trailing: [{
        kind: "interaction", id: "permission",
        interaction: { kind: "permission", id: "permission", tool: "shell", summary: "make check", scopes: ["once"], state: "allowed" },
      }],
      visible: ["answer", "permission"],
    },
    {
      agent: "Grok",
      trailing: [{ kind: "rawNotice", id: "event", event: "grok:update" }, blankText],
      visible: ["answer", "event"],
    },
  ];

  for (const { agent, trailing, visible } of metadataCases) {
    it(`keeps the ${agent} answer visible before trailing metadata`, () => {
      const pieces = splitFinishedTurn([thinking("thought", 2), text("progress"), command, text("answer"), ...trailing]);
      expect(pieces[0]).toMatchObject({
        kind: "fold", autoOpen: false, blocks: [expect.objectContaining({ id: "thought" }), text("progress"), command],
      });
      expect(pieces.slice(1).map((p) => p.kind === "block" && p.block.id)).toEqual(visible);
    });
  }

  it("keeps the last nonblank text and its files outside even before another process step", () => {
    const pieces = splitFinishedTurn([thinking("before", 2), text("answer"), files("report"), command, blankText]);
    expect(pieces.map((p) => p.kind === "fold" ? p.id : p.block.id)).toEqual(["before", "answer", "report", "run"]);
  });

  it("opens by default for blank text and files without an answer", () => {
    for (const tail of [[blankText], [emptyFiles], [files("report")]]) {
      const pieces = splitFinishedTurn([command, ...tail]);
      expect(pieces[0]).toMatchObject({ kind: "fold", autoOpen: true });
    }
  });

  it("never folds pending interaction cards or warning/error notices, keeping them in place", () => {
    const blocks: Block[] = [
      { kind: "tools", id: "t1", calls: [{ id: "c1", kind: "read", summary: "a.ts" }] },
      { kind: "notice", id: "n-info", tone: "info", text: "上下文压缩过了" },
      { kind: "notice", id: "n-warn", tone: "warning", text: "需要注意" },
      { kind: "tools", id: "t2", calls: [{ id: "c2", kind: "run", summary: "npm test" }] },
      {
        kind: "interaction",
        id: "ix-pending",
        interaction: { kind: "permission", id: "p1", tool: "shell", summary: "rm", scopes: ["once"], state: "pending" },
      },
      { kind: "notice", id: "n-err", tone: "error", text: "模型 API 出错" },
    ];
    const pieces = splitFinishedTurn(blocks);
    expect(pieces.map((p) => (p.kind === "fold" ? `F(${p.blocks.map((b) => b.id).join(",")},open=${p.autoOpen})` : p.block.id))).toEqual([
      "F(t1,n-info,open=true)",
      "n-warn",
      "F(t2,open=true)",
      "ix-pending",
      "n-err",
    ]);
  });

  it("does not create a fold when there are no process blocks", () => {
    expect(splitFinishedTurn([{ kind: "rawNotice", id: "raw", event: "transport" }]).map((p) => p.kind)).toEqual(["block"]);
    expect(splitFinishedTurn([text("intro"), { kind: "leader", id: "l1", sessionId: "claude:l-1" }]).map((p) => p.kind)).toEqual([
      "block",
      "block",
    ]);
  });
});

describe("mergeAdjacentTools and turnFileEdits", () => {
  it("merges adjacent tools blocks and aggregates per-file edits while skipping failed edits", () => {
    const merged = mergeAdjacentTools([
      { kind: "tools", id: "t1", calls: [{ id: "a", kind: "read", summary: "a.ts" }] },
      { kind: "tools", id: "t2", calls: [{ id: "b", kind: "read", summary: "b.ts" }] },
    ]);
    expect(merged).toHaveLength(1);
    expect(merged[0]?.kind === "tools" && merged[0].calls.map((c) => c.id)).toEqual(["a", "b"]);

    const edits = turnFileEdits([
      {
        kind: "tools",
        id: "t1",
        calls: [
          { id: "e1", kind: "edit", summary: "src/a.ts", added: 3, removed: 1, diff: "@@ -1 +1 @@\n+a" },
          { id: "e2", kind: "edit", summary: "src/b.ts", added: 2, removed: 0, diff: "@@ -1 +1 @@\n+b" },
          { id: "e3", kind: "edit", summary: "src/a.ts", added: 1, removed: 2, diff: "@@ -10 +10 @@\n+c" },
          { id: "e4", kind: "edit", summary: "src/fail.ts", added: 9, removed: 9, failed: true },
        ],
      },
    ]);
    expect(edits).toEqual({
      added: 6,
      removed: 3,
      files: [
        { id: "src/a.ts", path: "src/a.ts", added: 4, removed: 3, diff: "@@ -1 +1 @@\n+a\n@@\n@@ -10 +10 @@\n+c" },
        { id: "src/b.ts", path: "src/b.ts", added: 2, removed: 0, diff: "@@ -1 +1 @@\n+b" },
      ],
    });

    const distant = turnFileEdits([
      {
        kind: "tools",
        id: "t2",
        calls: [
          { id: "d1", kind: "edit", summary: "src/c.go", added: 1, removed: 1, diff: "-old1\n+new1" },
          { id: "d2", kind: "edit", summary: "src/c.go", added: 1, removed: 1, diff: "-old2\n+new2" },
        ],
      },
    ]);
    expect(distant.files[0]?.diff).toBe("-old1\n+new1\n@@\n-old2\n+new2");
  });
});

const runTools = (id: string): Block => ({ kind: "tools", id, calls: [{ id: `${id}-c`, kind: "run", summary: "ls" }] });

describe("subagents stay outside the fold (design-system 6)", () => {
  it("a subagent between tool runs gets its own row; the tools around it still fold", () => {
    const sub: Block = { kind: "subagent", id: "a", toolUseId: "toolu_a", name: "Explore", task: "map the repo", state: "running", calls: [], background: true };
    const pieces = splitFinishedTurn([runTools("t1"), sub, runTools("t2"), { kind: "text", id: "x", text: "answer" }]);
    expect(pieces.map((p) => (p.kind === "fold" ? `fold:${p.blocks.map((b) => b.id).join(",")}` : p.block.id))).toEqual(["fold:t1", "a", "fold:t2", "x"]);
  });
});

interface TurnVector {
  name: string;
  durationMs?: number;
  blocks: Array<
    | { kind: "thinking"; id: string; seconds: number }
    | { kind: "tools"; id: string; calls: ToolCall[] }
    | { kind: "subagent"; id: string; name: string; state: "running" | "done" | "failed"; calls: ToolCall[] }
  >;
  expected: unknown;
}

const turnVectors: TurnVector[] = JSON.parse(
  readFileSync(new URL("../../../../testdata/agent-ui/turn-vectors.json", import.meta.url), "utf8"),
);

describe("testdata/agent-ui/turn-vectors.json", () => {
  it.each(turnVectors)("$name", (vector) => {
    const blocks: Block[] = vector.blocks.map((b) => {
      if (b.kind === "thinking") return { kind: "thinking", id: b.id, text: "", seconds: b.seconds };
      if (b.kind === "subagent") {
        return { kind: "subagent", id: b.id, toolUseId: b.id, name: b.name, task: "", state: b.state, calls: b.calls };
      }
      return b;
    });
    const summary = processSummary(blocks, vector.durationMs);
    const rhythm = blocksToRhythm(blocks);
    expect({ ...summary, rhythm }).toEqual(vector.expected);
  });
});
