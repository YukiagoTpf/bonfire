import type { AgentKind, Block, HubSnapshot, SessionView, ToolCall, TurnView } from "@/model/types";

import { NOW, SAMPLE_PNG_BLUE, baseSnapshot, minutesAgo } from "./base";
import { BUSY_DEFAULT, CAPS, MODELS } from "./caps";
import { TRANSCRIPTS, type CallSample } from "./render-agents";
import { ELEMENTS_ANSWER } from "./render-markdown";
import clip from "./render-sample.webm?inline";
import type { Scenario, StreamChunk } from "./scenarios";

interface RenderScenario extends Scenario {
  sessionId: string;
}

const text = (id: string, value: string): Block => ({ kind: "text", id, text: value });
const tools = (id: string, calls: ToolCall[]): Extract<Block, { kind: "tools" }> => ({ kind: "tools", id, calls });

function finished(id: string, prompt: string, startedAt: number, blocks: Block[]): TurnView {
  return { id, cause: "you", prompt, startedAt, endedAt: startedAt + 70_000, state: "done", blocks };
}

function running(id: string, prompt: string, blocks: Block[]): TurnView {
  return { id, cause: "you", prompt, startedAt: NOW - 32_000, state: "running", blocks };
}

function renderSnapshot(id: string, title: string, agent: AgentKind, project: string, turns: TurnView[], role: SessionView["role"] = "solo"): HubSnapshot {
  const active = turns.at(-1)?.state === "running" ? turns.at(-1) : undefined;
  const { models, efforts } = MODELS[agent];
  const snapshot = baseSnapshot();
  snapshot.sessions = [{
    id,
    title,
    agent,
    project,
    projectId: project,
    machine: "my-mac",
    cwd: project ? `/home/me/${project}` : "/home/me",
    role,
    attention: active ? "working" : "quiet",
    busyDefault: BUSY_DEFAULT,
    caps: CAPS[agent],
    model: models[0] ?? "",
    models,
    effort: efforts[0],
    efforts,
    permissionMode: CAPS[agent].permissionModes[0],
    startedAt: minutesAgo(120),
    turnStartedAt: active?.startedAt,
    updatedAt: NOW,
  }];
  snapshot.details = { [id]: { turns, queued: [], background: [] } };
  snapshot.tasks = [];
  return snapshot;
}

function agentScene(agent: AgentKind, label: string): RenderScenario {
  const sessionId = `${agent}:render-review`;
  const sample = TRANSCRIPTS[agent];
  const title = `${label}：${sample.title}`;
  const batch = (id: string, at: number, calls: CallSample[]) =>
    tools(id, calls.map((call, i) => {
      const startedAt = at + i * 3200;
      const duration = i % 2 === 0 ? 600 : 2400;
      // A native Codex result and its call use the same timestamp.
      const endedAt = agent === "codex" ? startedAt : startedAt + duration;
      return { ...call, id: call.id ?? `${id}-${i}`, startedAt, endedAt };
    }));
  const nowRunning = batch("live-runs", NOW - 25_000, sample.verify.slice(1));
  const live: ToolCall = { ...sample.live, id: "live-run", startedAt: NOW - 12_000, running: true };
  nowRunning.calls.push(live);

  const exploreAt = minutesAgo(42);
  const editAt = minutesAgo(27);
  const interruptAt = minutesAgo(14);
  const failedAt = minutesAgo(6);
  const turns = [
    finished("explore", `先查一下：${sample.title}。找到原因后告诉我。`, exploreAt, [
      { kind: "thinking", id: "explore-thought", text: sample.thinking, seconds: agent === "codex" ? 0 : 12 },
      batch("explore-tools", exploreAt + 12_000, sample.explore),
      ...(agent === "claude" ? [batch("explore-followup", exploreAt + 32_000, [
        { kind: "tasks", summary: "TodoWrite", output: "Todos have been modified successfully." },
        { kind: "other", summary: "ledger.lookup", output: "上一轮压测记录：查询超过 2 秒，网关仍在等数据库。" },
        { kind: "agent", summary: "核对超时与取消的测试覆盖", output: "测试覆盖正常响应，缺少请求取消的用例。" },
      ])] : []),
      text("explore-answer", sample.finding),
    ]),
    finished("edit", "补一个能复现问题的用例，再修改实现。", editAt, [
      batch("baseline-run", editAt + 1000, [
        { kind: "run", summary: "git status --short", output: "?? reports/baseline.json" },
        ...sample.verify.slice(0, 1),
      ]),
      text("before-edit", sample.change),
      batch("file-edits", editAt + 13_000, sample.edits),
      text("before-verify", "改动已经写入，我重跑刚才失败的用例，再做一次相关检查。"),
      batch("verify-runs", editAt + 38_000, sample.verify.slice(1)),
      text("edit-answer", sample.answer),
    ]),
    {
      ...finished("interrupted", "再做一轮完整验证。", interruptAt, [
        ...(agent === "claude" ? [{ kind: "thinking", id: "redacted-thought", text: "", seconds: 3 } as const] : []),
        text("interrupt-prose", "环境准备好了，我开始跑完整验证。"),
        tools("interrupted-run", [{ ...sample.live, id: "stopped-run", startedAt: interruptAt + 12_000 }]),
      ]),
      state: "interrupted" as const,
    },
    finished("failed", "先整理已经完成的检查。", failedAt, [
      batch("last-read", failedAt + 1000, sample.explore.slice(0, 1)),
      { kind: "notice", id: "turn-error", tone: "error", text: sample.error },
    ]),
    running("live", "继续刚才的验证。", [
      batch("live-explore", NOW - 31_000, sample.explore.slice(0, 2)),
      text("live-prose", "先核对了入口和用例，正在继续验证。"),
      ...(agent === "codex" ? [{ kind: "interjection", id: "live-interjection", text: "也检查一下浏览器后退后的筛选条件。" } as const] : []),
      nowRunning,
    ]),
  ];
  return {
    title,
    sessionId,
    snapshot: () => renderSnapshot(sessionId, sample.title, agent, sample.project, structuredClone(turns)),
  };
}

function streamingScene(agent: "claude" | "codex"): RenderScenario {
  const sessionId = `${agent}:render-streaming`;
  const title = agent === "claude" ? "Claude Code：流式思考、命令和回答" : "Codex：流式推理摘要、命令和回答";
  const command = "go test ./internal/session -run TestFindTimeout -count=1 -v";
  const initialThought = agent === "claude" ? "先检查超时触发的路径。" : "Summary: Verify the query deadline.";
  const moreThoughts = agent === "claude" ? [
    "\n\n要让模拟查询在截止时间之后仍处于等待，避免测试只覆盖快路径。",
    "\n\n再加一个父 context 提前取消的用例，确认取消原因仍然可区分。",
    "\n\n测试报告会列出返回错误、处理时间、取消次数和连接池余量。要等子用例跑完再汇总。",
  ] : [
    "\n\nAdd a slow fixture so the test reaches the deadline path.",
    "\n\nVerify that a caller cancellation wins when it arrives first.",
    "\n\nCheck elapsed time and the connection count before summarizing.",
  ];
  const cases = ["query_deadline", "parent_cancellation", "connection_released", "empty_pool", "clock_skew", "retry_budget"];
  const chunks: StreamChunk[] = [
    ...moreThoughts.map((value): StreamChunk => ({ target: "thinking", afterMs: 500, text: value })),
    { target: "output", afterMs: 600, command, text: "=== RUN   TestFindTimeout\n" },
    ...cases.map((name): StreamChunk => ({
      target: "output",
      afterMs: 450,
      command,
      text: `=== RUN   TestFindTimeout/${name}\n    store_test.go:61: started a fake query\n    store_test.go:74: cancellation received\n    --- PASS: TestFindTimeout/${name} (0.02s)\n`,
    })),
    { target: "output", afterMs: 500, command, text: "--- PASS: TestFindTimeout (0.12s)\nPASS\nok  acme-api/internal/session  0.125s\n" },
    { target: "text", afterMs: 700, text: "## 查询超时检查\n\n回归用例已通过。\n\n- 查询截止时间会生效。" },
    { target: "text", afterMs: 500, text: "\n- 请求取消后会释放连接。\n\n下面是这次用的配置。\n\n```yaml\nsession:\n" },
    { target: "text", afterMs: 500, text: "  query_timeout: 2s\n  pool_size: 8\n  retry_limit: 1\n" },
    { target: "text", afterMs: 1800, text: "```\n\n| 用例 | 结果 |\n| --- | ---: |\n" },
    { target: "text", afterMs: 480, text: "| 查询超时 | 通过 |\n" },
    { target: "text", afterMs: 480, text: "| 请求取消 | 通过 |\n" },
    { target: "text", afterMs: 480, text: "\n可以继续在预发环境里对照连接池指标。" },
  ];
  return {
    title,
    sessionId,
    snapshot: () => renderSnapshot(sessionId, "查询超时回归", agent, "acme-api", [
      running("streaming", "跑一下查询超时用例，汇报超时和取消的结果。", [
        { kind: "thinking", id: "streaming-thought", text: initialThought, seconds: 0, streaming: true },
      ]),
    ]),
    fake: { stream: { sessionId, chunks } },
  };
}

const legacyHandoff: Block = {
  kind: "handoff",
  id: "legacy-handoff",
  project: "acme-api",
  machine: "my-mac",
  text: "在预发环境对照查询超时前后的连接池计数，带上请求 ID 和响应时间。",
  sentAt: minutesAgo(35),
};

const elements: RenderScenario = {
  title: "Fire Keeper：Markdown 元素与工具过程",
  sessionId: "claude:render-elements",
  snapshot: () => renderSnapshot("claude:render-elements", "Fire Keeper", "claude", "", [
    finished("handoff", "把预发验收交给 acme-api。", minutesAgo(37), [
      text("handoff-answer", "我已把验收步骤交给 acme-api。"),
      { ...legacyHandoff },
    ]),
    finished("elements", "把会话查询的验收数据和各语言的检查代码放在一份报告里。", minutesAgo(4), [
      { kind: "thinking", id: "elements-thinking", text: "核对两组测试使用的是同一份输入，再整理报告。", seconds: 3 },
      tools("elements-tools", [
        { kind: "read", id: "elements-read", summary: "ledger/acme-api.md", output: "启用前 p95 3221.0 ms，启用后 p95 1843.6 ms。两组各 1200 次请求。" },
        { kind: "search", id: "elements-search", summary: "query_timeout", output: "config/default.yaml:10:  query_timeout: 2s" },
      ]),
      text("elements-answer", ELEMENTS_ANSWER),
    ]),
  ], "super"),
};

// The gallery source is inline in both dev and static review. Keep one playable
// Blob URL for the page lifetime so the media URL guard treats it as local.
let clipUrl: string | undefined;
function reviewClip(): string {
  if (!clipUrl) {
    const bytes = Uint8Array.from(atob(clip.slice(clip.indexOf(",") + 1)), (char) => char.charCodeAt(0));
    clipUrl = URL.createObjectURL(new Blob([bytes], { type: "video/webm" }));
  }
  return clipUrl;
}

const GAPS_SESSION = "claude:render-gaps";
const GAPS_QUESTION = "gaps-question";
const gaps: RenderScenario = {
  title: "补充场景：子 agent、工作流、提问与媒体",
  sessionId: GAPS_SESSION,
  snapshot: () => {
    const snapshot = renderSnapshot(GAPS_SESSION, "检查预发验收结果", "claude", "acme-api", [
      finished("gaps-failed", "跑预发验收，把可用的记录发给我。", minutesAgo(12), [
        {
          kind: "rawNotice",
          id: "gaps-raw",
          event: "verification_snapshot",
          payload: "{\n  \"workflow\": \"session-check\",\n  \"artifact\": \"session-check.webm\",\n  \"complete\": false\n}",
        },
        {
          kind: "subagent", id: "subagent-failed", state: "failed", name: "Replay", agentType: "general-purpose",
          task: "读预发日志并回放慢请求",
          calls: [
            { id: "replay-read", kind: "read", summary: "/home/me/acme-api/reports/slow-requests.json", output: "{\"latency_ms\":2241,\"status\":504}" },
            { id: "replay-run", kind: "run", summary: "go run ./cmd/replay --input reports/slow-requests.json", output: "replay: fixture clock could not be initialized", failed: true },
          ],
          result: "回放在初始化时钟时中止。",
        },
        {
          kind: "workflow", id: "gaps-workflow", name: "预发验收",
          steps: [
            { label: "采集请求样本", state: "done" },
            { label: "回放慢请求", state: "failed" },
            { label: "生成汇总报告", state: "pending" },
          ],
        },
        {
          kind: "subagent", id: "subagent-background", state: "running", name: "Explore", agentType: "Explore",
          task: "整理回放工具能做什么", background: true, calls: [], startedAt: NOW - 95_000,
          progress: "Reading docs/replay.md", toolUses: 4, totalTokens: 27_900,
        },
        { kind: "notice", id: "gaps-error", tone: "error", text: "预发验收未完成：回放环境的时钟初始化失败。" },
        text("gaps-partial", "已保存回放中止前的画面和可用截图。"),
        {
          kind: "files", id: "gaps-media", files: [
            { id: "gaps-image", name: "session-pool.png", mime: "image/png", width: 160, height: 100, url: SAMPLE_PNG_BLUE },
            { id: "gaps-broken", name: "replay-overlay.png", mime: "image/png", width: 160, height: 100, url: "data:image/png;base64,AA==" },
            { id: "gaps-video", name: "session-check.webm", mime: "video/webm", width: 160, height: 90, size: 9639, url: reviewClip() },
          ],
        },
      ]),
      finished("gaps-handoff", "上次把什么验收步骤交给了 Keeper？", minutesAgo(8), [
        { ...legacyHandoff, sentAt: minutesAgo(7) },
      ]),
      running("gaps-running", "先看测试环境的日志，再问我用哪份回放数据。", [
        {
          kind: "subagent", id: "subagent-running", state: "running", name: "Diagnostics", agentType: "general-purpose",
          task: "核对回放时钟和测试样本", startedAt: NOW - 72_000, progress: "Running go test ./internal/replay", toolUses: 6, totalTokens: 41_200,
          calls: [
            { id: "diagnostics-read", kind: "read", summary: "/home/me/acme-api/config/replay.yaml", output: "fixture_clock: monotonic\nsample_count: 50" },
            { id: "diagnostics-run", kind: "run", summary: "go test ./internal/replay -run TestFixtureClock -v", output: "=== RUN   TestFixtureClock", running: true, startedAt: NOW - 11_000 },
          ],
        },
        {
          kind: "interaction", id: "gaps-card",
          interaction: {
            kind: "question",
            id: GAPS_QUESTION,
            state: "pending",
            questions: [{
              header: "回放数据",
              question: "下一轮用哪组请求样本？",
              multiSelect: false,
              options: [
                { label: "测试样本 (Recommended)", description: "用固定输入复现时钟问题。", preview: "source: fixtures/requests.json\nclock: monotonic\nsample_count: 50" },
                { label: "预发样本", description: "重放新采集的慢请求。", preview: "source: reports/slow-requests.json\nclock: recorded\nsample_count: 1200" },
              ],
            }],
          },
        },
      ]),
    ]);
    const session = snapshot.sessions[0]!;
    session.attention = "waiting";
    session.pendingCards = 1;
    session.escalation = {
      text: "下一轮用哪组请求样本？",
      at: NOW - 8000,
      card: { sessionId: GAPS_SESSION, interactionId: GAPS_QUESTION },
    };
    return snapshot;
  },
};

export const RENDER_SCENARIOS = {
  claude: agentScene("claude", "Claude Code"),
  codex: agentScene("codex", "Codex"),
  pi: agentScene("pi", "Pi"),
  agy: agentScene("agy", "Antigravity"),
  grok: agentScene("grok", "Grok"),
  elements,
  "streaming-claude": streamingScene("claude"),
  "streaming-codex": streamingScene("codex"),
  gaps,
} satisfies Record<string, RenderScenario>;
