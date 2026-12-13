import type {
  AgentKind,
  Block,
  HubSnapshot,
  SessionDetail,
  SessionView,
  TodoView,
  ToolCall,
  TurnView,
} from "@/model/types";

import { BUSY_DEFAULT, CAPS, MODELS } from "./caps";

// The default scenario: two computers (my-mac, dev-box), three projects,
// a Keeper per project, Leaders with Workers, and solo sessions; each of
// the five agents in at least one. Placeholders only (CLAUDE.md): no real
// machines, paths or people.

/** 2026-11-24 14:30 local time: fixtures never read the real clock. */
export const NOW = new Date(2026, 10, 24, 14, 30).getTime();
export const minutesAgo = (m: number) => NOW - m * 60_000;

export const SAMPLE_PNG_BLUE =
  "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAKAAAABkCAIAAACO1KzYAAABDElEQVR4nO3RsQmAMAAAweyPtRs4mVUWsE5j4wASeA5ugIcfx3kRNrYX8Kt38D0fYgyOMzjO4DiD4wyOMzjO4DiD4wyOMzjO4DiD4wyOMzjO4DiD4wyOMzjO4DiD4wyOMzjO4DiD4wyOMzjO4DiD4wyOMzjO4DiD4wyOMzjO4DiD4wyOMzjO4DiD4wyOMzjO4DiD4wyOMzjO4DiD4wyOMzjO4DiD4wyOMzjO4DiD4wyOMzjO4DiD4wyOMzjO4DiD4wyOMzjO4DiD4wyOMzjO4DiD4wyOMzjO4DiD4wyOMzjO4DiD4wyOMzjO4DiD4wyOMzjO4DiD4wyOMzjO4DiD4wyOMzjO4LjPYKoMjls8sXrZ42rUPwAAAABJRU5ErkJggg==";

export const SAMPLE_PNG_WARM =
  "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAKAAAABkCAIAAACO1KzYAAABDUlEQVR4nO3RsQmAMAAAweyPtRu4lROkcoQ0Ng4ggefgBnj4cZwXYWN7Ab96Bz/zJsbgOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI4zOM7gOIPjDI77DKbK4LgFcZW8rI1Z9d0AAAAASUVORK5CYII=";

function session(fields: Partial<SessionView> & Pick<SessionView, "id" | "title" | "project" | "machine" | "agent" | "role" | "attention">): SessionView {
  const { models, efforts } = MODELS[fields.agent];
  return {
    projectId: fields.projectId ?? fields.project,
    model: models[0] ?? "",
    effort: efforts[2] ?? efforts[0],
    permissionMode: CAPS[fields.agent].permissionModes[0],
    models,
    efforts,
    startedAt: minutesAgo(180),
    updatedAt: minutesAgo(5),
    busyDefault: BUSY_DEFAULT,
    caps: CAPS[fields.agent],
    context: CAPS[fields.agent].contextWindow ? { used: 64_000, window: 200_000 } : undefined,
    ...fields,
  };
}

/** A to-do list: the first `done` are done, the next one is in progress, the rest wait. */
export function todoList(texts: string[], done: number): TodoView[] {
  return texts.map((text, i) => ({ text, status: i < done ? "done" : i === done ? "in_progress" : "pending" }));
}

let blockSeq = 0;
const id = (prefix: string) => `${prefix}-${++blockSeq}`;

const text = (t: string, streaming = false): Block => ({ kind: "text", id: id("t"), text: t, streaming });
const thinking = (t: string, seconds: number, streaming = false): Block => ({ kind: "thinking", id: id("th"), text: t, seconds, streaming });
const tools = (...calls: ToolCall[]): Block => ({ kind: "tools", id: id("tools"), calls });
const run = (summary: string, output?: string, extra: Partial<ToolCall> = {}): ToolCall => ({ id: id("run"), kind: "run", summary, output, ...extra });
const read = (path: string): ToolCall => ({ id: id("read"), kind: "read", summary: path });
const search = (query: string): ToolCall => ({ id: id("search"), kind: "search", summary: query });
const edit = (path: string, diff: string, added: number, removed: number): ToolCall => ({ id: id("edit"), kind: "edit", summary: path, diff, added, removed });

const leader = (sessionId: string): Block => ({ kind: "leader", id: id("ld"), sessionId });

function turn(fields: Omit<TurnView, "id">): TurnView {
  return { id: id("turn"), ...fields };
}

const LOGIN_DIFF = `@@ -12,7 +12,9 @@
 export async function login(req: Request) {
-  const session = await db.sessions.find(req.token);
+  const session = await db.sessions.find(req.token, {
+    timeoutMs: 2_000,
+  });
   if (!session) throw new HttpError(401);
   return session;
 }`;

const TEST_DIFF = `@@ -0,0 +1,14 @@
+import { login } from "../src/login";
+
+test("login gives up after 2 s", async () => {
+  db.sessions.find = slowly(5_000);
+  await expect(login(request())).rejects.toThrow(HttpError);
+});`;

// --- Sessions ---------------------------------------------------------

const sessions: SessionView[] = [
  // acme-api
  session({
    id: "claude:k-acme",
    title: "acme-api Keeper",
    project: "acme-api",
    machine: "my-mac",
    agent: "claude",
    role: "keeper",
    attention: "quiet",
    brief: { goal: "acme-api Keeper", now: "登录超时在修；CI 和索引两项待处理" },
    startedAt: minutesAgo(60 * 26),
    updatedAt: minutesAgo(10),
  }),
  session({
    id: "claude:l-login",
    title: "修登录超时",
    project: "acme-api",
    machine: "my-mac",
    agent: "claude",
    role: "leader",
    parentId: "claude:k-acme",
    taskId: "t-login",
    attention: "working",
    emoji: "🚨",
    brief: { goal: "修登录超时", now: "压测通过，等 Worker 补完回归测试" },
    activity: "正在跑 npm test",
    turnStartedAt: minutesAgo(25),
    updatedAt: minutesAgo(1),
    context: { used: 151_000, window: 200_000 },
    workers: { total: 2, working: 1, waiting: 1, failed: 0 },
    startedAt: minutesAgo(130),
    todos: todoList(["找出慢的查询", "sessions.find 加 2 秒上限", "压测 p95 低于 800 ms", "补超时的回归测试", "把超时写进 README"], 3),
    editedFiles: 2,
    linesAdded: 9,
    linesRemoved: 1,
    recent: ["Edit src/db/sessions.ts", "Bash k6 run bench/login.js", "Bash npm test"],
  }),
  session({
    id: "codex:w-login-1",
    title: "查 session 查询为什么慢",
    project: "acme-api",
    machine: "my-mac",
    agent: "codex",
    role: "worker",
    parentId: "claude:l-login",
    taskId: "t-login",
    attention: "waiting",
    emoji: "🔍",
    brief: { goal: "查 session 查询为什么慢", now: "压测脚本待批准", ask: "允许运行 npm run bench:login？" },
    effort: "high",
    permissionMode: "auto",
    turnStartedAt: minutesAgo(12),
    updatedAt: minutesAgo(3),
  }),
  session({
    id: "claude:w-login-2",
    title: "补登录超时的回归测试",
    project: "acme-api",
    machine: "dev-box",
    agent: "claude",
    role: "worker",
    parentId: "claude:l-login",
    taskId: "t-login",
    attention: "working",
    emoji: "🧪",
    brief: { goal: "补登录超时的回归测试", now: "正在运行 3 个新用例" },
    model: "Sonnet 5.5",
    turnStartedAt: minutesAgo(8),
    updatedAt: minutesAgo(1),
  }),
  session({
    id: "grok:l-ci",
    title: "CI 提速到 5 分钟内",
    project: "acme-api",
    machine: "dev-box",
    agent: "grok",
    role: "leader",
    parentId: "claude:k-acme",
    taskId: "t-ci",
    attention: "waiting",
    emoji: "⏱️",
    brief: { goal: "CI 提速到 5 分钟内", now: "依赖缓存能省 3 分钟", ask: "缓存放哪：GitHub Actions cache 还是自建的 S3？" },
    escalation: {
      text: "缓存放哪：GitHub Actions cache 还是自建的 S3？",
      card: { sessionId: "grok:l-ci", interactionId: "ix-grok-cache" },
      // It asks with what it measured (docs/layout.md 11.2: files under the question).
      files: [
        { name: "ci-timing.png", kind: "image" },
        { name: "ci.yml", kind: "file" },
      ],
      at: minutesAgo(4),
    },
    turnStartedAt: minutesAgo(30),
    updatedAt: minutesAgo(4),
    workers: { total: 1, working: 0, waiting: 0, failed: 1 },
    startedAt: minutesAgo(125),
    todos: todoList(["量一遍现在每一步多久", "测试分 4 片跑", "依赖加缓存", "main 上跑一次看总时长"], 2),
    editedFiles: 1,
    linesAdded: 18,
    linesRemoved: 4,
    recent: ["Read test/cart.test.ts", "Bash npm test -- --shard=3/4", "依赖缓存能省 3 分钟，存放位置待确认"],
  }),
  session({
    id: "claude:l-index",
    title: "给 sessions 表加索引",
    project: "acme-api",
    machine: "my-mac",
    agent: "claude",
    role: "leader",
    parentId: "claude:k-acme",
    attention: "waiting",
    emoji: "🗂️",
    brief: { goal: "给 sessions 表加索引", now: "Worker 要先在 staging 上建一次", ask: "允许在 staging 上建索引？" },
    // A Worker's card, passed up through its Leader: the Worker is not named.
    escalation: {
      text: "要在 staging 上建索引（不锁表），允许吗？",
      card: { sessionId: "codex:w-index", interactionId: "ix-index-staging" },
      at: minutesAgo(6),
    },
    turnStartedAt: minutesAgo(9),
    updatedAt: minutesAgo(6),
    workers: { total: 1, working: 0, waiting: 1, failed: 0 },
    startedAt: minutesAgo(40),
    todos: todoList(["看 sessions 表的慢查询", "写建索引的迁移", "在 staging 上建一次量时间"], 2),
    editedFiles: 1,
    linesAdded: 12,
    linesRemoved: 0,
    recent: ["Read src/db/schema.sql", "Write migrations/0042_sessions_token_index.sql", "Worker 要先在 staging 上建一次"],
  }),
  session({
    id: "codex:w-index",
    title: "在 staging 上建索引",
    project: "acme-api",
    machine: "dev-box",
    agent: "codex",
    role: "worker",
    parentId: "claude:l-index",
    attention: "waiting",
    emoji: "🗂️",
    brief: { goal: "在 staging 上建索引", now: "等允许" },
    turnStartedAt: minutesAgo(8),
    updatedAt: minutesAgo(6),
  }),
  session({
    id: "claude:s-plan",
    title: "重写限流中间件",
    project: "acme-api",
    machine: "my-mac",
    agent: "claude",
    role: "solo",
    attention: "waiting",
    emoji: "🧩",
    brief: { goal: "重写限流中间件", now: "计划待批", ask: "批准计划？" },
    escalation: { text: "计划写好了，批准吗？", card: { sessionId: "claude:s-plan", interactionId: "ix-plan" }, at: minutesAgo(9) },
    permissionMode: "plan",
    updatedAt: minutesAgo(9),
  }),
  // Three questions at once: the card asks them one at a time (ui-polish U4).
  session({
    id: "claude:s-onboard",
    title: "新用户引导",
    project: "web-shop",
    machine: "dev-box",
    agent: "claude",
    role: "solo",
    attention: "waiting",
    emoji: "👋",
    brief: { goal: "新用户引导", now: "引导页的草图画好了，有三个问题待回答", ask: "三个问题" },
    escalation: { text: "引导放在哪一步、上哪些平台、用什么语气？", card: { sessionId: "claude:s-onboard", interactionId: "ix-onboard" }, at: minutesAgo(3) },
    updatedAt: minutesAgo(3),
  }),
  session({
    id: "claude:s-slog",
    title: "日志库换成 slog",
    project: "acme-api",
    machine: "my-mac",
    agent: "claude",
    role: "solo",
    attention: "new",
    emoji: "☕",
    brief: { goal: "日志库换成 slog", now: "改完 14 个文件，测试都过了", outcome: "改了 14 个文件，测试全过" },
    model: "Sonnet 5.5",
    updatedAt: minutesAgo(15),
  }),
  // web-shop
  session({
    id: "codex:k-shop",
    title: "web-shop Keeper",
    project: "web-shop",
    machine: "dev-box",
    agent: "codex",
    role: "keeper",
    attention: "waiting",
    brief: { goal: "web-shop Keeper", now: "结账页改版到了验收，截图在任务里" },
    // A Leader's question, passed up through its Keeper (docs/layout.md 11.2).
    escalation: {
      text: "满减和折扣券能不能叠加？代码里都能，产品文档没写。",
      fromId: "claude:l-coupon",
      options: ["能叠加", "只用力度大的那张"],
      at: minutesAgo(5),
    },
    startedAt: minutesAgo(60 * 50),
    updatedAt: minutesAgo(5),
  }),
  session({
    id: "agy:l-checkout",
    title: "结账页改版",
    project: "web-shop",
    machine: "dev-box",
    agent: "agy",
    role: "leader",
    parentId: "codex:k-shop",
    taskId: "t-checkout",
    attention: "working",
    emoji: "🛒",
    brief: { goal: "结账页改版", now: "截好了 360 和 1280 的图，等定时任务再查一次" },
    activity: "等 15:00 的定时唤醒",
    turnStartedAt: minutesAgo(42),
    updatedAt: minutesAgo(6),
    workers: { total: 0, working: 0, waiting: 0, failed: 0 },
    startedAt: minutesAgo(60 * 5),
    todos: todoList(["拆出单页的结账组件", "旧地址跳转到新页", "埋点和 A/B 分流照旧", "e2e 补 4 个用例", "截 360 和 1280 的图", "等支付回调再查一次"], 5),
    editedFiles: 7,
    linesAdded: 186,
    linesRemoved: 74,
    recent: ["Bash npm run e2e", "Bash node scripts/shot.js 360 1280", "截好了 360 和 1280 的图"],
  }),
  session({
    id: "claude:l-coupon",
    title: "理清优惠券叠加规则",
    project: "web-shop",
    machine: "dev-box",
    agent: "claude",
    role: "leader",
    parentId: "codex:k-shop",
    attention: "quiet",
    emoji: "🎟️",
    brief: { goal: "理清优惠券叠加规则", now: "问 Keeper 了：满减和折扣券能不能叠加" },
    model: "Sonnet 5.5",
    startedAt: minutesAgo(50),
    workers: { total: 0, working: 0, waiting: 0, failed: 0 },
    todos: todoList(["读优惠券的计算代码", "列出所有能叠加的组合", "按定下的规则补测试"], 2),
    editedFiles: 0,
    linesAdded: 0,
    linesRemoved: 0,
    recent: ["Read src/cart/coupon.ts", "Grep stackable", "问 Keeper 了：满减和折扣券能不能叠加"],
    updatedAt: minutesAgo(5),
  }),
  session({
    id: "codex:s-old",
    title: "README 加上部署说明",
    project: "web-shop",
    machine: "dev-box",
    agent: "codex",
    role: "solo",
    attention: "quiet",
    ended: true,
    emoji: "📝",
    brief: { goal: "README 加上部署说明", now: "写完了", outcome: "加了「部署」一节" },
    updatedAt: minutesAgo(60 * 20),
  }),
  // notes
  session({
    id: "claude:k-notes",
    title: "notes Keeper",
    project: "notes",
    machine: "my-mac",
    agent: "claude",
    role: "keeper",
    attention: "quiet",
    brief: { goal: "notes Keeper", now: "11 月的读书清单整理好了" },
    startedAt: minutesAgo(60 * 70),
    updatedAt: minutesAgo(25),
  }),
  session({
    id: "grok:l-reading",
    title: "整理 11 月读书清单",
    project: "notes",
    machine: "my-mac",
    agent: "grok",
    role: "leader",
    parentId: "claude:k-notes",
    attention: "new",
    emoji: "📖",
    brief: { goal: "整理 11 月读书清单", now: "列好 12 本，按主题分了 4 组", outcome: "写在 reading/2026-11.md" },
    startedAt: minutesAgo(60),
    workers: { total: 0, working: 0, waiting: 0, failed: 0 },
    todos: todoList(["收集 11 月读过的书", "按主题分组", "写成 reading/2026-11.md"], 3),
    editedFiles: 1,
    linesAdded: 64,
    linesRemoved: 0,
    recent: ["Read reading/2026-10.md", "Write reading/2026-11.md", "列好 12 本，按主题分了 4 组"],
    updatedAt: minutesAgo(25),
  }),
  session({
    id: "pi:s-notes",
    title: "整理本周读书笔记",
    project: "notes",
    machine: "my-mac",
    agent: "pi",
    role: "solo",
    attention: "waiting",
    emoji: "📚",
    brief: { goal: "整理本周读书笔记", now: "找到 3 篇重复的草稿", ask: "把 3 篇草稿合成一篇？" },
    escalation: { text: "把 3 篇草稿合成一篇？", card: { sessionId: "pi:s-notes", interactionId: "ix-pi-merge" }, at: minutesAgo(2) },
    updatedAt: minutesAgo(2),
  }),
  session({
    id: "grok:s-research",
    title: "查 Rust 和 Go 的协程调度差别",
    project: "notes",
    machine: "my-mac",
    agent: "grok",
    role: "solo",
    attention: "quiet",
    emoji: "🔬",
    brief: { goal: "查 Rust 和 Go 的协程调度差别", now: "写了一页对比" },
    updatedAt: minutesAgo(90),
  }),
  // Solo session outside any git repository: empty projectId stays in 「独行」 (§12.7).
  session({
    id: "claude:s-scratch",
    title: "写个一次性数据清洗脚本",
    project: "",
    projectId: "",
    machine: "my-mac",
    agent: "claude",
    role: "solo",
    attention: "quiet",
    emoji: "🧹",
    brief: { goal: "写个一次性数据清洗脚本", now: "整理了 CSV 列名，还没跑" },
    startedAt: minutesAgo(75),
    updatedAt: minutesAgo(45),
  }),
  // The user's own agent: no project, never a list row (docs/redesign.md 8, docs/layout.md 12.7).
  session({
    id: "claude:super",
    title: "Fire Keeper",
    project: "",
    projectId: "",
    machine: "my-mac",
    agent: "claude",
    role: "super",
    attention: "quiet",
    brief: { goal: "Fire Keeper", now: "记下了，周五 10:00 提醒你。" },
    handoffs: [
      {
        id: "fk-handoff-sent",
        projectId: "web-shop",
        text: "首页红点在手机上太小、看不清。请把它放大到和状态点一样，并在 360 宽的屏幕上截一张图给我看。",
        state: "sent",
        createdAt: minutesAgo(68),
        smithId: "codex:k-shop",
      },
      {
        id: "fk-handoff-draft",
        projectId: "acme-api",
        text:
          "两件和登录有关的事，一起看：\n" +
          "1. 登录页加「记住我」：勾上以后 30 天内不用再登录；没勾的照旧关浏览器就退出。\n" +
          "2. 上周说的登录太慢：手机上从点「登录」到进首页要 4 秒多，先查是哪一步慢。\n" +
          "做不做、先做哪件由你定；拆好了在账本里记一条，我会转告。",
        state: "draft",
        createdAt: minutesAgo(34),
        smithId: "claude:k-acme",
      },
    ],
    startedAt: minutesAgo(60 * 24 * 30),
    updatedAt: minutesAgo(35),
  }),
];

// --- Conversations ----------------------------------------------------

const SHARD_FAIL = `FAIL test/cart.test.ts
  ● 购物车 › 合并优惠 › 满减和折扣一起用

    expect(received).toBe(expected)

    Expected: 90
    Received: 85

      41 |   const total = applyCoupons(cart, [fullReduction, discount]);
      42 |   expect(total).toBe(90);
         |                 ^
      43 | });

    at Object.<anonymous> (test/cart.test.ts:42:17)

Tests: 1 failed, 47 passed, 48 total`;

const details: Record<string, SessionDetail> = {
  "claude:l-login": {
    turns: [
      turn({
        cause: "team",
        prompt: "Keeper 开的任务：修登录超时。高峰期登录 p95 超过 3 秒，用户投诉。验收：p95 低于 800 ms，有回归测试。",
        digest: "Keeper 开的任务 → 找到原因：session 查询没有超时",
        startedAt: minutesAgo(130),
        endedAt: minutesAgo(95),
        state: "done",
        blocks: [
          thinking("先看登录路径上的数据库调用，再看监控里的慢查询。", 8),
          tools(read("src/login.ts"), read("src/db/sessions.ts"), search("sessions.find"), run("npm run logs:slow -- --since 1d", "14 slow queries, all sessions.find, p95 3.4 s")),
          {
            kind: "subagent",
            id: id("sub"),
            name: "Explore",
            agentType: "Explore",
            task: "找出所有调用 sessions.find 的地方",
            state: "done",
            calls: [search("sessions.find("), read("src/middleware/auth.ts"), read("src/routes/admin.ts")],
            result: "3 处调用，都没有超时参数：\n\n- `src/middleware/auth.ts:42`\n- `src/routes/admin.ts:17`\n- `src/routes/admin.ts:88`",
            startedAt: minutesAgo(128),
            endedAt: minutesAgo(127),
            toolUses: 3,
            totalTokens: 18_400,
          },
          text("找到原因了：`sessions.find` 没有超时，高峰期连接池被慢查询占满，登录就排队。\n\n计划：\n\n1. 给 `sessions.find` 加 2 秒上限，超时返回 503；\n2. 开两个 Worker：一个查查询本身为什么慢，一个补回归测试。"),
        ],
      }),
      turn({
        cause: "you",
        prompt: "可以，按这个做。超时之后记一条告警日志。",
        digest: "按计划做，超时记告警 → 加了 2 秒超时和告警，开了 2 个 Worker",
        startedAt: minutesAgo(60),
        endedAt: minutesAgo(40),
        state: "done",
        blocks: [
          tools(edit("src/db/sessions.ts", LOGIN_DIFF, 3, 1), edit("test/login-timeout.test.ts", TEST_DIFF, 6, 0), run("npm test -- login", "Tests: 12 passed, 12 total")),
          { kind: "team", id: id("team"), texts: ["Leader → Worker：查 session 查询为什么慢，给出索引建议。", "Leader → Worker：补登录超时的回归测试，覆盖 503 路径。"] },
          text("加好了：超时 2 秒，超时时记一条 `warn` 日志。开了两个 Worker，一个查查询为什么慢，一个补测试。"),
        ],
      }),
      turn({
        cause: "background",
        prompt: "后台任务结束：k6 压测",
        digest: "压测 p95 620 ms",
        startedAt: minutesAgo(32),
        endedAt: minutesAgo(30),
        state: "done",
        unseen: true,
        blocks: [text("压测跑完：p95 **620 ms**，达标（要求 800 ms 以内）。")],
      }),
      turn({
        cause: "you",
        prompt: "再把 CI 里的测试也跑一遍，顺便看看有没有别的慢查询。",
        startedAt: minutesAgo(25),
        state: "running",
        blocks: [
          thinking("先跑全量测试，同时用工作流把三个服务的慢查询日志过一遍。", 4),
          {
            kind: "workflow",
            id: id("wf"),
            name: "慢查询巡检",
            steps: [
              { label: "auth 服务", state: "done" },
              { label: "orders 服务", state: "done" },
              { label: "billing 服务", state: "running" },
              { label: "汇总", state: "pending" },
            ],
          },
          tools(run("npm test", undefined, { running: true, startedAt: NOW - 12_000 })),
          text("正在运行全量测试，已经过了 182 个，", true),
        ],
      }),
    ],
    queued: [
      { id: "q-1", text: "测试过了就合进 main，别推。" },
      { id: "q-2", text: "顺便把超时时间写进 README 的配置一节。" },
    ],
    background: [
      { id: "bg-1", kind: "shell", description: "npm test（全量）", state: "running", startedAt: minutesAgo(3) },
      {
        id: "bg-2",
        kind: "shell",
        description: "k6 压测",
        summary: "p95 从 2.4 s 降到 420 ms（exit code 0）",
        state: "completed",
        startedAt: minutesAgo(36),
        endedAt: minutesAgo(30),
      },
      {
        id: "bg-3",
        kind: "monitor",
        description: "盯着 staging 的错误率",
        summary: "连续 15 分钟错误率为 0，已手动停掉",
        state: "stopped",
        startedAt: minutesAgo(55),
        endedAt: minutesAgo(40),
      },
      {
        id: "bg-4",
        kind: "workflow",
        description: "回归镜像构建",
        summary: "acme-api-test:local 构建完成",
        state: "completed",
        startedAt: minutesAgo(62),
        endedAt: minutesAgo(58),
      },
      {
        id: "bg-5",
        kind: "shell",
        description: "试跑第 3 片超时测试",
        summary: "超时用例重试失败（exit code 1）",
        state: "failed",
        startedAt: minutesAgo(75),
        endedAt: minutesAgo(71),
      },
      ...Array.from({ length: 18 }, (_, i) => {
        const index = i + 6;
        const start = 80 + i * 5;
        return {
          id: `bg-${index}`,
          kind: (i % 4 === 0 ? "agent" : i % 4 === 1 ? "schedule" : i % 4 === 2 ? "monitor" : "shell") as
            | "agent"
            | "schedule"
            | "monitor"
            | "shell",
          description: `历史检查任务 #${index}`,
          ...(i < 3 ? { summary: `检查批次 #${index} 已通过` } : {}),
          state: "completed" as const,
          startedAt: minutesAgo(start),
          endedAt: minutesAgo(start - 2),
        };
      }),
    ],
  },
  "codex:w-login-1": {
    turns: [
      turn({
        cause: "team",
        prompt: "Leader 开的任务：查 session 查询为什么慢，给出索引建议。",
        startedAt: minutesAgo(12),
        state: "running",
        blocks: [
          tools(run("psql -c 'EXPLAIN ANALYZE SELECT * FROM sessions WHERE token = $1'", "Seq Scan on sessions (cost=0.00..18420.00) actual time=2841 ms")),
          text("`sessions.token` 上没有索引，走的是全表扫描。"),
          { kind: "interjection", id: id("int"), text: "顺便看一下 expires_at 要不要一起建复合索引" },
          text("好，复合索引也一起比较。先用压测脚本量一下现在的基线。"),
          {
            kind: "interaction",
            id: id("ix"),
            interaction: {
              kind: "permission",
              id: "ix-codex-bench",
              tool: "shell",
              summary: "npm run bench:login",
              reason: "量一下加索引前的基线",
              scopes: ["once", "session", "always"],
              alwaysNote: "以 npm run bench 开头的命令以后都不再问",
              rejectWithMessage: true,
              canHandBack: true,
              state: "pending",
            },
          },
        ],
      }),
    ],
    queued: [],
    background: [],
  },
  "claude:w-login-2": {
    turns: [
      turn({
        cause: "team",
        prompt: "Leader 开的任务：补登录超时的回归测试，覆盖 503 路径。",
        startedAt: minutesAgo(8),
        state: "running",
        blocks: [tools(read("test/login-timeout.test.ts"), edit("test/login-timeout.test.ts", TEST_DIFF, 6, 0), run("npm test -- login-timeout", undefined, { running: true, startedAt: NOW - 41_000 }))],
      }),
    ],
    queued: [],
    background: [],
  },
  "grok:l-ci": {
    turns: [
      turn({
        cause: "team",
        prompt: "Keeper 开的任务：CI 提速到 5 分钟内。",
        digest: "Keeper 开的任务 → 现在 9 分 12 秒，依赖安装占 3 分钟",
        startedAt: minutesAgo(70),
        endedAt: minutesAgo(55),
        state: "done",
        blocks: [
          tools(read(".github/workflows/ci.yml"), run("gh run view --log 1024 | grep -c 'npm ci'", "1")),
          text("现在一次 CI 要 **9 分 12 秒**：\n\n| 步骤 | 时间 |\n| --- | --- |\n| 安装依赖 | 3 分 05 秒 |\n| 测试 | 4 分 40 秒 |\n| 构建 | 1 分 27 秒 |\n\n依赖缓存能省下大约 3 分钟，测试分片能再省 2 分钟。"),
        ],
      }),
      turn({
        cause: "continue",
        prompt: "接着做：测试分片",
        startedAt: minutesAgo(30),
        state: "running",
        blocks: [
          // One shard failed, then passed on a rerun: the process line says 「1 个出错」 and opens (ui-guidelines 7.9).
          tools(
            run("npm test -- --shard=1/4", "Tests: 46 passed, 46 total", { startedAt: minutesAgo(29), endedAt: minutesAgo(29) + 52_000 }),
            run("npm test -- --shard=3/4", SHARD_FAIL, { failed: true, startedAt: minutesAgo(28), endedAt: minutesAgo(28) + 61_000 }),
            read("test/cart.test.ts"),
            run("npm test -- --shard=3/4", "Tests: 48 passed, 48 total", { startedAt: minutesAgo(25), endedAt: minutesAgo(25) + 49_000 }),
          ),
          text("分片试过了，4 片的时候测试是 1 分 50 秒。缓存位置待确认："),
          {
            kind: "interaction",
            id: id("ix"),
            interaction: {
              kind: "question",
              id: "ix-grok-cache",
              questions: [
                {
                  header: "缓存",
                  question: "依赖缓存放哪？",
                  multiSelect: false,
                  options: [
                    { label: "GitHub Actions cache", description: "不用维护，10 GB 上限，偶尔被清" },
                    { label: "自建 S3 (Recommended)", description: "要配密钥，没有上限，跨仓库共用" },
                  ],
                },
              ],
              state: "pending",
            },
          },
        ],
      }),
    ],
    queued: [],
    background: [{ id: "bg-ci", kind: "shell", description: "试跑 4 片测试", state: "failed", startedAt: minutesAgo(20), endedAt: minutesAgo(18) }],
  },
  "claude:s-plan": {
    turns: [
      turn({
        cause: "you",
        prompt: "限流中间件现在是按 IP 的，改成按账号，先给我计划。",
        startedAt: minutesAgo(14),
        state: "running",
        blocks: [
          thinking("现在的中间件在 src/middleware/ratelimit.ts，用的是内存计数。按账号限流要放到 redis，否则多实例不准。", 21),
          tools(read("src/middleware/ratelimit.ts"), read("src/config.ts"), search("rateLimit(")),
          {
            kind: "interaction",
            id: id("ix"),
            interaction: {
              kind: "plan",
              id: "ix-plan",
              acceptEditsMode: "acceptEdits",
              markdown:
                "## 按账号限流\n\n1. 计数从内存挪到 redis（`INCR` + `EXPIRE`），多实例共用；\n2. key 从 IP 换成账号 id，没登录的还按 IP；\n3. 上限写进配置：默认每分钟 120 次；\n4. 补测试：同一账号两台机器打进来，合起来算。\n\n不改：返回码还是 429，响应头不变。\n\n## 上线\n\n1. 先在 staging 开一天，只记日志不拦；\n2. 看日志里会被拦的账号，确认没有误伤；\n3. 正式打开，盯一小时 429 的比例。\n\n## 风险\n\n- redis 挂了时放行，不拦；\n- 共用账号（团队账号）会更早撞到上限，先给它们单独的配额。",
              state: "pending",
            },
          },
        ],
      }),
    ],
    queued: [],
    background: [],
  },
  "claude:s-onboard": {
    turns: [
      turn({
        cause: "you",
        prompt: "给新用户做个引导，先问我几件事再动手。",
        startedAt: minutesAgo(4),
        state: "running",
        blocks: [
          tools(read("src/pages/signup.tsx"), read("src/pages/home.tsx")),
          text("注册到首页之间可以插一段引导。动手前有三个问题待回答："),
          {
            kind: "interaction",
            id: id("ix"),
            interaction: {
              kind: "question",
              id: "ix-onboard",
              questions: [
                {
                  header: "位置",
                  question: "引导放在哪一步？",
                  multiSelect: false,
                  options: [
                    { label: "注册完马上", description: "人人都看到，可能嫌烦" },
                    { label: "第一次进首页 (Recommended)", description: "有内容可指，能跳过" },
                    { label: "第一次下单前", description: "最相关，但看到的人少" },
                  ],
                },
                {
                  header: "平台",
                  question: "上哪些平台？",
                  multiSelect: true,
                  options: [
                    { label: "Web" },
                    { label: "iOS" },
                    { label: "Android" },
                  ],
                },
                {
                  header: "语气",
                  question: "文案用什么语气？",
                  multiSelect: false,
                  options: [
                    { label: "简洁", description: "一句话一步" },
                    { label: "活泼", description: "带一点玩笑" },
                  ],
                },
              ],
              state: "pending",
            },
          },
        ],
      }),
    ],
    queued: [],
    background: [],
  },
  "claude:s-slog": {
    turns: [
      turn({
        cause: "you",
        prompt: "把 logrus 都换成 slog，保持字段名不变。",
        digest: "logrus 换成 slog → 改了 14 个文件，测试全过",
        startedAt: minutesAgo(48),
        endedAt: minutesAgo(15),
        state: "done",
        unseen: true,
        blocks: [
          tools(search("logrus."), run("go test ./...", "ok  	acme/api	3.214s")),
          text("换完了：14 个文件，字段名都没变。`go test ./...` 全过。"),
        ],
      }),
    ],
    queued: [],
    background: [],
  },
  "codex:k-shop": {
    turns: [
      turn({
        cause: "you",
        prompt: "结账页按新设计稿改，顺便把优惠券的规则理一下。",
        digest: "结账页改版、理优惠券规则 → 开了 2 个 Leader",
        startedAt: minutesAgo(125),
        endedAt: minutesAgo(118),
        state: "done",
        blocks: [
          text("拆成两件，各开一个 Leader："),
          leader("agy:l-checkout"),
          leader("claude:l-coupon"),
        ],
      }),
      turn({
        cause: "you",
        prompt: "结账页改版做到哪了？",
        digest: "问进度 → 到了验收，截图在任务里",
        startedAt: minutesAgo(20),
        endedAt: minutesAgo(18),
        state: "done",
        unseen: true,
        blocks: [text("结账页改版到了验收：360 和 1280 两种宽度的截图、一段下单录屏都在任务里。")],
      }),
      turn({
        cause: "team",
        prompt: "Leader 求助（理清优惠券叠加规则）：满减和折扣券能不能叠加？",
        digest: "转来一个提问待回答",
        startedAt: minutesAgo(6),
        endedAt: minutesAgo(5),
        state: "done",
        blocks: [text("**满减和折扣券能不能叠加？** 现在的代码两种能一起用，产品文档没写。你定了我转给 Leader。")],
      }),
    ],
    queued: [],
    background: [],
  },
  "claude:l-coupon": {
    turns: [
      turn({
        cause: "team",
        prompt: "Keeper 开的任务：理清优惠券叠加规则，写进文档，补测试。",
        digest: "Keeper 开的任务 → 规则有一处要定，问了 Keeper",
        startedAt: minutesAgo(50),
        endedAt: minutesAgo(6),
        state: "done",
        blocks: [
          tools(search("applyCoupon("), read("src/cart/coupons.ts"), run("npm test -- coupons", "Tests: 18 passed")),
          text("规则理出来了，只有一处没定：满减和折扣券能不能叠加。代码现在允许，文档没写。问 Keeper 了。"),
        ],
      }),
    ],
    queued: [],
    background: [],
  },
  "claude:l-index": {
    turns: [
      turn({
        cause: "team",
        prompt: "Keeper 开的任务：sessions 表的 token 列加索引，不能锁表。",
        startedAt: minutesAgo(9),
        state: "running",
        blocks: [
          thinking("线上表 4000 万行，只能 CREATE INDEX CONCURRENTLY。先在 staging 上量一次要多久。", 6),
          tools(read("db/migrations/0042_sessions.sql"), run("psql \"$STAGING_URL\" -c 'SELECT count(*) FROM sessions'", "41 862 113")),
          { kind: "team", id: id("team"), texts: ["Leader → Worker：在 staging 上建索引，记下花了多久。"] },
          text("开了一个 Worker 在 staging 上建索引，它要先得到允许。"),
        ],
      }),
    ],
    queued: [],
    background: [],
  },
  "codex:w-index": {
    turns: [
      turn({
        cause: "team",
        prompt: "Leader 开的任务：在 staging 上建索引，记下花了多久。",
        startedAt: minutesAgo(8),
        state: "running",
        blocks: [
          {
            kind: "interaction",
            id: id("ix"),
            interaction: {
              kind: "permission",
              id: "ix-index-staging",
              tool: "shell",
              summary: "psql \"$STAGING_URL\" -c 'CREATE INDEX CONCURRENTLY idx_sessions_token ON sessions (token)'",
              reason: "在 staging 上先建一次，量一下要多久",
              // Changes a database: never allowed for good (ui-guidelines 6.4).
              scopes: ["once", "session", "always"],
              destructive: true,
              destructiveReason: "会在 staging 数据库里直接建索引",
              canHandBack: true,
              state: "pending",
            },
          },
        ],
      }),
    ],
    queued: [],
    background: [],
  },
  "claude:k-notes": {
    turns: [
      turn({
        cause: "you",
        prompt: "把这个月读的书整理一下，按主题分。",
        digest: "整理读书清单 → 开了 Leader",
        startedAt: minutesAgo(62),
        endedAt: minutesAgo(60),
        state: "done",
        blocks: [text("开了一个 Leader 去整理："), leader("grok:l-reading")],
      }),
    ],
    queued: [],
    background: [],
  },
  "grok:l-reading": {
    turns: [
      turn({
        cause: "team",
        prompt: "Keeper 开的任务：整理 11 月读书清单，按主题分组。",
        digest: "Keeper 开的任务 → 列好 12 本，分了 4 组",
        startedAt: minutesAgo(60),
        endedAt: minutesAgo(25),
        state: "done",
        unseen: true,
        blocks: [
          tools(search("2026-11"), edit("reading/2026-11.md", "@@ -0,0 +1,4 @@\n+## 系统\n+- 《数据密集型应用系统设计》\n+## 写作\n+- 《风格感觉》", 4, 0)),
          text("列好了 12 本，分成系统、写作、历史、闲书 4 组，写在 `reading/2026-11.md`。"),
        ],
      }),
    ],
    queued: [],
    background: [],
  },
  // Layout H draws this as a chat (docs/layout.md 12.4): a note, a long answer
  // with code, handoffs sent and still to send, tool lines (one with a
  // failed step), a day line and time lines.
  "claude:super": {
    turns: [
      turn({
        cause: "you",
        prompt: "想到一个：登录页可以加「记住我」。",
        digest: "登录页加「记住我」 → 记下了",
        startedAt: minutesAgo(60 * 22),
        endedAt: minutesAgo(60 * 22 - 1),
        state: "done",
        blocks: [tools(edit("notes/ideas.md", "@@ -3,0 +4 @@\n+- 登录页加「记住我」", 1, 0)), text("记下了，放在「产品想法」里。")],
      }),
      turn({
        cause: "you",
        prompt: "Rust 的 async drop 现在什么进展？给个能跑的例子。",
        digest: "async drop 进展 → 还在实验",
        startedAt: minutesAgo(60 * 5 + 20),
        endedAt: minutesAgo(60 * 5 + 18),
        state: "done",
        blocks: [
          tools(
            { id: "fk-web-1", kind: "web", summary: "rust async drop tracking issue" },
            { id: "fk-web-2", kind: "web", summary: "https://blog.example.com/async-drop", failed: true, output: "403 Forbidden" },
            search("async drop"),
            read("notes/rust.md"),
          ),
          text(
            "还在实验阶段，稳定版里没有。要点：\n\n" +
              "- 夜间版有 `async_drop` 特性开关，接口还会变；\n" +
              "- 现在常见的做法是显式写一个 `async fn close(self)`，用完自己调；\n" +
              "- 有人用 `Drop` 里 `spawn` 一个任务兜底，但拿不到结果，出错也没人知道。\n\n" +
              "能跑的例子（稳定版）：\n\n" +
              "```rust\n" +
              "struct Conn { inner: tokio::net::TcpStream }\n\n" +
              "impl Conn {\n" +
              "    async fn close(mut self) -> std::io::Result<()> {\n" +
              "        use tokio::io::AsyncWriteExt;\n" +
              "        self.inner.shutdown().await // flush and say goodbye before it goes\n" +
              "    }\n" +
              "}\n" +
              "```\n\n" +
              "| 做法 | 能拿到错误 | 要记得调 |\n| --- | --- | --- |\n| 显式 `close()` | 能 | 要 |\n| `Drop` 里 `spawn` | 不能 | 不用 |\n\n" +
              "放进「想看的」了，周末可以对着例子试。",
          ),
        ],
      }),
      turn({
        cause: "you",
        prompt: "首页的红点太小，手机上看不清。交给 web-shop。",
        digest: "首页红点太小 → 已交给 web-shop",
        startedAt: minutesAgo(70),
        endedAt: minutesAgo(69),
        state: "done",
        blocks: [
          tools(read("ledger/web-shop.md")),
          text("写好了，你看一下再发："),
        ],
      }),
      turn({
        cause: "you",
        prompt: "交给 acme-api：登录页加「记住我」，连同上周说的登录太慢一起看。",
        digest: "交给 acme-api → 已写好，待发送",
        startedAt: minutesAgo(36),
        endedAt: minutesAgo(35),
        state: "done",
        blocks: [
          tools(read("notes/ideas.md"), read("ledger/acme-api.md")),
          text("写好了，你看一下再发："),
        ],
      }),
      turn({
        cause: "you",
        prompt: "提醒我周五把发票交了。",
        digest: "周五交发票 → 记下了",
        startedAt: minutesAgo(12),
        endedAt: minutesAgo(12),
        state: "done",
        blocks: [tools(edit("notes/reminders.md", "@@ -1,0 +2 @@\n+- 周五 10:00 交发票", 1, 0)), text("记下了，周五 10:00 提醒你。")],
      }),
    ],
    suggestions: ["这周还有什么没做完？", "周五的提醒改到 9 点"],
    queued: [],
    background: [],
  },
  "agy:l-checkout": {
    turns: [
      turn({
        cause: "team",
        prompt: "Keeper 开的任务：结账页改版，按设计稿，手机和桌面都要过。",
        digest: "Keeper 开的任务 → 改完了，截了图",
        startedAt: minutesAgo(120),
        endedAt: minutesAgo(60),
        state: "done",
        blocks: [
          tools(edit("src/pages/checkout.tsx", "@@ -40,6 +40,8 @@\n   <Summary order={order} />\n+  <Coupon onApply={applyCoupon} />\n+  <PayButton total={order.total} />\n   </Page>", 2, 0), run("npm run e2e -- checkout", "4 passed")),
          text("改完了，e2e 4 个都过。截了 360 和 1280 两张图，录了一段下单。"),
        ],
      }),
      turn({
        cause: "wake",
        prompt: "定时唤醒：14:00 复查 staging",
        startedAt: minutesAgo(42),
        state: "running",
        blocks: [
          text("staging 上结账页正常。15:00 再查一次支付回调。"),
          { kind: "notice", id: id("n"), tone: "info", text: "下一次定时唤醒：15:00" },
        ],
      }),
    ],
    queued: [],
    background: [{ id: "bg-agy", kind: "monitor", description: "盯着支付回调", state: "running", startedAt: minutesAgo(42) }],
  },
  "codex:s-old": {
    turns: [
      turn({
        cause: "you",
        prompt: "README 加上部署说明。",
        digest: "加部署说明 → 加了「部署」一节",
        startedAt: minutesAgo(60 * 21),
        endedAt: minutesAgo(60 * 20),
        state: "done",
        blocks: [tools(edit("README.md", "@@ -30,3 +30,9 @@\n+## 部署\n+\n+1. `npm run build`\n+2. 把 `dist/` 放到服务器上", 4, 0)), text("加了「部署」一节。")],
      }),
    ],
    queued: [],
    background: [],
  },
  "pi:s-notes": {
    turns: [
      turn({
        cause: "you",
        prompt: "把这周的读书笔记整理成一篇，按书分节。",
        startedAt: minutesAgo(6),
        state: "running",
        blocks: [
          tools(run("ls /home/me/notes/2026-w47", "a.md  b.md  b-draft.md  c.md  c-copy.md")),
          text("有 3 篇像是同一本书的草稿（`b.md`、`b-draft.md`、`c-copy.md`）。"),
          {
            kind: "interaction",
            id: id("ix"),
            interaction: {
              kind: "dialog",
              id: "ix-pi-merge",
              title: "把 3 篇草稿合成一篇？",
              detail: "notes-merge 扩展问的",
              options: [
                { key: "merge", label: "合成一篇" },
                { key: "keep", label: "分开保留" },
                { key: "skip", label: "这次不管" },
              ],
              state: "pending",
            },
          },
        ],
      }),
    ],
    queued: [],
    background: [],
  },
  "grok:s-research": {
    turns: [
      turn({
        cause: "you",
        prompt: "Rust 的 tokio 和 Go 的 goroutine 调度有什么差别？写一页对比。",
        digest: "对比协程调度 → 写了一页",
        startedAt: minutesAgo(100),
        endedAt: minutesAgo(90),
        state: "done",
        blocks: [
          thinking("两边都是 M:N 调度，差别在抢占和 work stealing 的细节。", 12),
          text("**Go**：运行时带抢占（基于信号），每个 P 一个本地队列，空了去别处偷。\n\n**tokio**：协作式，任务只在 `.await` 让出；多线程运行时也有 work stealing。\n\n结论：长时间不 await 的计算在 tokio 里会饿死别的任务，要 `spawn_blocking`。"),
        ],
      }),
      // The user stopped this one: 「已中断」 at its end, not an error (ui-guidelines 5.5).
      turn({
        cause: "you",
        prompt: "再补一段 Python asyncio 的对比。",
        startedAt: minutesAgo(89),
        endedAt: minutesAgo(88),
        state: "interrupted",
        blocks: [thinking("asyncio 是单线程事件循环，没有 work stealing。", 3), text("**asyncio**：单线程事件循环，")],
      }),
    ],
    queued: [],
    background: [],
  },
  "claude:s-scratch": {
    turns: [
      turn({
        cause: "you",
        prompt: "帮我写个脚本把 exports.csv 里的重复邮箱去掉。",
        digest: "CSV 去重脚本 → 整理了列名",
        startedAt: minutesAgo(50),
        endedAt: minutesAgo(45),
        state: "done",
        blocks: [text("写好了 `dedupe.py`，按小写邮箱去重并保留最新一行。")],
      }),
    ],
    queued: [],
    background: [],
  },
  "claude:k-acme": {
    turns: [
      turn({
        cause: "you",
        prompt: "这周先把登录超时修了，再看 CI 能不能快一点。",
        digest: "先修登录超时，再提速 CI → 开了 2 个 Leader",
        startedAt: minutesAgo(140),
        endedAt: minutesAgo(130),
        state: "done",
        blocks: [
          text("拆成两个任务，各开一个 Leader，账本里记了这两条："),
          leader("claude:l-login"),
          leader("grok:l-ci"),
        ],
      }),
      turn({
        cause: "you",
        prompt: "sessions 表的索引也一起处理，别锁表。",
        digest: "加索引 → 开了 Leader",
        startedAt: minutesAgo(12),
        endedAt: minutesAgo(10),
        state: "done",
        blocks: [text("线上表 4000 万行，要用不锁表的建法。开了一个 Leader 先在 staging 上试："), leader("claude:l-index")],
      }),
    ],
    queued: [],
    background: [
      {
        id: "bg-k1",
        kind: "workflow",
        description: "每日依赖与漏洞巡检",
        summary: "0 个高危漏洞，生成巡检摘要",
        state: "completed",
        startedAt: minutesAgo(24),
        endedAt: minutesAgo(21),
      },
      {
        id: "bg-k2",
        kind: "shell",
        description: "清理过期预览镜像",
        summary: "回收 3.2 GB 缓存",
        state: "completed",
        startedAt: minutesAgo(65),
        endedAt: minutesAgo(63),
      },
      {
        id: "bg-k3",
        kind: "monitor",
        description: "观察构建队列积压",
        state: "stopped",
        startedAt: minutesAgo(95),
        endedAt: minutesAgo(80),
      },
      {
        id: "bg-k4",
        kind: "schedule",
        description: "同步 staging 性能基线",
        summary: "基线拉取超时（exit code 124）",
        state: "failed",
        startedAt: minutesAgo(140),
        endedAt: minutesAgo(138),
      },
    ],
  },
};

// --- Projects, tasks, ledger -------------------------------------------

export function baseSnapshot(): HubSnapshot {
  return {
    hub: {
      name: "Firelink",
      connected: true,
      role: "owner",
      canEditPersonas: true,
      caps: { ledger: true, teams: true, runtime: true, terminal: true, plugins: true, hubPlugins: true, addProject: true, removeProject: true, trouble: true, headlessMove: true },
    },
    now: NOW,
    boards: [],
    machines: [
      { id: "m-1", name: "my-mac", online: true, build: 0, latestBuild: 0, updatesItself: false, behind: false, canUpdate: false, setupProblems: 0 },
      { id: "m-2", name: "dev-box", online: true, build: 0, latestBuild: 0, updatesItself: false, behind: false, canUpdate: false, setupProblems: 0 },
    ],
    envs: [
      { machineId: "m-1", machineName: "my-mac", envId: "native", name: "本机", online: true, hostState: "ready", launchable: true, hostKind: "runtime", caps: ["folders"] },
      { machineId: "m-1", machineName: "my-mac", envId: "herdr", name: "herdr", online: true, hostState: "ready", launchable: true, hostKind: "herdr", caps: ["folders"] },
      { machineId: "m-2", machineName: "dev-box", envId: "native", name: "本机", online: true, hostState: "ready", launchable: true, hostKind: "runtime", caps: ["ledger", "folders"] },
    ],
    projects: [
      {
        id: "acme-api",
        name: "acme-api",
        keys: ["git:github.com/acme/acme-api"],
        remote: "github.com/acme/acme-api",
        locations: [
          { machineId: "m-1", machineName: "my-mac", envId: "native", dir: "/home/me/acme-api" },
          { machineId: "m-2", machineName: "dev-box", envId: "native", dir: "/home/me/acme-api" },
          { machineId: "m-2", machineName: "dev-box", envId: "wsl:Ubuntu", dir: "/home/me/work/acme-api" },
        ],
        machines: ["my-mac", "dev-box"],
        dirs: ["/home/me/acme-api", "/home/me/work/acme-api"],
        createdAt: minutesAgo(60 * 24 * 30),
        pinned: true,
        rev: 3,
      },
      {
        id: "web-shop",
        name: "web-shop",
        keys: ["git:github.com/acme/web-shop"],
        remote: "github.com/acme/web-shop",
        locations: [{ machineId: "m-2", machineName: "dev-box", envId: "native", dir: "/home/me/web-shop" }],
        machines: ["dev-box"],
        dirs: ["/home/me/web-shop"],
        createdAt: minutesAgo(60 * 24 * 20),
        rev: 2,
      },
      {
        id: "notes",
        name: "notes",
        keys: ["path:m-1/native/home/me/notes"],
        locations: [{ machineId: "m-1", machineName: "my-mac", envId: "native", dir: "/home/me/notes" }],
        machines: ["my-mac"],
        dirs: ["/home/me/notes"],
        createdAt: minutesAgo(60 * 24 * 10),
        rev: 1,
      },
    ],
    tasks: [
      {
        id: "t-login",
        projectId: "acme-api",
        goal: "修登录超时",
        state: "working",
        leaderSessionId: "claude:l-login",
        dir: "/home/me/acme-api/.worktrees/login-timeout",
        acceptance: {
          criteria: [
            { text: "高峰期登录 p95 低于 800 ms", met: true },
            { text: "回归测试覆盖超时返回 503", met: false },
            { text: "不改对外的接口", met: true },
          ],
          tools: ["npm test", "k6 压测脚本 bench/login.js"],
          evidence: [
            {
              blobId: "11111111111111111111111111111111",
              attachment: {
                id: "11111111111111111111111111111111",
                name: "bench-login.png",
                mime: "image/png",
                size: 42_000,
                width: 160,
                height: 100,
                url: SAMPLE_PNG_BLUE,
              },
              kind: "压测图",
              note: "p95 620 ms，p99 910 ms，1000 并发 5 分钟",
              reviewed: false,
            },
          ],
        },
        edits: [
          { path: "src/db/sessions.ts", added: 3, removed: 1 },
          { path: "test/login-timeout.test.ts", added: 6, removed: 0 },
        ],
        createdAt: minutesAgo(130),
        updatedAt: minutesAgo(1),
        rev: 4,
      },
      {
        id: "t-ci",
        projectId: "acme-api",
        goal: "CI 提速到 5 分钟内",
        state: "waiting",
        leaderSessionId: "grok:l-ci",
        dir: "/home/me/acme-api/.worktrees/ci-speed",
        acceptance: {
          criteria: [
            { text: "main 上一次 CI 不超过 5 分钟", met: false },
            { text: "缓存失效时也能跑完", met: false },
          ],
          tools: ["gh run view"],
          evidence: [],
        },
        edits: [{ path: ".github/workflows/ci.yml", added: 18, removed: 4 }],
        createdAt: minutesAgo(125),
        updatedAt: minutesAgo(4),
        rev: 2,
      },
      {
        id: "t-auth-review",
        projectId: "acme-api",
        goal: "登录失败限速审计",
        state: "review",
        leaderSessionId: "claude:l-index",
        dir: "/home/me/acme-api/.worktrees/auth-audit",
        acceptance: {
          criteria: [
            { text: "连续失败 5 次进入冷却", met: true },
            { text: "审计日志带上来源 IP", met: true },
          ],
          tools: ["npm test -- auth"],
          evidence: [
            {
              blobId: "22222222222222222222222222222222",
              attachment: {
                id: "22222222222222222222222222222222",
                name: "auth-audit.png",
                mime: "image/png",
                size: 48_000,
                width: 160,
                height: 100,
                url: SAMPLE_PNG_WARM,
              },
              kind: "截图",
              note: "冷却提示与审计日志核对",
              reviewed: false,
            },
          ],
        },
        createdAt: minutesAgo(90),
        updatedAt: minutesAgo(8),
        rev: 3,
      },
      {
        id: "t-plan-trace",
        projectId: "acme-api",
        goal: "补齐登录链路追踪埋点",
        state: "planning",
        leaderSessionId: "",
        dir: "/home/me/acme-api",
        acceptance: {
          criteria: [{ text: "登录到数据库查询全程带 trace id", met: false }],
          tools: [],
          evidence: [],
        },
        createdAt: minutesAgo(35),
        updatedAt: minutesAgo(20),
        rev: 1,
      },
      {
        id: "t-node",
        projectId: "acme-api",
        goal: "升级 Node 到 24",
        state: "done",
        leaderSessionId: "",
        dir: "/home/me/acme-api",
        acceptance: { criteria: [{ text: "CI 全绿", met: true }], tools: ["npm test"], evidence: [] },
        edits: [],
        createdAt: minutesAgo(60 * 10),
        updatedAt: minutesAgo(60 * 6),
        rev: 2,
      },
      {
        id: "t-cron-fail",
        projectId: "acme-api",
        goal: "迁移旧定时任务到队列",
        state: "failed",
        leaderSessionId: "m-2/native/claude:old-cron",
        dir: "/home/me/acme-api/.worktrees/cron-queue",
        acceptance: {
          criteria: [{ text: "旧 cron 任务零重复触发", met: false }],
          tools: ["npm test -- cron"],
          evidence: [],
        },
        createdAt: minutesAgo(60 * 14),
        updatedAt: minutesAgo(60 * 11),
        rev: 2,
      },
      {
        id: "t-checkout",
        projectId: "web-shop",
        goal: "结账页改版",
        state: "review",
        leaderSessionId: "agy:l-checkout",
        dir: "/home/me/web-shop/.worktrees/checkout",
        acceptance: {
          criteria: [
            { text: "360 和 1280 宽度下都不横向滚动", met: true },
            { text: "优惠券能用", met: true },
            { text: "e2e 全过", met: true },
          ],
          tools: ["npm run e2e", "截图脚本"],
          evidence: [
            {
              blobId: "33333333333333333333333333333333",
              attachment: {
                id: "33333333333333333333333333333333",
                name: "checkout-360.png",
                mime: "image/png",
                size: 42_000,
                width: 160,
                height: 100,
                url: SAMPLE_PNG_BLUE,
              },
              kind: "截图",
              note: "手机 360：结账页全貌，优惠券展开",
              reviewed: false,
            },
            {
              blobId: "44444444444444444444444444444444",
              attachment: {
                id: "44444444444444444444444444444444",
                name: "checkout-1280.png",
                mime: "image/png",
                size: 48_000,
                width: 160,
                height: 100,
                url: SAMPLE_PNG_WARM,
              },
              kind: "截图",
              note: "桌面 1280：两栏，右边订单摘要",
              reviewed: true,
            },
            {
              blobId: "55555555555555555555555555555555",
              attachment: {
                id: "55555555555555555555555555555555",
                name: "checkout-flow.json",
                mime: "application/json",
                size: 12_288,
                url: "/v1/blobs/55555555555555555555555555555555?session=agy%3Al-checkout",
              },
              kind: "报告",
              note: "e2e 4 个用例全部通过",
              reviewed: true,
            },
          ],
        },
        edits: [{ path: "src/pages/checkout.tsx", added: 2, removed: 0 }],
        createdAt: minutesAgo(60 * 5),
        updatedAt: minutesAgo(6),
        rev: 3,
      },
    ],
    sessions: structuredClone(sessions),
    details: structuredClone(details),
    ledgers: {
      "acme-api": {
        entries: [
          { id: "le-1", projectId: "acme-api", at: minutesAgo(30), source: "session", text: "修登录超时：压测 p95 620 ms，达标", ref: "claude:l-login" },
          { id: "le-2", projectId: "acme-api", at: minutesAgo(40), source: "session", text: "修登录超时：sessions.find 加了 2 秒上限，超时记告警", ref: "claude:l-login" },
          { id: "le-3", projectId: "acme-api", at: minutesAgo(55), source: "task", text: "CI 提速：缓存位置待确认", ref: "t-ci" },
          { id: "le-4", projectId: "acme-api", at: minutesAgo(130), source: "task", text: "新任务：修登录超时、CI 提速到 5 分钟内", ref: "t-login" },
          { id: "le-5", projectId: "acme-api", at: minutesAgo(60 * 6), source: "git", text: "main 合并：升级 Node 到 24", ref: "a1b2c3d4e5f6" },
          { id: "le-6", projectId: "acme-api", at: minutesAgo(60 * 7), source: "user", text: "想法：登录页加「记住我」", ref: "handoff:internal-99" },
          { id: "le-7", projectId: "acme-api", at: minutesAgo(60 * 9), source: "plugin", text: "CI：main 第 1024 次构建 9 分 12 秒", ref: "run-1024" },
        ],
        moreBefore: true,
        notes: [
          {
            id: "ln-1",
            projectId: "acme-api",
            kind: "decision",
            title: "数据库调用一律 2 秒超时",
            body: "高峰期连接池会被慢查询占满。超时返回 503，客户端会重试。",
            updatedAt: minutesAgo(40),
            reviewed: false,
            rev: 2,
          },
          {
            id: "ln-2",
            projectId: "acme-api",
            kind: "convention",
            title: "测试用 npm test，压测用 k6",
            body: "压测脚本在 bench/，跑之前先起 redis。",
            updatedAt: minutesAgo(60 * 30),
            reviewed: true,
            rev: 1,
          },
          {
            id: "ln-3",
            projectId: "acme-api",
            kind: "open",
            title: "sessions 表要不要加索引",
            body: "Worker 在查；加索引要走 CONCURRENTLY，避免锁表。",
            updatedAt: minutesAgo(12),
            reviewed: false,
            rev: 1,
          },
          {
            id: "ln-4",
            projectId: "acme-api",
            kind: "pitfall",
            title: "本地跑测试前要先起 redis",
            body: "不起会卡在连接上 30 秒才失败，看着像测试挂了。",
            updatedAt: minutesAgo(60 * 50),
            reviewed: true,
            rev: 1,
          },
        ],
        loaded: true,
        cachedAt: NOW,
      },
      "web-shop": {
        entries: [
          { id: "le-8", projectId: "web-shop", at: minutesAgo(18), source: "task", text: "结账页改版到了验收", ref: "t-checkout" },
          { id: "le-9", projectId: "web-shop", at: minutesAgo(60), source: "session", text: "结账页改版：e2e 4 个都过，截了图", ref: "agy:l-checkout" },
        ],
        moreBefore: false,
        notes: [
          {
            id: "ln-5",
            projectId: "web-shop",
            kind: "convention",
            title: "截图要 360 和 1280 两种宽度",
            body: "验收时两张都看。",
            updatedAt: minutesAgo(60 * 48),
            reviewed: true,
            rev: 1,
          },
        ],
        loaded: true,
        cachedAt: NOW,
      },
      notes: {
        entries: [
          { id: "le-10", projectId: "notes", at: minutesAgo(90), source: "session", text: "写了 tokio 和 goroutine 调度的对比", ref: "grok:s-research" },
        ],
        moreBefore: false,
        notes: [],
        loaded: true,
        cachedAt: NOW,
      },
    },
    plugins: {
      "m-1": {
        machineId: "m-1",
        revision: 4,
        online: true,
        supported: true,
        sources: [
          {
            name: "internal",
            kind: "git",
            url: "https://git.example.com/acme/bonfire-extensions.git",
            path: "",
            ref: "main",
            trust: "ask",
            commits: [],
          },
          {
            name: "local-dev",
            kind: "dir",
            url: "",
            path: "/home/me/dev-plugins",
            ref: "",
            trust: "ask",
            commits: [],
          },
        ],
        installed: [
          {
            manifest: {
              pluginId: "work-im",
              version: "0.2.0",
              source: "internal",
              commit: "a1b2c3d4e5f678901234567890abcdef12345678",
              provides: ["agent_tools"],
              permissions: ["fleet.read", "network:im.example.com"],
              mcpServers: [{ name: "work-im", roles: ["fire_keeper"] }],
              description: "把工作 IM 接给 Fire Keeper 的 MCP 服务",
            },
            config: [
              {
                name: "client_dir",
                type: "path",
                description: "本机工作 IM 客户端插件目录",
                value: "/home/me/work-im-client",
              },
              {
                name: "workspace_tag",
                type: "string",
                description: "同步消息时附带的工作区标签",
                defaultValue: "default",
                value: "ops",
              },
              {
                name: "include_threads",
                type: "bool",
                description: "拉取对话时是否包含子讨论串",
                defaultValue: "true",
                value: "true",
              },
              {
                name: "poll_interval_sec",
                type: "int",
                description: "轮询新消息间隔（秒）",
                defaultValue: "30",
                value: "60",
              },
            ],
            secrets: [
              { name: "AGENT_TOKEN", description: "客户端给 agent 用的访问令牌", set: true },
              { name: "WEBHOOK_SIGNING_KEY", description: "校验回调签名的密钥", set: false },
            ],
            problems: ["缺少必填密钥 WEBHOOK_SIGNING_KEY", "来源 internal 上次同步超时，请检查网络连接"],
          },
          {
            manifest: {
              pluginId: "calendar-brief",
              version: "0.3.1",
              source: "internal",
              commit: "9876543210fedcba0123456789abcdef87654321",
              provides: ["tools", "ui"],
              permissions: ["device.calendar.read"],
              mcpServers: [],
              description: "汇总当日会议与日程提醒",
            },
            config: [
              { name: "lookahead_days", type: "int", description: "提前查看几天内的日程", defaultValue: "2", value: "3" },
            ],
            secrets: [],
            problems: [],
          },
        ],
        problems: [],
      },
      "m-2": {
        machineId: "m-2",
        revision: 2,
        online: true,
        supported: true,
        sources: [
          {
            name: "internal",
            kind: "git",
            url: "https://git.example.com/acme/bonfire-extensions.git",
            path: "",
            ref: "main",
            trust: "pinned",
            commits: ["a1b2c3d4e5f678901234567890abcdef12345678"],
          },
        ],
        installed: [],
        problems: [],
      },
      "@hub": {
        machineId: "@hub",
        hub: true,
        revision: 2,
        online: true,
        supported: true,
        sources: [
          {
            name: "internal",
            kind: "git",
            url: "https://git.example.com/acme/bonfire-extensions.git",
            path: "",
            ref: "main",
            trust: "ask",
            commits: [],
          },
        ],
        installed: [
          {
            manifest: {
              pluginId: "hub-echo",
              version: "0.1.0",
              source: "internal",
              commit: "0123456789abcdef0123456789abcdef01234567",
              provides: ["agent_tools"],
              permissions: ["fleet.read"],
              mcpServers: [],
              description: "Firelink 上的示例工具插件",
            },
            config: [],
            secrets: [{ name: "ECHO_TOKEN", description: "调用回声接口的密钥", set: false }],
            problems: [],
          },
        ],
        problems: [],
      },
    },
    pluginApprovals: [],
  };
}

export const AGENT_SHOWCASE: Record<AgentKind, string> = {
  claude: "claude:l-login",
  codex: "codex:w-login-1",
  pi: "pi:s-notes",
  grok: "grok:l-ci",
  agy: "agy:l-checkout",
};
