import { useState, type ReactNode } from "react";

import { Badge } from "@/ui/Badge";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { Checkbox } from "@/ui/Checkbox";
import { Field } from "@/ui/Field";
import { IconButton } from "@/ui/IconButton";
import { CloseIcon, InfoIcon, SearchIcon, SecretIcon } from "@/ui/icons";
import { Input } from "@/ui/Input";
import { Kbd, KbdGroup } from "@/ui/Kbd";
import { MenuPreview } from "@/ui/Menu";
import { Popover, PopoverClose, PopoverPreview } from "@/ui/Popover";
import { RadioGroup, RadioItem } from "@/ui/RadioGroup";
import { ScrollArea } from "@/ui/ScrollArea";
import { Select, SelectGroup, SelectItem, SelectSeparator } from "@/ui/Select";
import { Separator } from "@/ui/Separator";
import { Switch } from "@/ui/Switch";
import { Textarea } from "@/ui/Textarea";
import { ToastPreview, ToastProvider, useToast } from "@/ui/Toast";
import { TooltipPreview } from "@/ui/Tooltip";

// Realistic settings-like showcase for all form and overlay primitives
// (primitives/fields). Gallery notes carry data-dev-note so the e2e scan
// treats them as developer annotations.

function Group({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-3 border-b border-border px-4 py-6">
      <h2 data-dev-note="" className="text-xs font-medium text-secondary">
        {title}
      </h2>
      {children}
    </section>
  );
}

const ARCHIVE_OPTIONS = [
  { value: "never", label: "不自动归档", detail: "一直保留在首页" },
  { value: "12h", label: "安静 12 小时后", detail: "推荐" },
  { value: "24h", label: "安静 1 天后" },
  { value: "7d", label: "安静 7 天后" },
  { value: "locked", label: "由管理员统一指定", disabled: true },
] as const;

const AUDIT_LOGS = [
  { id: "1", time: "10:32", action: "更新空间配置", actor: "本机浏览器", tone: "success" as const, status: "成功" },
  { id: "2", time: "10:18", action: "安装插件 work-im", actor: "my-mac", tone: "success" as const, status: "成功" },
  { id: "3", time: "09:54", action: "等待二次确认", actor: "my-mac", tone: "warning" as const, status: "待确认" },
  { id: "4", time: "09:41", action: "刷新插件目录", actor: "dev-box", tone: "neutral" as const, status: "已缓存" },
  { id: "5", time: "09:20", action: "设置密钥失败（未启用 TLS）", actor: "dev-box", tone: "danger" as const, status: "失败" },
  { id: "6", time: "08:55", action: "同步设备推送偏好", actor: "本机浏览器", tone: "info" as const, status: "已同步" },
  { id: "7", time: "08:30", action: "切换默认运行环境", actor: "my-mac", tone: "neutral" as const, status: "完成" },
  { id: "8", time: "08:12", action: "重新连接中转通道", actor: "本机浏览器", tone: "info" as const, status: "已连接" },
  { id: "9", time: "昨天", action: "添加插件来源 main", actor: "my-mac", tone: "success" as const, status: "成功" },
  { id: "10", time: "昨天", action: "归档 3 个安静会话", actor: "自动规则", tone: "neutral" as const, status: "自动" },
  { id: "11", time: "昨天", action: "更新 Fire Keeper 头像", actor: "本机浏览器", tone: "success" as const, status: "成功" },
  { id: "12", time: "2 天前", action: "配对新设备", actor: "my-mac", tone: "info" as const, status: "owner" },
];

function ToastControls() {
  const toast = useToast();
  return (
    <div className="flex flex-wrap items-center gap-2">
      <Button variant="secondary" size="sm" onClick={() => toast.done("设置已保存")}>
        完成提示（2 秒）
      </Button>
      <Button
        variant="secondary"
        size="sm"
        onClick={() => toast.info("已同步最新配置", { description: "所有已配对设备会在几秒内生效" })}
      >
        说明提示（4 秒）
      </Button>
      <Button variant="secondary" size="sm" onClick={() => toast.warning("电脑离线，改动将在重连后下发")}>
        提醒（常驻）
      </Button>
      <Button
        variant="secondary"
        size="sm"
        onClick={() =>
          toast.error("没连上 Firelink", {
            description: "请确认网络或中转状态后再试",
            action: { label: "重试", onClick: () => toast.done("正在重新连接") },
          })
        }
      >
        出错（常驻）
      </Button>
      <Button variant="secondary" size="sm" onClick={() => toast.progress("正在校验插件签名…")}>
        进行中
      </Button>
    </div>
  );
}

function FieldsShowcaseBody() {
  const [hubUrl, setHubUrl] = useState("https://hub.example.com:8443");
  const [search, setSearch] = useState("bonfire");
  const [workDir, setWorkDir] = useState("/home/me/bonfire");
  const [notes, setNotes] = useState("优先在本地运行环境开启会话。\n遇到破坏性操作一律停下来等确认。");
  const [archiveAfter, setArchiveAfter] = useState("12h");
  const [modelChoice, setModelChoice] = useState("claude");
  const [pushNeedsYou, setPushNeedsYou] = useState(true);
  const [pushTurnDone, setPushTurnDone] = useState(false);
  const [relayEnabled, setRelayEnabled] = useState(true);
  const [autoMute, setAutoMute] = useState(false);
  const [permMode, setPermMode] = useState("ask");
  const [densityChoice, setDensityChoice] = useState("compact");
  const [savedNotice, setSavedNotice] = useState(false);
  const toast = useToast();

  return (
    <div className="min-h-dvh bg-bg text-text">
      <div className="mx-auto flex max-w-chat flex-col">
        <header className="flex flex-wrap items-center justify-between gap-2 border-b border-border px-4 py-4">
          <div className="flex flex-col gap-0.5">
            <div className="flex items-center gap-2">
              <h1 className="text-lg font-medium text-text">空间与运行设置</h1>
              <Badge tone="success">已连接</Badge>
              <Badge tone="outline">描边</Badge>
              <Badge tone="neutral">只读预览</Badge>
            </div>
            <p className="text-sm text-secondary">所有表单与浮层原语的交互状态展示</p>
          </div>
          <div className="flex items-center gap-2">
            <Popover
              title="快捷操作"
              description="常用键盘组合键说明"
              align="end"
              trigger={
                <Button variant="ghost" size="sm">
                  <InfoIcon aria-hidden className="size-4 text-secondary" />
                  快捷键
                </Button>
              }
            >
              <div className="flex flex-col gap-2 text-xs">
                <div className="flex items-center justify-between gap-4">
                  <span className="text-secondary">快速搜索</span>
                  <KbdGroup>
                    <Kbd>⌘</Kbd>
                    <Kbd>K</Kbd>
                  </KbdGroup>
                </div>
                <Separator />
                <div className="flex items-center justify-between gap-4">
                  <span className="text-secondary">切换侧边栏</span>
                  <KbdGroup>
                    <Kbd>⌘</Kbd>
                    <Kbd>B</Kbd>
                  </KbdGroup>
                </div>
                <Separator />
                <div className="flex items-center justify-between gap-4">
                  <span className="text-secondary">关闭浮层</span>
                  <Kbd>Esc</Kbd>
                </div>
                <div className="mt-1 flex justify-end">
                  <PopoverClose render={<Button variant="secondary" size="sm">知道了</Button>} />
                </div>
              </div>
            </Popover>
            <Button
              variant="primary"
              size="sm"
              done={savedNotice ? "已保存" : undefined}
              onClick={() => {
                setSavedNotice(true);
                toast.done("已保存空间设置");
                setTimeout(() => setSavedNotice(false), 2000);
              }}
            >
              保存设置
            </Button>
          </div>
        </header>

        <Group title="Input + Field：36 px 默认高度、filled 填充态、悬停/柔焦环、占位灰与校验出错态">
          <Card>
            <div className="flex flex-col gap-4">
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <Field label="Firelink 地址（默认发丝线）" description="支持 HTTPS 域名或内网地址" required>
                  <Input
                    mono
                    value={hubUrl}
                    onChange={(e) => setHubUrl(e.target.value)}
                    placeholder="https://hub.example.com:8443"
                  />
                </Field>

                <Field label="聚焦态预览（2 像素柔焦环）" description="键盘或点击聚焦时的边框与光环">
                  <Input
                    previewState="focus"
                    defaultValue="https://hub.example.com:8443"
                    mono
                  />
                </Field>
              </div>

              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <Field label="筛选项目与会话（填充态）" description="带前置搜索图标与尾部清空按钮">
                  <Input
                    variant="filled"
                    value={search}
                    onChange={(e) => setSearch(e.target.value)}
                    placeholder="输入项目名或电脑名"
                    leading={<SearchIcon />}
                    trailing={
                      search ? (
                        <IconButton icon={CloseIcon} label="清空筛选内容" size="sm" shape="round" noTooltip onClick={() => setSearch("")} />
                      ) : undefined
                    }
                  />
                </Field>

                <Field label="空占位符预览" description="占位字使用专用占位档">
                  <Input placeholder="输入设备名称或路径…" />
                </Field>
              </div>

              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <Field label="默认工作目录（紧凑 32 像素）" description="新建会话时预填">
                  <Input
                    size="sm"
                    mono
                    value={workDir}
                    onChange={(e) => setWorkDir(e.target.value)}
                    placeholder="/home/me/project"
                  />
                </Field>

                <Field label="设备标识（只读禁用）" description="配对时自动生成">
                  <Input size="sm" mono value="dev-my-mac" disabled />
                </Field>
              </div>

              <Field label="代理密钥（出错态）" error="密钥不能为空，且仅在启用 TLS 后允许保存">
                <Input
                  type="password"
                  defaultValue=""
                  placeholder="输入一次性配对密钥"
                  leading={<SecretIcon />}
                />
              </Field>
            </div>
          </Card>
        </Group>

        <Group title="Textarea：自动增高（maxRows=4）、静态聚焦态、等宽出错态与禁用态">
          <Card>
            <div className="flex flex-col gap-4">
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <Field label="Fire Keeper 协作说明" description="随内容自动增高，最多展开 4 行">
                  <Textarea
                    autoGrow
                    maxRows={4}
                    value={notes}
                    onChange={(e) => setNotes(e.target.value)}
                    placeholder="写下希望 Fire Keeper 记住的长期规则"
                  />
                </Field>
                <Field label="聚焦态预览" description="2 像素柔焦环与 8 像素圆角">
                  <Textarea previewState="focus" defaultValue="遇到涉及数据删除的指令时，先给出预览再等待确认。" />
                </Field>
              </div>

              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <Field label="启动环境变量（出错态）" error="第 2 行缺少等号分隔符">
                  <Textarea mono defaultValue={"NODE_ENV=development\nINVALID_LINE"} />
                </Field>
                <Field label="只读备注（禁用态）">
                  <Textarea defaultValue="当前设备为受限角色，无法修改全局说明。" disabled />
                </Field>
              </div>
            </div>
          </Card>
        </Group>

        <Group title="Select：36 px 默认与 32 px 紧凑触发器、静态聚焦态、下拉列表静态样板、出错与禁用态">
          <Card>
            <div className="flex flex-col gap-4">
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <Field label="安静会话自动归档" description="超过设定时间没有新消息自动收起">
                  <Select
                    value={archiveAfter}
                    onValueChange={setArchiveAfter}
                    options={ARCHIVE_OPTIONS}
                    placeholder="选择归档时机"
                  />
                </Field>

                <Field label="默认启动模型（分组、紧凑 32 像素）" description="支持键盘方向键与回车选择">
                  <Select
                    size="sm"
                    value={modelChoice}
                    onValueChange={setModelChoice}
                    items={{ claude: "Claude", codex: "Codex", pi: "Pi", legacy: "旧版适配器（不可用）" }}
                    placeholder="选择模型"
                  >
                    <SelectGroup label="主力模型">
                      <SelectItem value="claude" detail="默认推荐">
                        Claude
                      </SelectItem>
                      <SelectItem value="codex" detail="适合代码改写">
                        Codex
                      </SelectItem>
                    </SelectGroup>
                    <SelectSeparator />
                    <SelectGroup label="其它运行时">
                      <SelectItem value="pi">Pi</SelectItem>
                      <SelectItem value="legacy" disabled>
                        旧版适配器（不可用）
                      </SelectItem>
                    </SelectGroup>
                  </Select>
                </Field>

                <Field label="聚焦态触发器">
                  <Select previewState="focus" value="12h" options={ARCHIVE_OPTIONS} />
                </Field>

                <Field label="填充态触发器">
                  <Select variant="filled" value="12h" options={ARCHIVE_OPTIONS} />
                </Field>

                <Field label="目标电脑（出错态）" error="请先选择一台在线电脑">
                  <Select value={null} options={[{ value: "my-mac", label: "my-mac" }]} placeholder="未选择电脑" />
                </Field>

                <Field label="中转节点（禁用态）">
                  <Select value="personal" options={[{ value: "personal", label: "个人空间（自动）" }]} disabled />
                </Field>
              </div>

              <div className="flex flex-wrap items-start gap-4 pt-2">
                <MenuPreview
                  label="下拉面板静态样板（圆角 12、32 像素行、右侧对勾）"
                  items={[
                    { kind: "item", label: "不自动归档", detail: "一直保留在首页" },
                    { kind: "item", label: "安静 12 小时后", detail: "推荐", checked: true, highlighted: true },
                    { kind: "item", label: "安静 1 天后" },
                    { kind: "item", label: "由管理员统一指定", disabled: true },
                  ]}
                />
              </div>
            </div>
          </Card>
        </Group>

        <Group title="Checkbox、Switch、RadioGroup：选中/未选/半选/禁用与标签点击切换">
          <Card>
            <div className="flex flex-col gap-4">
              <div className="flex flex-col gap-2">
                <Checkbox
                  checked={pushNeedsYou}
                  onCheckedChange={setPushNeedsYou}
                  label="有卡片等我回答时发通知"
                  description="权限请求、提问与计划确认会立刻提醒"
                />
                <Checkbox
                  checked={pushTurnDone}
                  onCheckedChange={setPushTurnDone}
                  label="会话完成一轮时发通知"
                />
                <Checkbox
                  indeterminate
                  checked={false}
                  label="部分项目已开启静默（半选态）"
                />
                <Checkbox checked disabled label="保留审计日志（不可关闭）" />
              </div>

              <Separator />

              <div className="flex flex-col gap-3">
                <Switch
                  checked={relayEnabled}
                  onCheckedChange={setRelayEnabled}
                  label="允许经个人空间中转连接"
                  description="直连超时时自动经个人 Firelink 建立端到端加密隧道"
                  className="w-full"
                />
                <Switch
                  checked={autoMute}
                  onCheckedChange={setAutoMute}
                  label="桌面端在前台时静音手机推送"
                  className="w-full"
                />
                <Switch checked disabled label="端到端证书指纹校验（始终启用）" className="w-full" />
              </div>

              <Separator />

              <Field label="默认权限确认方式" description="方向键可在选项间移动">
                <RadioGroup value={permMode} onValueChange={setPermMode}>
                  <RadioItem value="ask" label="每次运行前确认" description="改动文件或执行命令时先问一次" />
                  <RadioItem value="acceptEdits" label="允许改文件，命令仍确认" description="适合日常开发" />
                  <RadioItem value="readonly" label="只读查看（当前受限）" disabled />
                </RadioGroup>
              </Field>

              <Field label="水平单选">
                <RadioGroup value={densityChoice} onValueChange={setDensityChoice} orientation="horizontal">
                  <RadioItem value="compact" label="紧凑" />
                  <RadioItem value="comfortable" label="舒展" />
                </RadioGroup>
              </Field>
            </div>
          </Card>
        </Group>

        <Group title="Popover 与 Tooltip 静态浮层样板（圆角 12、柔阴影、深色内描边）">
          <div className="flex flex-wrap items-start gap-6">
            <PopoverPreview title="快捷操作" description="常用键盘组合键说明">
              <div className="flex flex-col gap-2 text-xs">
                <div className="flex items-center justify-between gap-4">
                  <span className="text-secondary">快速搜索</span>
                  <KbdGroup>
                    <Kbd>⌘</Kbd>
                    <Kbd>K</Kbd>
                  </KbdGroup>
                </div>
                <Separator />
                <div className="flex items-center justify-between gap-4">
                  <span className="text-secondary">关闭浮层</span>
                  <Kbd>Esc</Kbd>
                </div>
              </div>
            </PopoverPreview>
            <div className="flex flex-col items-start gap-3">
              <TooltipPreview label="发送消息（⌥Enter 立即发送）" />
              <TooltipPreview label="中断这一轮（Esc）" />
            </div>
          </div>
        </Group>

        <Group title="Badge（5 种语义色）、Kbd、Separator（水平与垂直）">
          <Card>
            <div className="flex flex-col gap-4">
              <div className="flex flex-wrap items-center gap-2">
                <Badge tone="neutral">默认中性</Badge>
                <Badge tone="info">同步中</Badge>
                <Badge tone="warning">待确认</Badge>
                <Badge tone="danger">连接失败</Badge>
                <Badge tone="success">已就绪</Badge>
              </div>

              <Separator />

              <div className="flex flex-wrap items-center gap-3 text-xs text-secondary">
                <span className="inline-flex items-center gap-1.5">
                  发送消息
                  <Kbd>Enter</Kbd>
                </span>
                <Separator orientation="vertical" className="h-4" />
                <span className="inline-flex items-center gap-1.5">
                  换行
                  <KbdGroup>
                    <Kbd>⇧</Kbd>
                    <Kbd>Enter</Kbd>
                  </KbdGroup>
                </span>
                <Separator orientation="vertical" className="h-4" />
                <span className="inline-flex items-center gap-1.5">
                  关闭面板
                  <Kbd>Esc</Kbd>
                </span>
              </div>
            </div>
          </Card>
        </Group>

        <Group title="Toast：实时弹出按钮与 5 种语义静态样板">
          <Card>
            <div className="flex flex-col gap-4">
              <div className="flex flex-col gap-2">
                <p className="text-xs text-secondary">点按钮在屏幕底部弹出真实的提示，手指可以下滑或右滑关掉。</p>
                <ToastControls />
              </div>
              <Separator />
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <ToastPreview tone="done" title="设置已保存" />
                <ToastPreview tone="info" title="已同步最新配置" description="所有已配对设备会在几秒内生效" />
                <ToastPreview tone="warning" title="电脑离线，改动将在重连后下发" />
                <ToastPreview tone="error" title="没连上 Firelink" description="请确认网络状态后再试" actionLabel="重试" />
              </div>
            </div>
          </Card>
        </Group>

        <Group title="ScrollArea（6 px 细浮层滚动条 + edgeFade 上下渐隐遮罩）">
          <Card>
            <ScrollArea edgeFade fadeFrom="surface" aria-label="最近操作记录" className="h-48">
              <div className="flex flex-col divide-y divide-border pr-3">
                {AUDIT_LOGS.map((entry) => (
                  <div key={entry.id} className="flex items-center justify-between gap-3 py-2 text-sm">
                    <div className="flex min-w-0 items-center gap-2">
                      <span className="shrink-0 text-xs text-tertiary tabular-nums">{entry.time}</span>
                      <span className="truncate text-text">{entry.action}</span>
                    </div>
                    <div className="flex shrink-0 items-center gap-2">
                      <span className="text-xs text-secondary">{entry.actor}</span>
                      <Badge tone={entry.tone}>{entry.status}</Badge>
                    </div>
                  </div>
                ))}
              </div>
            </ScrollArea>
          </Card>
        </Group>
      </div>
    </div>
  );
}

/** Gallery entry `primitives/fields`. */
export function FieldsShowcase() {
  return (
    <ToastProvider>
      <FieldsShowcaseBody />
    </ToastProvider>
  );
}
