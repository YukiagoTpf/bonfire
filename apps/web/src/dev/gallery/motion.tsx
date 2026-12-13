import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";

import type { SignInResult } from "@/desktop/bridge";
import LocalPanel from "@/desktop/LocalPanel";
import { PairForm } from "@/desktop/PairForm";
import { TransportProvider, useHub } from "@/model/hub";
import type { Transport } from "@/model/transport";
import type { HubSnapshot, TurnView } from "@/model/types";
import { soloCount, soloSplit, steadySplit } from "@/screens/main/layoutH/fleet";
import { AskDot, SoloRow, type AskControls } from "@/screens/main/layoutH/rows";
import { useAsks } from "@/screens/main/layoutH/useAsks";
import { useInside } from "@/screens/main/layoutH/useInside";
import { ChatTimeline } from "@/screens/session/ChatTimeline";
import { SpaceSwitcher, type SpaceSwitcherEntry } from "@/spaces/SpaceSwitcher";
import { SessionAvatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { cn } from "@/ui/cn";
import { Composer } from "@/ui/Composer";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { Disclosure } from "@/ui/Disclosure";
import { AddIcon, RenameIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { ListRow } from "@/ui/ListRow";
import { Menu, MenuItem } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";
import { OrbitSpinner } from "@/ui/OrbitSpinner";
import { Popover, PopoverClose } from "@/ui/Popover";
import { Reveal } from "@/ui/Reveal";
import { Sheet } from "@/ui/Sheet";
import { ShellPager, type ShellPagerHandle } from "@/ui/ShellPager";
import { Spinner } from "@/ui/Spinner";
import { StatusDot } from "@/ui/StatusDot";
import { Tabs } from "@/ui/Tabs";
import { Tooltip } from "@/ui/Tooltip";

import { FakeTransport } from "../FakeTransport";
import { NOW } from "../fixtures/base";
import { SCENARIOS } from "../fixtures/scenarios";
import { Demo } from "./Demo";
import { createDesktopReviewBridge, reviewLocal, reviewPairTarget } from "./DesktopDemo";

type MotionSpeed = "1x" | "0.25x";
type MotionMode = "normal" | "reduced";

const STREAM_SAMPLE =
  "超时已加到 2 秒，超过阈值会自动记一条告警日志。\n\n两个 Worker 已跑完压测和回归测试，p95 从 2.4 秒降到 620 ms，可以合入主分支。";
const STREAM_CHUNKS = STREAM_SAMPLE.match(/.{1,6}/gsu) ?? [STREAM_SAMPLE];

function useSystemReducedMotion(): boolean {
  const [reduced, setReduced] = useState(() =>
    typeof window !== "undefined" && typeof window.matchMedia === "function"
      ? window.matchMedia("(prefers-reduced-motion: reduce)").matches
      : false,
  );
  useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") return;
    const mq = window.matchMedia("(prefers-reduced-motion: reduce)");
    const onChange = () => setReduced(mq.matches);
    mq.addEventListener("change", onChange);
    return () => mq.removeEventListener("change", onChange);
  }, []);
  return reduced;
}

/** Schedules abortable timeouts for a replay sequence and cleans up on unmount or next replay. */
function useReplayRunner() {
  const timers = useRef<number[]>([]);
  const clear = useCallback(() => {
    for (const id of timers.current) window.clearTimeout(id);
    timers.current = [];
  }, []);
  const after = useCallback((ms: number, fn: () => void) => {
    const id = window.setTimeout(fn, ms);
    timers.current.push(id);
  }, []);
  useEffect(() => clear, [clear]);
  return { clear, after };
}

function MotionCard({
  id,
  title,
  spec,
  status,
  onReplay,
  replayLabel,
  extraControls,
  children,
}: {
  id: string;
  title: string;
  spec: string;
  status?: string;
  onReplay: () => void;
  replayLabel: string;
  extraControls?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section
      data-motion-demo={id}
      aria-label={title}
      className="flex min-w-0 flex-col gap-3 rounded-xl border border-border bg-surface p-4 shadow-card"
    >
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <h2 className="text-sm font-medium text-text">{title}</h2>
          <p data-dev-note="" className="text-xs text-secondary">
            {spec}
          </p>
        </div>
        <div className="flex max-w-full shrink-0 flex-wrap items-center gap-2">
          {status ? (
            <span data-motion-status="" className="text-xs text-secondary">
              {status}
            </span>
          ) : null}
          {extraControls}
          <Button variant="secondary" size="sm" onClick={onReplay} aria-label={`重播：${replayLabel}`}>
            重播
          </Button>
        </div>
      </div>
      <div className="min-w-0">{children}</div>
    </section>
  );
}

// --- 0. Motion tokens & primitive system (styles/motion.css, web-ui 3.3) ----

const DURATION_TOKENS = [
  { token: "--duration-instant", ms: 80, use: "按下缩放、弹层和提示退出、菜单高亮" },
  { token: "--duration-fast", ms: 140, use: "悬停变色、弹层进入、箭头转、图标换" },
  { token: "--duration-base", ms: 220, use: "对话框进入、标签滑块、行和工具展开、提示进入" },
  { token: "--duration-slow", ms: 340, use: "面板滑入、翻页、批准卡收起" },
  { token: "--duration-expressive", ms: 420, use: "「待处理」环出现、完成对勾、计数变化" },
  { token: "--duration-exit-fast", ms: 100, use: "短离场（0.71× fast）" },
  { token: "--duration-exit-base", ms: 150, use: "标准离场（0.68× base）" },
  { token: "--duration-exit-slow", ms: 240, use: "面板离场（0.71× slow）" },
] as const;

const EASING_TOKENS = [
  { name: "ease-out", curve: "cubic-bezier(0.22, 1, 0.36, 1)", use: "默认进入、展开", cls: "ease-out" },
  { name: "ease-in", curve: "cubic-bezier(0.4, 0, 1, 1)", use: "退出、收起", cls: "ease-in" },
  { name: "ease-sheet", curve: "cubic-bezier(0.32, 0.72, 0, 1)", use: "面板、翻页（无过冲）", cls: "ease-sheet" },
  { name: "ease-snappy", curve: "linear(0, 0.118, …, 1.017, …, 1) · 约 1.5% 过冲", use: "滑块、开关、对勾", cls: "ease-snappy" },
  { name: "ease-bouncy", curve: "linear(0, 0.063, …, 1.094, …, 1) · 约 9% 过冲", use: "待处理环、完成对勾、计数变化", cls: "ease-bouncy" },
] as const;

function TokenSystemMotion({ factor, reduced }: { factor: number; reduced: boolean }) {
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [sheetOpen, setSheetOpen] = useState(false);
  const [collapseOpen, setCollapseOpen] = useState(false);
  const [fadeStep, setFadeStep] = useState(0);
  const [appearRows, setAppearRows] = useState<readonly number[]>([1, 2]);
  const [nextRow, setNextRow] = useState(3);
  const [dotsAtEnd, setDotsAtEnd] = useState(false);
  const [btnPhase, setBtnPhase] = useState<"idle" | "busy" | "done">("idle");
  const { clear, after } = useReplayRunner();

  const appendRow = () => {
    const id = nextRow;
    setNextRow((n) => n + 1);
    setAppearRows((cur) => [...cur.slice(-3), id]);
  };

  const replay = () => {
    clear();
    setDotsAtEnd(false);
    setAppearRows([1, 2]);
    const id = nextRow;
    setNextRow((n) => n + 1);
    after(reduced ? 30 : Math.round(60 * factor), () => {
      setDotsAtEnd(true);
      setFadeStep((s) => s + 1);
      setAppearRows([1, 2, id]);
      setCollapseOpen((open) => !open);
    });
  };

  return (
    <MotionCard
      id="tokens"
      title="动效令牌"
      spec="styles/motion.css + tokens.css：press / press-icon、方向感知 motion-popup、motion-dialog、可拖拽 motion-sheet-*、motion-appear/leaving、motion-toast、motion-pop、motion-btn-slot、motion-fade、motion-collapse、5 进场 + 3 离场时长与 5 曲线（含 linear() 弹簧）"
      status={dotsAtEnd ? "轨迹终点" : "轨迹起点"}
      onReplay={replay}
      replayLabel="动效令牌"
      extraControls={
        <Button variant="ghost" size="sm" onClick={() => setDotsAtEnd((v) => !v)}>
          {dotsAtEnd ? "圆点复位" : "跑一次曲线"}
        </Button>
      }
    >
      <div className="flex flex-col gap-4">
        <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
          <div className="flex flex-col gap-2 rounded-lg border border-border bg-bg p-3">
            <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5">
              <span className="shrink-0 text-xs font-medium text-secondary">按压反馈</span>
              <code className="font-mono text-2xs text-tertiary">press / press-icon</code>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Button variant="primary" size="sm">
                主要按钮
              </Button>
              <Button
                variant="outline"
                size="sm"
                busy={btnPhase === "busy"}
                done={btnPhase === "done" ? "已完成" : undefined}
                onClick={() => {
                  setBtnPhase("busy");
                  after(Math.round(700 * factor), () => setBtnPhase("done"));
                  after(Math.round(1800 * factor), () => setBtnPhase("idle"));
                }}
              >
                状态切换
              </Button>
              <IconButton icon={AddIcon} size="sm" variant="secondary" label="图标按钮回弹" />
            </div>
          </div>

          <div className="flex flex-col gap-2 rounded-lg border border-border bg-bg p-3">
            <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5">
              <span className="shrink-0 text-xs font-medium text-secondary">弹出浮层</span>
              <code className="font-mono text-2xs text-tertiary">motion-popup</code>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Menu trigger={<Button variant="secondary" size="sm">打开菜单</Button>}>
                <MenuItem icon={RenameIcon}>重命名</MenuItem>
                <MenuItem detail="示例">保留焦点对齐</MenuItem>
              </Menu>
              <Tooltip label="悬停或键盘聚焦显示提示">
                <Button variant="ghost" size="sm">
                  悬停提示
                </Button>
              </Tooltip>
              <Popover
                title="浮层说明"
                description="从触发位置展开"
                trigger={<Button variant="secondary" size="sm">打开浮层</Button>}
              >
                <div className="flex justify-end">
                  <PopoverClose render={<Button size="sm" variant="primary">知道了</Button>} />
                </div>
              </Popover>
            </div>
          </div>

          <div className="flex flex-col gap-2 rounded-lg border border-border bg-bg p-3">
            <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5">
              <span className="shrink-0 text-xs font-medium text-secondary">对话框与面板</span>
              <code className="font-mono text-2xs text-tertiary">motion-dialog / sheet-bottom/end</code>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Button variant="secondary" size="sm" onClick={() => setConfirmOpen(true)}>
                打开确认框
              </Button>
              <Button variant="secondary" size="sm" onClick={() => setSheetOpen(true)}>
                打开面板
              </Button>
            </div>
            <ConfirmDialog
              open={confirmOpen}
              onOpenChange={setConfirmOpen}
              title="确认执行示例操作？"
              description="展示居中缩放与遮罩渐隐离开过渡。"
              confirmLabel="确认"
              tone="primary"
              onConfirm={() => undefined}
            />
            <Sheet open={sheetOpen} onOpenChange={setSheetOpen} title="令牌面板示例">
              <div className="flex flex-col gap-3">
                <p className="text-sm text-secondary">窄屏从底滑入，宽屏从右侧滑入。</p>
                <div className="flex justify-end">
                  <Button variant="primary" size="sm" onClick={() => setSheetOpen(false)}>
                    关闭
                  </Button>
                </div>
              </div>
            </Sheet>
          </div>

          <div className="flex flex-col gap-2 rounded-lg border border-border bg-bg p-3">
            <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5">
              <span className="shrink-0 text-xs font-medium text-secondary">内容切换与高度折叠</span>
              <code className="font-mono text-2xs text-tertiary">motion-fade / motion-collapse</code>
            </div>
            <div className="flex items-center gap-2">
              <Button variant="ghost" size="sm" onClick={() => setFadeStep((s) => s + 1)}>
                切换内容
              </Button>
              <div
                key={fadeStep}
                data-motion-fade-box=""
                className="motion-fade min-w-0 flex-1 rounded-md border border-border bg-surface-sunken px-3 py-1.5 text-xs text-text"
              >
                {fadeStep % 2 === 0 ? "当前内容状态：概览视图" : "当前内容状态：明细视图"}
              </div>
            </div>
            <Disclosure look="row" open={collapseOpen} onOpenChange={setCollapseOpen} summary={<span>高度折叠示例</span>}>
              <p className="px-2 pb-2 text-xs text-secondary">按内容高度平滑展开与收起，并保持页面内查找可达。</p>
            </Disclosure>
          </div>
        </div>

        <div className="flex flex-col gap-2 rounded-lg border border-border bg-bg p-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <span className="text-xs font-medium text-secondary">列表新行入场</span>
              <code className="font-mono text-2xs text-tertiary">motion-appear</code>
            </div>
            <Button variant="secondary" size="sm" onClick={appendRow}>
              新增一行
            </Button>
          </div>
          <ul data-motion-appear-list="" className="flex flex-col gap-1">
            {appearRows.map((n) => (
              <li
                key={n}
                className="motion-appear flex min-h-ctl-xs items-center justify-between rounded-md bg-surface-sunken px-3 text-sm text-text"
              >
                <span>{`新到达条目 #${n}`}</span>
                <span className="font-mono text-2xs text-tertiary">+4px → 0</span>
              </li>
            ))}
          </ul>
        </div>

        <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
          <div className="flex flex-col gap-2 rounded-lg border border-border bg-bg p-3">
            <span className="text-xs font-medium text-secondary">时长令牌</span>
            <table className="w-full text-left text-xs">
              <tbody>
                {DURATION_TOKENS.map((item) => (
                  <tr key={item.token} className="border-b border-border last:border-b-0">
                    <td className="py-1.5 pr-2 font-mono text-text">{item.token}</td>
                    <td className="py-1.5 pr-2 text-secondary tabular-nums whitespace-nowrap">
                      {reduced ? "120 ms" : `${item.ms * factor} ms`}
                    </td>
                    <td className="py-1.5 text-secondary">{item.use}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>

          <div className="flex flex-col gap-2 rounded-lg border border-border bg-bg p-3">
            <span className="text-xs font-medium text-secondary">缓动曲线对比</span>
            <ul className="flex flex-col gap-2">
              {EASING_TOKENS.map((item) => (
                <li key={item.name} className="flex items-center gap-2">
                  <div className="min-w-0 flex-1">
                    <div className="font-mono text-xs text-text">{item.name}</div>
                    <div className="truncate font-mono text-2xs text-tertiary">{item.curve}</div>
                  </div>
                  <div className="relative flex h-6 w-36 shrink-0 items-center rounded-full bg-surface-sunken px-2">
                    <span
                      aria-hidden
                      className={`size-2.5 rounded-full bg-ink transition-transform duration-expressive ${item.cls} ${dotsAtEnd ? "translate-x-28" : "translate-x-0"}`}
                    />
                  </div>
                </li>
              ))}
            </ul>
          </div>
        </div>
      </div>
    </MotionCard>
  );
}

// --- 1. Sheet open/close -----------------------------------------------------

function SheetMotion({ factor, reduced }: { factor: number; reduced: boolean }) {
  const [open, setOpen] = useState(false);
  const [side, setSide] = useState<"auto" | "start">("auto");
  const { clear, after } = useReplayRunner();

  const replay = () => {
    clear();
    setOpen(false);
    after(50, () => {
      setOpen(true);
      after(reduced ? 500 : Math.round(900 * factor), () => setOpen(false));
    });
  };

  return (
    <MotionCard
      id="sheet"
      title="面板开合"
      spec="Sheet：duration-base (200ms) + ease-standard；窄屏从底滑入、宽屏从右滑入，side=start 从左滑入"
      status={open ? "已打开" : "已关闭"}
      onReplay={replay}
      replayLabel="面板开合"
      extraControls={
        <>
          <Tabs
            label="面板方向"
            value={side}
            onChange={setSide}
            items={[
              { value: "auto", label: "自动" },
              { value: "start", label: "左侧" },
            ]}
          />
          <Button variant="ghost" size="sm" onClick={() => setOpen(true)}>
            打开面板
          </Button>
        </>
      }
    >
      <p className="text-xs text-secondary">点击「重播」自动打开再收起真实面板，或点「打开面板」手动检查开合过渡。</p>
      <Sheet open={open} onOpenChange={setOpen} title="会话设置" side={side}>
        <div className="flex flex-col gap-3">
          <p className="text-sm text-text">这是真实面板组件，按窗口宽度决定从底部还是右侧滑入。</p>
          <div className="flex justify-end">
            <Button variant="primary" size="sm" onClick={() => setOpen(false)}>
              关闭
            </Button>
          </div>
        </div>
      </Sheet>
    </MotionCard>
  );
}

// --- 2. Layout H pager swipe demo ---------------------------------------------

const DEMO_PAGE_FIRST = 0;
const DEMO_PAGE_SECOND = 1;

function DemoPagerBar({ page, onSelect }: { page: number; onSelect: (next: number) => void }) {
  return (
    <div className="flex h-11 items-center justify-between border-b border-border bg-bg px-3">
      <div className="inline-flex rounded-lg bg-surface-sunken p-0.5">
        <Button size="sm" variant={page === DEMO_PAGE_FIRST ? "secondary" : "ghost"} onClick={() => onSelect(DEMO_PAGE_FIRST)}>
          Fire Keeper
        </Button>
        <Button size="sm" variant={page === DEMO_PAGE_SECOND ? "secondary" : "ghost"} onClick={() => onSelect(DEMO_PAGE_SECOND)}>
          Agents
        </Button>
      </div>
    </div>
  );
}

function PagerMotion({ factor, reduced }: { factor: number; reduced: boolean }) {
  const pager = useRef<ShellPagerHandle>(null);
  const [page, setPage] = useState(DEMO_PAGE_FIRST);
  const { clear, after } = useReplayRunner();

  const replay = () => {
    clear();
    pager.current?.go(DEMO_PAGE_FIRST);
    after(reduced ? 120 : Math.round(220 * factor), () => {
      pager.current?.go(DEMO_PAGE_SECOND);
      after(reduced ? 480 : Math.round(900 * factor), () => {
        pager.current?.go(DEMO_PAGE_FIRST);
      });
    });
  };

  return (
    <MotionCard
      id="pager"
      title="翻页切换"
      spec="ShellPager (duration-base ease-standard)"
      status={page === DEMO_PAGE_FIRST ? "Fire Keeper 页" : "Agents 页"}
      onReplay={replay}
      replayLabel="翻页切换"
    >
      <Demo scenario={SCENARIOS.default}>
        <div className="h-72 overflow-hidden rounded-xl border border-border bg-bg">
          <ShellPager
            ref={pager}
            index={page}
            onIndexChange={setPage}
            header={<DemoPagerBar page={page} onSelect={(next) => pager.current?.go(next)} />}
            pages={[
              {
                key: "fk",
                label: "Fire Keeper",
                node: (
                  <div className="flex h-full flex-col gap-2 p-4">
                    <Card>
                      <p className="text-sm text-text">第一页：对话视图。</p>
                    </Card>
                  </div>
                ),
              },
              {
                key: "agents",
                label: "Agents",
                node: (
                  <div className="flex h-full flex-col gap-2 p-4">
                    <Card>
                      <p className="text-sm text-text">第二页：列表视图。</p>
                    </Card>
                  </div>
                ),
              },
            ]}
          />
        </div>
      </Demo>
    </MotionCard>
  );
}

// --- 3. Sidebar open ---------------------------------------------------------

function SidebarMotion({ factor, reduced }: { factor: number; reduced: boolean }) {
  const pager = useRef<ShellPagerHandle>(null);
  const [page, setPage] = useState(DEMO_PAGE_FIRST);
  const { clear, after } = useReplayRunner();

  const replay = () => {
    clear();
    pager.current?.go(DEMO_PAGE_FIRST);
    after(reduced ? 120 : Math.round(180 * factor), () => {
      pager.current?.go(-1);
      after(reduced ? 500 : Math.round(950 * factor), () => {
        pager.current?.go(DEMO_PAGE_FIRST);
      });
    });
  };

  return (
    <MotionCard
      id="sidebar"
      title="侧边栏展开"
      spec="ShellPager drawer (-drawerWidth → 0) + stage 右推 + 遮罩淡入（duration-base ease-standard）"
      status={page === -1 ? "侧边栏已展开" : "侧边栏已收起"}
      onReplay={replay}
      replayLabel="侧边栏展开"
      extraControls={
        <Button variant="ghost" size="sm" onClick={() => pager.current?.go(page === -1 ? DEMO_PAGE_FIRST : -1)}>
          {page === -1 ? "收起" : "展开"}
        </Button>
      }
    >
      <Demo scenario={SCENARIOS.default}>
        <div className="h-72 overflow-hidden rounded-xl border border-border bg-bg">
          <ShellPager
            ref={pager}
            index={page}
            onIndexChange={setPage}
            drawer={
              <div className="flex h-full flex-col gap-2 bg-surface-sunken p-3">
                <p className="px-2 text-xs font-medium text-secondary">侧边栏</p>
                <ListRow look="inset" title="acme-api" label="acme-api" onOpen={() => pager.current?.go(DEMO_PAGE_FIRST)} />
                <ListRow look="inset" title="web-shop" label="web-shop" onOpen={() => pager.current?.go(DEMO_PAGE_FIRST)} />
              </div>
            }
            header={<DemoPagerBar page={Math.max(0, page)} onSelect={(next) => pager.current?.go(next)} />}
            pages={[
              {
                key: "fk",
                label: "Fire Keeper",
                node: (
                  <div className="p-4">
                    <Card>
                      <p className="text-sm text-text">向右拖动或点击「展开」查看抽屉滑入动效。</p>
                    </Card>
                  </div>
                ),
              },
              {
                key: "agents",
                label: "Agents",
                node: (
                  <div className="p-4">
                    <Card>
                      <p className="text-sm text-text">Agents 页。</p>
                    </Card>
                  </div>
                ),
              },
            ]}
          />
        </div>
      </Demo>
    </MotionCard>
  );
}

// --- 4. Message send (bubble appearing) --------------------------------------

const INITIAL_CHAT_TURN: TurnView = {
  id: "motion-chat-0",
  cause: "you",
  prompt: "帮我看看今天有哪些项目在工作。",
  startedAt: NOW - 120_000,
  endedAt: NOW - 110_000,
  state: "done",
  blocks: [{ kind: "text", id: "mc-0-t", text: "现在有 3 个项目工作中，登录超时那条已经快测完了。" }],
};

function MessageSendMotion({ factor, reduced }: { factor: number; reduced: boolean }) {
  const [turns, setTurns] = useState<TurnView[]>([INITIAL_CHAT_TURN]);
  const [draft, setDraft] = useState("");
  const [seq, setSeq] = useState(1);
  const { clear, after } = useReplayRunner();

  const sendText = (text: string) => {
    const id = `motion-chat-${seq}`;
    setSeq((n) => n + 1);
    setTurns((prev) => [
      ...prev,
      {
        id,
        cause: "you",
        prompt: text,
        startedAt: NOW,
        state: "running",
        blocks: [],
      },
    ]);
    after(reduced ? 300 : Math.round(700 * factor), () => {
      setTurns((prev) =>
        prev.map((t) =>
          t.id === id
            ? {
                ...t,
                state: "done",
                endedAt: NOW + 1_000,
                blocks: [{ kind: "text", id: `${id}-reply`, text: "收到，已经交给 acme-api Keeper 处理。" }],
              }
            : t,
        ),
      );
    });
  };

  const replay = () => {
    clear();
    setTurns([INITIAL_CHAT_TURN]);
    setDraft("把登录超时改成 2 秒并补回归测试");
    after(reduced ? 120 : Math.round(300 * factor), () => {
      setDraft("");
      sendText("把登录超时改成 2 秒并补回归测试");
    });
  };

  const working = turns.some((t) => t.state === "running");

  return (
    <MotionCard
      id="message-send"
      title="发送消息（气泡出现）"
      spec="ChatTimeline + Composer：发送后立即清空输入框且不禁用（8.6），右侧气泡直接落位不做弹跳，紧接左侧空气泡转圈（9.7）"
      status={working ? "等待回复" : `共 ${turns.length} 轮`}
      onReplay={replay}
      replayLabel="发送消息"
    >
      <Demo scenario={SCENARIOS.default}>
        <div className="flex flex-col gap-3 rounded-xl border border-border bg-bg p-3">
          <ChatTimeline turns={turns} live={working} now={NOW} onRespond={async () => undefined} />
          <Composer
            value={draft}
            onChange={setDraft}
            placeholder="发一句试试…"
            sendLabel="发送消息"
            onSend={(text) => {
              setDraft("");
              sendText(text);
            }}
          />
        </div>
      </Demo>
    </MotionCard>
  );
}

// --- 5. Streaming text -------------------------------------------------------

function buildStreamTurn(text: string, running: boolean): TurnView {
  return {
    id: "motion-stream-1",
    cause: "you",
    prompt: "压测结果怎么样？",
    startedAt: NOW - 15_000,
    ...(running ? {} : { endedAt: NOW }),
    state: running ? "running" : "done",
    blocks: [
      { kind: "tools", id: "ms-tools", calls: [{ id: "c1", kind: "run", summary: "k6 run bench/login.js" }] },
      ...(text ? [{ kind: "text" as const, id: "ms-text", text, streaming: running }] : []),
    ],
  };
}

function StreamingMotion({ factor, reduced }: { factor: number; reduced: boolean }) {
  const [chunks, setChunks] = useState(STREAM_CHUNKS.length);
  const [running, setRunning] = useState(false);
  const { clear, after } = useReplayRunner();

  const replay = () => {
    clear();
    setChunks(0);
    setRunning(true);
    const stepMs = reduced ? 35 : Math.round(60 * factor);
    const startDelay = reduced ? 120 : Math.round(400 * factor);
    STREAM_CHUNKS.forEach((_, i) => {
      after(startDelay + i * stepMs, () => {
        setChunks(i + 1);
      });
    });
    after(startDelay + STREAM_CHUNKS.length * stepMs + (reduced ? 80 : Math.round(200 * factor)), () => {
      setRunning(false);
    });
  };

  const shownText = STREAM_CHUNKS.slice(0, chunks).join("");
  const turns = [buildStreamTurn(shownText, running)];

  return (
    <MotionCard
      id="streaming"
      title="流式文本"
      spec="ChatTimeline + LazyMarkdown：照收到速度直接上屏，不做打字机延迟（9.4）；出字后转圈挪到气泡下，结束后收成工具行"
      status={running ? (chunks === 0 ? "空占位等待" : "正在流式输出") : "已完成"}
      onReplay={replay}
      replayLabel="流式文本"
    >
      <Demo scenario={SCENARIOS.default}>
        <div className="rounded-xl border border-border bg-bg p-3">
          <ChatTimeline turns={turns} live={running} now={NOW} onRespond={async () => undefined} />
        </div>
      </Demo>
    </MotionCard>
  );
}

// --- 6. Spinner rules (ui-guidelines 9.7) ------------------------------------

type SpinnerStage = "empty-bubble" | "under-bubble" | "done";

function SpinnerRulesMotion({ factor, reduced }: { factor: number; reduced: boolean }) {
  const [stage, setStage] = useState<SpinnerStage>("empty-bubble");
  const [btnState, setBtnState] = useState<"idle" | "busy" | "done">("idle");
  const { clear, after } = useReplayRunner();

  const replay = () => {
    clear();
    setStage("empty-bubble");
    setBtnState("busy");
    after(reduced ? 450 : Math.round(900 * factor), () => {
      setStage("under-bubble");
      setBtnState("done");
      after(reduced ? 450 : Math.round(900 * factor), () => {
        setStage("done");
        setBtnState("idle");
      });
    });
  };

  const chatTurn: TurnView = {
    id: "motion-spin-1",
    cause: "you",
    prompt: "检查一下数据库索引迁移",
    startedAt: NOW - 10_000,
    ...(stage === "done" ? { endedAt: NOW } : {}),
    state: stage === "done" ? "done" : "running",
    blocks:
      stage === "empty-bubble"
        ? [{ kind: "thinking", id: "sp-th", text: "", seconds: 2, streaming: true }]
        : stage === "under-bubble"
          ? [{ kind: "text", id: "sp-txt", text: "已经核对完迁移脚本，正在补最后一条校验…", streaming: true }]
          : [
              { kind: "tools", id: "sp-tools", calls: [{ id: "sp-c1", kind: "read", summary: "migrations/0042.sql" }] },
              { kind: "text", id: "sp-txt", text: "迁移脚本没有锁表风险，可以直接上线。" },
            ],
  };

  return (
    <MotionCard
      id="spinner"
      title="转圈规则（9.7）"
      spec="一页只转一个圈：按钮 busy 原位叠加不变宽（1.8）、加载用细线转圈（减弱动态效果仍保持旋转）；会话「工作中」用轨道转圈，未出字在空气泡内、出字后挪到气泡下，减弱动态效果时停为静态帧（9.2、9.7）"
      status={stage === "empty-bubble" ? "空气泡占位" : stage === "under-bubble" ? "气泡下轨道转圈" : "已完成"}
      onReplay={replay}
      replayLabel="转圈规则"
      extraControls={
        <Tabs
          label="转圈阶段"
          value={stage}
          onChange={setStage}
          items={[
            { value: "empty-bubble", label: "未出字" },
            { value: "under-bubble", label: "出字中" },
            { value: "done", label: "完成" },
          ]}
        />
      }
    >
      <div className="flex flex-col gap-3">
        <div className="flex flex-wrap items-center gap-4 rounded-lg border border-border bg-surface-sunken px-3 py-2">
          <Button
            variant="primary"
            size="sm"
            busy={btnState === "busy"}
            done={btnState === "done" ? "已批准" : undefined}
            onClick={() => {
              setBtnState("busy");
              after(reduced ? 400 : Math.round(800 * factor), () => {
                setBtnState("done");
                after(reduced ? 400 : Math.round(800 * factor), () => setBtnState("idle"));
              });
            }}
          >
            批准执行
          </Button>
          <span className="inline-flex items-center gap-2 text-xs text-secondary">
            <Spinner size="sm" />
            <span>按钮与加载：减弱动态效果仍旋转</span>
          </span>
          <span className="inline-flex items-center gap-2 text-xs text-secondary">
            <OrbitSpinner />
            <span>会话「工作中」：减弱动态效果为静态帧</span>
          </span>
        </div>
        <Demo scenario={SCENARIOS.default}>
          <div className="rounded-xl border border-border bg-bg p-3">
            <ChatTimeline turns={[chatTurn]} live={stage !== "done"} now={NOW} onRespond={async () => undefined} />
          </div>
        </Demo>
      </div>
    </MotionCard>
  );
}

// --- 7. Red dot appear -------------------------------------------------------

function RedDotMotion({ factor, reduced }: { factor: number; reduced: boolean }) {
  const [shown, setShown] = useState(true);
  const [gen, setGen] = useState(1);
  const { clear, after } = useReplayRunner();

  const replay = () => {
    clear();
    setShown(false);
    after(reduced ? 80 : Math.round(180 * factor), () => {
      setGen((n) => n + 1);
      setShown(true);
    });
  };

  return (
    <MotionCard
      id="red-dot"
      title="红点出现"
      spec="AskDot 红点：@starting-style (starting:scale-0 starting:opacity-0) + duration-slow ease-spring 弹出一次后静止（9.1）"
      status={shown ? "有待回答" : "无待回答"}
      onReplay={replay}
      replayLabel="红点出现"
      extraControls={
        <Button variant="ghost" size="sm" onClick={() => setShown((v) => !v)}>
          {shown ? "隐藏红点" : "显示红点"}
        </Button>
      }
    >
      <Demo scenario={SCENARIOS.default}>
        <div className="flex flex-col gap-3">
          <div className="flex items-center justify-between rounded-xl border border-border bg-bg px-3 py-2">
            <span className="text-sm font-medium text-text">待处理</span>
            <span
              key={`dot-${gen}`}
              data-agents-dot=""
              aria-hidden
              className={cn(
                "inline-flex transition duration-slow ease-spring starting:scale-0 starting:opacity-0",
                shown ? "scale-100 opacity-100" : "scale-0 opacity-0",
              )}
            >
              <StatusDot tone="waiting" />
            </span>
          </div>
          <Card padding="none">
            <ListRow
              avatar={<SessionAvatar project="acme-api" agent="claude" model="claude-opus-5-5" emoji="🧩" />}
              title="修登录超时"
              subtitle={
                shown ? (
                  <span className="text-secondary">
                    <span key={gen} className="mr-1.5 inline-flex">
                      <AskDot inline />
                    </span>
                    允许在测试库建索引？
                  </span>
                ) : (
                  "空闲 · 刚才"
                )
              }
              label="修登录超时"
              onOpen={() => undefined}
            />
          </Card>
        </div>
      </Demo>
    </MotionCard>
  );
}

// --- 8. Card arrive / leave without moving rows under finger (7.10) ----------

class MotionSoloTransport extends FakeTransport {
  private extraAsking = false;
  private firstAnswered = false;
  private readonly subListeners = new Set<() => void>();
  private cachedSnap: HubSnapshot | null = null;
  private lastBase: HubSnapshot | null = null;

  constructor() {
    super(SCENARIOS.default);
    const baseGet = this.getSnapshot;
    this.getSnapshot = (): HubSnapshot => {
      const base = baseGet();
      if (this.cachedSnap && this.lastBase === base) return this.cachedSnap;
      this.lastBase = base;
      const sessions = base.sessions.map((s) => {
        if (s.id === "claude:s-plan" && this.firstAnswered) {
          return { ...s, attention: "quiet" as const, escalation: undefined };
        }
        if (s.id === "claude:s-slog" && this.extraAsking) {
          return {
            ...s,
            attention: "waiting" as const,
            escalation: { text: "日志级别保留默认还是改成仅告警？", options: ["保留默认", "仅告警"], at: base.now },
          };
        }
        return s;
      });
      this.cachedSnap = { ...base, sessions };
      return this.cachedSnap;
    };
    const baseSub = this.subscribe;
    this.subscribe = (listener: () => void): (() => void) => {
      const off = baseSub(listener);
      this.subListeners.add(listener);
      return () => {
        off();
        this.subListeners.delete(listener);
      };
    };
  }

  private emit() {
    this.cachedSnap = null;
    for (const l of this.subListeners) l();
  }

  setState(next: { extraAsking?: boolean; firstAnswered?: boolean }) {
    if (next.extraAsking !== undefined) this.extraAsking = next.extraAsking;
    if (next.firstAnswered !== undefined) this.firstAnswered = next.firstAnswered;
    this.emit();
  }
}

function MotionSoloList({ asks }: { asks: AskControls }) {
  const hub = useHub();
  const live = soloSplit(hub, (s) => asks.askOf(s) !== undefined || asks.held(s.id));
  const group = useRef<HTMLElement>(null);
  const inside = useInside(group);
  const [keep, setKeep] = useState<string[] | null>(null);
  if (inside && !keep) setKeep(live.asking.map((s) => s.id));
  if (!inside && keep) setKeep(null);
  const { asking, folded } = steadySplit(live, inside ? keep : null);
  const count = soloCount({ asking, folded });
  if (count === 0) return null;
  return (
    <section ref={group} aria-label="其他会话" className="rounded-lg bg-surface-sunken py-1">
      <ul className="flex flex-col gap-0.5">
        {asking.map((s) => (
          <li key={s.id}>
            <SoloRow session={s} asks={asks} look="inset" onOpen={() => undefined} />
          </li>
        ))}
        <li>
          <ListRow look="inset" leadingSlot="avatar" title={`其他会话 · ${count} 个会话`} chevron label={`其他会话，${count} 个会话`} onOpen={() => undefined} />
        </li>
      </ul>
    </section>
  );
}

function SoloStabilityInner({
  transport,
  factor,
  reduced,
}: {
  transport: MotionSoloTransport;
  factor: number;
  reduced: boolean;
}) {
  const asks = useAsks({ announce: false });
  const [extra, setExtra] = useState(false);
  const [resolvedFirst, setResolvedFirst] = useState(false);
  const [revealOpen, setRevealOpen] = useState(false);
  const { clear, after } = useReplayRunner();

  const toggleExtra = (next: boolean) => {
    setExtra(next);
    transport.setState({ extraAsking: next });
  };
  const toggleFirst = (next: boolean) => {
    setResolvedFirst(next);
    transport.setState({ firstAnswered: next });
  };

  const replay = () => {
    clear();
    asks.collapse();
    toggleExtra(false);
    toggleFirst(false);
    setRevealOpen(false);
    after(reduced ? 150 : Math.round(300 * factor), () => {
      toggleExtra(true);
      setRevealOpen(true);
      after(reduced ? 450 : Math.round(850 * factor), () => {
        toggleFirst(true);
        after(reduced ? 450 : Math.round(850 * factor), () => {
          setRevealOpen(false);
          toggleExtra(false);
          toggleFirst(false);
        });
      });
    });
  };

  return (
    <MotionCard
      id="card-stability"
      title="卡片进出与行位稳定（7.10）"
      spec="SoloGroup (useInside + steadySplit：指针/焦点在组内时行不挪位，新到排在后面) + Reveal (transition-[height] duration-base ease-standard)"
      status={extra ? "新待答已到达" : "平稳状态"}
      onReplay={replay}
      replayLabel="卡片进出与行位稳定"
      extraControls={
        <>
          <Button variant="ghost" size="sm" onClick={() => toggleExtra(!extra)}>
            {extra ? "撤回新卡片" : "新卡片到达"}
          </Button>
          <Button variant="ghost" size="sm" onClick={() => toggleFirst(!resolvedFirst)}>
            {resolvedFirst ? "恢复首行待答" : "首行已答"}
          </Button>
          <Button variant="ghost" size="sm" onClick={() => setRevealOpen((v) => !v)}>
            {revealOpen ? "收起展开区" : "展开卡片区"}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3">
        <p className="text-xs text-secondary">
          把鼠标悬停或键盘焦点留在下方列表内，再点「首行已答」或「新卡片到达」：原行保持不动，移出焦点后才收拢。
        </p>
        <MotionSoloList asks={asks} />
        <Card padding="none">
          <div className="px-3 py-2 text-xs text-secondary">展开区高度滑动（收起时保留上一帧内容，避免闪空）</div>
          <Reveal open={revealOpen}>
            <div className="border-t border-border bg-surface-sunken px-3 py-2.5 text-sm text-text">
              提问卡已展开：允许把限流阈值调整到每秒 120 次？
            </div>
          </Reveal>
        </Card>
      </div>
    </MotionCard>
  );
}

function CardStabilityMotion({ factor, reduced }: { factor: number; reduced: boolean }) {
  const [transport] = useState<MotionSoloTransport>(() => new MotionSoloTransport());
  return (
    <TransportProvider transport={transport as Transport}>
      <SoloStabilityInner transport={transport} factor={factor} reduced={reduced} />
    </TransportProvider>
  );
}

// --- 9. Toast / Notice line --------------------------------------------------

function NoticeMotion() {
  const [showDone, setShowDone] = useState(true);
  const [showInfo, setShowInfo] = useState(true);
  const [showError, setShowError] = useState(true);
  const [autoDismiss, setAutoDismiss] = useState(false);
  const [gen, setGen] = useState(0);

  const replay = () => {
    setGen((n) => n + 1);
    setAutoDismiss(true);
    setShowDone(true);
    setShowInfo(true);
    setShowError(true);
  };

  return (
    <MotionCard
      id="notice"
      title="提示行（5.10）"
      spec="Notice：完成 2 秒自动消失、说明 4 秒自动消失，错误/警告/进行中保持显示直到处理（无花哨入场动画）"
      status={autoDismiss ? (showDone ? "2 秒倒计时中" : showInfo ? "4 秒倒计时中" : "自动提示已消失") : "常驻展示"}
      onReplay={replay}
      replayLabel="提示行"
    >
      <div className="flex flex-col gap-2">
        {showDone ? (
          <Notice key={`done-${gen}`} tone="done" onDismiss={autoDismiss ? () => setShowDone(false) : undefined}>
            已发给 acme-api Keeper（完成提示 2 秒后消失）
          </Notice>
        ) : null}
        {showInfo ? (
          <Notice key={`info-${gen}`} tone="info" onDismiss={autoDismiss ? () => setShowInfo(false) : undefined}>
            已撤回，放回输入框了（说明提示 4 秒后消失）
          </Notice>
        ) : null}
        <Notice tone="progress">正在重新连接 Firelink…</Notice>
        {showError ? (
          <Notice
            key={`err-${gen}`}
            tone="error"
            retryLabel="重试发送"
            onRetry={() => setGen((n) => n + 1)}
            onDismiss={() => setShowError(false)}
          >
            没发出去：那台电脑离线了（错误提示不自动消失）
          </Notice>
        ) : null}
      </div>
    </MotionCard>
  );
}

// --- 10. Space switch --------------------------------------------------------

const DEMO_SPACES: readonly SpaceSwitcherEntry[] = [
  { id: "serving", name: "个人", icon: "home", color: "slate", hasWaiting: false },
  { id: "space-work", name: "公司", icon: "work", color: "blue", hasWaiting: true },
];

function SpaceSwitchMotion({ factor, reduced }: { factor: number; reduced: boolean }) {
  const [activeId, setActiveId] = useState("serving");
  const { clear, after } = useReplayRunner();

  const active = DEMO_SPACES.find((s) => s.id === activeId) ?? DEMO_SPACES[0]!;
  const snapshot = { visible: DEMO_SPACES, active };

  const replay = () => {
    clear();
    setActiveId("serving");
    after(reduced ? 180 : Math.round(320 * factor), () => {
      setActiveId("space-work");
      after(reduced ? 480 : Math.round(900 * factor), () => {
        setActiveId("serving");
      });
    });
  };

  return (
    <MotionCard
      id="space-switch"
      title="空间切换"
      spec="SpaceSwitcher：按钮悬停 transition-colors duration-fast，切换时整页按空间隔离即时切换（不混用草稿与项目），另一空间待答只显红点"
      status={`当前：${active.name}`}
      onReplay={replay}
      replayLabel="空间切换"
    >
      <div className="grid gap-3 md:grid-cols-2">
        <div className="overflow-hidden rounded-xl border border-border bg-surface-sunken">
          <SpaceSwitcher variant="rail" snapshot={snapshot} onSelect={setActiveId} />
          <div key={active.id} className="p-3 text-xs text-secondary">
            {active.id === "serving" ? "个人空间：my-mac · acme-api（3 个会话）" : "公司空间：work-box · acme-api（1 件待回答）"}
          </div>
        </div>
        <div className="overflow-hidden rounded-xl border border-border bg-surface">
          <SpaceSwitcher variant="drawer" snapshot={snapshot} onSelect={setActiveId} />
          <div className="p-3 text-xs text-secondary">手机与折叠屏抽屉顶部样式。</div>
        </div>
      </div>
    </MotionCard>
  );
}

// --- 11. Relay mark ----------------------------------------------------------

function RelayMarkMotion({ factor, reduced }: { factor: number; reduced: boolean }) {
  const [relayed, setRelayed] = useState(true);
  const { clear, after } = useReplayRunner();

  const active = DEMO_SPACES[1]!;
  const snapshot = { visible: DEMO_SPACES, active };

  const replay = () => {
    clear();
    setRelayed(false);
    after(reduced ? 250 : Math.round(500 * factor), () => {
      setRelayed(true);
    });
  };

  return (
    <MotionCard
      id="relay-mark"
      title="中转标记"
      spec="SpaceSwitcher relayedBy + SpaceRelayIcon（桌面端经个人 hub 中转连接公司空间，读屏念「经个人中转」）"
      status={relayed ? "经个人中转" : "直连"}
      onReplay={replay}
      replayLabel="中转标记"
      extraControls={
        <Button variant="ghost" size="sm" onClick={() => setRelayed((v) => !v)}>
          {relayed ? "切为直连" : "切为中转"}
        </Button>
      }
    >
      <div className="grid gap-3 md:grid-cols-2">
        <div className="overflow-hidden rounded-xl border border-border bg-surface-sunken">
          <SpaceSwitcher
            variant="rail"
            snapshot={snapshot}
            relayedBy={relayed ? "个人" : undefined}
            onSelect={() => undefined}
          />
          <div className="p-3 text-xs text-secondary">{relayed ? "侧栏顶栏：公司名称右侧展示中转图标。" : "直连状态：不显示中转图标。"}</div>
        </div>
        <div className="overflow-hidden rounded-xl border border-border bg-surface">
          <SpaceSwitcher
            variant="drawer"
            snapshot={snapshot}
            relayedBy={relayed ? "个人" : undefined}
            onSelect={() => undefined}
          />
          <div className="p-3 text-xs text-secondary">{relayed ? "抽屉顶栏：同步展示中转图标与读屏说明。" : "直连状态：不显示中转图标。"}</div>
        </div>
      </div>
    </MotionCard>
  );
}

function DesktopSignInMotion({ factor, success }: { factor: number; success: boolean }) {
  const { clear, after } = useReplayRunner();
  const [sample, setSample] = useState<{ attempt: number; bridge: ReturnType<typeof createDesktopReviewBridge> }>();
  const [entered, setEntered] = useState(false);
  const replay = () => {
    clear();
    let completeRequest: (() => void) | undefined;
    let completeApproval: ((result: SignInResult) => void) | undefined;
    const request = new Promise<void>((resolve) => { completeRequest = resolve; });
    const approval = new Promise<SignInResult>((resolve) => { completeApproval = resolve; });
    setEntered(false);
    setSample((previous) => ({
      attempt: (previous?.attempt ?? 0) + 1,
      bridge: createDesktopReviewBridge("waiting", { request, approval }),
    }));
    after(380 * factor, () => completeRequest?.());
    after(1400 * factor, () => completeApproval?.(success ? "approved" : "denied"));
    if (success) after(2250 * factor, () => setEntered(true));
  };
  const title = success ? "桌面登录 · 已批准" : "桌面登录 · 状态切换";
  return (
    <MotionCard id={success ? "desktop-success" : "desktop-sign-in"} title={title} replayLabel={title} onReplay={replay}
      spec={success ? "手机批准 → 对勾 → 打开空间" : "申请 → 二维码和倒计时 → 重新申请"}>
      {entered ? <div data-desktop-space-enter="" className="rounded-lg border border-border bg-bg p-6 text-sm">个人空间</div>
        : sample && <PairForm key={sample.attempt} bridge={sample.bridge} local={reviewPairTarget} />}
    </MotionCard>
  );
}

function DesktopSheetMotion({ factor }: { factor: number }) {
  const { clear, after } = useReplayRunner();
  const [open, setOpen] = useState(false);
  const [bridge] = useState(() => createDesktopReviewBridge("address"));
  const replay = () => {
    clear();
    setOpen(false);
    after(50, () => {
      setOpen(true);
      after(850 * factor, () => setOpen(false));
    });
  };
  return (
    <MotionCard id="desktop-sheet" title="桌面面板开合" replayLabel="桌面面板开合" onReplay={replay}
      spec="本机面板覆盖原页面。收起后回到原入口。" status={open ? "已打开" : "已关闭"}>
      <LocalPanel bridge={bridge} local={reviewLocal} open={open} close={() => setOpen(false)} />
    </MotionCard>
  );
}

// --- Page wrapper ------------------------------------------------------------

/**
 * Gallery 「动效」 showcase: every motion the web UI uses, playable on demand
 * with a replay button, 0.25x slow-motion toggle (scales real CSS duration tokens),
 * and prefers-reduced-motion preview (mirrors tokens.css 1ms rule while keeping
 * Spinner rotating).
 */
export function MotionShowcase({ initialReduced = false }: { initialReduced?: boolean }) {
  const systemReduced = useSystemReducedMotion();
  const [speed, setSpeed] = useState<MotionSpeed>("1x");
  const [mode, setMode] = useState<MotionMode>(initialReduced ? "reduced" : "normal");

  const effectiveReduced = systemReduced || mode === "reduced";
  const factor = speed === "0.25x" && !effectiveReduced ? 4 : 1;

  useEffect(() => {
    const root = document.documentElement;
    const clearDurations = () => {
      root.style.removeProperty("--duration-instant");
      root.style.removeProperty("--duration-fast");
      root.style.removeProperty("--duration-base");
      root.style.removeProperty("--duration-slow");
      root.style.removeProperty("--duration-expressive");
      root.style.removeProperty("--duration-exit-fast");
      root.style.removeProperty("--duration-exit-base");
      root.style.removeProperty("--duration-exit-slow");
      root.style.removeProperty("--animate-spin");
    };
    if (effectiveReduced) {
      root.setAttribute("data-motion-reduce", "true");
      clearDurations();
    } else if (speed === "0.25x") {
      root.removeAttribute("data-motion-reduce");
      root.style.setProperty("--duration-instant", "320ms");
      root.style.setProperty("--duration-fast", "560ms");
      root.style.setProperty("--duration-base", "880ms");
      root.style.setProperty("--duration-slow", "1360ms");
      root.style.setProperty("--duration-expressive", "1680ms");
      root.style.setProperty("--duration-exit-fast", "400ms");
      root.style.setProperty("--duration-exit-base", "600ms");
      root.style.setProperty("--duration-exit-slow", "960ms");
      root.style.setProperty("--animate-spin", "spin 3.2s linear infinite");
    } else {
      root.removeAttribute("data-motion-reduce");
      clearDurations();
    }
    return () => {
      root.removeAttribute("data-motion-reduce");
      clearDurations();
    };
  }, [speed, effectiveReduced]);

  return (
    <div
      data-motion-showcase=""
      data-motion-speed={speed}
      data-motion-effective-reduced={effectiveReduced ? "true" : "false"}
      className="min-h-dvh bg-bg text-text"
    >
      <header className="sticky top-0 z-20 flex flex-wrap items-center justify-between gap-2 border-b border-border bg-surface px-4 py-2.5">
        <div className="flex min-w-0 flex-col gap-0.5">
          <h1 className="text-base font-medium text-text">动效</h1>
          <p data-dev-note="" className="text-xs text-secondary">
            {effectiveReduced
              ? "减弱动态效果已开启：所有过渡缩为 1ms，仅按钮/加载 Spinner [data-essential-motion] 保持旋转，轨道转圈停为静态帧（ui-guidelines 9.2、9.7）"
              : speed === "0.25x"
                ? "慢放 0.25×：instant 320ms · fast 560ms · base 800ms · slow 1120ms · slower 1600ms（实时覆盖 tokens.css 时长变量）"
                : "正常速度 1×：instant 80ms · fast 140ms · base 200ms · slow 280ms · slower 400ms（复用真实组件与原版缓动曲线）"}
          </p>
        </div>
        <div className="flex max-w-full shrink-0 flex-wrap items-center gap-2">
          <Tabs
            label="动效速度"
            value={speed}
            onChange={setSpeed}
            items={[
              { value: "1x", label: "正常 1×" },
              { value: "0.25x", label: "慢放 0.25×" },
            ]}
          />
          <Tabs
            label="动态效果"
            value={effectiveReduced ? "reduced" : "normal"}
            onChange={setMode}
            items={[
              { value: "normal", label: "正常动效" },
              { value: "reduced", label: "减弱动态效果" },
            ]}
          />
        </div>
      </header>
      <main className="mx-auto flex max-w-4xl flex-col gap-4 p-4">
        {systemReduced ? (
          <Notice tone="info">系统已开启「减弱动态效果」，页面已自动按 1 毫秒即时切换，仅加载转圈保持旋转。</Notice>
        ) : null}
        <TokenSystemMotion factor={factor} reduced={effectiveReduced} />
        <SheetMotion factor={factor} reduced={effectiveReduced} />
        <PagerMotion factor={factor} reduced={effectiveReduced} />
        <SidebarMotion factor={factor} reduced={effectiveReduced} />
        <MessageSendMotion factor={factor} reduced={effectiveReduced} />
        <StreamingMotion factor={factor} reduced={effectiveReduced} />
        <SpinnerRulesMotion factor={factor} reduced={effectiveReduced} />
        <RedDotMotion factor={factor} reduced={effectiveReduced} />
        <CardStabilityMotion factor={factor} reduced={effectiveReduced} />
        <NoticeMotion />
        <SpaceSwitchMotion factor={factor} reduced={effectiveReduced} />
        <RelayMarkMotion factor={factor} reduced={effectiveReduced} />
        <DesktopSignInMotion factor={factor} success={false} />
        <DesktopSignInMotion factor={factor} success />
        <DesktopSheetMotion factor={factor} />
      </main>
    </div>
  );
}
