import { useEffect, useLayoutEffect, useRef, useState } from "react";

import { applyTheme } from "@/app/theme";
import { Button } from "@/ui/Button";
import { Tabs } from "@/ui/Tabs";

import { frameHref, galleryHref, reviewHref } from "../routes";
import { GALLERY } from "./registry";

export type ReviewTheme = "light" | "dark";
export type ReviewPresetId = "402" | "816" | "1440";

export interface ReviewPreset {
  id: ReviewPresetId;
  label: string;
  layout: string;
  width: number;
  height: number;
}

export const REVIEW_PRESETS: readonly ReviewPreset[] = [
  { id: "402", label: "手机 402", layout: "布局 H", width: 402, height: 874 },
  { id: "816", label: "折叠屏 816", layout: "布局 H", width: 816, height: 616 },
  { id: "1440", label: "桌面 1440", layout: "布局 I", width: 1440, height: 900 },
] as const;

export interface ReviewItem {
  screen: string;
  state: string;
  label: string;
}

export interface ReviewSection {
  id: "controls" | "agent" | "cards" | "start" | "pages" | "render" | "desktop" | "android" | "motion";
  title: string;
  items: readonly ReviewItem[];
}

export const REVIEW_SECTIONS: readonly ReviewSection[] = [
  {
    id: "controls",
    title: "控件",
    items: [
      { screen: "primitives", state: "buttons", label: "按钮与图标" },
      { screen: "primitives", state: "avatars", label: "头像与人设" },
      { screen: "primitives", state: "controls", label: "胶囊、菜单、面板与折叠" },
      { screen: "primitives", state: "composer", label: "输入栏" },
      { screen: "primitives", state: "rows", label: "列表行、状态与卡片" },
      { screen: "primitives", state: "truncated", label: "截断与完整提示" },
      { screen: "primitives", state: "notices", label: "提示行" },
      { screen: "primitives", state: "markdown", label: "代码与 Markdown" },
      { screen: "primitives", state: "loading", label: "加载与空态" },
      { screen: "primitives", state: "agent", label: "Agent 原语" },
    ],
  },
  {
    id: "agent",
    title: "Agent 组件",
    items: [
      { screen: "agent", state: "work", label: "工具轨迹与文件改动" },
      { screen: "agent", state: "team", label: "进度环、任务清单与团队树" },
      { screen: "agent", state: "activity", label: "团队动态与活动节奏条" },
      { screen: "agent", state: "decisions", label: "审批、破坏性、提问与出错卡" },
      { screen: "agent", state: "live", label: "思考行、炉丝输入框、状态标记与电脑胶囊" },
    ],
  },
  {
    id: "cards",
    title: "卡片",
    items: [
      { screen: "cards", state: "home", label: "首页卡片（Leader / 待答）" },
      { screen: "session", state: "destructive", label: "权限卡（破坏性操作）" },
      { screen: "session", state: "questions", label: "提问卡（多题单选）" },
      { screen: "session", state: "question-preview", label: "提问卡（带预览：宽屏分栏 / 窄屏折起）" },
      { screen: "session", state: "question-preview-expanded", label: "提问卡（带预览：展开「看预览」）" },
      { screen: "session", state: "question-preview-failed", label: "提问卡（带预览：回答未确认 + 看终端）" },
      { screen: "session", state: "question-preview-multi", label: "提问卡（多选带预览）" },
      { screen: "session", state: "plan", label: "计划卡" },
      { screen: "session", state: "form", label: "表单卡" },
      { screen: "fire-keeper", state: "handoffs", label: "Fire Keeper 转交卡" },
      { screen: "plugins", state: "approvals", label: "Firelink 插件待批准卡" },
    ],
  },
  {
    id: "start",
    title: "开始页",
    items: [
      { screen: "start", state: "leader-worktree", label: "Leader + 新开 worktree（带分支 slug）" },
      { screen: "start", state: "session", label: "普通会话（worktree 关闭）" },
      { screen: "start", state: "pick-project", label: "电脑·项目选择器展开" },
      { screen: "start", state: "leader-running", label: "主目录已有 Leader 工作中（提醒行）" },
      { screen: "start", state: "starting", label: "发送后：正在建 worktree / 启动中" },
      { screen: "session", state: "worktree-ask", label: "会话结束：worktree 留着还是删掉" },
      { screen: "session", state: "worktree-delete-confirm", label: "会话结束：worktree 强删确认弹窗" },
    ],
  },
  {
    id: "pages",
    title: "页面（按布局）",
    items: [
      { screen: "main", state: "default", label: "主界面：平常的一天" },
      { screen: "main", state: "android-parity", label: "主界面：看板入口与草稿标记" },
      { screen: "solo", state: "folded", label: "其他会话：收起（待处理红圈与计数）" },
      { screen: "solo", state: "open", label: "其他会话：展开（会话缩进一级）" },
      { screen: "solo", state: "working", label: "其他会话：收起（仅有工作中的会话）" },
      { screen: "solo", state: "none", label: "其他会话：没有其他会话（不出这一行）" },
      { screen: "board", state: "phone", label: "看板：手机分页列" },
      { screen: "board", state: "wide", label: "看板：宽屏多列" },
      { screen: "board", state: "main", label: "看板：主界面与卡片分栏" },
      { screen: "machines", state: "behind", label: "电脑页：旧版与更新按钮" },
      { screen: "machines", state: "setup-problems", label: "电脑页：就绪检查与修复" },
      { screen: "machines", state: "hidden-sessions", label: "电脑页：认不出窗格的已隐藏会话" },
      { screen: "machines", state: "joined-setup", label: "添加电脑：连上后就绪清单" },
      { screen: "machines", state: "firelink-update", label: "Firelink 有新版面板" },
      { screen: "avatars", state: "agents", label: "主界面：仓库头像与人设" },
      { screen: "avatars", state: "personas-owner", label: "头像页：模型人设（owner）" },
      { screen: "avatars", state: "personas-readonly", label: "头像页：模型人设（只读）" },
      { screen: "fire-keeper", state: "avatar-custom", label: "主界面：Fire Keeper 自定义头像" },
      { screen: "spaces", state: "red-dot", label: "主界面：多空间切换与红点" },
      { screen: "session", state: "claude", label: "会话页：Claude Leader" },
      { screen: "session", state: "card-zone-pager", label: "会话页：卡片区 1/N 翻页（权限 + 提问）" },
      { screen: "session", state: "worker-readonly", label: "会话页：Worker 只读与接管副栏" },
      { screen: "session", state: "context-warning", label: "会话页：上下文环（警戒 84%）" },
      { screen: "session", state: "context-danger", label: "会话页：上下文环（危险 97%）" },
      { screen: "session", state: "context-popover", label: "会话页：上下文详情浮层" },
      { screen: "session", state: "composer-text", label: "会话页：工作中输入框有字" },
      { screen: "session", state: "composer-stopping", label: "会话页：正在中断" },
      { screen: "session", state: "delivery-sending", label: "会话页：消息发送中（> 0.6 秒）" },
      { screen: "session", state: "delivery-unsure", label: "会话页：消息可能没发出去（重发 + 看终端）" },
      { screen: "session", state: "delivery-retrying", label: "会话页：消息正在重发（防连点）" },
      { screen: "session", state: "delivery-maybe", label: "会话页：消息可能已经发出去了（看终端）" },
      { screen: "session", state: "superagent", label: "会话页：Fire Keeper 聊天" },
      { screen: "session", state: "port-chips", label: "会话回复：本机端口胶囊" },
      { screen: "main", state: "trouble-stalled", label: "卡住：待处理列表与已告诉上级" },
      { screen: "main", state: "trouble-batch", label: "批量中断：单行「处理」与决定面板" },
      { screen: "session", state: "trouble-stalled", label: "会话页：卡住（打断并继续 / 结束 / 看终端）" },
      { screen: "session", state: "trouble-stalled-nudged", label: "会话页：卡住已自动继续过一次" },
      { screen: "session", state: "trouble-parent-told", label: "会话页：卡住且已告诉 Keeper" },
      { screen: "session", state: "trouble-interrupted", label: "会话页：普通会话中断（恢复 / 知道了）" },
      { screen: "session", state: "trouble-interrupted-leader", label: "会话页：Leader 中断与中断任务" },
      { screen: "session", state: "headless-offer-keeper", label: "切到无头：herdr Keeper 提示条" },
      { screen: "session", state: "headless-offer-leader", label: "切到无头：忙 Leader 提示条" },
      { screen: "session", state: "headless-confirm-busy", label: "切到无头：确认面板（工作中）" },
      { screen: "session", state: "headless-waiting", label: "切到无头：等这一轮结束" },
      { screen: "session", state: "headless-failed-running", label: "切到无头：失败（旧会话继续运行）" },
      { screen: "session", state: "headless-failed-ended", label: "切到无头：失败（旧会话已结束）" },
      { screen: "session", state: "headless-succeeded", label: "切到无头：已切到无头链接" },
      { screen: "session", state: "headless-moved-from", label: "切到无头：从终端切过来链接" },
      { screen: "project", state: "tasks-interrupted", label: "项目任务：中断状态置顶" },
      { screen: "project", state: "log", label: "项目页与账本" },
      { screen: "project", state: "remove-menu", label: "项目操作菜单（含移除项目）" },
      { screen: "project", state: "remove", label: "移除项目确认弹窗" },
      { screen: "plugins", state: "installed", label: "插件管理" },
      { screen: "pair-approval", state: "pending", label: "批准桌面登录" },
      { screen: "pair-approval", state: "expired", label: "桌面登录请求过期" },
      { screen: "invites", state: "device", label: "添加设备" },
      { screen: "invites", state: "device-code", label: "设备配对码和链接" },
      { screen: "invites", state: "machine", label: "电脑安装命令" },
      { screen: "session", state: "rename", label: "改会话名字" },
      { screen: "session", state: "terminal-keeper", label: "顶栏终端按钮：Keeper（挨着检视开关）" },
      { screen: "session", state: "terminal-fire-keeper", label: "顶栏终端按钮：Fire Keeper" },
      { screen: "session", state: "terminal-leader", label: "顶栏终端按钮：Leader 会话" },
      { screen: "agents-rules", state: "ready", label: "Agents 规则" },
      { screen: "terminal", state: "control", label: "终端镜像与接管" },
    ],
  },
  {
    id: "render",
    title: "Agent 输出",
    items: Object.entries(GALLERY.render!.states).map(([state, info]) => ({ screen: "render", state, label: info.title })),
  },
  {
    id: "desktop",
    title: "桌面端",
    items: Object.entries(GALLERY.desktop!.states).map(([state, info]) => ({ screen: "desktop", state, label: info.title })),
  },
  {
    id: "android",
    title: "Android",
    items: Object.entries(GALLERY.android!.states).map(([state, info]) => ({ screen: "android", state, label: info.title })),
  },
  {
    id: "motion",
    title: "动效",
    items: [
      { screen: "motion", state: "all", label: "全部动效（可重播 · 0.25× 慢放）" },
      { screen: "motion", state: "reduced", label: "减弱动态效果对比" },
    ],
  },
] as const;

const ALL_PRESET_IDS: readonly ReviewPresetId[] = REVIEW_PRESETS.map((p) => p.id);

export interface ReviewQuery {
  theme: ReviewTheme;
  screen: string;
  state: string;
  widths: ReviewPresetId[];
}

export function readReviewQuery(search: string): ReviewQuery {
  const q = new URLSearchParams(search);
  const theme: ReviewTheme = q.get("theme") === "dark" ? "dark" : "light";
  const rawScreen = q.get("screen") ?? "main";
  const rawState = q.get("state") ?? "default";
  const valid = Boolean(GALLERY[rawScreen]?.states[rawState]);
  const rawWidths = (q.get("widths") ?? "")
    .split(",")
    .map((s) => s.trim())
    .filter((s): s is ReviewPresetId => ALL_PRESET_IDS.includes(s as ReviewPresetId));
  const widths = rawWidths.length > 0 ? [...new Set(rawWidths)] : [...ALL_PRESET_IDS];
  return {
    theme,
    screen: valid ? rawScreen : "main",
    state: valid ? rawState : "default",
    widths,
  };
}

/**
 * Short UI review index page:
 * - Controls, cards, pages per layout, agent output, desktop and motion.
 * - Light / dark switch.
 * - Phone (402), Fold (816), and Desktop (1440) presets rendered side by side in iframes.
 * - Works from any static sub-path in `npm run build:review` via hash routes.
 */
export function ReviewIndex({ search, navigate }: { search: string; navigate: (path: string) => void }) {
  const [query, setQuery] = useState(() => readReviewQuery(search));

  useEffect(() => applyTheme(query.theme), [query.theme]);

  const update = (patch: Partial<ReviewQuery>) => {
    const next: ReviewQuery = { ...query, ...patch };
    setQuery(next);
    const params = new URLSearchParams({
      theme: next.theme,
      screen: next.screen,
      state: next.state,
      widths: next.widths.join(","),
    });
    window.history.replaceState(null, "", reviewHref(params));
  };

  const toggleWidth = (id: ReviewPresetId) => {
    const has = query.widths.includes(id);
    if (has && query.widths.length === 1) return;
    const next = has ? query.widths.filter((w) => w !== id) : ALL_PRESET_IDS.filter((w) => w === id || query.widths.includes(w));
    update({ widths: next });
  };

  const activePresets = REVIEW_PRESETS.filter((p) => query.widths.includes(p.id));
  const selectedInfo = GALLERY[query.screen]?.states[query.state];
  const fullGalleryUrl = galleryHref(query.screen, query.state, new URLSearchParams({ theme: query.theme, width: "1280", text: "100" }));

  return (
    <div data-review-index="" className="flex min-h-dvh flex-col bg-bg text-text">
      <header className="sticky top-0 z-20 flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-border bg-surface px-4 py-2.5">
        <div className="flex min-w-0 flex-1 items-baseline gap-2">
          <h1 className="shrink-0 text-sm font-medium text-text">Bonfire UI 审阅</h1>
          <span className="min-w-0 truncate text-xs text-secondary">
            {GALLERY[query.screen]?.title} · {selectedInfo?.title}
          </span>
        </div>
        <div className="flex shrink-0 flex-wrap items-center gap-2">
          <fieldset aria-label="宽度预设" className="flex flex-wrap items-center gap-1">
            {REVIEW_PRESETS.map((preset) => {
              const active = query.widths.includes(preset.id);
              return (
                <Button
                  key={preset.id}
                  size="sm"
                  variant={active ? "primary" : "secondary"}
                  aria-pressed={active}
                  onClick={() => toggleWidth(preset.id)}
                >
                  {preset.label}
                </Button>
              );
            })}
            {query.widths.length < REVIEW_PRESETS.length ? (
              <Button size="sm" variant="ghost" onClick={() => update({ widths: [...ALL_PRESET_IDS] })}>
                三屏并排
              </Button>
            ) : null}
          </fieldset>
          <Tabs
            label="主题"
            value={query.theme}
            onChange={(theme) => update({ theme })}
            items={[
              { value: "light", label: "浅" },
              { value: "dark", label: "深" },
            ]}
          />
          <a
            href={fullGalleryUrl}
            onClick={(e) => {
              e.preventDefault();
              navigate(fullGalleryUrl);
            }}
            className="text-xs text-link underline underline-offset-2"
          >
            完整目录
          </a>
        </div>
      </header>

      <div className="flex min-h-0 flex-1 flex-col lg:flex-row">
        <nav
          aria-label="审阅索引"
          className="shrink-0 border-b border-border bg-surface p-3 lg:w-64 lg:overflow-y-auto lg:border-r lg:border-b-0"
        >
          <div className="flex flex-col gap-4">
            {REVIEW_SECTIONS.map((section) => (
              <section key={section.id} data-review-section={section.id} aria-label={section.title}>
                <h2 className="px-2 pb-1 text-xs font-medium text-secondary">{section.title}</h2>
                <ul className="flex flex-col gap-0.5">
                  {section.items.map((item) => {
                    const active = item.screen === query.screen && item.state === query.state;
                    const itemHref = reviewHref(
                      new URLSearchParams({
                        theme: query.theme,
                        screen: item.screen,
                        state: item.state,
                        widths: query.widths.join(","),
                      }),
                    );
                    return (
                      <li key={`${item.screen}/${item.state}`}>
                        <a
                          href={itemHref}
                          aria-current={active ? "page" : undefined}
                          onClick={(e) => {
                            e.preventDefault();
                            update({ screen: item.screen, state: item.state });
                          }}
                          className={
                            active
                              ? "block rounded-md bg-selected px-2 py-1.5 text-sm text-text"
                              : "block rounded-md px-2 py-1.5 text-sm text-secondary hover:bg-hover hover:text-text"
                          }
                        >
                          {item.label}
                        </a>
                      </li>
                    );
                  })}
                </ul>
              </section>
            ))}
          </div>
        </nav>

        <main className="min-w-0 flex-1 overflow-auto bg-surface-sunken p-4">
          <SideBySideFrames
            presets={activePresets}
            screen={query.screen}
            state={query.state}
            theme={query.theme}
            title={`${GALLERY[query.screen]?.title ?? ""} ${selectedInfo?.title ?? ""}`}
          />
        </main>
      </div>
    </div>
  );
}

const GAP_PX = 16;

function SideBySideFrames({
  presets,
  screen,
  state,
  theme,
  title,
}: {
  presets: readonly ReviewPreset[];
  screen: string;
  state: string;
  theme: ReviewTheme;
  title: string;
}) {
  const stage = useRef<HTMLDivElement>(null);
  const [stageWidth, setStageWidth] = useState(0);

  useLayoutEffect(() => {
    const el = stage.current;
    if (!el) return;
    const measure = () => setStageWidth(el.clientWidth);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  const src = frameHref(screen, state, new URLSearchParams({ theme, text: "100" }));
  const rowLayout = stageWidth >= 720;
  const totalWidth = presets.reduce((sum, p) => sum + p.width, 0);
  const rowScale =
    rowLayout && totalWidth > 0
      ? Math.min(1, Math.max(0.28, (stageWidth - GAP_PX * Math.max(0, presets.length - 1)) / totalWidth))
      : 1;

  return (
    <div
      ref={stage}
      data-review-stage=""
      className={rowLayout ? "flex items-start gap-4 overflow-x-auto pb-4" : "flex flex-col items-start gap-4 pb-4"}
    >
      {stageWidth > 0
        ? presets.map((preset) => {
            const scale = rowLayout ? rowScale : Math.min(1, stageWidth / preset.width);
            const boxW = Math.max(1, Math.round(preset.width * scale));
            const boxH = Math.max(1, Math.round(preset.height * scale));
            return (
              <div
                key={preset.id}
                data-review-viewport={preset.id}
                className="flex shrink-0 flex-col gap-1.5"
                style={{ width: boxW }}
              >
                <div className="flex items-center justify-between gap-2 px-1 text-xs text-secondary">
                  <span className="truncate font-medium text-text">
                    {preset.label} · {preset.layout}
                  </span>
                  <a
                    href={src}
                    target="_blank"
                    rel="noreferrer"
                    aria-label={`单独打开 ${preset.label}`}
                    className="shrink-0 text-link underline underline-offset-2"
                  >
                    打开
                  </a>
                </div>
                <div
                  className="relative overflow-hidden rounded-xl border border-border bg-bg shadow-card"
                  style={{ width: boxW, height: boxH }}
                >
                  {/* oxlint-disable-next-line react/iframe-missing-sandbox -- same-origin review fixture frame; sandbox would block module scripts */}
                  <iframe
                    key={`${preset.id}:${src}`}
                    data-review-frame={preset.id}
                    src={src}
                    title={`${title}（${preset.label}）`}
                    className="block origin-top-left border-0 bg-bg"
                    style={{
                      width: preset.width,
                      height: preset.height,
                      transform: `scale(${scale})`,
                    }}
                  />
                </div>
              </div>
            );
          })
        : null}
    </div>
  );
}
