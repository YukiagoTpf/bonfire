import type { TerminalStatus } from "@/model/terminal";
import { boardsOf } from "@/model/boards";
import type { HostProblemInput, LauncherOption, ModelOption } from "@/model/transport";
import type { AgentKind, EnvHostState, HubPluginToolApprovalView, HubSnapshot, PluginApprovalView, SessionView, TurnView } from "@/model/types";

import { NOW, SAMPLE_PNG_BLUE, SAMPLE_PNG_WARM, baseSnapshot, minutesAgo, todoList } from "./base";
import {
  headlessMoveCompletedSnapshot,
  headlessMoveFailedSnapshot,
  headlessMoveOfferSnapshot,
  headlessMovePhaseSnapshot,
} from "./headlessMove";
import {
  hiddenPaneUnverifiedSnapshot,
  troubleBatchInterruptedSnapshot,
  troubleInterruptedSnapshot,
  troubleLegacyHubSnapshot,
  troubleStalledSnapshot,
} from "./trouble";
import { BUSY_DEFAULT, CAPS, MODELS } from "./caps";

export interface Scenario {
  /** Shown in the gallery's index. */
  title: string;
  snapshot: () => HubSnapshot;
  /** FakeTransport options for this scenario. */
  fake?: {
    terminal?: TerminalStatus;
    /** One-off actions fail, to see the card come back (ui-guidelines 5.7). */
    failActions?: boolean;
    /** listModels fails, to see the model menu's retryable error (ui-guidelines 5.4). */
    failModels?: boolean;
    /** loadEarlier fails, to see the earlier-turns error and retry. */
    failEarlier?: boolean;
    /** Note ids whose first saveLedgerNote throws ConflictError (ui-guidelines 5.12). */
    conflictNoteIds?: string[];
    /** confirmHandoff throws MaybeDoneError to test ambiguous-outcome handling (5.4, 5.7). */
    handoffMaybeDone?: boolean;
    /** setPluginSecret fails with hub TLS-required error (ui-guidelines 6.5). */
    pluginSecretTlsError?: boolean;
    /** First confirmation token submission fails with expired error so E2E can test re-preview (6.6). */
    pluginTokenExpiresOnce?: boolean;
    /** HubPluginDecide outcome for gallery/e2e (protocol §11.14). */
    pluginApprovalDecide?: "ok" | "lost" | "timeout" | "in_flight";
    /** Remove pending Firelink tool-approval cards after this many ms (timeout e2e). */
    pluginApprovalTimeoutMs?: number;
    /** Inject pending approvals after a delay (reconnect-refetch e2e). */
    pluginApprovalsArrive?: { afterMs: number; approvals: HubPluginToolApprovalView[] };
    /** Snapshot applied on Transport.reconnect (reconnect-refetch unit/e2e). */
    pluginApprovalsOnReconnect?: HubPluginToolApprovalView[];
    /** Per-session ModelOption list returned by FakeTransport.listModels. */
    models?: Record<string, ModelOption[]>;
    /** Per-session older turn pages returned one by one from FakeTransport.loadEarlier. */
    earlier?: Record<string, TurnView[][]>;
    /** Keep streaming into this session's running turn after it opens. */
    streamInto?: string;
    /** And this one, a while later, with these words (the Fire Keeper's reply in a chat). */
    alsoStream?: { sessionId: string; afterMs: number; text: string };
    /** A staged stream of thinking, command output and reply text for a running turn. */
    stream?: { sessionId: string; chunks: readonly StreamChunk[] };
    /** A while after it opens, this session starts asking (a new red dot). */
    arrive?: { sessionId: string; afterMs: number; text: string; options: string[] };
    /** Resolve listLaunchers without waiting on setTimeout (for paused-clock gallery states). */
    instantLaunchers?: boolean;
    /** Optional custom launcher list returned by FakeTransport.listLaunchers. */
    launchers?: LauncherOption[];
    /** Whether ListLaunchers reports takes_files (default true). */
    takesFiles?: boolean;
    /** Optional per-launcher ModelOption list returned by FakeTransport.listStartModels. */
    startModels?: Record<string, ModelOption[]>;
    /** Simulated worktree delete check per session (when non-zero without force, returns done=false). */
    worktreeDelete?: Record<string, { uncommittedFiles?: number; unmergedCommits?: number; branchKept?: boolean }>;
    /** Simulated delay while starting herdr on demand before resolving or failing. */
    startDelayMs?: number;
    /** Fail startSession/resumeSession on a herdr env with `host_unavailable`. */
    startHostProblem?: HostProblemInput;
    /** Resolve browseFolders without waiting on setTimeout (for paused-clock gallery states & fast tests). */
    instantFolders?: boolean;
    /** Simulated error code for addProject in scenarios/tests. */
    addProjectError?: "not_found" | "forbidden" | "env_offline" | "timeout" | "internal";
    /** Simulated error code for removeProject in scenarios/tests. */
    removeProjectError?: "not_found" | "forbidden" | "disconnected" | "timeout" | "internal";
    /** Simulated sendMessage delivery result in dev/test scenarios. */
    sendOutcome?: "yes" | "not_submitted" | "not_confirmed" | "unknown" | "none" | "screen_unrecognized" | "pending";
    /** Simulated respond(answer) outcome in dev/test scenarios. */
    respondOutcome?: "ok" | "not_confirmed";
    /** Simulated delay in ms before FakeTransport.send settles (default 150). */
    sendDelayMs?: number;
    /** Outcome used when retrying (`retryOf` set); falls back to `sendOutcome`. */
    retryOutcome?: "yes" | "not_submitted" | "not_confirmed" | "unknown" | "none" | "screen_unrecognized" | "pending";
    /** Outcome used when resending with `sendAnyway`; defaults to `"yes"` after `"screen_unrecognized"`. */
    sendAnywayOutcome?: "yes" | "not_submitted" | "not_confirmed" | "unknown" | "none" | "screen_unrecognized" | "pending";
    /** Static outgoing bubbles seeded at mount for paused-clock gallery/review states. */
    seedOutgoing?: Array<{
      sessionId: string;
      text: string;
      status: "sending" | "delivered" | "unsure" | "maybe";
      showSendingLabel?: boolean;
      retrying?: boolean;
      clientMsgId?: string;
    }>;
    /** Session ids whose terminal overlay can be opened in FakeTransport. */
    terminalSessionIds?: string[];
  };
}

export type StreamChunk = { afterMs: number; text: string } & (
  | { target: "text" | "thinking" }
  | { target: "output"; command: string }
);

const LONG_ZH = "把整个结账流程从旧的多页表单迁到单页，同时保留旧地址的跳转、埋点和所有 A/B 实验的分流逻辑，不能影响正在进行的大促活动";
const LONG_EN = "Migrate the entire checkout flow from the legacy multi-page form to a single page while keeping redirects, analytics and A/B buckets";

function long(s: SessionView, title: string) {
  s.title = title;
  if (s.brief) s.brief.goal = title;
}

function withLongTitles(): HubSnapshot {
  const snap = baseSnapshot();
  for (const s of snap.sessions) {
    if (s.id === "agy:l-checkout") long(s, LONG_ZH);
    if (s.id === "grok:l-ci") long(s, LONG_EN);
    if (s.id === "pi:s-notes") long(s, `${LONG_ZH}（${LONG_EN}）`);
  }
  snap.projects.push({
    id: "a-really-long-project-name-for-the-monorepo-tooling",
    name: "a-really-long-project-name-for-the-monorepo-tooling",
    keys: ["path:m-2/native/home/me/a-really-long-project-name-for-the-monorepo-tooling"],
    locations: [{ machineId: "m-2", machineName: "dev-box", envId: "native", dir: "/home/me/a-really-long-project-name-for-the-monorepo-tooling" }],
    machines: ["dev-box"],
    dirs: ["/home/me/a-really-long-project-name-for-the-monorepo-tooling"],
    createdAt: minutesAgo(60 * 24),
    rev: 1,
  });
  const task = snap.tasks.find((t) => t.id === "t-checkout");
  if (task) task.goal = LONG_ZH;
  return snap;
}

function waitingEverywhere(): HubSnapshot {
  const snap = baseSnapshot();
  for (const s of snap.sessions) {
    if (s.id === "claude:w-login-2" || s.id === "grok:s-research") {
      s.attention = "waiting";
      s.brief = { goal: s.brief?.goal ?? s.title, now: "停下来了", ask: "要继续吗？" };
    }
  }
  return snap;
}

/**
 * Repo avatar + per-model-family persona images across Layouts H and I:
 * - `acme-api` has a repo avatar; `web-shop` and `notes` fall back to colour + folder.
 * - `claude`, `gpt`, `gemini`, `deepseek` personas are set; `grok` stays unset (AgentMark fallback).
 * - `claude:l-index` has no task emoji so its main tile falls back to the repo avatar while keeping its persona badge.
 */
function withAvatarsAndPersonas(): HubSnapshot {
  const snap = baseSnapshot();
  snap.personas = {
    claude: { family: "claude", imageId: "demo-claude", url: SAMPLE_PNG_WARM },
    gpt: { family: "gpt", imageId: "demo-gpt", url: SAMPLE_PNG_BLUE },
    gemini: { family: "gemini", imageId: "demo-gemini", url: SAMPLE_PNG_WARM },
    deepseek: { family: "deepseek", imageId: "demo-deepseek", url: SAMPLE_PNG_BLUE },
  };
  for (const p of snap.projects) {
    if (p.id === "acme-api") p.repoAvatar = SAMPLE_PNG_BLUE;
  }
  for (const s of snap.sessions) {
    if (s.projectId === "acme-api") s.repoAvatar = SAMPLE_PNG_BLUE;
    if (s.id === "claude:l-index") s.emoji = undefined;
  }
  return snap;
}

const FIRE_KEEPER_STREAM =
  "三个项目都在动：\n\n- **acme-api**：登录超时在修，CI 和索引两项待处理；\n- **web-shop**：优惠券规则问到一半；\n- **notes**：读书清单整理好了。\n\n要先看哪个？";

/** The Fire Keeper was just asked something and is about to answer (a chat's spinner bubble, then the words). */
function fireKeeperAsked(): HubSnapshot {
  const snap = baseSnapshot();
  const fk = snap.sessions.find((s) => s.role === "super");
  const detail = fk ? snap.details[fk.id] : undefined;
  if (!fk || !detail) return snap;
  fk.attention = "working";
  fk.turnStartedAt = NOW;
  detail.suggestions = [];
  detail.turns.push({
    id: "fk-asked",
    cause: "you",
    prompt: "今天各个项目怎么样？",
    startedAt: NOW,
    state: "running",
    blocks: [
      { kind: "thinking", id: "fk-th", text: "看一下各个 Keeper 的账本。", seconds: 1, streaming: true },
      { kind: "tools", id: "fk-tools", calls: [{ id: "fk-read", kind: "read", summary: "ledger/acme-api.md", running: true, startedAt: NOW }] },
    ],
  });
  return snap;
}

function emptyHub(): HubSnapshot {
  const snap = baseSnapshot();
  snap.sessions = [];
  snap.details = {};
  snap.tasks = [];
  snap.ledgers = {};
  return snap;
}

function nothingWaiting(): HubSnapshot {
  const snap = baseSnapshot();
  for (const s of snap.sessions) {
    if (s.attention === "waiting" || s.attention === "new") s.attention = "quiet";
    if (s.brief) delete s.brief.ask;
    delete s.escalation;
    delete s.pendingCards;
  }
  for (const detail of Object.values(snap.details)) {
    for (const turn of detail.turns) {
      for (const block of turn.blocks) {
        if (block.kind === "interaction" && block.interaction.state === "pending") {
          if (block.interaction.kind === "permission") block.interaction.state = "allowed";
          else if (block.interaction.kind === "question") block.interaction.state = "answered";
          else if (block.interaction.kind === "plan") block.interaction.state = "approved";
          else if (block.interaction.kind === "dialog") block.interaction.state = "chosen";
          else if (block.interaction.kind === "form") block.interaction.state = "accepted";
        }
      }
    }
  }
  return snap;
}

function disconnected(): HubSnapshot {
  const snap = baseSnapshot();
  snap.hub = { ...snap.hub, connected: false, cachedAt: minutesAgo(15) };
  return snap;
}

const AGENTS: AgentKind[] = ["claude", "codex", "pi", "grok", "agy"];
const ATTENTION = ["working", "quiet", "quiet", "new", "quiet", "waiting", "quiet"] as const;
const LEADER_ATTENTION = ["working", "working", "quiet", "working", "new", "working", "waiting"] as const;
const LEADER_WORK = ["加缓存层", "迁到新的消息队列", "修分页的边界", "升级依赖", "补监控告警", "拆开太大的文件", "重写导出 CSV", "清理废弃接口", "加快冷启动", "修时区换算", "补齐接口文档", "给上传加断点续传"];
const RECENT = ["Read src/index.ts", "Edit src/handlers.ts", "Bash npm test", "Grep TODO", "Bash git diff --stat", "改完了，正在运行全量测试"];

function generated(fields: Partial<SessionView> & Pick<SessionView, "id" | "title" | "project" | "machine" | "agent" | "role" | "attention">): SessionView {
  return {
    projectId: fields.projectId ?? fields.project,
    model: MODELS[fields.agent].models[0] ?? "",
    models: MODELS[fields.agent].models,
    efforts: MODELS[fields.agent].efforts,
    startedAt: NOW - 3 * 3_600_000,
    updatedAt: NOW - 5 * 60_000,
    busyDefault: BUSY_DEFAULT,
    caps: CAPS[fields.agent],
    ...fields,
  };
}

function androidParity(): HubSnapshot {
  const snap = withAvatarsAndPersonas();
  snap.sessions.find((session) => session.id === "claude:l-login")!.draft =
    { text: "先用小流量复测登录超时", deviceName: "笔记本", at: minutesAgo(4) };
  snap.hub.serverVersion = "0.8.2";
  snap.hub.firelinkUpdate = { version: "0.8.3", build: 103 };
  Object.assign(snap.machines[0]!, { build: 100, latestBuild: 103, updatesItself: true, behind: true, canUpdate: true });
  Object.assign(snap.machines[1]!, {
    setupProblems: 2,
    setup: [
      { name: "herdr", ok: false, detail: "0.9.1", fix: "运行 herdr update，升到 0.9.2 以上" },
      { name: "Claude Code", ok: true, detail: "已装", fix: "" },
      { name: "Codex", ok: false, detail: "已装 · herdr 集成没装好", fix: "运行 herdr integration install codex" },
    ],
  });
  const machineId = "m-1";
  const envId = "plugin:plaza";
  snap.envs.push({
    machineId, envId, machineName: "my-mac", name: "Plaza", online: true, hostState: "ready", launchable: true, hostKind: "plugin",
    caps: ["board", "send", "tunnel"],
    boardColumns: [
      { id: "todo", name: "待处理", terminal: false, droppable: true, confirm: false },
      { id: "working", name: "进行中", terminal: false, droppable: false, confirm: false },
      { id: "review", name: "待审", terminal: false, droppable: true, confirm: false },
      { id: "done", name: "完成", terminal: true, droppable: true, confirm: true },
    ],
  });
  const add = (key: string, title: string, boardColumn: string, attention: SessionView["attention"], group: string) => {
    const id = `${machineId}/${envId}/codex:${key}`;
    const session = generated({ id, title, boardColumn, attention, group, project: "Plaza", machine: "my-mac", agent: "codex", role: "solo" });
    snap.sessions.push(session);
    snap.details[id] = { turns: [], queued: [], background: [] };
    return session;
  };
  const preview = add("preview", "检查新版结账页", "review", "waiting", "店铺");
  preview.draft = { text: "先确认移动端的结账流程", deviceName: "平板", at: minutesAgo(2) };
  snap.details[preview.id]!.turns.push({
    id: "preview-turn", cause: "you", prompt: "启动结账预览", startedAt: minutesAgo(7), endedAt: minutesAgo(3), state: "done",
    blocks: [{ kind: "text", id: "preview-text", text: "预览已经启动，可以打开 http://localhost:5173/checkout。" }],
  });
  add("receipt", "准备收据样式", "todo", "quiet", "店铺");
  add("export", "整理导出字段", "working", "working", "报表");
  add("reconcile", "确认对账结果", "review", "new", "报表");
  add("archive", "检查旧版报表", "retired", "quiet", "报表");
  snap.boards = boardsOf(snap.envs, snap.sessions);
  return snap;
}

/**
 * 200 sessions over 12 projects, 40 of them Leaders: the default's three
 * projects and six Leaders, then nine more projects, each with a Keeper,
 * 34 Leaders spread over them with their Workers, and solo sessions to
 * make up the rest. Every layout must stay usable with this many.
 */
function manySessions(): HubSnapshot {
  const snap = baseSnapshot();
  const add = (s: SessionView) => {
    snap.sessions.push(s);
    snap.details[s.id] = { turns: [], queued: [], background: [] };
  };
  const projects: string[] = [];
  for (let p = 0; p < 9; p++) {
    const name = `service-${String(p + 1).padStart(2, "0")}`;
    const machine = p % 2 ? "dev-box" : "my-mac";
    projects.push(name);
    snap.projects.push({
      id: name,
      name,
      keys: [`path:${p % 2 ? "m-2" : "m-1"}/native/home/me/${name}`],
      locations: [{ machineId: p % 2 ? "m-2" : "m-1", machineName: machine, envId: "native", dir: `/home/me/${name}` }],
      machines: [machine],
      dirs: [`/home/me/${name}`],
      createdAt: NOW - (p + 20) * 3_600_000,
      rev: 1,
    });
    const agent = AGENTS[p % AGENTS.length] ?? "claude";
    add(
      generated({
        id: `${agent}:k-${name}`,
        title: `${name} Keeper`,
        project: name,
        machine,
        agent,
        role: "keeper",
        attention: "quiet",
        brief: { goal: `${name} Keeper`, now: "几个 Leader 工作中" },
        startedAt: NOW - (p + 20) * 3_600_000,
      }),
    );
  }
  for (let i = 0; i < 34; i++) {
    const p = i % projects.length;
    const project = projects[p] ?? "service-01";
    const keeperAgent = AGENTS[p % AGENTS.length] ?? "claude";
    const agent = AGENTS[(i + 1) % AGENTS.length] ?? "claude";
    const machine = p % 2 ? "dev-box" : "my-mac";
    const attention = LEADER_ATTENTION[i % LEADER_ATTENTION.length] ?? "quiet";
    const work = `${LEADER_WORK[i % LEADER_WORK.length] ?? "修小问题"} #${i + 1}`;
    const id = `${agent}:l-gen-${i}`;
    const total = 3 + (i % 4);
    const done = attention === "new" ? total : i % total;
    const workerCount = i % 4;
    const failed = workerCount > 0 && i % 5 === 0 ? 1 : 0;
    const startedAt = NOW - (i + 3) * 11 * 60_000;
    add(
      generated({
        id,
        title: work,
        project,
        machine,
        agent,
        role: "leader",
        parentId: `${keeperAgent}:k-${project}`,
        attention,
        brief: {
          goal: work,
          now: attention === "working" ? "正在运行测试" : attention === "waiting" ? "两种做法待选择" : "改完了",
          ask: attention === "waiting" ? "先做简单的那种？" : undefined,
        },
        escalation: attention === "waiting" ? { text: `${work}：先做简单的那种，还是一次做完？`, options: ["先做简单的", "一次做完"], at: NOW - (i + 1) * 60_000 } : undefined,
        activity: attention === "working" ? "正在跑 npm test" : undefined,
        startedAt,
        turnStartedAt: attention === "working" ? NOW - ((i % 7) + 1) * 4 * 60_000 : undefined,
        updatedAt: NOW - ((i % 9) + 1) * 3 * 60_000,
        workers: { total: workerCount, working: workerCount - failed, waiting: 0, failed },
        todos: todoList(Array.from({ length: total }, (_, n) => `第 ${n + 1} 步`), done),
        editedFiles: (i % 6) + 1,
        linesAdded: (i * 37) % 400,
        linesRemoved: (i * 13) % 120,
        recent: [0, 1, 2].map((n) => RECENT[(i + n) % RECENT.length] ?? ""),
      }),
    );
    for (let w = 0; w < workerCount; w++) {
      const workerAgent = AGENTS[(i + w + 2) % AGENTS.length] ?? "claude";
      add(
        generated({
          id: `${workerAgent}:w-gen-${i}-${w}`,
          title: `${work}：第 ${w + 1} 块`,
          project,
          machine,
          agent: workerAgent,
          role: "worker",
          parentId: id,
          attention: w < failed ? "quiet" : "working",
          brief: { goal: `${work}：第 ${w + 1} 块`, now: w < failed ? "测试挂了" : "在改" },
          startedAt: startedAt + 5 * 60_000,
          turnStartedAt: w < failed ? undefined : NOW - (w + 2) * 60_000,
        }),
      );
    }
  }
  const allProjects = snap.projects.map((p) => p.id);
  for (let i = 0; snap.sessions.length < 200; i++) {
    const agent = AGENTS[i % AGENTS.length] ?? "claude";
    const project = allProjects[i % allProjects.length] ?? "acme-api";
    const attention = ATTENTION[i % ATTENTION.length] ?? "quiet";
    add(
      generated({
        id: `${agent}:gen-${i}`,
        title: `第 ${i + 1} 个会话：修 ${project} 的小问题`,
        project,
        machine: i % 2 ? "dev-box" : "my-mac",
        agent,
        role: "solo",
        attention,
        brief: { goal: `修 ${project} 的小问题 #${i + 1}`, now: attention === "working" ? "正在运行测试" : "改完了" },
        startedAt: NOW - (i + 10) * 7 * 60_000,
        updatedAt: NOW - (i + 1) * 5 * 60_000,
      }),
    );
  }
  return snap;
}

/** A Codex Worker at work (its permission allowed): it takes a message mid-turn or queued (ui-guidelines 8.13). */
function codexAtWork(): HubSnapshot {
  const snap = baseSnapshot();
  const worker = snap.sessions.find((s) => s.id === "codex:w-login-1");
  const turn = snap.details["codex:w-login-1"]?.turns.at(-1);
  if (!worker || !turn) return snap;
  worker.attention = "working";
  worker.turnStartedAt = NOW - 12 * 60_000;
  delete worker.escalation;
  if (worker.brief) {
    delete worker.brief.ask;
    worker.brief.now = "在量加索引前的基线";
  }
  for (const block of turn.blocks) if (block.kind === "interaction" && block.interaction.kind === "permission") Object.assign(block.interaction, { state: "allowed", scope: "once" });
  turn.blocks.push({ kind: "tools", id: "busy-tools", calls: [{ id: "busy-run", kind: "run", summary: "npm run bench:login", running: true, startedAt: NOW - 20_000 }] });
  return snap;
}

/** Context usage preview states for ContextRing normal/warning/danger & open popover (idle so compact is active). */
function withContextLevel(used: number, window = 200_000): HubSnapshot {
  const snap = baseSnapshot();
  const leader = snap.sessions.find((s) => s.id === "claude:l-login");
  if (leader) {
    leader.attention = "quiet";
    leader.context = { used, window };
  }
  return snap;
}

/** Running Leader with an unsent draft in the composer: shows Send primary + small round ghost Stop. */
function workingLeaderWithDraft(): HubSnapshot {
  const snap = baseSnapshot();
  const leader = snap.sessions.find((s) => s.id === "claude:l-login");
  if (leader) {
    leader.attention = "working";
    leader.draft = { text: "先把失败用例补全再交给我看", deviceName: "本机", at: minutesAgo(2) };
  }
  return snap;
}

/** Questions asked in words, with no card (docs/web-ui.md 9): a solo session's and a Keeper's, answered from the row with a line. */
function askedInWords(): HubSnapshot {
  const snap = baseSnapshot();
  for (const s of snap.sessions) {
    if (s.id === "grok:s-research") {
      s.attention = "waiting";
      s.escalation = { text: "对比写完了。要不要再补一段 async-std 的？", at: minutesAgo(1) };
      s.updatedAt = minutesAgo(1);
    }
    if (s.id === "claude:k-acme") {
      s.attention = "waiting";
      s.escalation = { text: "登录超时修完了，要不要顺手把会话的过期时间也改成 7 天？", at: minutesAgo(2) };
      s.updatedAt = minutesAgo(2);
    }
  }
  return snap;
}

/** No Fire Keeper: a real Firelink has none yet (the protocol has no such role). */
function noFireKeeper(): HubSnapshot {
  const snap = baseSnapshot();
  const fk = snap.sessions.find((s) => s.role === "super");
  snap.sessions = snap.sessions.filter((s) => s.role !== "super");
  if (fk) delete snap.details[fk.id];
  return snap;
}

/** A session with older turns on the hub: 「加载更早的对话」 pages them in while holding scroll position. */
function withEarlierTurns(): HubSnapshot {
  const snap = baseSnapshot();
  const detail = snap.details["claude:l-login"];
  if (detail) {
    // Keep the newer turns starting from a user turn; the spawn turn moves to the oldest earlier page.
    detail.turns = detail.turns.slice(1);
    detail.hasEarlier = true;
  }
  return snap;
}

const EARLIER_PAGES: TurnView[][] = [
  [
    {
      id: "turn-earlier-2",
      cause: "you",
      prompt: "先看一下最近一周登录接口的慢查询日志。",
      digest: "查慢查询日志 → 找到 sessions.find 偶发超过 5 秒",
      startedAt: minutesAgo(160),
      endedAt: minutesAgo(156),
      state: "done",
      blocks: [
        {
          kind: "text",
          id: "t-earlier-2",
          text: "看完了最近 7 天的慢查询日志：`sessions.find` 在高峰期有 14 次超过 5 秒，和数据库连接池耗尽重合。",
        },
      ],
    },
    {
      id: "turn-earlier-3",
      cause: "you",
      prompt: "把复现脚本先写出来。",
      digest: "写复现脚本 → 本地能稳定复现超时",
      startedAt: minutesAgo(150),
      endedAt: minutesAgo(144),
      state: "done",
      blocks: [
        {
          kind: "text",
          id: "t-earlier-3",
          text: "加了 `bench/login.js`，模拟 200 并发请求，稳定复现 5 秒卡住。",
        },
      ],
    },
  ],
  [
    {
      id: "turn-earlier-1",
      cause: "team",
      prompt: "Keeper 开的任务：排查登录接口超时并给出修复方案。",
      digest: "排查登录超时 → 从入口日志开始排查",
      startedAt: minutesAgo(180),
      endedAt: minutesAgo(176),
      state: "done",
      blocks: [
        {
          kind: "text",
          id: "t-earlier-1",
          text: "我先从入口网关日志和数据库慢查询开始看，定位超时落在哪一段。",
        },
      ],
    },
  ],
];

/** Fire Keeper with all 4 handoff states (draft, sending, sent, failed) interleaved in chat. */
function fireKeeperAllHandoffs(): HubSnapshot {
  const snap = baseSnapshot();
  const fk = snap.sessions.find((s) => s.role === "super");
  if (!fk) return snap;
  fk.handoffs = [
    {
      id: "fk-handoff-sent",
      projectId: "web-shop",
      text: "首页红点在手机上太小、看不清。请把它放大到和状态点一样，并在 360 宽的屏幕上截一张图给我看。",
      state: "sent",
      createdAt: minutesAgo(68),
      smithId: "codex:k-shop",
    },
    {
      id: "fk-handoff-failed",
      projectId: "notes",
      text: "把 11 月读书清单按主题整理完，顺便加上本周的新笔记链接。",
      state: "failed",
      error: "电脑 my-mac 离线，未能送达",
      createdAt: minutesAgo(50),
      smithId: "claude:k-notes",
    },
    {
      id: "fk-handoff-sending",
      projectId: "acme-api",
      text: "CI 依赖缓存方案确认用自建 S3，请让 Leader 补齐配置并跑一次计时。",
      state: "sending",
      createdAt: minutesAgo(42),
      smithId: "claude:k-acme",
    },
    {
      id: "fk-handoff-draft",
      projectId: "acme-api",
      text:
        "两件和登录有关的事，一起看：\n" +
        "1. 登录页加「记住我」：勾上以后 30 天内不用再登录；没勾的照旧关浏览器就退出。\n" +
        "2. 上周说的登录太慢：手机上从点「登录」到进首页要 4 秒多，先查是哪一步慢。",
      state: "draft",
      createdAt: minutesAgo(34),
      smithId: "claude:k-acme",
    },
  ];
  return snap;
}

/** No running Fire Keeper, owner + online runtime env + an ended previous Fire Keeper session. */
function noFireKeeperWithEnded(): HubSnapshot {
  const snap = baseSnapshot();
  const fk = snap.sessions.find((s) => s.role === "super");
  if (fk) {
    fk.ended = true;
    fk.attention = "quiet";
    fk.updatedAt = minutesAgo(60 * 12);
  }
  return snap;
}

/**
 * Projects without a running Keeper (docs/layout.md 12.5): 「notes」 never had
 * one, 「web-shop」's ended; and no Fire Keeper, so nothing else starts one.
 */
function noSmith(): HubSnapshot {
  const snap = noFireKeeper();
  const notes = snap.sessions.find((s) => s.id === "claude:k-notes");
  snap.sessions = snap.sessions.filter((s) => s.id !== "claude:k-notes");
  if (notes) delete snap.details[notes.id];
  const shop = snap.sessions.find((s) => s.id === "codex:k-shop");
  if (shop) {
    shop.ended = true;
    shop.attention = "quiet";
    shop.updatedAt = minutesAgo(60 * 5);
  }
  return snap;
}

/** No running Fire Keeper, owner without any online local runtime env (herdr only). */
function noFireKeeperNoRuntime(): HubSnapshot {
  const snap = noFireKeeper();
  snap.envs = snap.envs.filter((e) => e.hostKind !== "runtime");
  return snap;
}

/** No running Fire Keeper, non-owner (limited) device role. */
function noFireKeeperNonOwner(): HubSnapshot {
  const snap = noFireKeeper();
  snap.hub = { ...snap.hub, role: "limited" };
  return snap;
}

/** Two online machines, a WSL filesystem, one offline machine, and an online herdr-only machine without runtime. */
function machineGroupsShowcase(): HubSnapshot {
  const snap = baseSnapshot();
  snap.machines.push(
    { id: "m-3", name: "quiet-box", online: false, build: 0, latestBuild: 0, updatesItself: false, behind: false, canUpdate: false, setupProblems: 0 },
    { id: "m-4", name: "no-runtime-box", online: true, build: 0, latestBuild: 0, updatesItself: false, behind: false, canUpdate: false, setupProblems: 0 },
  );
  snap.envs.push(
    { machineId: "m-3", machineName: "quiet-box", envId: "native", name: "herdr", online: false, hostState: "down", launchable: false, hostKind: "herdr", caps: ["folders"] },
    { machineId: "m-4", machineName: "no-runtime-box", envId: "native", name: "herdr", online: true, hostState: "ready", launchable: true, hostKind: "herdr", caps: ["folders"] },
  );
  const template = snap.projects.find((p) => p.id === "notes")!;
  const offlineLocation = { machineId: "m-3", machineName: "quiet-box", envId: "native", dir: "/home/me/offline-notes" };
  const noRuntimeLocation = { machineId: "m-4", machineName: "no-runtime-box", envId: "native", dir: "/home/me/legacy-tool" };
  snap.projects.push(
    {
      ...template,
      id: "offline-project",
      name: "offline-notes",
      keys: ["dir:m-3:native:/home/me/offline-notes"],
      locations: [offlineLocation],
      machines: ["quiet-box"],
      dirs: ["/home/me/offline-notes"],
      pinned: false,
    },
    {
      ...template,
      id: "no-runtime-project",
      name: "legacy-tool",
      keys: ["dir:m-4:native:/home/me/legacy-tool"],
      locations: [noRuntimeLocation],
      machines: ["no-runtime-box"],
      dirs: ["/home/me/legacy-tool"],
      pinned: false,
    },
  );
  return snap;
}

/** Legacy hub that did not advertise `ledger` capability: degrades cleanly (§12.7). */
function legacyHubNoLedger(): HubSnapshot {
  const snap = baseSnapshot();
  snap.hub = { ...snap.hub, caps: { ...snap.hub.caps, ledger: false, plugins: false, addProject: false, removeProject: false } };
  snap.ledgers = {};
  snap.plugins = {};
  snap.sessions = snap.sessions.filter((s) => s.id !== "claude:s-scratch");
  return snap;
}

/** A session with prompt attachments, turn images, and shared files (HTML stays downloadable, never rendered as HTML). */
function addProjectShowcase(): HubSnapshot {
  const snap = baseSnapshot();
  snap.envs.push({
    machineId: "m-1",
    machineName: "my-mac",
    envId: "wsl:Ubuntu",
    name: "wsl:Ubuntu",
    online: true,
    hostState: "ready",
    launchable: true,
    hostKind: "runtime",
    caps: ["folders"],
  });
  return snap;
}

function withTurnMedia(): HubSnapshot {
  const snap = baseSnapshot();
  const id = "claude:s-slog";
  const detail = snap.details[id];
  if (detail) {
    detail.turns.push({
      id: "turn-media-1",
      cause: "you",
      prompt: "对比一下改版前后的截图，把压测报告也发给我。",
      attachments: [
        { id: "m-prompt-img", name: "layout-before.png", mime: "image/png", size: 42_000, width: 160, height: 100, url: SAMPLE_PNG_BLUE },
        {
          id: "m-prompt-pdf",
          name: "spec.pdf",
          mime: "application/pdf",
          size: 245_760,
          url: "/v1/blobs/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa?session=my-mac%2Fnative%2Fclaude%3As-slog",
        },
      ],
      digest: "对比改版截图并输出报告 → 已对比截图并分享压测报告",
      startedAt: minutesAgo(4),
      endedAt: minutesAgo(2),
      state: "done",
      blocks: [
        {
          kind: "files",
          id: "b-turn-images",
          files: [{ id: "m-agent-img", name: "layout-after.png", mime: "image/png", size: 48_000, width: 160, height: 100, url: SAMPLE_PNG_WARM }],
        },
        { kind: "text", id: "b-media-text", text: "截图对好了，两栏间距和对齐都没问题。完整压测报告和原始数据放在下面：" },
        {
          kind: "files",
          id: "b-shared-files",
          files: [
            {
              id: "m-shared-html",
              name: "report.html",
              mime: "text/html",
              size: 36_864,
              url: "/v1/blobs/bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb?session=my-mac%2Fnative%2Fclaude%3As-slog",
            },
            {
              id: "m-shared-json",
              name: "metrics.json",
              mime: "application/json",
              size: 12_288,
              url: "/v1/blobs/cccccccccccccccccccccccccccccccc?session=my-mac%2Fnative%2Fclaude%3As-slog",
            },
          ],
        },
      ],
    });
  }
  return snap;
}

/** A session waiting on a JSON Schema form card (protocol FormRequest, §7.1–7.2), plus a resolved form turn. */
function withFormCard(): HubSnapshot {
  const snap = baseSnapshot();
  const id = "claude:s-slog";
  const session = snap.sessions.find((s) => s.id === id);
  const detail = snap.details[id];
  const schemaJson = JSON.stringify({
    type: "object",
    required: ["target", "reason"],
    properties: {
      target: {
        type: "string",
        title: "目标环境",
        oneOf: [
          { const: "staging", title: "预发环境" },
          { const: "prod", title: "线上环境" },
        ],
        default: "staging",
      },
      reason: { type: "string", title: "变更说明", description: "会写入发布流水记录", minLength: 2 },
      retries: { type: "integer", title: "失败重试次数", minimum: 0, maximum: 5, default: 2 },
      dryRun: { type: "boolean", title: "先只演练不落库", default: true },
    },
  });
  if (session && detail) {
    session.attention = "waiting";
    session.escalation = {
      text: "发布前确认参数：选好目标环境并填变更说明",
      card: { sessionId: id, interactionId: "ix-form-deploy" },
      at: minutesAgo(1),
    };
    session.brief = { goal: session.title, now: "等着填发布表单", ask: "发布前确认参数" };
    detail.turns.push({
      id: "turn-form-1",
      cause: "you",
      prompt: "帮我准备这次 slog 改造的发布配置。",
      startedAt: minutesAgo(2),
      state: "running",
      blocks: [
        { kind: "text", id: "b-form-intro", text: "改动都测过了，发布前有几个参数待确认：" },
        {
          kind: "interaction",
          id: "b-form-card",
          interaction: {
            kind: "form",
            id: "ix-form-deploy",
            title: "发布前确认参数",
            message: "选好目标环境并填变更说明，提交后继续执行。",
            schemaJson,
            state: "pending",
          },
        },
      ],
    });
  }
  return snap;
}

/** Custom Fire Keeper avatar synced from hub (with waiting Agents red dot). */
function customFireKeeperAvatar(): HubSnapshot {
  const snap = baseSnapshot();
  snap.fireKeeperAvatar = {
    imageId: "demo-fk-warm-01",
    url: SAMPLE_PNG_WARM,
    size: 2048,
    updatedAt: minutesAgo(10),
  };
  return snap;
}

/** Custom Fire Keeper avatar viewed on a non-owner device (no edit/reset controls, 1.11). */
function customFireKeeperAvatarNonOwner(): HubSnapshot {
  const snap = customFireKeeperAvatar();
  snap.hub = { ...snap.hub, role: "limited" };
  return snap;
}

/** Non-owner device with default avatar and Agents red dot. */
function nonOwnerDefault(): HubSnapshot {
  const snap = baseSnapshot();
  snap.hub = { ...snap.hub, role: "limited" };
  return snap;
}

/** Owner device with empty plugin catalog on my-mac (no installed plugins, no sources). */
function pluginsEmpty(): HubSnapshot {
  const snap = baseSnapshot();
  snap.plugins = {
    "@hub": {
      machineId: "@hub",
      hub: true,
      revision: 1,
      online: true,
      supported: true,
      sources: [],
      installed: [],
      problems: [],
    },
    "m-1": { machineId: "m-1", revision: 1, online: true, supported: true, sources: [], installed: [], problems: [] },
    "m-2": { machineId: "m-2", revision: 1, online: false, supported: true, sources: [], installed: [], problems: [] },
  };
  const devBox = snap.machines.find((m) => m.id === "m-2");
  if (devBox) devBox.online = false;
  return snap;
}

/** Owner device with installed plugins + problems + offline machine + unsupported machine. */
function pluginsWithProblems(): HubSnapshot {
  const snap = baseSnapshot();
  snap.machines[1]!.online = false;
  snap.machines.push({ ...snap.machines[0]!, id: "m-3", name: "legacy-box" });
  const m1 = snap.plugins["m-1"];
  if (m1) {
    m1.problems = ["有 1 个插件存在配置或密钥问题"];
  }
  snap.plugins["m-2"] = { machineId: "m-2", revision: 3, online: false, supported: true, sources: [], installed: [], problems: [] };
  snap.plugins["m-3"] = { machineId: "m-3", revision: 1, online: true, supported: false, sources: [], installed: [], problems: [] };
  return snap;
}

/** Owner device on a hub that lacks the `plugins` capability (entry hidden, 1.11). */
function pluginsNoCapability(): HubSnapshot {
  const snap = baseSnapshot();
  snap.hub = { ...snap.hub, caps: { ...snap.hub.caps, plugins: false } };
  snap.plugins = {};
  return snap;
}

export const SAMPLE_HUB_PLUGIN_APPROVAL: HubPluginToolApprovalView = {
  id: "appr-1",
  pluginId: "hub-echo",
  command: "echo",
  args: [JSON.stringify({ text: "hello from Fire Keeper", n: 2, nested: { ok: true } })],
  sessionKey: "claude:super",
  expiresAtMs: NOW + 120_000,
  pending: true,
};

function pluginsWithHubApprovals(): HubSnapshot {
  const snap = pluginsWithProblems();
  snap.pluginApprovals = [structuredClone(SAMPLE_HUB_PLUGIN_APPROVAL)];
  return snap;
}

export const SAMPLE_INSTALL_APPROVAL: PluginApprovalView = {
  token: "ABCDEFGHIJKLMNOPQRSTUVWXYZ",
  expiresAtMs: NOW + 120_000,
  after: {
    pluginId: "ops-alerts",
    version: "0.4.0",
    source: "internal",
    commit: "deadbeef1234567890abcdef1234567890abcdef",
    provides: ["agent_tools", "notify"],
    permissions: ["fleet.read", "notify", "network:alerts.example.com"],
    mcpServers: [{ name: "ops-alerts", roles: ["fire_keeper", "keeper"] }],
    description: "把线上告警摘要同步到 Fire Keeper 与项目 Keeper",
  },
  manifestSha256: "11223344556677889900aabbccddeeff11223344556677889900aabbccddeeff",
  packageSha256: "ffeeddccbbaa00998877665544332211ffeeddccbbaa00998877665544332211",
};

export const SAMPLE_UPGRADE_APPROVAL: PluginApprovalView = {
  token: "ZYXWVUTSRQPONMLKJIHGFEDCBA",
  expiresAtMs: NOW - 30_000,
  before: {
    pluginId: "work-im",
    version: "0.2.0",
    source: "internal",
    commit: "a1b2c3d4e5f678901234567890abcdef12345678",
    provides: ["agent_tools"],
    permissions: ["fleet.read", "network:im.example.com"],
    mcpServers: [{ name: "work-im", roles: ["fire_keeper"] }],
    description: "把工作 IM 接给 Fire Keeper 的 MCP 服务",
  },
  after: {
    pluginId: "work-im",
    version: "0.3.0",
    source: "internal",
    commit: "f0e1d2c3b4a5968778695a4b3c2d1e0f12345678",
    provides: ["agent_tools", "notify"],
    permissions: ["fleet.read", "network:im.example.com", "notify", "ledger.write"],
    mcpServers: [{ name: "work-im", roles: ["fire_keeper", "keeper"] }],
    description: "把工作 IM 接给 Fire Keeper 的 MCP 服务",
  },
  manifestSha256: "aaaa1111bbbb2222cccc3333dddd4444eeee5555ffff6666aaaa1111bbbb2222",
  packageSha256: "9999888877776666555544443333222211110000aaaabbbbccccddddeeeeffff",
};

function fireKeeperSwapFixture(phase?: "handoff" | "succeeded" | "failed", problem = "start_failed"): HubSnapshot {
  const hub = baseSnapshot();
  hub.hub.caps.fireKeeperSwap = true;
  const current = hub.sessions.find((s) => s.role === "super");
  const env = hub.envs.find((e) => e.hostKind === "runtime" && e.online);
  if (!current || !env) return hub;
  env.caps.push("fire_keeper_swap");
  const oldId = current.id;
  current.id = `${env.machineId}/${env.envId}/agy:fire-keeper`;
  current.agent = "agy";
  current.launcher = "agy";
  current.fireKeeperBusy = true;
  const details = hub.details[oldId];
  if (details) hub.details[current.id] = details;
  if (phase) {
    hub.fireKeeperSwap = { phase, agent: phase === "succeeded" ? "claude" : undefined, problem: phase === "failed" ? problem : undefined };
  }
  if (phase === "succeeded" || phase === "failed") {
    current.ended = true;
    if (phase === "succeeded") hub.sessions.push({
      ...current, id: `${env.machineId}/${env.envId}/claude:replacement`, agent: "claude", launcher: "claude-default",
      ended: false, fireKeeperBusy: false, fireKeeperReplaces: current.id, fireKeeperReplacedAgent: "agy",
    });
  }
  return hub;
}

export function herdrHostSnapshot(hostState: Exclude<EnvHostState, "ready">): HubSnapshot {
  const snap = baseSnapshot();
  const herdr = snap.envs.find((e) => e.machineId === "m-1" && e.hostKind === "herdr");
  if (herdr) {
    herdr.online = false;
    herdr.hostState = hostState;
    herdr.launchable = true;
  }
  return snap;
}

export const SCENARIOS = {
  default: {
    title: "平常的一天",
    snapshot: (): HubSnapshot => {
      const snap = baseSnapshot();
      return {
        ...snap,
        hub: {
          ...snap.hub,
          caps: { ...snap.hub.caps, userLeaders: true, userWorkers: true, taskGroups: true },
        },
        envs: snap.envs.map((env) =>
          env.hostKind === "runtime" && !env.caps.includes("worktrees")
            ? { ...env, caps: [...env.caps, "worktrees"] }
            : env,
        ),
      };
    },
  },
  "legacy-tasks": {
    title: "旧 Firelink（无任务组/直开 Worker 能力）",
    snapshot: (): HubSnapshot => {
      const snap = baseSnapshot();
      return {
        ...snap,
        hub: {
          ...snap.hub,
          caps: { ...snap.hub.caps, userLeaders: true, userWorkers: false, taskGroups: false },
        },
      };
    },
  },
  "android-parity": { title: "看板、草稿、更新、就绪和人设", snapshot: androidParity },
  "plugins-empty": { title: "插件管理：空列表（无已装插件与来源）", snapshot: pluginsEmpty },
  "plugins-problems": { title: "插件管理：已安装含问题、离线电脑与不支持电脑", snapshot: pluginsWithProblems },
  "plugins-no-cap": { title: "插件管理：旧 Firelink（无 plugins 能力）", snapshot: pluginsNoCapability },
  "plugins-secret-tls": {
    title: "插件管理：设置密钥时 Firelink 要求 TLS",
    snapshot: pluginsWithProblems,
    fake: { pluginSecretTlsError: true },
  },
  "plugins-token-expired": {
    title: "插件管理：确认令牌过期后重新预览",
    snapshot: pluginsWithProblems,
    fake: { pluginTokenExpiresOnce: true },
  },
  "plugins-hub-approvals": {
    title: "Firelink 插件：待批准的写工具调用",
    snapshot: pluginsWithHubApprovals,
  },
  "plugins-hub-approve-lost": {
    title: "Firelink 插件：批准时已在别的设备上处理",
    snapshot: pluginsWithHubApprovals,
    fake: { pluginApprovalDecide: "lost" },
  },
  "plugins-hub-timeout": {
    title: "Firelink 插件：审批超时后卡片消失",
    snapshot: pluginsWithHubApprovals,
    fake: { pluginApprovalTimeoutMs: 800 },
  },
  "plugins-hub-reconnect": {
    title: "Firelink 插件：重连后重新拉取待批准调用",
    snapshot: pluginsWithProblems,
    fake: {
      pluginApprovalsArrive: { afterMs: 400, approvals: [structuredClone(SAMPLE_HUB_PLUGIN_APPROVAL)] },
    },
  },
  "plugins-hub-secret-tls": {
    title: "Firelink 插件：设置密钥时要求 TLS",
    snapshot: pluginsWithProblems,
    fake: { pluginSecretTlsError: true },
  },
  "custom-avatar": { title: "自定义 Fire Keeper 头像（含 Agents 红点）", snapshot: customFireKeeperAvatar },
  "custom-avatar-non-owner": { title: "自定义 Fire Keeper 头像（非 owner 设备，只看不改）", snapshot: customFireKeeperAvatarNonOwner },
  "avatars-custom": { title: "仓库头像与模型人设（含无 emoji 与文件夹回退）", snapshot: withAvatarsAndPersonas },
  "non-owner": { title: "非 owner 设备（默认头像）", snapshot: nonOwnerDefault },
  streaming: {
    title: "正在流式输出（Fire Keeper 先转圈 2 秒再出字）",
    snapshot: fireKeeperAsked,
    fake: { streamInto: "claude:l-login", alsoStream: { sessionId: "claude:super", afterMs: 2000, text: FIRE_KEEPER_STREAM } },
  },
  waiting: { title: "多项待处理", snapshot: waitingEverywhere },
  calm: { title: "没有待处理事项", snapshot: nothingWaiting },
  empty: { title: "没有会话", snapshot: emptyHub },
  disconnected: { title: "没连上 Firelink（显示缓存）", snapshot: disconnected },
  "long-titles": { title: "很长的标题（中英各一）", snapshot: withLongTitles },
  many: { title: "200 个会话（12 个项目、40 个 Leader）", snapshot: manySessions },
  "actions-fail": { title: "回答、中断都失败", snapshot: baseSnapshot, fake: { failActions: true } },
  "context-warning": { title: "上下文 84%（警戒色圆环，可压缩）", snapshot: () => withContextLevel(168_000) },
  "context-danger": { title: "上下文 97%（危险色圆环，接近上限）", snapshot: () => withContextLevel(194_000) },
  "composer-text": { title: "工作中、框里有字（发送为主，左侧小圆停止）", snapshot: workingLeaderWithDraft },
  busy: { title: "Codex 工作中：忙时发话默认等这轮结束，也能立即发送", snapshot: codexAtWork },
  words: { title: "用话问你的（没有卡）：行上直接写回答", snapshot: askedInWords },
  "no-smith": { title: "项目没有工作中的 Keeper（一个从没开过、一个已结束），也没有 Fire Keeper", snapshot: noSmith },
  "no-fire-keeper": { title: "还没有 Fire Keeper（owner 且有运行时）", snapshot: noFireKeeperWithEnded },
  "no-fire-keeper-no-runtime": { title: "还没有 Fire Keeper（无在线运行时）", snapshot: noFireKeeperNoRuntime },
  "machine-groups": { title: "机器优先分组：两台在线、WSL、离线、无运行时", snapshot: machineGroupsShowcase },
  "no-fire-keeper-non-owner": { title: "还没有 Fire Keeper（非 owner 设备）", snapshot: noFireKeeperNonOwner },
  "fire-keeper-handoffs": { title: "Fire Keeper 转交卡 4 种状态（草稿/发送中/已发/失败）", snapshot: fireKeeperAllHandoffs },
  "fire-keeper-swap": { title: "换 agent 面板", snapshot: () => fireKeeperSwapFixture() },
  "fire-keeper-swapping": { title: "正在交接", snapshot: () => fireKeeperSwapFixture("handoff") },
  "fire-keeper-swapped": { title: "已换成 Claude Code", snapshot: () => fireKeeperSwapFixture("succeeded") },
  "fire-keeper-swap-failed": { title: "换 agent 失败", snapshot: () => fireKeeperSwapFixture("failed") },
  "fire-keeper-swap-herdr-missing": { title: "换 agent 失败：没装 herdr", snapshot: () => fireKeeperSwapFixture("failed", "herdr_missing") },
  "fire-keeper-swap-herdr-too-old": { title: "换 agent 失败：herdr 太旧", snapshot: () => fireKeeperSwapFixture("failed", "herdr_too_old") },
  "fire-keeper-swap-herdr-down": { title: "换 agent 失败：herdr 没在运行", snapshot: () => fireKeeperSwapFixture("failed", "herdr_down") },
  "herdr-down": {
    title: "herdr 未运行（只显示终端宿主状态，客户端会话走运行时）",
    snapshot: () => herdrHostSnapshot("down"),
    fake: { instantLaunchers: true },
  },
  "herdr-starting": {
    title: "herdr 正在启动（终端宿主）",
    snapshot: () => herdrHostSnapshot("starting"),
    fake: { instantLaunchers: true },
  },
  "herdr-fail-missing": {
    title: "开启失败：没装 herdr",
    snapshot: () => herdrHostSnapshot("down"),
    fake: { instantLaunchers: true, startHostProblem: { kind: "missing", minVersion: "0.9.2" } },
  },
  "herdr-fail-too-old": {
    title: "开启失败：herdr 版本太旧",
    snapshot: () => herdrHostSnapshot("down"),
    fake: { instantLaunchers: true, startHostProblem: { kind: "too_old", version: "0.9.1", minVersion: "0.9.2" } },
  },
  "herdr-fail-too-old-unknown": {
    title: "开启失败：herdr 版本读不出来",
    snapshot: () => herdrHostSnapshot("down"),
    fake: { instantLaunchers: true, startHostProblem: { kind: "too_old", version: "", minVersion: "0.9.2" } },
  },
  "herdr-fail-start-failed": {
    title: "开启失败：herdr 没能启动",
    snapshot: () => herdrHostSnapshot("down"),
    fake: {
      instantLaunchers: true,
      startHostProblem: {
        kind: "start_failed",
        version: "0.9.2",
        minVersion: "0.9.2",
        detail: "herdr server exited before answering\nlisten unix /tmp/herdr.sock: address already in use",
      },
    },
  },
  "herdr-fail-autostart-off": {
    title: "开启失败：关了自动启动",
    snapshot: () => herdrHostSnapshot("down"),
    fake: { instantLaunchers: true, startHostProblem: { kind: "autostart_off", version: "0.9.2", minVersion: "0.9.2" } },
  },
  "herdr-fail-no-detail": {
    title: "开启失败：herdr 没在运行",
    snapshot: () => herdrHostSnapshot("down"),
    fake: { instantLaunchers: true, startHostProblem: { kind: "unknown" } },
  },
  "note-conflict": {
    title: "沉淀保存版本冲突（5.12 对照最新内容）",
    snapshot: baseSnapshot,
    fake: { conflictNoteIds: ["ln-1"] },
  },
  "legacy-hub": { title: "旧 Firelink（无 ledger 能力，降级显示）", snapshot: legacyHubNoLedger },
  "trouble-stalled": {
    title: "卡住：用户接手（12 分 / 已自动继续）与已告诉上级",
    snapshot: troubleStalledSnapshot,
  },
  "trouble-interrupted": {
    title: "中断：普通会话与中断任务 Leader",
    snapshot: troubleInterruptedSnapshot,
  },
  "trouble-batch": {
    title: "批量中断（herdr 重启单行「处理」进决定面板）",
    snapshot: troubleBatchInterruptedSnapshot,
  },
  "hidden-sessions": {
    title: "隐藏会话（认不出窗格，仅电脑页留一行）",
    snapshot: hiddenPaneUnverifiedSnapshot,
  },
  "trouble-legacy": {
    title: "旧 Firelink（未声明 trouble 能力，不显示新按钮）",
    snapshot: troubleLegacyHubSnapshot,
  },
  "add-project": {
    title: "添加项目面板（分组建议、分支与远程提示）",
    snapshot: addProjectShowcase,
    fake: { instantFolders: true },
  },
  earlier: {
    title: "有更早的对话（按需翻页，不跳滚动条）",
    snapshot: withEarlierTurns,
    fake: { earlier: { "claude:l-login": EARLIER_PAGES } },
  },
  media: {
    title: "轮次里的图片和文件（HTML 只作文件下载，不渲染）",
    snapshot: withTurnMedia,
  },
  form: {
    title: "表单卡片（JSON Schema 校验、提交、拒绝与取消）",
    snapshot: withFormCard,
  },
  arrives: {
    title: "过 4 秒新增一项待处理事项（读屏念一次；按着、滚着时先不进来）",
    snapshot: baseSnapshot,
    fake: { arrive: { sessionId: "grok:l-reading", afterMs: 4000, text: "Leader 求助：闲书那组要不要拆成小说和散文？", options: ["拆开", "不拆"] } },
  },
  "delivery-sending": {
    title: "发消息 · 超过 0.6 秒还在等确认（发送中）",
    snapshot: () => deliveryShowcaseSnapshot(),
    fake: {
      sendOutcome: "pending",
      seedOutgoing: [
        { sessionId: "claude:l-login", text: "帮我把登录校验的边界情况再测一遍", status: "sending", showSendingLabel: true },
      ],
    },
  },
  "delivery-unsure": {
    title: "发消息 · 可能没发出去（重发 + 看终端）",
    snapshot: () => deliveryShowcaseSnapshot(),
    fake: {
      sendOutcome: "not_submitted",
      retryOutcome: "yes",
      seedOutgoing: [
        { sessionId: "claude:l-login", text: "帮我把登录校验的边界情况再测一遍", status: "unsure" },
      ],
    },
  },
  "delivery-retrying": {
    title: "发消息 · 正在重发（发送中 · 重发按钮转圈防连点）",
    snapshot: () => deliveryShowcaseSnapshot(),
    fake: {
      sendOutcome: "pending",
      seedOutgoing: [
        { sessionId: "claude:l-login", text: "帮我把登录校验的边界情况再测一遍", status: "sending", showSendingLabel: true, retrying: true },
      ],
    },
  },
  "delivery-maybe": {
    title: "发消息 · 可能已经发出去了（仅保留看终端）",
    snapshot: () => deliveryShowcaseSnapshot(),
    fake: {
      sendOutcome: "unknown",
      seedOutgoing: [
        { sessionId: "claude:l-login", text: "帮我把登录校验的边界情况再测一遍", status: "maybe" },
      ],
    },
  },
  "delivery-unrecognized": {
    title: "发消息 · 认不出终端画面（看终端 + 仍然发送）",
    snapshot: () => deliveryShowcaseSnapshot(),
    fake: {
      sendOutcome: "screen_unrecognized",
      sendAnywayOutcome: "yes",
    },
  },
  "headless-offer": {
    title: "切到无头 · 终端会话可切（Keeper / 忙 Leader / 其他会话）",
    snapshot: headlessMoveOfferSnapshot,
  },
  "headless-waiting": {
    title: "切到无头 · 等待本轮结束（可中断后切换 / 取消）",
    snapshot: () => headlessMovePhaseSnapshot("waiting"),
  },
  "headless-handoff": {
    title: "切到无头 · 写交接（4 步）",
    snapshot: () => headlessMovePhaseSnapshot("handoff"),
  },
  "headless-ending": {
    title: "切到无头 · 结束旧的（3 步）",
    snapshot: () => headlessMovePhaseSnapshot("ending"),
  },
  "headless-starting": {
    title: "切到无头 · 启动新的（3 步）",
    snapshot: () => headlessMovePhaseSnapshot("starting"),
  },
  "headless-unknown": {
    title: "切到无头 · 结果不明",
    snapshot: () => headlessMovePhaseSnapshot("unknown"),
  },
  "headless-failed-running": {
    title: "切到无头 · 失败（旧会话继续运行，可再试）",
    snapshot: () => headlessMoveFailedSnapshot(true),
  },
  "headless-failed-ended": {
    title: "切到无头 · 失败（旧会话已结束，可以恢复）",
    snapshot: () => headlessMoveFailedSnapshot(false),
  },
  "headless-completed": {
    title: "切到无头 · 已切完（旧会话链接 / 新会话来源）",
    snapshot: headlessMoveCompletedSnapshot,
  },
} satisfies Record<string, Scenario>;

function deliveryShowcaseSnapshot(): HubSnapshot {
  const snap = baseSnapshot();
  const s = snap.sessions.find((x) => x.id === "claude:l-login");
  if (s) {
    s.attention = "quiet";
    delete s.activity;
  }
  const d = snap.details["claude:l-login"];
  if (d) {
    d.queued = [];
    for (const turn of d.turns) {
      if (turn.state === "running") {
        turn.state = "done";
        turn.endedAt = snap.now;
      }
    }
  }
  return snap;
}

export type ScenarioName = keyof typeof SCENARIOS;
