import type { ReactNode } from "react";

import { LAYOUT_VARIANTS, layoutSessionScreen, MainScreen, SESSION_VARIANTS } from "@/screens/main/MainScreen";

import { AGENT_SHOWCASE } from "../fixtures/base";
import { SCENARIOS, type Scenario, type ScenarioName } from "../fixtures/scenarios";
import { HomeCardsShowcase } from "./cards";
import { Demo, SessionDemo } from "./Demo";
import type { Variant } from "./Gallery";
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
} from "./primitives";

// The gallery's index: screens × states, each at a fixed address
// /dev/gallery/<screen>/<state> (docs/web-ui.md). To add a state, add a
// fixture scenario or a showcase and list it here.

export interface FrameParams {
  variant: Variant;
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
  /** Layout candidates (?variant=): the toolbar shows them. */
  variants?: ReadonlyArray<{ value: Variant; label: string }>;
  states: Record<string, GalleryState>;
}

/** On wide frames, open the first waiting session so the session page shows. */
function firstWaiting(name: ScenarioName): string | undefined {
  const snapshot = SCENARIOS[name].snapshot();
  return snapshot.sessions.find((s) => s.attention === "waiting" && s.role !== "worker")?.id ?? snapshot.sessions[0]?.id;
}

/** D opens a Keeper first, so its Leaders' column shows on wide frames. */
function firstKeeper(name: ScenarioName): string | undefined {
  return SCENARIOS[name].snapshot().sessions.find((s) => s.role === "keeper" && !s.ended)?.id;
}

function mainState(name: ScenarioName): GalleryState {
  const scenario: Scenario = SCENARIOS[name];
  const first = (variant: Variant) =>
    scenario.fake?.streamInto ?? (variant === "D" ? (firstKeeper(name) ?? firstWaiting(name)) : firstWaiting(name));
  return {
    title: scenario.title,
    render: ({ variant, open, wide }) => (
      <Demo scenario={scenario}>
        <MainScreen key={variant} variant={variant} initialSession={open ?? (wide ? first(variant) : undefined)} />
      </Demo>
    ),
  };
}

function sessionState(title: string, name: ScenarioName, sessionId: string): GalleryState {
  return {
    title,
    render: ({ open, variant }) => (
      <Demo scenario={SCENARIOS[name]}>
        {layoutSessionScreen({ variant, sessionId: open ?? sessionId }) ?? <SessionDemo initial={open ?? sessionId} />}
      </Demo>
    ),
  };
}

const showcase = (title: string, node: () => ReactNode): GalleryState => ({ title, render: node });

export const GALLERY: Record<string, GalleryScreen> = {
  main: {
    title: "主界面（布局候选）",
    variants: LAYOUT_VARIANTS,
    states: Object.fromEntries((Object.keys(SCENARIOS) as ScenarioName[]).map((name) => [name, mainState(name)])),
  },
  session: {
    title: "会话页",
    variants: SESSION_VARIANTS,
    states: {
      claude: sessionState("Claude Code：Leader，排队、工作流、子 agent、后台任务", "default", AGENT_SHOWCASE.claude),
      codex: sessionState("Codex：Worker，中途补充、权限卡（范围胶囊、拒绝并说明）", "default", AGENT_SHOWCASE.codex),
      busy: sessionState("忙时发话：默认等这轮结束，胶囊可选立即发送，⌥Enter 用另一种，Esc 中断", "busy", "codex:w-login-1"),
      destructive: sessionState("权限卡：改数据库的命令不给「以后都允许」", "default", "codex:w-index"),
      pi: sessionState("Pi：没有权限模式，扩展的对话框", "default", AGENT_SHOWCASE.pi),
      grok: sessionState("Grok：Leader，提问卡，权限模式不能中途换", "default", AGENT_SHOWCASE.grok),
      agy: sessionState("Agy：只能等这轮结束再发（没有胶囊），定时唤醒", "default", AGENT_SHOWCASE.agy),
      plan: sessionState("计划卡", "default", "claude:s-plan"),
      questions: sessionState("提问卡：三道题一次一题，推荐项在前，「自己写…」", "default", "claude:s-onboard"),
      keeper: sessionState("Keeper", "default", "claude:k-acme"),
      fresh: sessionState("新进展", "default", "claude:s-slog"),
      ended: sessionState("已结束（恢复会话）", "default", "codex:s-old"),
      interrupted: sessionState("中断过的一轮（末尾「已中断 · 时间」）", "default", "grok:s-research"),
      superagent: sessionState("SuperAgent（H 里是聊天：气泡、工具行、转交卡）", "default", "claude:super"),
      "superagent-streaming": sessionState("SuperAgent 正在回答（H：先转圈的空气泡，2 秒后出字）", "streaming", "claude:super"),
      "leader-asks": sessionState("Leader：Worker 的请求经它转上来", "default", "claude:l-index"),
      streaming: sessionState("正在流式输出", "streaming", "claude:l-login"),
      "actions-fail": sessionState("回答失败（卡片恢复原样）", "actions-fail", "codex:w-login-1"),
      "long-titles": sessionState("很长的标题", "long-titles", "agy:l-checkout"),
      disconnected: sessionState("没连上 Firelink", "disconnected", "claude:l-login"),
    },
  },
  cards: {
    title: "首页卡片（只收数据）",
    states: {
      home: showcase("SuperAgent、Keeper、Leader、等你", () => <HomeCardsShowcase />),
    },
  },
  primitives: {
    title: "原语",
    states: {
      agent: showcase("选项、计时、状态数目、做成了的按钮、Keeper 行", () => <AgentPrimitivesShowcase />),
      buttons: showcase("按钮和图标", () => <ButtonsShowcase />),
      notices: showcase("提示行", () => <NoticesShowcase />),
      rows: showcase("列表行、状态、卡片", () => <RowsShowcase />),
      avatars: showcase("头像", () => <AvatarsShowcase />),
      controls: showcase("胶囊、分段、菜单、确认框、面板、折叠", () => <ControlsShowcase />),
      composer: showcase("输入栏", () => <ComposerShowcase />),
      markdown: showcase("Markdown 和 diff", () => <MarkdownShowcase />),
      loading: showcase("加载、空", () => <LoadingShowcase />),
    },
  },
};
