import type { ReactNode } from "react";

import { LocalMachine } from "@/model/localMachine";
import { PortOpenerContext, type PortOpener } from "@/model/ports";
import type { TerminalStatus } from "@/model/terminal";
import type { InviteTarget, PairRequestView } from "@/model/types";
import { BoardPage } from "@/screens/board/BoardPage";
import { HomeRulesPage } from "@/screens/main/HomeRulesPage";
import { InviteSheet } from "@/screens/main/InviteSheet";
import { MachinePage } from "@/screens/main/MachinePage";
import { MainScreen } from "@/screens/main/MainScreen";
import { ManagePage } from "@/screens/main/ManagePage";
import { PairRequestSheet } from "@/screens/main/PairRequests";
import type { Place } from "@/screens/main/parts";
import { PersonasPage } from "@/screens/main/PersonasPage";
import { InteractionPreviewProvider } from "@/screens/session/InteractionCard";
import { SessionTitleSheet } from "@/screens/session/SessionActions";
import { CompactionStatus } from "@/screens/session/SessionCompaction";
import { ContextRing } from "@/ui/ContextRing";
import { DeleteIcon, RenameIcon, UnpinIcon } from "@/ui/icons";
import { MenuPreview } from "@/ui/Menu";

import { AGENT_SHOWCASE } from "../fixtures/base";
import { DESK_THREE_LEADER_SCENARIO, DESK_TWO_LEADER_SCENARIO } from "../fixtures/desk";
import { HEADLESS_REPLACEMENT_KEEPER_ID } from "../fixtures/headlessMove";
import { sampleInvite } from "../fixtures/invite";
import {
  QUESTION_PREVIEW_FAILED_SCENARIO,
  QUESTION_PREVIEW_MULTI_SCENARIO,
  QUESTION_PREVIEW_SCENARIO,
  QUESTION_PREVIEW_SESSION_ID,
} from "../fixtures/questionPreview";
import { RENDER_SCENARIOS } from "../fixtures/render";
import {
  START_SCENARIO,
  START_STARTING_LEADER_ID,
  START_STARTING_SCENARIO,
  WORKTREE_ASK_SCENARIO,
  WORKTREE_ASK_SESSION_ID,
} from "../fixtures/start";
import {
  SAMPLE_HUB_PLUGIN_APPROVAL,
  SAMPLE_INSTALL_APPROVAL,
  SAMPLE_UPGRADE_APPROVAL,
  SCENARIOS,
  type Scenario,
  type ScenarioName,
} from "../fixtures/scenarios";
import { HomeCardsShowcase } from "./cards";
import {
  AgentActivityShowcase,
  AgentDecisionsShowcase,
  AgentLiveShowcase,
  AgentTeamShowcase,
  AgentWorkShowcase,
} from "./agent";
import { AndroidDemo } from "./AndroidDemo";
import { BackgroundTasksShowcase } from "./BackgroundTasksShowcase";
import { Demo } from "./Demo";
import { DesktopDemo } from "./DesktopDemo";
import { SOLO_STATES } from "./solo";
import { FieldsShowcase } from "./fields";
import { MotionShowcase } from "./motion";
import { PHONE_STATES } from "./phone";
import { SpacesDemo } from "./SpacesDemo";
import {
  AgentPrimitivesShowcase,
  AvatarsShowcase,
  ButtonsShowcase,
  ComposerShowcase,
  ControlsShowcase,
  LoadingShowcase,
  MarkdownShowcase,
  NoticesShowcase,
  RowsShowcase,
  TruncatedShowcase,
} from "./primitives";
import { SurfacesShowcase } from "./surfaces";

// The gallery's index: screens × states, each at a fixed address
// /dev/gallery/<screen>/<state> (docs/web-ui.md). To add a state, add a
// fixture scenario or a showcase and list it here.

export interface FrameParams {
  /** A session to open first (?open=). */
  open?: string;
  /** The frame is at least 768 px wide. */
  wide: boolean;
}

export interface GalleryState {
  title: string;
  render: (params: FrameParams) => ReactNode;
}

export interface GalleryScreen {
  title: string;
  states: Record<string, GalleryState>;
}

/**
 * The main screen (docs/layout.md section 12): the window's width picks
 * the form, so one state serves the phone, the Fold and the desktop. Desktop
 * opens on 本机 (D3); ?open= opens a session.
 */
function mainState(name: ScenarioName): GalleryState {
  const scenario: Scenario = SCENARIOS[name];
  return {
    title: scenario.title,
    render: ({ open }) => (
      <Demo scenario={scenario}>
        <MainScreen initial={open ? { page: "agents", session: open } : undefined} />
      </Demo>
    ),
  };
}

/** The main screen with this session open: the Fire Keeper's on its page, any other on the Agents side. */
function sessionState(title: string, name: ScenarioName, sessionId: string): GalleryState {
  return sessionFixture(title, SCENARIOS[name], sessionId);
}

function sessionFixture(title: string, scenario: Scenario, sessionId: string): GalleryState {
  return {
    title,
    render: ({ open }) => {
      const id = open ?? sessionId;
      const page = scenario.snapshot().sessions.find((s) => s.id === id)?.role === "super" ? "fire-keeper" : "agents";
      return (
        <Demo scenario={scenario}>
          <MainScreen initial={{ page, session: id }} />
        </Demo>
      );
    },
  };
}

const DEMO_PORT_OPENER: PortOpener = {
  async title(_machineId, _envId, port) {
    if (port === 5173) return "结账预览";
    if (port === 4173) return null;
    return "";
  },
  async open() {},
};

const CARD_ZONE_PAGER_SCENARIO: Scenario = {
  title: "底部卡片区 1/N 翻页（权限卡 + 提问卡）",
  snapshot() {
    const snap = SCENARIOS.default.snapshot();
    const detail = snap.details["claude:l-login"];
    if (detail) {
      detail.turns.push({
        id: "t-dock-pager",
        cause: "you",
        prompt: "先核对压测参数再继续",
        startedAt: snap.now - 10_000,
        state: "running",
        blocks: [
          {
            kind: "interaction",
            id: "b-dock-perm",
            interaction: {
              kind: "permission",
              id: "ix-dock-perm",
              tool: "shell",
              summary: "npm run bench:login -- --concurrency=32",
              reason: "用 32 并发验证修复后的登录超时",
              scopes: ["once", "session"],
              canHandBack: true,
              state: "pending",
            },
          },
          {
            kind: "interaction",
            id: "b-dock-q",
            interaction: {
              kind: "question",
              id: "ix-dock-q",
              state: "pending",
              questions: [
                {
                  header: "范围",
                  question: "压测结果写进哪份报告？",
                  multiSelect: false,
                  options: [
                    { label: "追加到本次任务验收证据", recommended: true },
                    { label: "只输出在对话里" },
                  ],
                },
              ],
            },
          },
        ],
      });
    }
    return snap;
  },
};

const COMMAND_ERROR_SCENARIO: Scenario = {
  title: "底部卡片区：命令出错卡（红三角、前几行输出、看报错 + 让 Leader 重试）",
  snapshot() {
    const snap = SCENARIOS.default.snapshot();
    const leader = snap.sessions.find((s) => s.id === "claude:l-coupon");
    if (leader) {
      leader.attention = "new";
      leader.working = false;
      snap.details[leader.id] = {
        turns: [
          ...(snap.details[leader.id]?.turns ?? []),
          {
            id: "t-cmd-error",
            cause: "you",
            prompt: "跑一下优惠券和认证模块的并发测试",
            startedAt: snap.now - 120_000,
            endedAt: snap.now - 20_000,
            state: "done",
            blocks: [
              {
                kind: "tools",
                id: "b-cmd-error-tools",
                calls: [
                  { id: "c-read-coupon", kind: "read", summary: "internal/auth/token.go" },
                  {
                    id: "c-run-race-fail",
                    kind: "run",
                    summary: "go test -race ./internal/auth",
                    failed: true,
                    startedAt: snap.now - 45_000,
                    endedAt: snap.now - 22_000,
                    output: [
                      "=== RUN   TestRefreshConcurrent",
                      "WARNING: DATA RACE",
                      "--- FAIL: TestRefreshConcurrent (0.18s)",
                      "    token_test.go:58: expected 200, got 401 unauthorized",
                      "FAIL\tacme-api/internal/auth\t0.51s",
                    ].join("\n"),
                  },
                ],
              },
              {
                kind: "text",
                id: "b-cmd-error-text",
                text: "并发刷新测试报了数据竞争，我先停在这里方便核对。",
              },
            ],
          },
        ],
        queued: [],
        background: [],
      };
    }
    return snap;
  },
};

const WORKER_COMMAND_ERROR_SCENARIO: Scenario = {
  title: "底部卡片区：Worker 命令出错卡优先于批准卡（1/2 翻页）",
  snapshot() {
    const snap = SCENARIOS.default.snapshot();
    const worker = snap.sessions.find((s) => s.id === "claude:w-login-2");
    if (worker) {
      worker.attention = "quiet";
      worker.working = false;
      worker.updatedAt = snap.now - 30_000;
      snap.details[worker.id] = {
        turns: [
          {
            id: "t-worker-fail",
            cause: "team",
            prompt: "补登录超时的回归测试，覆盖 503 路径。",
            startedAt: snap.now - 180_000,
            endedAt: snap.now - 30_000,
            state: "done",
            blocks: [
              {
                kind: "tools",
                id: "b-worker-fail-tools",
                calls: [
                  {
                    id: "c-worker-fail",
                    kind: "run",
                    summary: "npm test -- login-timeout",
                    failed: true,
                    startedAt: snap.now - 70_000,
                    endedAt: snap.now - 32_000,
                    output: [
                      "FAIL test/login-timeout.test.ts",
                      "  ● login gives up after 2 s",
                      "    Expected status: 503",
                      "    Received status: 500",
                      "Tests: 1 failed, 2 passed, 3 total",
                    ].join("\n"),
                  },
                ],
              },
              {
                kind: "text",
                id: "b-worker-fail-text",
                text: "回归测试里的超时分支返回了 500 而不是 503。",
              },
            ],
          },
        ],
        queued: [],
        background: [],
      };
    }
    return snap;
  },
};

const PORT_CHIPS_SCENARIO: Scenario = {
  title: "本机端口状态（运行中 / 没在运行 / 无标题）",
  snapshot() {
    const snap = SCENARIOS["android-parity"].snapshot();
    const id = "m-1/plugin:plaza/codex:preview";
    const turns = snap.details[id]?.turns;
    const block = turns?.[0]?.blocks[0];
    if (block?.kind === "text") {
      block.text = "预览已经启动，可以打开 http://localhost:5173/checkout ，备用服务在 http://localhost:4173 和 http://localhost:3000。";
    }
    return snap;
  },
};

const READ_ONLY_PERSONAS_SCENARIO: Scenario = {
  title: "只读人设头像",
  snapshot() {
    const snap = SCENARIOS["android-parity"].snapshot();
    return { ...snap, hub: { ...snap.hub, role: "limited", canEditPersonas: false } };
  },
};

function PortChipsShowcase() {
  return (
    <PortOpenerContext value={DEMO_PORT_OPENER}>
      <Demo scenario={PORT_CHIPS_SCENARIO}>
        <MainScreen initial={{ page: "agents", session: "m-1/plugin:plaza/codex:preview" }} />
      </Demo>
    </PortOpenerContext>
  );
}

const showcase = (title: string, node: () => ReactNode): GalleryState => ({ title, render: node });

function placeState(title: string, name: ScenarioName, initial: Place): GalleryState {
  return showcase(title, () => (
    <Demo scenario={SCENARIOS[name]}>
      <MainScreen initial={initial} />
    </Demo>
  ));
}

function startState(title: string, scenario: Scenario, initial: Place): GalleryState {
  return showcase(title, () => (
    <LocalMachine value={{ spaceId: "demo-start", machineId: "m-1" }}>
      <Demo scenario={scenario}>
        <MainScreen initial={initial} />
      </Demo>
    </LocalMachine>
  ));
}

/** The terminal button in the header (no row of its own): the Keeper, the Fire Keeper and a Leader all have a terminal here. */
function terminalHeaderState(title: string, initial: Place): GalleryState {
  const base = SCENARIOS.default;
  const scenario: Scenario = { ...base, fake: { terminalSessionIds: ["claude:k-acme", "claude:super"] } };
  return showcase(title, () => (
    <Demo scenario={scenario}>
      <MainScreen initial={initial} />
    </Demo>
  ));
}

function terminalState(title: string, terminal: TerminalStatus): GalleryState {
  const base = SCENARIOS.default;
  const scenario: Scenario = { ...base, fake: { terminal } };
  const session = scenario.snapshot().sessions.find((s) => s.id === AGENT_SHOWCASE.claude);
  return showcase(title, () => (
    <Demo scenario={scenario}>
      <MainScreen initial={{ page: "agents", session: session?.id }} initialTerminal={session} />
    </Demo>
  ));
}

function pairRequestState(expired: boolean): ReactNode {
  const request: PairRequestView = {
    requestId: "sample", name: "桌面端示例", platform: "desktop", os: "darwin", fromMachine: false,
    machineName: "", remoteIp: "192.0.2.10", matchCode: "0427", expiresAtMs: Date.now() + (expired ? -1000 : 300_000),
  };
  const base = SCENARIOS.default;
  const scenario: Scenario = { ...base, snapshot: () => {
    const snapshot = base.snapshot();
    return { ...snapshot, hub: { ...snapshot.hub, role: "owner", caps: { ...snapshot.hub.caps, pairRequests: true } }, pairRequests: [request] };
  } };
  return <Demo scenario={scenario}><PairRequestSheet target={{ id: request.requestId, request }} onClose={() => undefined} /></Demo>;
}

export const GALLERY: Record<string, GalleryScreen> = {
  "agents-rules": {
    title: "Agents 规则",
    states: { ready: showcase("空间规则", () => (
      <Demo scenario={SCENARIOS.default}>
        <HomeRulesPage short={false} onBack={() => undefined} initial={{ archiveIdleHours: 24, archiveTests: true, escalateAfterMinutes: 10 }} />
      </Demo>
    )) },
  },
  invites: {
    title: "添加设备和电脑",
    states: {
      device: inviteState("添加设备", "device"),
      "device-code": inviteState("设备配对码和链接", "device", true),
      machine: inviteState("电脑安装命令", "machine", true),
    },
  },
  "pair-approval": {
    title: "批准登录",
    states: {
      pending: showcase("待核对", () => pairRequestState(false)),
      expired: showcase("已过期", () => pairRequestState(true)),
    },
  },
  main: {
    title: "主界面",
    states: Object.fromEntries((Object.keys(SCENARIOS) as ScenarioName[]).map((name) => [name, mainState(name)])),
  },
  desk: {
    title: "桌面任务界面",
    states: {
      welcome: startState("欢迎页（项目选择、大输入框、待处理与两列任务卡）", SCENARIOS.default, {
        page: "local",
      }),
      "task-one": startState("单 Leader 任务（Keeper 开的、内联 Worker 卡与看对话批准卡）", SCENARIOS.default, {
        page: "agents",
        session: "claude:l-login",
      }),
      "task-two": startState("双 Leader 并排与窄屏切标签", DESK_TWO_LEADER_SCENARIO, {
        page: "agents",
        session: "claude:l-login",
      }),
      "task-three": startState("三 Leader 任务（标签页与宽屏三列）", DESK_THREE_LEADER_SCENARIO, {
        page: "agents",
        session: "claude:l-login",
      }),
      "worker-list": startState("Worker 右栏：列表模式（按出错/待批准/工作中排序 + 已完成折叠）", DESK_TWO_LEADER_SCENARIO, {
        page: "agents",
        session: "claude:l-login",
        workerPanel: "list",
      }),
      "worker-conv": startState("Worker 右栏：对话模式（来源气泡、单行指针、直接发话）", DESK_TWO_LEADER_SCENARIO, {
        page: "agents",
        session: "claude:l-login",
        workerPanel: "codex:w-login-1",
      }),
      "create-worker": startState("新建 Worker 浮层（多 Leader 归属选择 + Leader 的 worktree）", DESK_TWO_LEADER_SCENARIO, {
        page: "agents",
        session: "claude:l-login",
        createOpen: "worker",
      }),
      "finish-confirm": startState("完成任务确认（有运行中成员时弹确认）", SCENARIOS.default, {
        page: "agents",
        session: "claude:l-login",
        finishConfirm: true,
      }),
      "legacy-hub": startState("旧 Firelink 降级态（隐藏 + Leader / + Worker / 完成）", SCENARIOS["legacy-tasks"], {
        page: "agents",
        session: "claude:l-login",
      }),
    },
  },
  start: {
    title: "开始页",
    states: {
      "leader-worktree": startState("Leader + 新开 worktree（英文首条消息 → ASCII 分支 slug）", START_SCENARIO, {
        page: "agents",
        start: {
          projectId: "web-shop",
          role: "leader",
          initialWorktree: true,
          initialDraft: "Fix checkout coupon validation and expiry check",
        },
      }),
      session: startState("普通会话（worktree 关闭）", START_SCENARIO, {
        page: "agents",
        start: {
          projectId: "web-shop",
          role: "session",
          initialWorktree: false,
        },
      }),
      "pick-project": startState("电脑·项目选择器展开（中文首条消息 → 回退分支名）", START_SCENARIO, {
        page: "agents",
        start: {
          projectId: "web-shop",
          role: "leader",
          initialWorktree: true,
          initialDraft: "把结账页的优惠券过期提示顺一遍",
          initialFallbackHex: "9c4e",
          openProjectPicker: true,
        },
      }),
      "leader-running": startState("主目录已有 Leader 工作中（提醒行 + 开 worktree）", START_SCENARIO, {
        page: "agents",
        start: {
          projectId: "acme-api",
          role: "leader",
          initialWorktree: false,
        },
      }),
      starting: startState("发送后：正在建 worktree 并启动 Leader（中文回退分支名）", START_STARTING_SCENARIO, {
        page: "agents",
        session: START_STARTING_LEADER_ID,
      }),
    },
  },
  session: {
    title: "会话页",
    states: {
      claude: sessionState("Claude Code：Leader，排队、工作流、子 agent、后台任务", "default", AGENT_SHOWCASE.claude),
      codex: sessionState("Codex：Worker，中途补充、权限卡（范围胶囊、拒绝并说明）", "default", AGENT_SHOWCASE.codex),
      busy: sessionState("忙时发话：默认等这轮结束，胶囊可选立即发送，⌥Enter 用另一种，Esc 中断", "busy", "codex:w-login-1"),
      destructive: sessionState("权限卡：改数据库的命令不给「以后都允许」", "default", "codex:w-index"),
      pi: sessionState("Pi：没有权限模式，扩展的对话框", "default", AGENT_SHOWCASE.pi),
      grok: sessionState("Grok：Leader，提问卡，权限模式不能中途换", "default", AGENT_SHOWCASE.grok),
      agy: sessionState("Antigravity：只能等这轮结束再发（没有胶囊），定时唤醒", "default", AGENT_SHOWCASE.agy),
      plan: sessionState("计划卡", "default", "claude:s-plan"),
      questions: sessionState("提问卡：三道题一次一题，推荐项在前，「自己写…」", "default", "claude:s-onboard"),
      "question-preview": sessionFixture(
        "提问卡（带预览）：宽屏左右分栏、窄屏折起「看预览」、可选备注与「就选这个」",
        QUESTION_PREVIEW_SCENARIO,
        QUESTION_PREVIEW_SESSION_ID,
      ),
      "question-preview-expanded": showcase("提问卡（带预览）：「看预览」展开态", () => (
        <Demo scenario={QUESTION_PREVIEW_SCENARIO}>
          <InteractionPreviewProvider defaultPreviewOpen defaultPicked={["留在电脑下，样子改成一行"]}>
            <MainScreen initial={{ page: "agents", session: QUESTION_PREVIEW_SESSION_ID }} />
          </InteractionPreviewProvider>
        </Demo>
      )),
      "question-preview-failed": showcase("提问卡（带预览）：回答未确认（顶栏提示 + 看终端）", () => (
        <Demo scenario={QUESTION_PREVIEW_FAILED_SCENARIO}>
          <InteractionPreviewProvider initialUnconfirmedError defaultPicked={["留在电脑下，样子改成一行"]}>
            <MainScreen initial={{ page: "agents", session: QUESTION_PREVIEW_SESSION_ID }} />
          </InteractionPreviewProvider>
        </Demo>
      )),
      "question-preview-multi": sessionFixture(
        "提问卡（多选带预览，含无预览选项）",
        QUESTION_PREVIEW_MULTI_SCENARIO,
        QUESTION_PREVIEW_SESSION_ID,
      ),
      keeper: sessionState("Keeper", "default", "claude:k-acme"),
      fresh: sessionState("新进展", "default", "claude:s-slog"),
      ended: sessionState("已结束（恢复会话）", "default", "codex:s-old"),
      interrupted: sessionState("中断过的一轮（末尾「已中断 · 时间」）", "default", "grok:s-research"),
      "trouble-stalled": sessionState("卡住：打断并继续 / 结束 / 看终端（12 分钟没有进展）", "trouble-stalled", "claude:l-login"),
      "trouble-stalled-nudged": sessionState("卡住：Keeper 已自动继续一次（1 小时 5 分钟没有进展）", "trouble-stalled", "claude:k-acme"),
      "trouble-parent-told": sessionState("卡住：已告诉上级（仍显示工作中与琥珀提示）", "trouble-stalled", "agy:l-checkout"),
      "trouble-interrupted": sessionState("中断：普通会话（恢复会话 / 知道了）", "trouble-interrupted", "grok:s-research"),
      "trouble-interrupted-leader": sessionState("中断：Leader 任务（恢复会话 / 标为完成 / 放弃）", "trouble-interrupted", "claude:l-login"),
      "headless-offer-keeper": sessionState("切到无头：herdr Keeper 提示条（可点击走完全程）", "headless-offer", "claude:k-acme"),
      "headless-offer-leader": sessionState("切到无头：忙 Leader 提示条（可点击走完全程）", "headless-offer", "claude:l-login"),
      "headless-confirm-busy": placeState("切到无头：确认面板（工作中 · RESUME）", "headless-offer", {
        page: "agents",
        session: "claude:l-login",
        headlessMoveSheet: true,
      }),
      "headless-confirm-handoff": placeState("切到无头：确认面板（工作中 · HANDOFF）", "headless-offer", {
        page: "agents",
        session: "agy:l-checkout",
        headlessMoveSheet: true,
      }),
      "headless-waiting": sessionState("切到无头：等这一轮结束（中断后切换 / 取消）", "headless-waiting", "claude:l-login"),
      "headless-handoff": sessionState("切到无头：写交接（4 步）", "headless-handoff", "agy:l-checkout"),
      "headless-ending": sessionState("切到无头：结束旧的（3 步）", "headless-ending", "claude:k-acme"),
      "headless-starting": sessionState("切到无头：启动新的（3 步）", "headless-starting", "claude:k-acme"),
      "headless-unknown": sessionState("切到无头：结果不明", "headless-unknown", "claude:k-acme"),
      "headless-failed-running": sessionState("切到无头：失败（旧会话继续运行 + 再试）", "headless-failed-running", "claude:k-acme"),
      "headless-failed-ended": sessionState("切到无头：失败（旧会话已结束，可以恢复）", "headless-failed-ended", "claude:l-login"),
      "headless-succeeded": sessionState("切到无头：旧会话「已切到无头 ›」", "headless-completed", "claude:k-acme"),
      "headless-moved-from": sessionState("切到无头：新会话「从终端切过来 ›」", "headless-completed", HEADLESS_REPLACEMENT_KEEPER_ID),
      "worktree-ask": startState("会话结束：worktree 留着还是删掉（含待处理行）", WORKTREE_ASK_SCENARIO, {
        page: "agents",
        session: WORKTREE_ASK_SESSION_ID,
      }),
      "worktree-delete-confirm": startState("会话结束：删掉 worktree 强删确认弹窗", WORKTREE_ASK_SCENARIO, {
        page: "agents",
        session: WORKTREE_ASK_SESSION_ID,
        worktreeDeleteConfirm: { done: false, uncommittedFiles: 3, unmergedCommits: 2, branchKept: false },
      }),
      superagent: sessionState("Fire Keeper：聊天（气泡、工具行、转交卡）", "default", "claude:super"),
      "superagent-streaming": sessionState("Fire Keeper 正在回答（先转圈的空气泡，2 秒后出字）", "streaming", "claude:super"),
      "card-zone-pager": sessionFixture(
        "底部卡片区：多张待答卡 1/N 翻页、左拒右许与半屏上限",
        CARD_ZONE_PAGER_SCENARIO,
        "claude:l-login",
      ),
      "command-error": sessionFixture(
        "底部卡片区：命令出错卡（红三角、前 4 行输出、看报错 + 让 Leader 重试）",
        COMMAND_ERROR_SCENARIO,
        "claude:l-coupon",
      ),
      "worker-command-error": sessionFixture(
        "底部卡片区：Worker 命令出错卡（优先于批准卡，1/2 翻页）",
        WORKER_COMMAND_ERROR_SCENARIO,
        "claude:l-login",
      ),
      "worker-readonly": sessionState("Worker 只读页（<Leader> 的 Worker · 只读 · 接管）", "default", "codex:w-login-1"),
      "leader-asks": sessionState("Leader：Worker 的请求经它转上来", "default", "claude:l-index"),
      streaming: sessionState("正在流式输出", "streaming", "claude:l-login"),
      earlier: sessionState("更早的对话：顶部按钮按需翻页，保持滚动位置", "earlier", "claude:l-login"),
      media: sessionState("图片和文件：提示附件、轮次图片、分享文件（HTML 不渲染）", "media", "claude:s-slog"),
      form: sessionState("表单卡：按 JSON Schema 渲染字段，支持提交、拒绝和取消", "form", "claude:s-slog"),
      "actions-fail": sessionState("回答失败（卡片恢复原样）", "actions-fail", "codex:w-login-1"),
      "context-warning": sessionState("上下文环：警戒（84%）", "context-warning", "claude:l-login"),
      "context-danger": sessionState("上下文环：危险（97%）", "context-danger", "claude:l-login"),
      "context-popover": placeState("上下文浮层展开（精确用量与压缩）", "context-warning", {
        page: "agents",
        session: "claude:l-login",
        contextOpen: true,
      }),
      "compact-ring": showcase("压缩中的上下文环", () => <ContextRing used={180_000} window={200_000} compacting />),
      "compact-progress": showcase("压缩进行中", () => <CompactionStatus status={{ kind: "progress" }} />),
      "compact-done": showcase("压缩完成", () => <CompactionStatus status={{ kind: "done", before: 180_000, after: 42_000 }} />),
      "compact-error": showcase("压缩失败", () => <CompactionStatus status={{ kind: "error", text: "上下文没压缩：模型服务暂时不可用" }} onRetry={() => undefined} />),
      "compact-timeout": showcase("压缩结果待确认", () => <CompactionStatus status={{ kind: "timeout" }} />),
      "composer-text": sessionState("工作中、框里有字（发送为主，左侧小圆停止）", "composer-text", "claude:l-login"),
      "composer-stopping": placeState("工作中、已点停止（转圈保持直到结束）", "default", {
        page: "agents",
        session: "claude:l-login",
        composerStopping: true,
      }),
      "delivery-sending": sessionState("发消息：正在发送（0.6 秒后显示「发送中」）", "delivery-sending", "claude:l-login"),
      "delivery-unsure": sessionState("发消息：可能没发出去（重发 + 看终端）", "delivery-unsure", "claude:l-login"),
      "delivery-retrying": sessionState("发消息：正在重发（按钮转圈防连点）", "delivery-retrying", "claude:l-login"),
      "delivery-maybe": sessionState("发消息：可能已经发出去了（先看看对话里有没有 + 看终端）", "delivery-maybe", "claude:l-login"),
      "delivery-unrecognized": sessionState("发消息：认不出终端画面（看终端 + 仍然发送）", "delivery-unrecognized", "claude:l-login"),
      "long-titles": sessionState("很长的标题", "long-titles", "agy:l-checkout"),
      disconnected: sessionState("没连上 Firelink", "disconnected", "claude:l-login"),
      "terminal-keeper": terminalHeaderState("顶栏里的「打开终端」：Keeper", { page: "agents", session: "claude:k-acme" }),
      "terminal-fire-keeper": terminalHeaderState("顶栏里的「打开终端」：Fire Keeper", { page: "fire-keeper" }),
      "terminal-leader": terminalHeaderState("顶栏里的「打开终端」：Leader", { page: "agents", session: "claude:l-login" }),
      rename: showcase("改会话名字", () => {
        const scenario = SCENARIOS.default;
        const session = scenario.snapshot().sessions.find((item) => item.id === AGENT_SHOWCASE.claude)!;
        return <Demo scenario={scenario}><SessionTitleSheet session={{ ...session, titleByUser: true, agentTitle: "修复登录" }} onClose={() => undefined} /></Demo>;
      }),
      "port-chips": showcase("本机端口按钮（运行中 / 没在运行 / 无标题）", () => <PortChipsShowcase />),
      "background-tasks": showcase("后台任务：时间线进度条、5 秒停留与检视历史", () => <BackgroundTasksShowcase />),
    },
  },
  board: {
    title: "插件看板",
    states: {
      phone: showcase("窄屏分页看板（< 600 px）", () => (
        <Demo scenario={SCENARIOS["android-parity"]}>
          <div className="h-dvh min-h-0 bg-bg">
            <BoardPage boardId="m-1/plugin:plaza" layout="phone" onOpenSession={() => undefined} onBack={() => undefined} />
          </div>
        </Demo>
      )),
      wide: showcase("宽屏多列看板（>= 600 px）", () => (
        <Demo scenario={SCENARIOS["android-parity"]}>
          <div className="h-dvh min-h-0 bg-bg">
            <BoardPage boardId="m-1/plugin:plaza" layout="wide" selectedSessionId="m-1/plugin:plaza/codex:preview" onOpenSession={() => undefined} />
          </div>
        </Demo>
      )),
      main: placeState("主界面看板入口与分栏联动", "android-parity", {
        page: "agents",
        board: "m-1/plugin:plaza",
        session: "m-1/plugin:plaza/codex:preview",
      }),
    },
  },
  machines: {
    title: "电脑与更新",
    states: {
      behind: showcase("电脑页：旧版 + 就地更新到 build 103", () => (
        <Demo scenario={SCENARIOS["android-parity"]}>
          <MachinePage name="my-mac" short={false} onBack={() => undefined} onOpenBoard={() => undefined} />
        </Demo>
      )),
      "setup-problems": showcase("电脑页：就绪检查（2 项没就绪）", () => (
        <Demo scenario={SCENARIOS["android-parity"]}>
          <MachinePage name="dev-box" short={false} onBack={() => undefined} />
        </Demo>
      )),
      "hidden-sessions": showcase("电脑页：认不出窗格的已隐藏会话", () => (
        <Demo scenario={SCENARIOS["hidden-sessions"]}>
          <MachinePage name="my-mac" short={false} onBack={() => undefined} onOpenBoard={() => undefined} />
        </Demo>
      )),
      "joined-setup": showcase("添加电脑：连上后的就绪检查", () => {
        const devBox = SCENARIOS["android-parity"].snapshot().machines[1]!;
        return (
          <Demo scenario={SCENARIOS["android-parity"]}>
            <InviteSheet kind="machine" joinedMachine={devBox} onClose={() => undefined} />
          </Demo>
        );
      }),
      "firelink-update": showcase("Firelink 有新版：命令复制面板", () => (
        <Demo scenario={SCENARIOS["android-parity"]}>
          <ManagePage short={false} initialFirelinkUpdate onBack={() => undefined} />
        </Demo>
      )),
    },
  },
  render: {
    title: "Agent 输出",
    states: Object.fromEntries(Object.entries(RENDER_SCENARIOS).map(([state, scene]) => [
      state, sessionFixture(scene.title, scene, scene.sessionId),
    ])),
  },
  project: {
    title: "项目页与账本（L3）",
    states: {
      log: placeState("流水（5 类来源、记一条、翻页、多机位置）", "default", { page: "agents", project: "acme-api", projectTab: "log" }),
      notes: placeState("沉淀（4 组、待确认置顶、一键确认）", "default", { page: "agents", project: "acme-api", projectTab: "notes" }),
      "note-conflict": placeState("沉淀冲突（5.12 保留草稿并对照最新版）", "note-conflict", {
        page: "agents",
        project: "acme-api",
        projectTab: "notes",
        projectConflictNoteId: "ln-1",
      }),
      tasks: placeState("任务（6 种状态、验收标准与证据）", "default", { page: "agents", project: "acme-api", projectTab: "tasks" }),
      "tasks-interrupted": placeState("任务（含中断态与置顶排序）", "trouble-interrupted", { page: "agents", project: "acme-api", projectTab: "tasks" }),
      rename: placeState("改项目名（owner 面板）", "default", { page: "agents", project: "acme-api", projectTab: "log", projectSheet: "rename" }),
      "remove-menu": showcase("项目操作菜单（置顶、改项目名、移除项目）", () => (
        <Demo scenario={SCENARIOS.default}>
          <div className="flex min-h-dvh flex-col items-center justify-center gap-6 bg-bg p-6">
            <MenuPreview
              label="acme-api"
              items={[
                { kind: "item", label: "取消置顶", icon: UnpinIcon },
                { kind: "separator" },
                { kind: "item", label: "改项目名", icon: RenameIcon },
                { kind: "item", label: "移除项目", icon: DeleteIcon, danger: true, highlighted: true },
              ]}
            />
          </div>
        </Demo>
      )),
      remove: placeState("移除项目（确认弹窗）", "default", { page: "agents", project: "acme-api", projectTab: "log", projectSheet: "remove" }),
      add: placeState("添加项目（分组建议、分支、已添加）", "add-project", { page: "agents", addProjectSheet: true }),
      legacy: placeState("旧 Firelink 降级（无 ledger 能力）", "legacy-hub", { page: "agents", project: "acme-api", projectTab: "tasks" }),
      "no-smith": placeState("还没有 Keeper：底部输入栏开启会话", "no-smith", { page: "agents", project: "notes", openSmith: true }),
      "smith-ended": placeState("Keeper 已结束：恢复会话或在输入栏开启新的", "no-smith", { page: "agents", project: "web-shop", openSmith: true }),
    },
  },
  "fire-keeper": {
    title: "Fire Keeper（L3 / F28）",
    states: {
      "avatar-default": placeState("顶栏胶囊：默认头像 + Agents 红点", "default", { page: "fire-keeper" }),
      "avatar-custom": placeState("顶栏胶囊：自定义头像 + Agents 红点", "custom-avatar", { page: "fire-keeper" }),
      "avatar-calm": placeState("顶栏胶囊：默认头像（无红点）", "calm", { page: "fire-keeper" }),
      "avatar-non-owner": placeState("顶栏胶囊：非 owner 设备（自定义头像）", "custom-avatar-non-owner", { page: "fire-keeper" }),
      "manage-default": placeState("管理页：默认头像（owner）", "default", { page: "fire-keeper", manage: true }),
      "manage-custom": placeState("管理页：自定义头像（owner，含恢复默认）", "custom-avatar", { page: "fire-keeper", manage: true }),
      "manage-non-owner": placeState("管理页：非 owner（只看头像无修改按钮）", "custom-avatar-non-owner", { page: "fire-keeper", manage: true }),
      handoffs: placeState("转交卡 4 状态（草稿 / 发送中 / 已发 / 失败）", "fire-keeper-handoffs", { page: "fire-keeper", openFireKeeper: true }),
      start: placeState("空态：owner + 运行时 + 上次对话", "no-fire-keeper", { page: "fire-keeper", openFireKeeper: true }),
      "start-sheet": placeState("开启 Fire Keeper 面板", "no-fire-keeper", { page: "fire-keeper", openFireKeeper: true, startFireKeeperSheet: true }),
      "swap-sheet": placeState("换 agent 面板", "fire-keeper-swap", { page: "fire-keeper", openFireKeeper: true, swapFireKeeperSheet: true }),
      "swap-handoff": placeState("正在交接", "fire-keeper-swapping", { page: "fire-keeper", openFireKeeper: true }),
      "swap-success": placeState("已换成 Claude Code", "fire-keeper-swapped", { page: "fire-keeper", openFireKeeper: true }),
      "swap-failed": placeState("换 agent 失败", "fire-keeper-swap-failed", { page: "fire-keeper", openFireKeeper: true }),
      "swap-herdr-missing": placeState("换 agent 失败：没装 herdr", "fire-keeper-swap-herdr-missing", { page: "fire-keeper", openFireKeeper: true }),
      "swap-herdr-too-old": placeState("换 agent 失败：herdr 太旧", "fire-keeper-swap-herdr-too-old", { page: "fire-keeper", openFireKeeper: true }),
      "swap-herdr-down": placeState("换 agent 失败：herdr 没在运行", "fire-keeper-swap-herdr-down", { page: "fire-keeper", openFireKeeper: true }),
      "no-runtime": placeState("空态：无可用运行时环境", "no-fire-keeper-no-runtime", { page: "fire-keeper", openFireKeeper: true }),
      "non-owner": placeState("空态：非 owner 设备", "no-fire-keeper-non-owner", { page: "fire-keeper", openFireKeeper: true }),
    },
  },
  avatars: {
    title: "仓库头像与人设",
    states: {
      agents: {
        title: "主界面：仓库头像、模型人设圆标与回退（布局 H / I）",
        render: ({ open, wide }) => (
          <Demo scenario={SCENARIOS["avatars-custom"]}>
            <MainScreen initial={{ page: "agents", session: open ?? (wide ? "claude:l-login" : undefined) }} />
          </Demo>
        ),
      },
      project: placeState("项目页：仓库头像与任务", "avatars-custom", {
        page: "agents",
        project: "acme-api",
        projectTab: "tasks",
      }),
      "personas-owner": showcase("头像页：模型人设（owner 可编辑）", () => (
        <Demo scenario={SCENARIOS["android-parity"]}>
          <ManagePage short={false} initialPersonas onBack={() => undefined} />
        </Demo>
      )),
      "personas-readonly": showcase("头像页：模型人设（只读设备）", () => (
        <Demo scenario={READ_ONLY_PERSONAS_SCENARIO}>
          <PersonasPage short={false} onBack={() => undefined} />
        </Demo>
      )),
    },
  },
  plugins: {
    title: "插件管理（P1b）",
    states: {
      empty: placeState("空态：无已安装插件与来源", "plugins-empty", { page: "fire-keeper", plugins: { machineId: "m-1" } }),
      installed: placeState("已安装（含问题提示、离线/不支持电脑、来源与分页审计）", "plugins-problems", {
        page: "fire-keeper",
        plugins: { machineId: "m-1" },
      }),
      preview: placeState("安装预览面板（权限、角色、MCP 服务与哈希）", "plugins-problems", {
        page: "fire-keeper",
        plugins: { machineId: "m-1", approval: SAMPLE_INSTALL_APPROVAL, approvalMode: "install" },
      }),
      "preview-expired": placeState("升级预览面板（新增权限 + 令牌过期与重新预览）", "plugins-problems", {
        page: "fire-keeper",
        plugins: {
          machineId: "m-1",
          pluginId: "work-im",
          approval: SAMPLE_UPGRADE_APPROVAL,
          approvalMode: "upgrade",
          approvalExpired: "expired",
        },
      }),
      config: placeState("插件详情：配置表单（string / path / bool / int）", "plugins-problems", {
        page: "fire-keeper",
        plugins: { machineId: "m-1", pluginId: "work-im" },
      }),
      secrets: placeState("插件详情：只写密钥（已设置 / 未设置 + 安全输入面板）", "plugins-problems", {
        page: "fire-keeper",
        plugins: { machineId: "m-1", pluginId: "work-im", secretName: "WEBHOOK_SIGNING_KEY" },
      }),
      "secret-tls-error": placeState("只写密钥：未启用 TLS 报错提示", "plugins-secret-tls", {
        page: "fire-keeper",
        plugins: {
          machineId: "m-1",
          pluginId: "work-im",
          secretName: "AGENT_TOKEN",
          secretError: "没设成：设置密钥需要客户端与电脑都通过 TLS（HTTPS / WSS）连接 Firelink",
        },
      }),
      "non-owner": placeState("非 owner 设备：管理页隐藏「插件」入口（1.11）", "non-owner", {
        page: "fire-keeper",
        manage: true,
      }),
      "no-cap": placeState("旧 Firelink 无 plugins 能力：管理页隐藏「插件」入口（1.11）", "plugins-no-cap", {
        page: "fire-keeper",
        manage: true,
      }),
      hub: placeState("目标选择器：Firelink 在最前", "plugins-empty", {
        page: "fire-keeper",
        plugins: { machineId: "@hub" },
      }),
      "hub-secret-tls": placeState("Firelink 密钥：未启用 TLS 报错提示", "plugins-hub-secret-tls", {
        page: "fire-keeper",
        plugins: {
          machineId: "@hub",
          pluginId: "hub-echo",
          secretName: "ECHO_TOKEN",
          secretError: "没设成：设置密钥需要客户端与电脑都通过 TLS（HTTPS / WSS）连接 Firelink",
        },
      }),
      approvals: placeState("Firelink 插件写工具：待批准卡片（完整 JSON 参数）", "plugins-hub-approvals", {
        page: "fire-keeper",
        plugins: { machineId: "@hub", toolApprovalId: SAMPLE_HUB_PLUGIN_APPROVAL.id },
      }),
      "approvals-lost": placeState("Firelink 插件写工具：批准时已在别的设备上处理", "plugins-hub-approve-lost", {
        page: "fire-keeper",
        plugins: { machineId: "@hub", toolApprovalId: SAMPLE_HUB_PLUGIN_APPROVAL.id },
      }),
      "approvals-timeout": placeState("Firelink 插件写工具：超时后卡片消失", "plugins-hub-timeout", {
        page: "fire-keeper",
        plugins: { machineId: "@hub" },
      }),
      "approvals-reconnect": placeState("Firelink 插件写工具：重连后重新拉取", "plugins-hub-reconnect", {
        page: "fire-keeper",
        plugins: { machineId: "@hub" },
      }),
      "approvals-notice": placeState("Fire Keeper 页顶：待批准提示行", "plugins-hub-approvals", {
        page: "fire-keeper",
        openFireKeeper: true,
      }),
    },
  },
  solo: {
    title: "每台电脑的其他会话",
    states: SOLO_STATES,
  },
  spaces: {
    title: "空间（多 hub）",
    states: {
      "two-spaces": showcase("两个空间（个人 / 公司）", () => (
        <SpacesDemo withCompany companyReachable companyWaiting={false} />
      )),
      "red-dot": showcase("另一空间有待回答（红点，不露内容）", () => (
        <SpacesDemo withCompany companyReachable companyWaiting />
      )),
      "unreachable-cache": showcase("当前空间断线（显示缓存 + 重连）", () => (
        <SpacesDemo withCompany companyReachable activeCompanyDropped companyWaiting />
      )),
      "single-space": showcase("仅单个空间（公司连不上，隐藏切换器）", () => (
        <SpacesDemo withCompany companyReachable={false} companyWaiting={false} />
      )),
      manage: showcase("设置：空间列表（含现在连不上）", () => (
        <SpacesDemo withCompany companyReachable={false} companyWaiting={false} initialPlace={{ page: "fire-keeper", manage: true }} />
      )),
      "manage-add": showcase("设置：添加空间面板", () => (
        <SpacesDemo withCompany={false} initialPlace={{ page: "fire-keeper", manage: true, addSpaceSheet: true }} />
      )),
    },
  },
  desktop: {
    title: "桌面端",
    states: {
      "sign-in": showcase("登录 · Firelink 地址", () => <DesktopDemo />),
      requesting: showcase("登录 · 正在申请", () => <DesktopDemo signIn="requesting" />),
      waiting: showcase("登录 · 等待手机批准", () => <DesktopDemo signIn="waiting" />),
      approved: showcase("登录 · 已批准", () => <DesktopDemo signIn="approved" />),
      denied: showcase("登录 · 已拒绝", () => <DesktopDemo signIn="denied" />),
      expired: showcase("登录 · 已过期", () => <DesktopDemo signIn="expired" />),
      retry: showcase("登录 · 申请失败", () => <DesktopDemo signIn="retry" />),
      code: showcase("登录 · 旧 Firelink 配对码", () => <DesktopDemo signIn="code" />),
      add: showcase("添加 Firelink", () => <DesktopDemo paired panel="add" />),
      "local-paired": showcase("本机 · 已配对", () => <DesktopDemo paired panel="local" />),
      "local-herdr-down": showcase("本机 · herdr 未运行（仍可新建会话）", () => (
        <DesktopDemo paired panel="local" scenario={SCENARIOS["herdr-down"]} herdrHostState="down" />
      )),
      "local-herdr-starting": showcase("本机 · 正在启动 herdr…", () => (
        <DesktopDemo paired panel="local" scenario={SCENARIOS["herdr-starting"]} herdrHostState="starting" />
      )),
      "local-unpaired": showcase("本机 · 未配对", () => <DesktopDemo panel="local" />),
      "chrome-mac": showcase("macOS 标题栏", () => <DesktopDemo paired />),
      "machine-groups": showcase("机器优先分组：本机、两台在线、WSL、离线、无运行时", () => (
        <DesktopDemo paired scenario={SCENARIOS["machine-groups"]} />
      )),
      "new-session-no-runtime": showcase("新建会话 · 所选机器没有运行时", () => (
        <DesktopDemo paired scenario={SCENARIOS["machine-groups"]} initialLaunching initialLaunchEnv="m-4/native" />
      )),
      "chrome-windows": showcase("Windows 标题栏", () => <DesktopDemo paired platform="windows" />),
      update: showcase("新版本已就绪 · 重启更新", () => <DesktopDemo paired update={1301} />),
      "update-windows": showcase("新版本已就绪 · Windows 标题栏", () => <DesktopDemo paired platform="windows" update={1301} />),
      spaces: showcase("两个空间：个人（当前）+ 公司（红点）", () => <DesktopDemo paired spaces={{ active: "personal" }} />),
      "spaces-relay": showcase("两个空间：公司（当前，经个人中转）", () => <DesktopDemo paired spaces={{ active: "company", relayed: true }} />),
      "spaces-offline": showcase("两个空间：公司连不上（经个人中转，显示 14:15 的缓存）", () => (
        <DesktopDemo paired spaces={{ active: "company", relayed: true, companyOffline: true }} />
      )),
      "local-empty": showcase("本机页：没有工作中的会话空态", () => (
        <DesktopDemo
          paired
          scenario={{
            title: "本机没有工作中的会话",
            snapshot: () => {
              const snap = SCENARIOS.default.snapshot();
              snap.sessions = snap.sessions.filter((s) => s.machine !== "my-mac" || s.role === "super");
              return snap;
            },
          }}
        />
      )),
      "local-offline": showcase("本机页：本机服务离线空态", () => (
        <DesktopDemo
          paired
          scenario={{
            title: "本机服务离线",
            snapshot: () => {
              const snap = SCENARIOS.default.snapshot();
              snap.machines = snap.machines.map((m) => (m.id === "m-1" ? { ...m, online: false } : m));
              return snap;
            },
          }}
        />
      )),
      "web-no-local": showcase("网页宽屏无本机服务：显示最近活跃电脑与提示", () => (
        <Demo scenario={SCENARIOS.default}>
          <MainScreen />
        </Demo>
      )),
    },
  },
  android: {
    title: "Android",
    states: {
      pairing: showcase("设备配对与扫码", () => <AndroidDemo state="pairing" />),
      settings: showcase("设置 · 推送与常驻通知", () => <AndroidDemo state="settings" />),
      update: showcase("应用更新提示", () => <AndroidDemo state="update" />),
    },
  },
  phone: {
    title: "手机与折叠屏（14.x）",
    states: PHONE_STATES,
  },
  terminal: {
    title: "终端",
    states: {
      mirror: terminalState("镜像", { mode: "mirror" }),
      control: terminalState("接管中", { mode: "control" }),
      busy: terminalState("电脑上有程序占着", { mode: "busy" }),
      taken: terminalState("电脑上的程序接管了终端", { mode: "taken", reason: "program" }),
      ended: terminalState("连接超时", { mode: "ended", reason: "lease_expired" }),
    },
  },
  cards: {
    title: "卡片（只收数据）",
    states: {
      home: showcase("Leader、待回答", () => <HomeCardsShowcase />),
    },
  },
  motion: {
    title: "动效",
    states: {
      all: showcase("全部动效（可重播 · 0.25× 慢放）", () => <MotionShowcase />),
      reduced: showcase("减弱动态效果（prefers-reduced-motion）", () => <MotionShowcase initialReduced />),
    },
  },
  agent: {
    title: "Agent 组件",
    states: {
      work: showcase("工具轨迹与文件改动（ToolTrail / Changes）", () => <AgentWorkShowcase />),
      team: showcase("进度环、任务清单与团队树（TaskRing / TaskList / TeamTree）", () => <AgentTeamShowcase />),
      activity: showcase("团队动态与活动节奏条（Activity / Rhythm）", () => <AgentActivityShowcase />),
      decisions: showcase("审批、破坏性、提问与出错卡（ApprovalCard）", () => <AgentDecisionsShowcase />),
      live: showcase("思考行、炉丝输入框、状态标记与电脑胶囊", () => <AgentLiveShowcase />),
    },
  },
  primitives: {
    title: "原语",
    states: {
      agent: showcase("选项、计时、状态数目、做成了的按钮、Keeper 行", () => <AgentPrimitivesShowcase />),
      buttons: showcase("按钮和图标", () => <ButtonsShowcase />),
      notices: showcase("提示行", () => <NoticesShowcase />),
      rows: showcase("列表行、状态、卡片", () => <RowsShowcase />),
      truncated: showcase("截断与完整提示", () => <TruncatedShowcase />),
      avatars: showcase("头像", () => <AvatarsShowcase />),
      controls: showcase("胶囊、分段、菜单、确认框、面板、折叠", () => <ControlsShowcase />),
      fields: showcase("表单、选择、开关、浮层、提示、滚动区", () => <FieldsShowcase />),
      composer: showcase("输入栏", () => <ComposerShowcase />),
      markdown: showcase("Markdown 和 diff", () => <MarkdownShowcase />),
      loading: showcase("加载、空", () => <LoadingShowcase />),
      surfaces: showcase("表面原语（Card、ListRow、Sheet、Dialog、Notice、Markdown、Avatar）", () => <SurfacesShowcase />),
    },
  },
};

function inviteState(title: string, kind: InviteTarget, showCode = false): GalleryState {
  const base = SCENARIOS.default;
  const scenario: Scenario = { ...base, snapshot: () => {
    const snapshot = base.snapshot();
    return { ...snapshot, hub: { ...snapshot.hub, role: "owner", caps: { ...snapshot.hub.caps, invites: true } } };
  } };
  return showcase(title, () => (
    <Demo scenario={scenario}>
      <InviteSheet kind={kind} initial={showCode ? sampleInvite(kind, Date.now()) : undefined} onClose={() => undefined} />
    </Demo>
  ));
}
