// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { turnFileEdits } from "@/model/process";
import { ProcessFold } from "@/screens/session/ToolCalls";
import { Timeline } from "@/screens/session/Timeline";
import { Composer } from "../Composer";
import { TooltipProvider } from "../Tooltip";
import {
  Activity,
  APPROVAL_HOLD_MS,
  ApprovalCard,
  ApprovalReceipt,
  attentionToStatus,
  Changes,
  computeTeamRollup,
  HearthFilament,
  homeMarkToStatus,
  MachineChip,
  parseUnifiedDiff,
  Rhythm,
  sessionsToTeamTree,
  StatusMark,
  TaskList,
  TaskRing,
  TeamTree,
  ThinkingLine,
  todosToProgress,
  todosToTaskItems,
  toolCallToTrailRow,
  ToolTrail,
  turnBlocksToToolTrail,
  turnChangesToProps,
  type StatusMarkState,
  type TeamTreeNode,
} from "./index";

beforeEach(() => {
  const observer = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  vi.stubGlobal("ResizeObserver", observer);
  vi.stubGlobal("IntersectionObserver", observer);
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener() {},
    removeEventListener() {},
  }));
  vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue(null);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

function renderUi(ui: React.ReactNode) {
  return render(<TooltipProvider>{ui}</TooltipProvider>);
}

describe("StatusMark & MachineChip", () => {
  it("renders all 8 status states inside one fixed 16x16 slot and maps model marks", () => {
    const states: StatusMarkState[] = [
      "needs",
      "error",
      "working",
      "unread",
      "done",
      "online",
      "offline",
      "idle",
    ];
    const { container } = renderUi(
      <div>
        {states.map((s) => (
          <StatusMark key={s} state={s} decorative={false} />
        ))}
      </div>,
    );
    const marks = container.querySelectorAll("[data-status-mark]");
    expect(marks).toHaveLength(states.length);
    for (const el of marks) {
      expect(el.className).toContain("size-4");
      expect(el.getAttribute("role")).toBe("img");
    }
    expect(homeMarkToStatus("none")).toBe("idle");
    expect(homeMarkToStatus("needs")).toBe("needs");
    expect(attentionToStatus("waiting")).toBe("needs");
    expect(attentionToStatus("working", { error: true })).toBe("error");
    expect(attentionToStatus("quiet", { ended: true })).toBe("done");
  });

  it("renders online working, online idle, offline and interactive MachineChip", () => {
    const onClick = vi.fn();
    renderUi(
      <div>
        <MachineChip name="my-mac" online running={2} onClick={onClick} />
        <MachineChip name="build-box" online={false} />
      </div>,
    );
    const btn = screen.getByRole("button", { name: "my-mac，2 个工作中" });
    fireEvent.click(btn);
    expect(onClick).toHaveBeenCalledTimes(1);
    expect(screen.getByText("build-box")).toBeTruthy();
    expect(screen.getByText("离线")).toBeTruthy();
  });
});

describe("HearthFilament & Composer filament", () => {
  it("drives top filament state from working and needs props on Composer", () => {
    const { container, rerender } = renderUi(
      <Composer value="" onChange={() => {}} onSend={() => {}} placeholder="发消息" />,
    );
    expect(container.querySelector("[data-hearth-filament]")?.getAttribute("data-filament-state")).toBe("idle");

    rerender(
      <TooltipProvider>
        <Composer value="" onChange={() => {}} onSend={() => {}} placeholder="发消息" working />
      </TooltipProvider>,
    );
    expect(container.querySelector("[data-hearth-filament]")?.getAttribute("data-filament-state")).toBe("working");

    rerender(
      <TooltipProvider>
        <Composer value="" onChange={() => {}} onSend={() => {}} placeholder="发消息" working needs />
      </TooltipProvider>,
    );
    expect(container.querySelector("[data-hearth-filament]")?.getAttribute("data-filament-state")).toBe("needs");

    const standalone = renderUi(<HearthFilament state="working" inset="sm" />);
    expect(standalone.container.querySelector("[data-filament-state='working']")).toBeTruthy();
  });
});

describe("ThinkingLine", () => {
  it("reuses OrbitSpinner in live mode and rolls stage labels without layout jump", () => {
    const { container, rerender } = renderUi(<ThinkingLine state="live" stage="正在分析上下文" />);
    expect(container.querySelector("[data-orbit-spinner]")).toBeTruthy();
    expect(container.innerHTML).not.toContain("data-essential-motion");
    expect(screen.getByText("正在分析上下文")).toBeTruthy();

    rerender(
      <TooltipProvider>
        <ThinkingLine state="live" stage="定位并发竞态" />
      </TooltipProvider>,
    );
    expect(screen.getByText("定位并发竞态")).toBeTruthy();
    expect(container.querySelector("[data-leaving='正在分析上下文']")).toBeTruthy();
  });

  it("renders settled 「思考了 N 秒」 and toggles expandable trace inside capped ScrollArea", () => {
    const { container } = renderUi(<ThinkingLine state="settled" seconds={12} trace={["先核对锁粒度", "再补并发单测"]} />);
    const btn = screen.getByRole("button", { name: /思考了 12 秒/u });
    expect(btn.getAttribute("aria-expanded")).toBe("false");
    expect(container.querySelector('[hidden="until-found"]')).toBeTruthy();
    fireEvent.click(btn);
    expect(btn.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByText("先核对锁粒度")).toBeTruthy();
    expect(screen.getByLabelText("思考过程")).toBeTruthy();
    expect(container.innerHTML).toContain("max-h-60");
  });
});

describe("Folded content a11y & tab order (rev1 #1)", () => {
  it("keeps folded panels hidden='until-found' (content-visibility: hidden), skips folded rows in tab order, and opens on beforematch", () => {
    const { container } = renderUi(
      <div>
        <ToolTrail
          summary="已处理 5 秒 · 1 次工具调用"
          rows={[
            { id: "r1", kind: "run", chip: "npm test", detail: "PASS ok" },
          ]}
        />
        <button type="button">after-trail</button>
      </div>,
    );
    const trigger = screen.getByRole("button", { name: /已处理 5 秒/u });
    const after = screen.getByRole("button", { name: "after-trail" });
    const panel = container.querySelector('[hidden="until-found"]');
    expect(panel).toBeTruthy();
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    expect(getComputedStyle(panel!).contentVisibility).toBe("hidden");

    // Every folded row button lives inside a `content-visibility: hidden` subtree,
    // so browser Tab order moves directly from trigger to `after-trail`.
    const visibleButtons = Array.from(container.querySelectorAll("button")).filter((btn) => {
      for (let el: Element | null = btn; el; el = el.parentElement) {
        const cs = getComputedStyle(el);
        if (cs.display === "none" || cs.visibility === "hidden" || cs.contentVisibility === "hidden") {
          return false;
        }
      }
      return true;
    });
    expect(visibleButtons).toEqual([trigger, after]);

    // Browser find-in-page fires `beforematch`, which Base UI Collapsible uses to open the fold.
    act(() => {
      panel!.dispatchEvent(new Event("beforematch", { bubbles: true }));
    });
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    expect(panel!.hasAttribute("hidden")).toBe(false);
  });
});

describe("ToolTrail & Changes", () => {
  it("auto-expands error rows in ToolTrail with 220px log cap, copy, command toggle, wrap and unique file pill keys", () => {
    const longCmd = `go test -race -count=10 ${Array.from({ length: 12 }, (_, i) => `./internal/pkg${i}`).join(" ")}`;
    const props = turnBlocksToToolTrail(
      [
        {
          id: "b1",
          kind: "tools",
          calls: [
            { id: "c1", kind: "read", summary: "/home/me/acme-api/internal/auth/token.go", startedAt: 0, endedAt: 1500 },
            {
              id: "c2",
              kind: "run",
              summary: longCmd,
              failed: true,
              output: "WARNING: DATA RACE",
              startedAt: 2000,
              endedAt: 4000,
            },
            { id: "c3", kind: "edit", summary: "/home/me/acme-api/a/index.ts", added: 10, removed: 2 },
            { id: "c4", kind: "edit", summary: "/home/me/acme-api/b/index.ts", added: 5, removed: 1 },
          ],
        },
      ],
      72_000,
      "/home/me/acme-api",
    );
    const { container } = renderUi(<ToolTrail {...props} moreFiles={2} />);
    expect(screen.getByText(/1 个出错/u)).toBeTruthy();
    expect(screen.getByText("WARNING: DATA RACE")).toBeTruthy();
    expect(container.innerHTML).toContain("max-h-55");
    expect(container.innerHTML).toContain("surface-error-log");
    expect(container.innerHTML).toContain("whitespace-pre-wrap");
    expect(screen.getByRole("button", { name: "展开命令" })).toBeTruthy();
    expect(screen.getByRole("button", { name: `复制${longCmd} 的输出` })).toBeTruthy();
    expect(screen.getAllByText("index.ts")).toHaveLength(2);
    expect(screen.getByText("还有 2 个")).toBeTruthy();
  });

  it("batches 60 reads in turnBlocksToToolTrail, uses Chinese stepTime, and auto-opens live running rows (rev1 #6)", () => {
    const reads = Array.from({ length: 60 }, (_, i) => ({
      id: `r-${i}`,
      kind: "read" as const,
      summary: `/home/me/acme-api/src/file-${i}.ts`,
      startedAt: 0,
      endedAt: 2000,
    }));
    const row = toolCallToTrailRow(reads[0]!, "/home/me/acme-api");
    expect(row.duration).toBe("2 秒");

    const props = turnBlocksToToolTrail([{ id: "t-many", kind: "tools", calls: reads }], 5000, "/home/me/acme-api");
    expect(props.entries).toHaveLength(1);
    expect(props.entries?.[0]?.entryKind).toBe("batch");
    renderUi(<ToolTrail {...props} defaultOpen />);
    expect(screen.getByText("查看了 60 个文件")).toBeTruthy();

    renderUi(
      <ToolTrail
        summary="处理中"
        defaultOpen
        rows={[
          {
            id: "live-run",
            kind: "run",
            chip: "npm test",
            status: "running",
            startedAt: 1000,
            now: 6000,
            detail: "running suite...",
          },
        ]}
      />,
    );
    expect(screen.getByText(/工作中/u)).toBeTruthy();
    expect(screen.getByText("running suite...")).toBeTruthy();
  });

  it("uses ToolTrail look in ProcessFold even for mixed thinking+tools turns (rev1 #6)", () => {
    const transport = new FakeTransport(SCENARIOS.default);
    const { container } = renderUi(
      <TransportProvider transport={transport}>
        <ProcessFold
          blocks={[
            { id: "th", kind: "thinking", text: "分析问题", seconds: 4 },
            {
              id: "tl",
              kind: "tools",
              calls: [
                { id: "r1", kind: "read", summary: "a.ts" },
                { id: "r2", kind: "read", summary: "b.ts" },
              ],
            },
          ]}
          autoOpen
        />
      </TransportProvider>,
    );
    expect(container.querySelector("[data-tool-trail]")).toBeTruthy();
    expect(screen.getByText("思考了 4 秒")).toBeTruthy();
    expect(screen.getByText("查看了 2 个文件")).toBeTruthy();
  });

  it("auto-opens a live ToolTrail batch on late failure and opens the last active batch when activeBatchOpen is set (rev2 #2)", () => {
    const baseEntries = [
      {
        entryKind: "batch" as const,
        batch: {
          id: "b-explore",
          family: "explore" as const,
          label: "查看了 2 个文件",
          rows: [
            { id: "r1", kind: "read" as const, chip: "a.ts" },
            { id: "r2", kind: "read" as const, chip: "b.ts" },
          ],
          failed: 0,
        },
      },
      {
        entryKind: "batch" as const,
        batch: {
          id: "b-run",
          family: "run" as const,
          label: "运行了 2 条命令",
          rows: [
            { id: "c1", kind: "run" as const, chip: "npm run lint" },
            { id: "c2", kind: "run" as const, chip: "npm test" },
          ],
          failed: 0,
          running: true,
        },
      },
    ];

    const { rerender } = renderUi(
      <ToolTrail summary="处理中" entries={baseEntries} defaultOpen activeBatchOpen />,
    );
    const exploreBtn = screen.getByRole("button", { name: /查看了 2 个文件/u });
    const runBtn = screen.getByRole("button", { name: /运行了 2 条命令/u });
    expect(exploreBtn.getAttribute("aria-expanded")).toBe("false");
    expect(runBtn.getAttribute("aria-expanded")).toBe("true");

    // Earlier batch fails while live -> auto-opens even though it was initially closed.
    const failedLater = [
      { ...baseEntries[0]!, batch: { ...baseEntries[0]!.batch, failed: 1 } },
      baseEntries[1]!,
    ];
    rerender(
      <TooltipProvider>
        <ToolTrail summary="处理中" entries={failedLater} defaultOpen activeBatchOpen={false} />
      </TooltipProvider>,
    );
    expect(screen.getByRole("button", { name: /查看了 2 个文件/u }).getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByRole("button", { name: /运行了 2 条命令/u }).getAttribute("aria-expanded")).toBe("false");
  });

  it("renders mixed running ProcessFold outside TransportProvider and avoids duplicate file pills under Timeline Changes (rev2 #4, #5)", () => {
    // 1. Mixed turn with a running tool call renders StillRunning cleanly with no TransportProvider.
    renderUi(
      <ProcessFold
        blocks={[
          { id: "th", kind: "thinking", text: "检查测试", seconds: 2 },
          {
            id: "tl",
            kind: "tools",
            calls: [{ id: "c1", kind: "run", summary: "npm test", running: true, startedAt: 1000 }],
          },
        ]}
        autoOpen
      />,
    );
    expect(screen.getByText("工作中")).toBeTruthy();

    // 2. Finished mixed turn in Timeline lists edited file once in Changes, not duplicated as pills inside ProcessFold.
    const { container } = renderUi(
      <Timeline
        turns={[
          {
            id: "turn-1",
            cause: "you",
            prompt: "fix token.go",
            startedAt: 1000,
            endedAt: 5000,
            state: "done",
            blocks: [
              { id: "th1", kind: "thinking", text: "定位问题", seconds: 2 },
              {
                id: "tl1",
                kind: "tools",
                calls: [
                  {
                    id: "e1",
                    kind: "edit",
                    summary: "internal/auth/token.go",
                    added: 3,
                    removed: 1,
                    diff: "-old\n+new",
                  },
                ],
              },
              { id: "ans", kind: "text", text: "修好了。" },
            ],
          },
        ]}
        live={false}
        now={10_000}
        onRespond={async () => {}}
      />,
    );
    const changesEl = container.querySelector("[data-changes]");
    const trailEl = container.querySelector("[data-tool-trail]");
    expect(changesEl?.textContent).toContain("internal/auth/token.go");
    // No duplicate file-diff pill footer inside the fold when Changes follows under Timeline.
    expect(trailEl?.querySelector("[data-trail-files]")).toBeNull();

    // Standalone ProcessFold (e.g. ChatTimeline with no Changes card) keeps the file pills once.
    const standalone = renderUi(
      <ProcessFold
        blocks={[
          {
            id: "tl-solo",
            kind: "tools",
            calls: [{ id: "e-solo", kind: "edit", summary: "internal/auth/token.go", added: 3, removed: 1 }],
          },
        ]}
        autoOpen
      />,
    );
    expect(standalone.container.querySelector("[data-trail-files]")?.textContent).toContain("token.go");
  });

  it("preserves removed SQL/Lua '-- x' lines in parseUnifiedDiff and joins distant edits with gap rows (rev2 #1, #3)", () => {
    const removedSql = parseUnifiedDiff("--- x\n+-- y");
    expect(removedSql.lines.map((l) => [l.type, l.ln, l.code])).toEqual([
      ["del", "", "-- x"],
      ["add", "", "-- y"],
    ]);

    const joined = turnFileEdits([
      {
        id: "t1",
        kind: "tools",
        calls: [
          { id: "e1", kind: "edit", summary: "q.sql", added: 1, removed: 1, diff: "--- old\n+-- new" },
          { id: "e2", kind: "edit", summary: "q.sql", added: 1, removed: 1, diff: "-select 1\n+select 2" },
        ],
      },
    ]);
    expect(joined.files[0]?.diff).toBe("--- old\n+-- new\n@@\n-select 1\n+select 2");
    const parsed = parseUnifiedDiff(joined.files[0]!.diff!);
    expect(parsed.lines.map((l) => [l.type, l.ln, l.code])).toEqual([
      ["del", "", "-- old"],
      ["add", "", "-- new"],
      ["gap", "", "…"],
      ["del", "", "select 1"],
      ["add", "", "select 2"],
    ]);
  });

  it("parses unified diffs without fake line numbers, renders bare @@ gaps and joined edits, lazy-mounts and caps at 320px (rev1 #3)", () => {
    // 1. Bare @@ gap with no line numbers: never invents 1, 2, 3.
    const bare = parseUnifiedDiff("-old1\n+new1\n@@\n-old2\n+new2");
    expect(bare.hasLineNumbers).toBe(false);
    expect(bare.lines.map((l) => [l.type, l.ln, l.code])).toEqual([
      ["del", "", "old1"],
      ["add", "", "new1"],
      ["gap", "", "…"],
      ["del", "", "old2"],
      ["add", "", "new2"],
    ]);

    // 2. Two edits joined by turnFileEdits with numbered hunk followed by bare @@ gap.
    const joined = turnFileEdits([
      {
        id: "t1",
        kind: "tools",
        calls: [
          { id: "e1", kind: "edit", summary: "a.go", added: 1, removed: 1, diff: "@@ -10,1 +10,1 @@\n-first\n+firstNew" },
          { id: "e2", kind: "edit", summary: "a.go", added: 1, removed: 1, diff: "@@\n-second\n+secondNew" },
        ],
      },
    ]);
    const joinedParsed = parseUnifiedDiff(joined.files[0]!.diff!);
    expect(joinedParsed.lines.map((l) => [l.type, l.ln, l.code])).toEqual([
      ["del", "10", "first"],
      ["add", "10", "firstNew"],
      ["gap", "", "…"],
      ["del", "", "second"],
      ["add", "", "secondNew"],
    ]);

    // 3. Lazy mount + 320px cap + expand footer + copy button.
    const longDiff = ["@@", ...Array.from({ length: 20 }, (_, i) => `+line-${i + 1}`)].join("\n");
    const changesProps = turnChangesToProps(
      {
        added: 20,
        removed: 0,
        files: [
          { id: "f1", path: "/home/me/acme-api/a.go", added: 20, removed: 0, diff: longDiff },
          { id: "f2", path: "/home/me/acme-api/b.go", added: 2, removed: 1 },
        ],
      },
      "/home/me/acme-api",
      { maxVisible: 1 },
    );
    const { container } = renderUi(<Changes {...changesProps} />);
    expect(screen.getByText("改了 2 个文件")).toBeTruthy();
    // Folded row does not mount table until first opened.
    expect(container.querySelector("table")).toBeNull();

    const rowBtn = screen.getByRole("button", { name: /a\.go/u });
    expect(rowBtn.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(rowBtn);
    expect(rowBtn.getAttribute("aria-expanded")).toBe("true");
    expect(container.querySelector("table")).toBeTruthy();
    expect(container.querySelector("[data-diff-gap]")).toBeTruthy();
    expect(container.innerHTML).toContain("max-h-80");
    expect(screen.getByRole("button", { name: "展开全部" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "复制a.go 的改动" })).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "还有 1 个" }));
    expect(screen.getByText("b.go")).toBeTruthy();
  });
});

describe("TaskRing & TaskList", () => {
  it("maps todos and renders TaskRing and TaskList with wrapping labels and no strike-through (rev1 #5)", () => {
    const todos = [
      { text: "复现竞态并验证所有长步骤标题能够完整换行不被截断", status: "done" as const },
      { text: "跑回归测试", status: "in_progress" as const },
      { text: "沉淀账本", status: "pending" as const },
    ];
    expect(todosToProgress(todos)).toEqual({ done: 1, total: 3, active: true });
    const { container } = renderUi(
      <div>
        <TaskRing done={3} total={5} active />
        <TaskList
          title="验收清单"
          items={[
            ...todosToTaskItems(todos),
            {
              id: "err",
              step: 4,
              label: "基准压测",
              status: "error",
              meta: "失败",
              details: [{ label: "p99 超出阈值", meta: "重试中" }],
            },
          ]}
        />
      </div>,
    );
    expect(screen.getByText("3/5")).toBeTruthy();
    expect(screen.getByText("1/4")).toBeTruthy();
    expect(container.innerHTML).not.toContain("line-through");
    const longStep = screen.getByText("复现竞态并验证所有长步骤标题能够完整换行不被截断");
    expect(longStep.className).toContain("break-words");
    expect(longStep.className).not.toContain("truncate");
    const errBtn = screen.getByRole("button", { name: /基准压测/u });
    fireEvent.click(errBtn);
    expect(screen.getByText("p99 超出阈值")).toBeTruthy();
  });
});

describe("TeamTree, Activity & Rhythm", () => {
  const sampleNodes: TeamTreeNode[] = [
    {
      id: "k-1",
      role: "keeper",
      title: "acme-api Keeper",
      status: "idle",
      elapsed: "2m",
      children: [
        {
          id: "l-1",
          role: "leader",
          title: "修登录超时",
          status: "working",
          elapsed: "14m",
          children: [
            { id: "w-1", role: "worker", title: "w-fix", status: "needs", elapsed: "3m" },
            { id: "w-2", role: "worker", title: "w-bench", status: "error", elapsed: "1m" },
          ],
        },
      ],
    },
  ];

  it("rolls up child errors/needs in full TeamTree and keeps compact TeamTree strictly 2 levels", () => {
    const rollup = computeTeamRollup(sampleNodes[0]!);
    expect(rollup).toEqual({ effective: "error", needs: 1, errors: 1, workers: 2 });

    const onSelect = vi.fn();
    const { rerender } = renderUi(
      <TeamTree
        nodes={sampleNodes}
        selectedId="l-1"
        onSelect={onSelect}
        completed={[{ title: "旧任务", elapsed: "2h 前" }]}
      />,
    );
    expect(screen.getAllByText("1 出错 · 1 个待处理").length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText("w-fix")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: /已完成 1/u }));
    expect(screen.getByText("旧任务")).toBeTruthy();

    rerender(
      <TooltipProvider>
        <TeamTree nodes={sampleNodes} variant="compact" selectedId="l-1" onSelect={onSelect} />
      </TooltipProvider>,
    );
    expect(screen.queryByText("w-fix")).toBeNull();
    expect(screen.queryByText("14m")).toBeNull();
    expect(screen.getByLabelText("2 个 Worker")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: /修登录超时/u }));
    expect(onSelect).toHaveBeenCalledWith("l-1");

    const mapped = sessionsToTeamTree([]);
    expect(mapped).toEqual([]);
  });

  it("renders Activity live insertions and Rhythm hover readout", () => {
    const { container } = renderUi(
      <div>
        <Activity
          title="团队动态"
          items={[
            {
              id: "a1",
              actor: "w-bench",
              action: "跑了",
              target: "go test",
              mono: true,
              suffix: "· 失败",
              tone: "error",
              time: "刚刚",
              live: true,
            },
          ]}
        />
        <Rhythm
          size="lg"
          caption="近 10 分钟"
          bars={[
            { kind: "think", label: "分析日志" },
            { kind: "edit", label: "修改 token.go" },
            { kind: "run", label: "运行测试", live: true },
          ]}
        />
      </div>,
    );
    expect(screen.getByText("团队动态")).toBeTruthy();
    expect(screen.getByText("go test")).toBeTruthy();
    expect(screen.getByText("近 10 分钟")).toBeTruthy();

    const liveBar = container.querySelector("[data-live='true']")!;
    fireEvent.pointerEnter(liveBar);
    expect(screen.getByText("运行测试")).toBeTruthy();
    fireEvent.pointerLeave(container.querySelector("[data-rhythm='lg']")!);
    expect(screen.getByText("近 10 分钟")).toBeTruthy();
  });
});

describe("ApprovalCard", () => {
  it("locks permission card into 「已允许」, holds 900 ms, then settles to a receipt", async () => {
    vi.useFakeTimers();
    const onAllow = vi.fn();
    renderUi(
      <ApprovalCard
        variant="permission"
        title="允许运行命令"
        command="npm run bench:login"
        onAllow={onAllow}
      />,
    );
    const allowBtn = screen.getByRole("button", { name: "允许这一次" });
    await act(async () => {
      fireEvent.click(allowBtn);
    });
    expect(onAllow).toHaveBeenCalledWith("once");
    expect(screen.getByText("已允许")).toBeTruthy();
    expect(screen.queryByText("已允许这一次：npm run bench:login")).toBeNull();

    await act(async () => {
      vi.advanceTimersByTime(APPROVAL_HOLD_MS - 10);
    });
    expect(screen.queryByText("已允许这一次：npm run bench:login")).toBeNull();

    await act(async () => {
      vi.advanceTimersByTime(20);
    });
    expect(screen.getByText("已允许这一次：npm run bench:login")).toBeTruthy();
  });

  it("requires two-step confirmation for destructive commands, uses 「改不回来：<reason>」 with no filler, and never offers wider scopes", async () => {
    vi.useFakeTimers();
    const onAllow = vi.fn();
    renderUi(
      <ApprovalCard
        variant="destructive"
        title="「写迁移脚本」申请运行命令"
        command="psql -c 'DROP SCHEMA public'"
        reason="清空本地测试库"
        onAllow={onAllow}
      />,
    );
    expect(screen.getByText("改不回来：清空本地测试库")).toBeTruthy();
    expect(screen.queryByText(/这一步/u)).toBeNull();
    expect(screen.queryByText(/无快捷放行/u)).toBeNull();
    expect(screen.queryByText(/范围/u)).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "核对并允许…" }));
    expect(onAllow).not.toHaveBeenCalled();
    expect(screen.getByText("确认执行不可逆操作？")).toBeTruthy();

    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "确认允许这一次" }));
    });
    expect(onAllow).toHaveBeenCalledTimes(1);
    await act(async () => {
      vi.advanceTimersByTime(APPROVAL_HOLD_MS);
    });
    expect(screen.getByText("已允许这一次：psql -c 'DROP SCHEMA public'")).toBeTruthy();
  });

  it("shows 「改不回来：<reason> · 这里只能拒绝」 when a destructive card cannot be allowed once, and uses canonical scope receipts", async () => {
    vi.useFakeTimers();
    const onDeny = vi.fn();
    const denyOnly = renderUi(
      <ApprovalCard
        variant="destructive"
        title="「清理数据」申请运行命令"
        command="rm -rf /tmp/staging"
        reason="会删除临时目录"
        onDeny={onDeny}
      />,
    );
    expect(denyOnly.getByText("改不回来：会删除临时目录 · 这里只能拒绝")).toBeTruthy();
    expect(denyOnly.queryByRole("button", { name: "核对并允许…" })).toBeNull();
    await act(async () => {
      fireEvent.click(denyOnly.getByRole("button", { name: "拒绝" }));
    });
    expect(onDeny).toHaveBeenCalledTimes(1);
    await act(async () => {
      vi.advanceTimersByTime(APPROVAL_HOLD_MS);
    });
    expect(denyOnly.getByText("已拒绝：rm -rf /tmp/staging")).toBeTruthy();
    denyOnly.unmount();

    const onAllowSession = vi.fn();
    renderUi(
      <ApprovalCard
        variant="permission"
        title="申请运行命令"
        command="npm test"
        scopes={[{ id: "session", label: "这个会话里", allowText: "这个会话里都允许" }]}
        onAllow={onAllowSession}
      />,
    );
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "这个会话里都允许" }));
    });
    await act(async () => {
      vi.advanceTimersByTime(APPROVAL_HOLD_MS);
    });
    expect(screen.getByText("已在这个会话里都允许：npm test")).toBeTruthy();
  });

  it("shows 「交给电脑处理」 at the bottom when onHandBack is passed, hides it during destructive step 2, and settles with canonical receipt", async () => {
    vi.useFakeTimers();
    const onHandBack = vi.fn();
    const destructive = renderUi(
      <ApprovalCard
        variant="destructive"
        title="「清理数据」申请运行命令"
        command="rm -rf /tmp/staging"
        reason="会删除临时目录"
        onAllow={() => undefined}
        onDeny={() => undefined}
        onHandBack={onHandBack}
      />,
    );
    expect(destructive.getByRole("button", { name: "交给电脑处理" })).toBeTruthy();
    fireEvent.click(destructive.getByRole("button", { name: "核对并允许…" }));
    expect(destructive.queryByRole("button", { name: "交给电脑处理" })).toBeNull();
    fireEvent.click(destructive.getByRole("button", { name: "取消" }));
    await act(async () => {
      fireEvent.click(destructive.getByRole("button", { name: "交给电脑处理" }));
    });
    expect(onHandBack).toHaveBeenCalledTimes(1);
    await act(async () => {
      vi.advanceTimersByTime(APPROVAL_HOLD_MS);
    });
    expect(destructive.getByText("已交给电脑处理")).toBeTruthy();
  });

  it("steps through multi-question card and resolves with summary receipt", async () => {
    vi.useFakeTimers();
    const onAnswer = vi.fn();
    renderUi(
      <ApprovalCard
        variant="question"
        questions={[
          {
            title: "缓存放哪里？",
            options: [
              { id: "a", label: "本机缓存", recommended: true },
              { id: "b", label: "远端缓存" },
            ],
          },
          {
            title: "超时设几秒？",
            options: [{ id: "10", label: "10 秒" }],
          },
        ]}
        onAnswer={onAnswer}
      />,
    );
    expect(screen.getByText("第 1 / 2 题")).toBeTruthy();
    fireEvent.click(screen.getByRole("radio", { name: /本机缓存/u }));
    fireEvent.click(screen.getByRole("button", { name: "继续" }));
    expect(screen.getByText("第 2 / 2 题")).toBeTruthy();
    fireEvent.change(screen.getByRole("textbox", { name: "自己写" }), { target: { value: "15 秒" } });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "提交回答" }));
    });
    expect(onAnswer).toHaveBeenCalledTimes(1);
    await act(async () => {
      vi.advanceTimersByTime(APPROVAL_HOLD_MS);
    });
    expect(screen.getByText("已回答：本机缓存 / 15 秒")).toBeTruthy();
  });

  it("renders dedicated error card with inspect and retry actions (no scope menu)", async () => {
    vi.useFakeTimers();
    const onInspect = vi.fn();
    const onRetry = vi.fn();
    const { container } = renderUi(
      <ApprovalCard
        variant="error"
        title="w-bench 出错"
        command="go test -race ./internal/auth"
        outputPreview="FAIL internal/auth"
        onInspect={onInspect}
        onRetry={onRetry}
      />,
    );
    expect(container.querySelector("[data-status-mark='error']")).toBeTruthy();
    expect(container.querySelector("[data-status-mark='needs']")).toBeNull();
    expect(screen.queryByText(/范围/u)).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "看报错" }));
    expect(onInspect).toHaveBeenCalledTimes(1);

    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "让 Leader 重试" }));
    });
    expect(onRetry).toHaveBeenCalledTimes(1);
    await act(async () => {
      vi.advanceTimersByTime(APPROVAL_HOLD_MS);
    });
    expect(within(container).getByText("已让 Leader 重试：go test -race ./internal/auth")).toBeTruthy();
    const liveReceipt = container.querySelector("[data-approval-receipt]");
    expect(liveReceipt?.className).toContain("motion-appear");
    expect(liveReceipt?.className).not.toContain("border-hairline");

    const settled = renderUi(<ApprovalReceipt text="已处理" />);
    const staticReceipt = settled.container.querySelector("[data-approval-receipt]");
    expect(settled.getByText("已处理")).toBeTruthy();
    expect(staticReceipt?.className).not.toContain("border-hairline");
    expect(staticReceipt?.className).not.toContain("motion-appear");
    expect(staticReceipt?.innerHTML).not.toContain("motion-pop");

    const customRetry = vi.fn();
    const soloErr = renderUi(
      <ApprovalCard
        variant="error"
        title="运行出错"
        command="npm run build"
        retryLabel="重试命令"
        onInspect={() => undefined}
        onRetry={customRetry}
      />,
    );
    await act(async () => {
      fireEvent.click(soloErr.getByRole("button", { name: "重试命令" }));
    });
    expect(customRetry).toHaveBeenCalledTimes(1);
    await act(async () => {
      vi.advanceTimersByTime(APPROVAL_HOLD_MS);
    });
    expect(soloErr.getByText("已重试命令：npm run build")).toBeTruthy();
  });

  it("still plays the receipt entrance once when hub resolved arrives during the 900 ms hold, without animating on remount (rev2 #6)", async () => {
    vi.useFakeTimers();
    const onAllow = vi.fn();
    const { container, rerender } = renderUi(
      <ApprovalCard
        variant="permission"
        title="允许运行命令？"
        command="npm test"
        onAllow={onAllow}
      />,
    );

    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "允许这一次" }));
    });
    expect(onAllow).toHaveBeenCalledTimes(1);
    expect(screen.getByText("已允许")).toBeTruthy();

    // Hub pushes `resolved={true}` 200 ms into the 900 ms hold.
    await act(async () => {
      vi.advanceTimersByTime(200);
    });
    rerender(
      <TooltipProvider>
        <ApprovalCard
          variant="permission"
          title="允许运行命令？"
          command="npm test"
          resolved
          receipt="已允许这一次：npm test"
          onAllow={onAllow}
        />
      </TooltipProvider>,
    );
    const receiptEl = container.querySelector("[data-approval-receipt]");
    expect(receiptEl).toBeTruthy();
    expect(receiptEl?.textContent).toContain("已允许这一次：npm test");
    expect(receiptEl?.className).toContain("motion-appear");
    expect(receiptEl?.innerHTML).toContain("motion-pop");

    // Advancing past the original 900 ms hold keeps the exact same DOM node (entrance plays once).
    await act(async () => {
      vi.advanceTimersByTime(APPROVAL_HOLD_MS);
    });
    expect(container.querySelector("[data-approval-receipt]")).toBe(receiptEl);

    // Remounting an already-resolved card never plays the pop/appear animation.
    const remounted = renderUi(
      <ApprovalCard
        variant="permission"
        title="允许运行命令？"
        command="npm test"
        resolved
        receipt="已允许这一次：npm test"
      />,
    );
    const remountReceipt = remounted.container.querySelector("[data-approval-receipt]");
    expect(remountReceipt?.className).not.toContain("motion-appear");
    expect(remountReceipt?.innerHTML).not.toContain("motion-pop");
  });
});
