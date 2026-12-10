import { useState, type ComponentProps, type ReactNode } from "react";

import { AgentMark, ProjectAvatar, SessionAvatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { ChoiceList } from "@/ui/ChoiceList";
import { CodeBlock } from "@/ui/CodeBlock";
import { Composer } from "@/ui/Composer";
import type { ComposerAttachment } from "@/ui/ComposerAttachments";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { ContextPopoverContent, ContextRing } from "@/ui/ContextRing";
import { CountBadge } from "@/ui/CountBadge";
import { Disclosure } from "@/ui/Disclosure";
import { Elapsed } from "@/ui/Elapsed";
import { EmptyState } from "@/ui/EmptyState";
import { FireKeeperAvatar } from "@/ui/FireKeeperAvatar";
import * as Icons from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { LineInput } from "@/ui/LineInput";
import { ListRow } from "@/ui/ListRow";
import { useAnnounce } from "@/ui/LiveRegion";
import { Markdown } from "@/ui/Markdown";
import { Menu, MenuChoices, MenuItem, MenuLabel, MenuPreview, MenuSeparator } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";
import { OrbitSpinner } from "@/ui/OrbitSpinner";
import { Pill, PillSummary } from "@/ui/Pill";
import { SectionHeader } from "@/ui/SectionHeader";
import { Sheet } from "@/ui/Sheet";
import { Skeleton, SkeletonRow, SkeletonText } from "@/ui/Skeleton";
import { Spinner } from "@/ui/Spinner";
import { StateCounts } from "@/ui/StateCounts";
import { StateLabel, StatusDot } from "@/ui/StatusDot";
import { Tabs } from "@/ui/Tabs";
import { TooltipPreview } from "@/ui/Tooltip";
import { TruncatedPath, TruncatedText } from "@/ui/TruncatedText";

import { SAMPLE_PNG_BLUE, SAMPLE_PNG_WARM } from "../fixtures/base";

// The primitives in their states, for the gallery (docs/web-ui.md).

// The gallery's own notes carry data-dev-note: the scan (e2e/) reads them
// as notes to the developer, not words the user sees.

/** A note above a group of states, drawn as a section header. */
function Note(props: ComponentProps<typeof SectionHeader>) {
  return (
    <div data-dev-note="" className="contents">
      <SectionHeader {...props} />
    </div>
  );
}

function Shelf({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-3 border-b border-border px-4 py-5">
      <h2 data-dev-note="" className="text-xs font-medium text-secondary">
        {title}
      </h2>
      <div className="flex flex-wrap items-center gap-3">{children}</div>
    </section>
  );
}

function Page({ children }: { children: ReactNode }) {
  return <div className="min-h-dvh bg-bg text-text">{children}</div>;
}

const seconds = (ms: number) => `${Math.floor(ms / 1000)} 秒`;
const minutes = (ms: number) => `${Math.round(ms / 60_000)} 分钟`;

/** The primitives made for agent cards: choices, running times, counts, done buttons, rows. */
export function AgentPrimitivesShowcase() {
  const [one, setOne] = useState<string[]>([]);
  const [many, setMany] = useState<string[]>(["web"]);
  const [own, setOwn] = useState("");
  const [done, setDone] = useState(false);
  const [mounted] = useState(() => Date.now());
  const announce = useAnnounce();
  const options = [
    { value: "first", label: "第一次进首页", detail: "有内容可指，能跳过", recommended: true },
    { value: "signup", label: "注册完马上", detail: "人人都看到，可能嫌烦" },
  ];
  return (
    <Page>
      <Shelf title="ChoiceList：整行大按钮，推荐在前标「推荐」，最后一行「自己写…」，有鼠标时 1–9 和 ↑↓（8.12）">
        <div className="w-full max-w-md">
          <ChoiceList label="引导放在哪一步？" options={options} value={one} onChange={setOne} own={{ text: own, onText: setOwn, onSubmit: () => setOne([]) }} />
        </div>
        <div className="w-full max-w-md">
          <ChoiceList
            label="上哪些平台？"
            multiple
            options={[
              { value: "web", label: "Web" },
              { value: "ios", label: "iOS" },
              { value: "android", label: "Android" },
            ]}
            value={many}
            onChange={setMany}
          />
        </div>
      </Shelf>
      <Shelf title="Elapsed：自己走，只重画它自己（7.8）；这里从打开页面算起">
        <span className="text-sm tabular-nums">
          跑 <span className="font-mono">npm test</span> · <Elapsed since={mounted - 12_000} now={mounted} format={seconds} />
        </span>
        <span className="text-sm tabular-nums">
          工作中 · <Elapsed since={mounted - 25 * 60_000} now={mounted} every="minute" format={minutes} />
        </span>
      </Shelf>
      <Shelf title="StateCounts：点和数字，读屏念全文；0 不显示（4.3、11.1）">
        <StateCounts waiting={1} working={2} fresh={0} />
        <StateCounts waiting={0} working={0} fresh={3} />
      </Shelf>
      <Shelf title="Button done、IconButton done：对勾加字，宽度不变（1.12）；读屏念一次（10.5）">
        <Button
          done={done ? "已允许" : undefined}
          onClick={() => {
            setDone(true);
            announce("已允许这一次：npm test");
            setTimeout(() => setDone(false), 2000);
          }}
        >
          允许这一次
        </Button>
        <IconButton icon={Icons.CopyIcon} label="已复制" done />
      </Shelf>
      <Shelf title="LineInput：带加文件（onAttach）、不带">
        <div className="flex w-full max-w-md flex-col gap-2">
          <LineInput placeholder="随手记一句…" sendLabel="记给 Fire Keeper" onSend={() => {}} onAttach={() => {}} />
          <LineInput placeholder="为什么拒绝，让它怎么做" sendLabel="拒绝并发出说明" onSend={() => {}} />
        </div>
      </Shelf>
      <Note title="ListRow：size=lg、qualifier 不截（7.7）、detail、aside；chevron 去别处；SectionHeader inset 对齐卡片" />
      <div className="flex max-w-md flex-col gap-3 px-4 pb-6">
        <SectionHeader inset title="Keeper" count={2} trailing="在跑的 Leader" />
        <Card padding="none">
          <ul className="divide-y divide-border">
            <li>
              <ListRow
                size="lg"
                avatar={<ProjectAvatar project="acme-api" />}
                title="acme-api Keeper"
                qualifier="my-mac"
                subtitle={<StateLabel tone="working">2 个 Leader 在干</StateLabel>}
                detail="登录超时在修；CI 和索引两件在等你定"
                aside={<StateCounts waiting={1} working={2} fresh={0} />}
                label="acme-api Keeper · my-mac"
                onOpen={() => {}}
              />
            </li>
            <li>
              <ListRow leadingSlot="avatar" title="独行 · 3 个会话" chevron label="独行，3 个会话" onOpen={() => {}} />
            </li>
          </ul>
        </Card>
      </div>
    </Page>
  );
}

export function ButtonsShowcase() {
  const [busy, setBusy] = useState(false);
  const [cycleState, setCycleState] = useState<"idle" | "busy" | "done">("idle");
  const sizes = ["lg", "md", "sm"] as const;
  const variants = [
    { key: "primary", label: "主操作" },
    { key: "outline", label: "描边" },
    { key: "secondary", label: "次操作" },
    { key: "ghost", label: "轻量" },
    { key: "danger", label: "危险操作" },
  ] as const;
  const staticStates = ["rest", "hover", "active", "focus"] as const;
  return (
    <Page>
      <Shelf title="Button：variant × size（lg 36 / md 32 / sm 28，primary 内高光、outline 细边高光、secondary 浅底、pill 圆形）">
        <div className="flex w-full flex-col gap-3">
          {sizes.map((size) => (
            <div key={size} className="flex flex-wrap items-center gap-3">
              <span data-dev-note="" className="w-10 text-xs text-tertiary">
                {size}
              </span>
              <Button variant="primary" size={size}>
                跟 Fire Keeper 说
              </Button>
              <Button variant="outline" size={size}>
                更多操作
              </Button>
              <Button variant="secondary" size={size}>
                允许这一次
              </Button>
              <Button variant="ghost" size={size}>
                打回
              </Button>
              <Button variant="danger" size={size}>
                结束会话
              </Button>
              <Button variant="secondary" size={size}>
                <Icons.AddIcon aria-hidden />
                新建会话
              </Button>
              <Button variant="primary" size={size} shape="pill">
                圆形主按钮
              </Button>
            </div>
          ))}
        </div>
      </Shelf>
      <Shelf title="Button 交互状态矩阵：rest / hover / active / focus / disabled（静态展示以便直接对照）">
        <div className="flex w-full flex-col gap-3">
          {variants.map((v) => (
            <div key={v.key} className="flex flex-wrap items-center gap-3">
              <span data-dev-note="" className="w-20 text-xs text-tertiary">
                {v.key}
              </span>
              {staticStates.map((st) => (
                <Button key={st} variant={v.key} previewState={st}>
                  {v.label}
                </Button>
              ))}
              <Button variant={v.key} disabled>
                不可点
              </Button>
            </div>
          ))}
        </div>
      </Shelf>
      <Shelf title="Button 状态：busy（保持宽度）、done（保持宽度，1.8、1.12）">
        <div className="flex w-full flex-col gap-3">
          <div className="flex flex-wrap items-center gap-3">
            <span data-dev-note="" className="w-16 text-xs text-tertiary">
              busy
            </span>
            <Button
              busy={busy}
              onClick={() => {
                setBusy(true);
                setTimeout(() => setBusy(false), 1500);
              }}
            >
              压缩上下文
            </Button>
            <Button variant="primary" busy>
              恢复会话
            </Button>
            <Button variant="danger" busy>
              结束会话
            </Button>
            <Button size="sm" busy>
              提交回答
            </Button>
          </div>
          <div className="flex flex-wrap items-center gap-3">
            <span data-dev-note="" className="w-16 text-xs text-tertiary">
              done
            </span>
            <Button done="已允许">允许这一次</Button>
            <Button variant="primary" done="已保存">
              保存设置
            </Button>
            <Button
              variant="outline"
              busy={cycleState === "busy"}
              done={cycleState === "done" ? "已允许" : undefined}
              onClick={() => {
                setCycleState("busy");
                setTimeout(() => setCycleState("done"), 900);
                setTimeout(() => setCycleState("idle"), 2400);
              }}
            >
              点击演练过渡
            </Button>
            <Button size="sm" done="已复制">
              复制命令
            </Button>
          </div>
        </div>
      </Shelf>
      <Shelf title="IconButton：variant × size × shape × 静态交互状态（16 px 图标，1.75 描边）">
        <div className="flex w-full flex-col gap-3">
          <div className="flex flex-wrap items-center gap-3">
            <span data-dev-note="" className="w-28 text-xs text-tertiary">
              md square (32)
            </span>
            <IconButton icon={Icons.MoreIcon} label="常规更多操作" noTooltip />
            <IconButton icon={Icons.MoreIcon} label="悬停更多操作" previewState="hover" noTooltip />
            <IconButton icon={Icons.MoreIcon} label="按下更多操作" previewState="active" noTooltip />
            <IconButton icon={Icons.MoreIcon} label="聚焦更多操作" previewState="focus" noTooltip />
            <IconButton icon={Icons.AddIcon} label="次按钮新建会话" variant="secondary" noTooltip />
            <IconButton icon={Icons.AddIcon} label="悬停次按钮" variant="secondary" previewState="hover" noTooltip />
            <IconButton icon={Icons.AddIcon} label="禁用次按钮" variant="secondary" disabled noTooltip />
            <IconButton icon={Icons.CopyIcon} label="正在复制" busy noTooltip />
            <IconButton icon={Icons.CopyIcon} label="已复制" done noTooltip />
          </div>
          <div className="flex flex-wrap items-center gap-3">
            <span data-dev-note="" className="w-28 text-xs text-tertiary">
              md round (32)
            </span>
            <IconButton icon={Icons.MoreIcon} label="圆形常规" shape="round" noTooltip />
            <IconButton icon={Icons.AddIcon} label="圆形次按钮" variant="secondary" shape="round" noTooltip />
            <IconButton icon={Icons.SendIcon} label="发送消息" variant="primary" shape="round" noTooltip />
            <IconButton icon={Icons.SendIcon} label="悬停发送" variant="primary" shape="round" previewState="hover" noTooltip />
            <IconButton icon={Icons.SendIcon} label="聚焦发送" variant="primary" shape="round" previewState="focus" noTooltip />
            <IconButton icon={Icons.StopIcon} label="中断这一轮" variant="danger" shape="round" noTooltip />
            <IconButton icon={Icons.SendIcon} label="禁用的发送消息" variant="primary" shape="round" disabled noTooltip />
          </div>
          <div className="flex flex-wrap items-center gap-3">
            <span data-dev-note="" className="w-28 text-xs text-tertiary">
              sm (28)
            </span>
            <IconButton icon={Icons.RetryIcon} label="重试发送" size="sm" noTooltip />
            <IconButton icon={Icons.RetryIcon} label="悬停重试" size="sm" previewState="hover" noTooltip />
            <IconButton icon={Icons.AddIcon} label="小号新建会话" variant="secondary" size="sm" noTooltip />
            <IconButton icon={Icons.SendIcon} label="小号发送消息" variant="primary" size="sm" shape="round" noTooltip />
            <IconButton icon={Icons.StopIcon} label="小号中断这一轮" variant="danger" size="sm" shape="round" noTooltip />
            <IconButton icon={Icons.RetryIcon} label="禁用的重试" size="sm" disabled noTooltip />
            <IconButton icon={Icons.CopyIcon} label="小号正在复制" size="sm" busy noTooltip />
            <IconButton icon={Icons.CopyIcon} label="小号已复制" size="sm" done noTooltip />
          </div>
        </div>
      </Shelf>
      <Shelf title="图标（1.9 的意思 · 1.75 统一描边）">
        {Object.entries(Icons)
          .filter(([name]) => name.endsWith("Icon"))
          .map(([name, Glyph]) => {
            const G = Glyph as Icons.Icon;
            return (
              <span key={name} className="flex w-24 flex-col items-center gap-1 text-xs text-secondary">
                <G aria-hidden className="size-4 text-text" />
                <span data-dev-note="" className="truncate">
                  {name.replace(/Icon$/u, "")}
                </span>
              </span>
            );
          })}
      </Shelf>
    </Page>
  );
}

export function NoticesShowcase() {
  const [done, setDone] = useState(true);
  return (
    <Page>
      <div className="flex max-w-xl flex-col gap-3 p-4">
        <Note title="提示行（5.10）：一种样子，左边小图标，一句话，最多三行" />
        <Notice tone="error" onRetry={() => {}} retryLabel="重试发送">
          没发出去：连不上 Firelink
        </Notice>
        <Notice tone="error" onDismiss={() => {}}>
          没允许成：会话不在了
        </Notice>
        <Notice tone="warning">没连上 Firelink，显示的是 14:15 的缓存</Notice>
        <Notice tone="info">下一次定时唤醒：15:00</Notice>
        <Notice tone="progress">正在压缩上下文…</Notice>
        {done ? (
          <Notice tone="done" onDismiss={() => setDone(false)}>
            已压缩上下文（2 秒后自己消失）
          </Notice>
        ) : (
          <Button size="sm" onClick={() => setDone(true)}>
            再看一次
          </Button>
        )}
        <Notice tone="warning" onOpen={() => {}}>
          work 连不上，那边 2 台电脑的会话没算进来
        </Notice>
        <Notice tone="error">
          一句很长的报错也最多三行：agent 返回了 529 overloaded，自己会重试；如果十分钟后还是这样，在电脑上看看网关的日志，或者换一个模型再试一次，多出来的字会被截掉不会撑高这一行。
        </Notice>
      </div>
    </Page>
  );
}

export function RowsShowcase() {
  const [selected, setSelected] = useState("2");
  const rows = [
    { id: "1", agent: "claude", emoji: "🚨", title: "修登录超时", sub: "acme-api · Claude Code · my-mac · 压测通过", time: "25 分钟", tone: "working" },
    { id: "2", agent: "codex", emoji: "🔍", title: "查 session 查询为什么慢", sub: "要你回答：允许运行 npm run bench:login？ · acme-api · Codex · my-mac", time: "3 分钟前", tone: "waiting" },
    { id: "3", agent: "pi", emoji: undefined, title: "整理本周读书笔记", sub: "notes · Pi · my-mac · 找到 3 篇重复的草稿", time: "14:28", tone: "new" },
    {
      id: "4",
      agent: "grok",
      emoji: "⏱️",
      title: "把整个结账流程从旧的多页表单迁到单页，同时保留旧地址的跳转、埋点和所有 A/B 实验的分流逻辑",
      sub: "Migrate the entire checkout flow from the legacy multi-page form to a single page while keeping redirects",
      time: "11/23",
      tone: "idle",
    },
  ] as const;
  return (
    <Page>
      <Note title="列表行静态状态：默认 / 悬停 / 选中 / 键盘聚焦（34 px 高，圆角 8，14 px 正文）" />
      <ul className="max-w-xl bg-surface-sunken py-1">
        <li>
          <ListRow title="默认态列表行" subtitle="次要说明文字（13 像素中性灰）" time="14:12" label="默认态列表行" onOpen={() => {}} />
        </li>
        <li>
          <ListRow title="悬停态列表行" subtitle="半透明墨水悬停底色" time="14:15" previewState="hover" label="悬停态列表行" onOpen={() => {}} />
        </li>
        <li>
          <ListRow title="选中态列表行" subtitle="更深的选中底色" time="14:18" selected label="选中态列表行" onOpen={() => {}} />
        </li>
        <li>
          <ListRow title="聚焦态列表行" subtitle="仅键盘可见的 2 像素柔焦环" time="14:20" previewState="focus" label="聚焦态列表行" onOpen={() => {}} />
          <ul aria-label="二级缩进示例" className="flex flex-col">
            <li>
              <ListRow title="二级缩进项" subtitle="缩进一档" inset chevron label="二级缩进项" onOpen={() => {}} />
            </li>
          </ul>
        </li>
      </ul>
      <Note title="会话行（7.1）：整行可点，尾部最多一个控件" count={rows.length} />
      <ul className="max-w-xl bg-surface py-1">
        {rows.map((r) => (
          <li key={r.id}>
            <ListRow
              avatar={<SessionAvatar project="acme-api" agent={r.agent} emoji={r.emoji} />}
              title={r.title}
              subtitle={r.sub}
              time={r.time}
              tone={r.tone}
              selected={selected === r.id}
              label={r.title}
              onOpen={() => setSelected(r.id)}
              trailing={
                <Menu trigger={<IconButton icon={Icons.MoreIcon} label={`${r.title}的更多操作`} size="sm" noTooltip />}>
                  <MenuItem icon={Icons.MuteIcon}>静音</MenuItem>
                  <MenuItem icon={Icons.ArchiveIcon}>归档</MenuItem>
                  <MenuSeparator />
                  <MenuItem icon={Icons.EndSessionIcon} danger>
                    结束会话
                  </MenuItem>
                </Menu>
              }
            />
          </li>
        ))}
      </ul>
      <Note title="状态：点 + 字、状态数目、数字角标（4.1、4.3）" />
      <div className="flex flex-wrap items-center gap-4 px-4 py-2">
        <StateLabel tone="waiting">要你回答</StateLabel>
        <StateLabel tone="working">工作中</StateLabel>
        <StateLabel tone="new">新进展</StateLabel>
        <StateLabel tone="idle">空闲</StateLabel>
        <StateLabel tone="offline">离线</StateLabel>
      </div>
      <div className="flex flex-wrap items-center gap-4 px-4 py-2">
        <span className="inline-flex items-center gap-2">
          <StatusDot tone="waiting" />
          <StatusDot tone="working" />
          <StatusDot tone="new" />
          <StatusDot tone="idle" />
          <StatusDot tone="offline" />
        </span>
        <StateCounts waiting={1} working={2} fresh={0} />
        <StateCounts waiting={0} working={1} fresh={3} />
        <CountBadge count={3} label="3 件要你回答" />
        <CountBadge count={12} label="12 件要你回答" />
        <CountBadge count={128} label="128 件要你回答" />
      </div>
      <Note title="卡片：默认平铺 / 紧凑内边距 / 等待态 / 选中态 / 抬升阴影" />
      <div className="grid max-w-xl gap-3 px-4 pb-6">
        <Card>
          <p className="text-sm">默认平铺卡片（圆角 12、1 像素发丝边框）</p>
        </Card>
        <Card accent="waiting" padding="sm">
          <p className="text-sm">Leader 求助：缓存放哪？（柔和等待边）</p>
        </Card>
        <Card selected onOpen={() => {}} label="打开已选中卡片">
          <p className="text-sm">可点击并处于选中态的卡片</p>
        </Card>
        <Card elevated>
          <p className="text-sm">抬升卡片（带轻阴影，用于独立浮起面板）</p>
        </Card>
      </div>
    </Page>
  );
}

export function AvatarsShowcase() {
  const projects = ["acme-api", "web-shop", "notes", "service-01", "service-02", "service-03", "bonfire", "a", "b", "c"];
  const personas: ReadonlyArray<{ label: string; agent: "claude" | "codex" | "pi" | "grok"; model: string; persona?: string }> = [
    { label: "Claude", agent: "claude", model: "claude-opus-5-5", persona: SAMPLE_PNG_WARM },
    { label: "GPT", agent: "codex", model: "gpt-5.4", persona: SAMPLE_PNG_BLUE },
    { label: "Gemini", agent: "pi", model: "google/gemini-2.5-pro", persona: SAMPLE_PNG_WARM },
    { label: "DeepSeek", agent: "pi", model: "deepseek-r1", persona: SAMPLE_PNG_BLUE },
    { label: "Grok（回退）", agent: "grok", model: "grok-4" },
  ];
  return (
    <Page>
      <Shelf title="项目头像：仓库头像（白底细边）与回退色块 + 白色文件夹（layout 5）">
        <span className="flex flex-col items-center gap-1 text-xs text-secondary">
          <ProjectAvatar project="acme-api" repoAvatar={SAMPLE_PNG_BLUE} />
          仓库头像
        </span>
        <span className="flex flex-col items-center gap-1 text-xs text-secondary">
          <ProjectAvatar project="acme-api" repoAvatar={SAMPLE_PNG_BLUE} round />
          圆形仓库头像
        </span>
        {projects.map((p) => (
          <span key={p} className="flex flex-col items-center gap-1 text-xs text-secondary">
            <ProjectAvatar project={p} />
            {p}
          </span>
        ))}
      </Shelf>
      <Shelf title="会话头像：模型家族人设圆标 + 家族环，无 emoji 回退仓库头像（layout 5）">
        {personas.map((item) => (
          <span key={item.label} className="flex flex-col items-center gap-1 text-xs text-secondary">
            <SessionAvatar project="acme-api" agent={item.agent} model={item.model} emoji="🧩" persona={item.persona} size="lg" />
            {item.label}
          </span>
        ))}
        <span className="flex flex-col items-center gap-1 text-xs text-secondary">
          <SessionAvatar project="acme-api" agent="claude" model="claude-opus-5-5" repoAvatar={SAMPLE_PNG_BLUE} persona={SAMPLE_PNG_WARM} size="lg" />
          无 emoji 仓库图
        </span>
        <span className="flex flex-col items-center gap-1 text-xs text-secondary">
          <SessionAvatar project="web-shop" agent="claude" size="lg" />
          无 emoji 文件夹
        </span>
      </Shelf>
      <Shelf title="会话头像回退：角上的 agent 记号（Claude 的 ✳ 是画的，1.10）">
        {(["claude", "codex", "pi", "grok", "agy"] as const).map((a) => (
          <span key={a} className="flex flex-col items-center gap-1 text-xs text-secondary">
            <SessionAvatar project="acme-api" agent={a} emoji="🧩" size="lg" />
            {a}
          </span>
        ))}
        <span className="flex size-6 items-center justify-center rounded-full border border-border">
          <AgentMark agent="claude" />
        </span>
      </Shelf>
      <Shelf title="Fire Keeper 圆形头像：默认应用图标与自定义图片（docs/layout.md 12.3）">
        <span className="flex flex-col items-center gap-1 text-xs text-secondary">
          <FireKeeperAvatar size="capsule" avatar={null} />
          默认
        </span>
        <span className="flex flex-col items-center gap-1 text-xs text-secondary">
          <FireKeeperAvatar size="lg" avatar={null} />
          默认大图
        </span>
        <span className="flex flex-col items-center gap-1 text-xs text-secondary">
          <FireKeeperAvatar size="capsule" avatar={{ imageId: "demo", url: SAMPLE_PNG_WARM }} />
          自定义
        </span>
        <span className="flex flex-col items-center gap-1 text-xs text-secondary">
          <FireKeeperAvatar size="lg" avatar={{ imageId: "demo", url: SAMPLE_PNG_WARM }} />
          自定义大图
        </span>
      </Shelf>
    </Page>
  );
}

export function ControlsShowcase() {
  const [model, setModel] = useState("Opus 5.5");
  const [effort, setEffort] = useState("high");
  const [tab, setTab] = useState<"talk" | "team" | "tasks">("talk");
  const [pillTab, setPillTab] = useState<"log" | "notes" | "tasks">("notes");
  const [choice, setChoice] = useState<string[]>(["first"]);
  const [ownChoice, setOwnChoice] = useState("");
  const [confirm, setConfirm] = useState(false);
  const [sheet, setSheet] = useState(false);
  return (
    <Page>
      <Shelf title="胶囊（无边框）与 PillSummary：能换的带菜单；不能换的只显示值（1.11）">
        <Pill label="模型" menu={<MenuChoices label="模型" value={model} options={["Opus 5.5", "Sonnet 5.5", "Haiku 5.5"].map((m) => ({ value: m, label: m }))} onChange={setModel} />}>
          {model}
        </Pill>
        <Pill label="思考强度" menu={<MenuChoices label="思考强度" value={effort} options={["low", "medium", "high", "xhigh", "max"].map((m) => ({ value: m, label: m }))} onChange={setEffort} />}>
          {effort}
        </Pill>
        <Pill
          label="权限模式"
          tone="warning"
          menu={
            <MenuChoices
              label="权限模式"
              value="auto"
              options={[
                { value: "default", label: "default", detail: "逐个确认" },
                { value: "auto", label: "auto", detail: "自动放行", warning: true },
              ]}
              onChange={() => {}}
            />
          }
        >
          auto
        </Pill>
        <Pill label="权限模式">read-only</Pill>
        <Pill label="权限模式" tone="warning">
          full access
        </Pill>
        <Pill label="模型" disabled menu={<MenuLabel>工作中不能换</MenuLabel>}>
          gpt-5.5
        </Pill>
        <div className="w-full">
          <PillSummary
            label="改模型、思考强度和权限模式"
            items={[
              { key: "model", text: model },
              { key: "effort", text: effort },
              { key: "mode", text: "auto", tone: "warning" },
            ]}
            onOpen={() => setSheet(true)}
          />
        </div>
      </Shelf>
      <Shelf title="上下文圆环与详情浮层（ContextRing）：正常 / 警戒（80%+）/ 危险（95%+）">
        <div className="flex flex-wrap items-center gap-4">
          <ContextRing used={124_000} window={200_000} canCompact onCompact={() => {}} />
          <ContextRing used={168_000} window={200_000} canCompact onCompact={() => {}} />
          <ContextRing used={194_000} window={200_000} canCompact={false} />
        </div>
        <div className="w-60 rounded-lg border border-border bg-surface-raised p-3 shadow-popover">
          <ContextPopoverContent used={168_000} window={200_000} canCompact onCompact={() => {}} />
        </div>
      </Shelf>
      <Shelf title="分段切换（Tabs）：默认 segmented 滑块槽与 pills 轻量页签">
        <Tabs
          label="对话、队伍或任务"
          value={tab}
          onChange={setTab}
          items={[
            { value: "talk", label: "对话" },
            { value: "team", label: "队伍", count: 2 },
            { value: "tasks", label: "任务", count: 12 },
          ]}
        />
        <Tabs
          variant="pills"
          label="项目页签（轻量胶囊）"
          value={pillTab}
          onChange={setPillTab}
          items={[
            { value: "log", label: "流水" },
            { value: "notes", label: "沉淀", count: 4 },
            { value: "tasks", label: "任务" },
          ]}
        />
        <div className="w-full max-w-sm">
          <Tabs
            stretch
            label="铺满宽度分段切换"
            value={pillTab}
            onChange={setPillTab}
            items={[
              { value: "log", label: "流水" },
              { value: "notes", label: "沉淀", count: 4 },
              { value: "tasks", label: "任务" },
            ]}
          />
        </div>
      </Shelf>
      <Shelf title="菜单（静态展开样板 + 实时弹出）：圆角 12、内边距 4、32 px 行高、右侧次要对齐对勾与快捷键">
        <div className="flex w-full flex-wrap items-start gap-6">
          <MenuPreview
            label="修登录超时"
            items={[
              { kind: "item", icon: Icons.RenameIcon, label: "改名字", shortcut: "R", highlighted: true },
              { kind: "item", icon: Icons.FaceIcon, label: "换头像", detail: "推荐" },
              { kind: "item", label: "纯文字也保持对齐", detail: "对齐占位" },
              { kind: "item", icon: Icons.ChangesIcon, label: "看改动（工作中灰着）", disabled: true },
              { kind: "separator" },
              { kind: "item", icon: Icons.DisbandIcon, label: "解散队伍", danger: true },
            ]}
          />
          <MenuPreview
            label="选择模型"
            items={[
              { kind: "item", label: "Opus 5.5", detail: "默认", checked: true, highlighted: true },
              { kind: "item", label: "Sonnet 5.5", detail: "快速" },
              { kind: "item", label: "Haiku 5.5", detail: "轻量" },
              { kind: "separator" },
              { kind: "item", label: "自定义端点", shortcut: "⌘," },
            ]}
          />
          <div className="flex flex-wrap items-center gap-2">
            <Menu trigger={<Button>打开菜单</Button>} align="start">
              <MenuLabel>修登录超时</MenuLabel>
              <MenuItem icon={Icons.RenameIcon} shortcut="R">
                改名字
              </MenuItem>
              <MenuItem icon={Icons.FaceIcon} detail="推荐">
                换头像
              </MenuItem>
              <MenuItem detail="对齐占位">只留文字也对齐</MenuItem>
              <MenuItem icon={Icons.ChangesIcon} disabled>
                看改动（工作中灰着）
              </MenuItem>
              <MenuSeparator />
              <MenuItem icon={Icons.DisbandIcon} danger onSelect={() => setConfirm(true)}>
                解散队伍
              </MenuItem>
            </Menu>
            <Menu trigger={<Button variant="ghost">纯文字菜单</Button>} align="start">
              <MenuItem detail="推荐">只这一次</MenuItem>
              <MenuItem>这个会话里都允许</MenuItem>
              <MenuSeparator />
              <MenuItem>打开会话</MenuItem>
            </Menu>
            <Button onClick={() => setConfirm(true)}>结束会话…</Button>
            <Button onClick={() => setSheet(true)}>打开面板</Button>
          </div>
        </div>
        <ConfirmDialog
          open={confirm}
          onOpenChange={setConfirm}
          title="结束「修登录超时」？"
          description="agent 会停下。对话记录还在，之后能恢复会话。"
          confirmLabel="结束"
          onConfirm={() => new Promise((r) => setTimeout(r, 800))}
        />
        <Sheet open={sheet} onOpenChange={setSheet} title="任务">
          <SkeletonText lines={4} />
        </Sheet>
      </Shelf>
      <Shelf title="LineInput 与 ChoiceList（单行输入与选项行）">
        <div className="flex w-full max-w-md flex-col gap-3">
          <LineInput placeholder="随手记一句…" sendLabel="记给 Fire Keeper" onSend={() => {}} onAttach={() => {}} />
          <LineInput placeholder="为什么拒绝，让它怎么做" sendLabel="拒绝并发出说明" onSend={() => {}} busy />
          <ChoiceList
            label="引导放在哪一步？"
            value={choice}
            onChange={setChoice}
            options={[
              { value: "first", label: "第一次进首页", detail: "有内容可指，能跳过", recommended: true },
              { value: "signup", label: "注册完马上", detail: "人人都看到，可能嫌烦" },
            ]}
            own={{ text: ownChoice, onText: setOwnChoice, onSubmit: () => setChoice([]) }}
          />
        </div>
      </Shelf>
      <Shelf title="折叠（最多两层，7.6）">
        <div className="w-full max-w-xl">
          <Disclosure look="row" defaultOpen summary={<span>修登录超时 · 14:31–15:20</span>}>
            <div className="pl-4">
              <Disclosure summary={<span>读了 2 个文件 · 跑了 1 个命令</span>}>
                <p className="pl-6 text-xs text-secondary">src/login.ts</p>
              </Disclosure>
            </div>
          </Disclosure>
        </div>
      </Shelf>
    </Page>
  );
}

export function ComposerShowcase() {
  const [a, setA] = useState("");
  const [b, setB] = useState("中文输入法组字时按回车不会发送");
  const [c, setC] = useState("第一行：检查登录超时\n第二行：补齐回归单测并跑 scan");
  const [sent, setSent] = useState<string[]>([]);
  return (
    <Page>
      <div className="flex max-w-2xl flex-col gap-6 p-4">
        <Note title="空闲：28 px 圆角浮起输入栏，底排无边框回形针与胶囊，右侧圆形实心发送键" />
        <Composer
          value={a}
          onChange={setA}
          onSend={(t) => setSent((s) => [...s, t])}
          placeholder="跟修登录超时说"
          showPicker
          onAddFiles={() => {}}
          toolbar={
            <>
              <Pill label="模型" menu={<MenuLabel>…</MenuLabel>}>
                Opus 5.5
              </Pill>
              <Pill label="思考强度">high</Pill>
            </>
          }
        />
        {sent.length ? <p className="text-xs text-secondary">发出去了：{sent.join(" / ")}</p> : null}
        <Note title="多行输入：自动长高，保留充裕内边距与输入节奏" />
        <Composer
          value={c}
          onChange={setC}
          onSend={() => {}}
          placeholder="跟修登录超时说"
          showPicker
          onAddFiles={() => {}}
          toolbar={
            <>
              <Pill label="模型" menu={<MenuLabel>…</MenuLabel>}>
                Opus 5.5
              </Pill>
              <Pill label="权限模式" tone="warning">
                auto
              </Pill>
              <ContextRing used={124_000} window={200_000} canCompact onCompact={() => {}} />
            </>
          }
        />
        <Note title="工作中、框里没字：发送位换成中性的圆形停止键，Esc 中断（1.6）" />
        <Composer value="" onChange={() => {}} onSend={() => {}} placeholder="等这轮结束再发" working onInterrupt={() => {}} sendLabel="等这轮结束再发" />
        <Note title="工作中、框里有字或附件：左侧出现小圆停止键，主按钮发送；⌥Enter 用另一种（8.13）" />
        <Composer value={b} onChange={setB} onSend={() => {}} placeholder="等这轮结束再发" working onInterrupt={() => {}} sendLabel="等这轮结束再发" otherLabel="立即发送" />
        <Note title="工作中、已点停止：按钮转圈保持禁用直到这轮结束或失败" />
        <Composer value="" onChange={() => {}} onSend={() => {}} placeholder="正在中断这一轮…" working stopping onInterrupt={() => {}} sendLabel="等这轮结束再发" />
        <Note title="没有 interrupt、没有 images 的 agent：没有停止键、没有加文件键（1.11）" />
        <Composer value="" onChange={() => {}} onSend={() => {}} placeholder="等这轮结束再发" working sendLabel="等这轮结束再发" />
        <Note title="附件上传中，上传成功和上传失败" />
        <ComposerAttachmentsShowcase />
      </div>
    </Page>
  );
}

function ComposerAttachmentsShowcase() {
  const [attachments, setAttachments] = useState<ComposerAttachment[]>([
    { id: "uploading", name: "uploading.png", size: 2048, previewUrl: SAMPLE_PNG_WARM, state: "uploading" },
    { id: "image", name: "screenshot.png", size: 4096, previewUrl: SAMPLE_PNG_BLUE, state: "done" },
    { id: "file", name: "report-report-report-report-report.md", size: 8621, state: "done" },
    { id: "failed", name: "运行日志.md", size: 256, state: "failed", error: "运行日志.md 没传上去：那台电脑离线了" },
  ]);
  const error = attachments.find((file) => file.state === "failed")?.error;
  return (
    <Composer
      value=""
      onChange={() => {}}
      onSend={() => setAttachments([])}
      placeholder="发消息"
      attachments={attachments}
      onRemoveAttachment={(id) => setAttachments((files) => files.filter((file) => file.id !== id))}
      onRetryAttachment={(id) => setAttachments((files) => files.map((file) => file.id === id ? { ...file, state: "done" } : file))}
      notice={error ? <Notice tone="error">{error}</Notice> : null}
    />
  );
}

const LONG_OUTPUT = Array.from({ length: 42 }, (_, i) => (i === 41 ? "Tests: 1 failed, 182 passed, 183 total" : `PASS test/case-${String(i + 1).padStart(2, "0")}.test.ts (${(i % 7) * 13 + 20} ms)`)).join("\n");

const LONG_COMMAND =
  "psql \"$STAGING_URL\" -c 'CREATE INDEX CONCURRENTLY idx_sessions_token_expires ON sessions (token, expires_at) WHERE revoked_at IS NULL' && psql \"$STAGING_URL\" -c 'ANALYZE sessions'";

const LONG_FENCED_CODE = Array.from({ length: 28 }, (_, i) =>
  i === 0
    ? "// 超过 24 行自动折叠并带底部淡出"
    : `export function step${String(i).padStart(2, "0")}(id: string) { return db.lookup(id, ${i}); }`,
).join("\n");

const LONG_DIFF = [
  "--- a/src/db/sessions.ts",
  "+++ b/src/db/sessions.ts",
  "@@ -12,7 +12,20 @@ export async function login(req: Request)",
  " export async function login(req: Request) {",
  "-  const session = await db.sessions.find(req.token);",
  "+  const session = await db.sessions.find(req.token, {",
  "+    timeoutMs: 2_000,",
  "+  });",
  ...Array.from({ length: 16 }, (_, i) => `+  auditLog("check-${i + 1}", session.id);`),
  "   if (!session) throw new HttpError(401);",
].join("\n");

const SAMPLE_MD = `# 登录超时排查

第一段中文说明。已经定位到连接池在高并发下未及时回收空闲连接，导致部分请求在 \`2_000\` ms 后触发超时。

第二段连续段落。调整了连接校验与退避策略，并在本地完成回归验证。

## 核心改动

### 嵌套列表与待办

- 第一层项目
  - 第二层项目
    - 第三层项目

1. 核对连接池指标
2. 运行完整验证套件

- [x] 加超时
- [ ] 补测试

##### 次要标题说明

| 检查项 | 耗时 | 状态 | 目标路径 |
| --- | ---: | --- | --- |
| 类型检查 | 2.10 秒 | 通过 | \`apps/web/src/ui/Markdown.tsx\` |
| 语法高亮 | 4.35 秒 | 通过 | \`apps/web/src/ui/highlight.tsx\` |
| 构建分包 | 12.80 秒 | 通过 | \`apps/web/dist/assets/Markdown.js\` |

\`\`\`ts
const session = await db.sessions.find(token, { timeoutMs: 2_000 });
// 单行与多行代码均按低饱和度 AA 对比度高亮
return session ?? null;
\`\`\`

\`\`\`ts
${LONG_FENCED_CODE}
\`\`\`

\`\`\`diff
@@ -4,3 +4,4 @@
-const timeout = 5_000;
+const timeout = 2_000;
+const retry = true;
\`\`\`

\`\`\`
BONFIRE_PORT=4431 npm run dev
\`\`\`

> 引用一段话，左侧使用 3 像素圆角竖线且正文不斜体。

---

[一个链接](https://example.com) · [不安全的链接](javascript:alert(1)) · <b>原始 HTML 不渲染</b>

<script>alert("x")</script>
`;

export function MarkdownShowcase() {
  return (
    <Page>
      <div className="max-w-2xl p-4">
        <Note title="agent 的回答：15/24 排版、h1–h6、嵌套列表、行线表格、代码块折叠与语法高亮" />
        <div className="px-4">
          <Markdown>{SAMPLE_MD}</Markdown>
        </div>
        <Note title="CodeBlock：diff 为圆角 8、12/18 等宽、hunk 分隔行、超过 320 px 内滚 + 展开全部" />
        <div className="px-4">
          <CodeBlock
            kind="diff"
            caption="src/db/sessions.ts"
            label="src/db/sessions.ts 的改动"
            code={LONG_DIFF}
          />
        </div>
        <Note title="CodeBlock：命令的输出先显示 10 行，「显示全部」后在框里滚（3.8）" />
        <div className="px-4">
          <CodeBlock tone="secondary" label="npm test 的输出" code={LONG_OUTPUT} />
        </div>
        <Note title="CodeBlock：很长的命令在窄屏上折行；权限卡上超过 6 行收起" />
        <div className="px-4">
          <CodeBlock lines={6} label="要运行的命令" code={LONG_COMMAND} />
        </div>
      </div>
    </Page>
  );
}

export function LoadingShowcase() {
  return (
    <Page>
      <Note title="没有缓存时的占位：Skeleton 通用块、SkeletonRow、SkeletonText（静态，9.1）" />
      <div className="flex max-w-xl flex-col gap-4 px-4 py-3">
        <div className="flex items-center gap-3">
          <Skeleton className="size-10 shrink-0" />
          <div className="flex flex-1 flex-col gap-2">
            <Skeleton className="h-4 w-40" />
            <Skeleton className="h-3 w-64 max-w-full" />
          </div>
        </div>
        <SkeletonText lines={3} />
      </div>
      <div className="max-w-xl bg-surface">
        <SkeletonRow />
        <SkeletonRow />
        <SkeletonRow />
      </div>
      <Note title="转圈：SVG 轨道 + 90° 弧，sm / md / lg，和字的中线对齐（7.5、9.1）" />
      <div className="flex flex-wrap items-center gap-6 px-4 py-3">
        <span className="inline-flex items-center gap-2 text-xs text-secondary">
          <Spinner size="sm" />
          <span data-dev-note="">sm (12)</span>
        </span>
        <span className="inline-flex items-center gap-2 text-sm text-secondary">
          <Spinner size="md" />
          正在压缩上下文…
        </span>
        <span className="inline-flex items-center gap-2 text-sm text-secondary">
          <Spinner size="lg" />
          <span data-dev-note="">lg (24)</span>
        </span>
        <span className="inline-flex items-center gap-2 rounded-md bg-ink px-3 py-1.5 text-sm text-on-ink">
          <Spinner size="md" tone="current" />
          正在恢复…
        </span>
      </div>
      <Note title="轨道转圈：点云球体，sm (16) / md (18)，会话「工作中」使用，减弱动态效果时停为静态帧（9.7）" />
      <div className="flex flex-wrap items-center gap-6 px-4 py-3">
        <span className="inline-flex items-center gap-2 text-xs text-secondary">
          <OrbitSpinner size="sm" />
          <span data-dev-note="">sm (16)</span>
        </span>
        <span className="inline-flex items-center gap-2 text-sm text-secondary">
          <OrbitSpinner size="md" />
          正在分析查询耗时…
        </span>
        <span className="inline-flex items-center gap-2 rounded-md bg-ink px-3 py-1.5 text-sm text-on-ink">
          <OrbitSpinner size="md" tone="current" />
          工作中…
        </span>
      </div>
      <Note title="空：说现在的情况，给下一步（5.1）" />
      <EmptyState title="都在自己跑，没有要你回答的" detail="新的进展和要你定的事会出现在这里。" action={<Button variant="primary">跟 Fire Keeper 说</Button>} />
    </Page>
  );
}

export function TruncatedShowcase() {
  const longPath = "/home/me/code/github.com/acme/bonfire/apps/web/src/screens/project";
  const shortPath = "/home/me/acme-api";
  const longSession = "acme-api · 修复多集群长连接超时并保留旧地址跳转与全部异常回退逻辑";
  return (
    <Page>
      <Note title="TruncatedText / TruncatedPath：超长时悬停与键盘聚焦显示完整提示，路径中间省略并保留末尾目录（3.7）" />
      <div className="flex max-w-md flex-col gap-4 px-4 py-3">
        <Card padding="sm">
          <div className="flex w-72 max-w-full flex-col gap-3">
            <div className="flex flex-col gap-1">
              <span data-dev-note="" className="text-xs text-tertiary">
                长路径（中间省略，保留最后目录且可选中复制全文）
              </span>
              <TruncatedPath tone="text" size="xs" className="w-full">
                {longPath}
              </TruncatedPath>
            </div>
            <div className="flex flex-col gap-1">
              <span data-dev-note="" className="text-xs text-tertiary">
                短路径（未截断，无提示也不可聚焦）
              </span>
              <TruncatedPath tone="secondary" size="xs" className="w-full">
                {shortPath}
              </TruncatedPath>
            </div>
            <div className="flex flex-col gap-1">
              <span data-dev-note="" className="text-xs text-tertiary">
                长会话名（末尾省略，悬停或聚焦提示全文）
              </span>
              <TruncatedText tone="text" size="sm" weight="medium" className="w-full">
                {longSession}
              </TruncatedText>
            </div>
          </div>
        </Card>
        <Note title="路径 Tooltip 静态样式预览（加宽换行等宽，不影响普通 Tooltip）" />
        <div className="flex flex-col items-start gap-2">
          <TooltipPreview label="普通提示：保持默认紧凑宽度" />
          <TooltipPreview variant="path" label={longPath} />
        </div>
      </div>
    </Page>
  );
}
