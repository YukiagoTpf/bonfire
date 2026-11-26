import type { AgentKind, HubSnapshot, SessionView } from "@/model/types";

import { NOW, baseSnapshot, minutesAgo } from "./base";
import { BUSY_DEFAULT, CAPS, MODELS } from "./caps";

export interface Scenario {
  /** Shown in the gallery's index. */
  title: string;
  snapshot: () => HubSnapshot;
  /** FakeTransport options for this scenario. */
  fake?: {
    /** One-off actions fail, to see the card come back (ui-guidelines 5.7). */
    failActions?: boolean;
    /** Keep streaming into this session's running turn after it opens. */
    streamInto?: string;
    /** A while after it opens, this session starts asking (a new 等你). */
    arrive?: { sessionId: string; afterMs: number; text: string; options: string[] };
  };
}

const LONG_ZH = "把整个结账流程从旧的多页表单迁到单页，同时保留旧地址的跳转、埋点和所有 A/B 实验的分流逻辑，不能影响正在跑的大促活动";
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
  snap.projects.push({ id: "a-really-long-project-name-for-the-monorepo-tooling", name: "a-really-long-project-name-for-the-monorepo-tooling", machines: ["dev-box"], dirs: ["/home/me/a-really-long-project-name-for-the-monorepo-tooling"] });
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

function emptyHub(): HubSnapshot {
  const snap = baseSnapshot();
  snap.sessions = [];
  snap.details = {};
  snap.tasks = [];
  snap.ledger = { entries: [], notes: [] };
  return snap;
}

function nothingWaiting(): HubSnapshot {
  const snap = baseSnapshot();
  for (const s of snap.sessions) {
    if (s.attention === "waiting" || s.attention === "new") s.attention = "quiet";
    if (s.brief) delete s.brief.ask;
  }
  return snap;
}

function disconnected(): HubSnapshot {
  const snap = baseSnapshot();
  snap.hub = { name: "Firelink", connected: false, cachedAt: minutesAgo(15) };
  return snap;
}

const AGENTS: AgentKind[] = ["claude", "codex", "pi", "grok", "agy"];
const ATTENTION = ["working", "quiet", "quiet", "new", "quiet", "waiting", "quiet"] as const;

/** 200 sessions over 12 projects: the list must stay usable. */
function manySessions(): HubSnapshot {
  const snap = baseSnapshot();
  for (let p = 0; p < 12; p++) {
    const name = `service-${String(p + 1).padStart(2, "0")}`;
    snap.projects.push({ id: name, name, machines: [p % 2 ? "dev-box" : "my-mac"], dirs: [`/home/me/${name}`] });
  }
  for (let i = 0; i < 200; i++) {
    const agent = AGENTS[i % AGENTS.length] ?? "claude";
    const project = `service-${String((i % 12) + 1).padStart(2, "0")}`;
    const attention = ATTENTION[i % ATTENTION.length] ?? "quiet";
    snap.sessions.push({
      id: `${agent}:gen-${i}`,
      title: `第 ${i + 1} 个会话：修 ${project} 的小问题`,
      project,
      machine: i % 2 ? "dev-box" : "my-mac",
      agent,
      model: MODELS[agent].models[0] ?? "",
      models: MODELS[agent].models,
      efforts: MODELS[agent].efforts,
      role: "solo",
      attention,
      brief: { goal: `修 ${project} 的小问题 #${i + 1}`, now: attention === "working" ? "在跑测试" : "改完了" },
      startedAt: NOW - (i + 10) * 7 * 60_000,
      updatedAt: NOW - (i + 1) * 5 * 60_000,
      busyDefault: BUSY_DEFAULT,
      caps: CAPS[agent],
    });
    snap.details[`${agent}:gen-${i}`] = { turns: [], queued: [], background: [] };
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

export const SCENARIOS = {
  default: { title: "平常的一天", snapshot: baseSnapshot },
  streaming: { title: "正在流式输出", snapshot: baseSnapshot, fake: { streamInto: "claude:l-login" } },
  waiting: { title: "很多等你", snapshot: waitingEverywhere },
  calm: { title: "没有等你的", snapshot: nothingWaiting },
  empty: { title: "没有会话", snapshot: emptyHub },
  disconnected: { title: "没连上 Firelink（显示缓存）", snapshot: disconnected },
  "long-titles": { title: "很长的标题（中英各一）", snapshot: withLongTitles },
  many: { title: "200 个会话", snapshot: manySessions },
  "actions-fail": { title: "回答、中断都失败", snapshot: baseSnapshot, fake: { failActions: true } },
  busy: { title: "Codex 在干活：忙时发话默认等这轮结束，也能立即发送", snapshot: codexAtWork },
  arrives: {
    title: "过 4 秒来一件等你（读屏念一次；按着、滚着时先不进来）",
    snapshot: baseSnapshot,
    fake: { arrive: { sessionId: "grok:l-reading", afterMs: 4000, text: "Leader 求助：闲书那组要不要拆成小说和散文？", options: ["拆开", "不拆"] } },
  },
} satisfies Record<string, Scenario>;

export type ScenarioName = keyof typeof SCENARIOS;
