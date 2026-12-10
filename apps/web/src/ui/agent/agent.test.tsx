// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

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
    const btn = screen.getByRole("button", { name: "my-mac，2 在跑" });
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

  it("renders settled 「思考了 N 秒」 and toggles expandable trace", () => {
    renderUi(<ThinkingLine state="settled" seconds={12} trace={["先核对锁粒度", "再补并发单测"]} />);
    const btn = screen.getByRole("button", { name: /思考了 12 秒/u });
    expect(btn.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(btn);
    expect(btn.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByText("先核对锁粒度")).toBeTruthy();
  });
});

describe("ToolTrail & Changes", () => {
  it("auto-expands error rows in ToolTrail with 220px log cap and renders file pills", () => {
    const props = turnBlocksToToolTrail(
      [
        {
          id: "b1",
          kind: "tools",
          calls: [
            { id: "c1", kind: "read", summary: "/home/me/acme-api/internal/auth/token.go", startedAt: 0, endedAt: 150 },
            {
              id: "c2",
              kind: "run",
              summary: "go test -race ./internal/auth",
              failed: true,
              output: "WARNING: DATA RACE",
              startedAt: 200,
              endedAt: 700,
            },
            { id: "c3", kind: "edit", summary: "/home/me/acme-api/internal/auth/token.go", added: 34, removed: 9 },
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
    expect(screen.getByText("token.go")).toBeTruthy();
    expect(screen.getByText("还有 2 个")).toBeTruthy();
  });

  it("parses unified diff and toggles inline mini diff rows in Changes", () => {
    const parsed = parseUnifiedDiff(
      "@@ -78,2 +78,3 @@ func Refresh\n func Refresh() {\n-  old()\n+  lock()\n+  new()",
    );
    expect(parsed.hunk).toContain("@@ -78,2 +78,3 @@");
    expect(parsed.lines.map((l) => l.type)).toEqual(["ctx", "del", "add", "add"]);

    const changesProps = turnChangesToProps(
      {
        added: 10,
        removed: 2,
        files: [
          {
            id: "f1",
            path: "/home/me/acme-api/a.go",
            added: 5,
            removed: 1,
            diff: "@@ -1,1 +1,2 @@\n-old\n+new",
          },
          { id: "f2", path: "/home/me/acme-api/b.go", added: 5, removed: 1 },
        ],
      },
      "/home/me/acme-api",
      { maxVisible: 1 },
    );
    renderUi(<Changes {...changesProps} />);
    expect(screen.getByText("改了 2 个文件")).toBeTruthy();
    const rowBtn = screen.getByRole("button", { name: /a\.go/u });
    expect(rowBtn.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(rowBtn);
    expect(rowBtn.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByText("new")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "还有 1 个" }));
    expect(screen.getByText("b.go")).toBeTruthy();
  });
});

describe("TaskRing & TaskList", () => {
  it("maps todos and renders TaskRing and TaskList without strike-through", () => {
    const todos = [
      { text: "复现竞态", status: "done" as const },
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
    expect(screen.getAllByText("1 出错 · 1 等你").length).toBeGreaterThanOrEqual(1);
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

  it("requires two-step confirmation for destructive commands and never offers wider scopes", async () => {
    vi.useFakeTimers();
    const onAllow = vi.fn();
    renderUi(
      <ApprovalCard
        variant="destructive"
        title="执行破坏性命令"
        command="psql -c 'DROP SCHEMA public'"
        reason="清空本地测试库"
        onAllow={onAllow}
      />,
    );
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

    const settled = renderUi(<ApprovalReceipt text="已处理" />);
    expect(settled.getByText("已处理")).toBeTruthy();
  });
});
