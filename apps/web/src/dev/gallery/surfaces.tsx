import { useState, type ComponentProps, type ReactNode } from "react";

import { ProjectAvatar, SessionAvatar, SuperAgentAvatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { Card, Tray } from "@/ui/Card";
import { CodeBlock } from "@/ui/CodeBlock";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { Disclosure } from "@/ui/Disclosure";
import { EmptyState } from "@/ui/EmptyState";
import { FireKeeperAvatar } from "@/ui/FireKeeperAvatar";
import * as Icons from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { LazyMarkdown } from "@/ui/LazyMarkdown";
import { Lightbox } from "@/ui/Lightbox";
import { ListRow } from "@/ui/ListRow";
import { Markdown } from "@/ui/Markdown";
import { Menu, MenuItem, MenuSeparator } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";
import { Reveal } from "@/ui/Reveal";
import { SectionHeader } from "@/ui/SectionHeader";
import { Sheet } from "@/ui/Sheet";
import { StateCounts } from "@/ui/StateCounts";
import { StateLabel, StatusDot } from "@/ui/StatusDot";

import { SAMPLE_PNG_BLUE, SAMPLE_PNG_WARM } from "../fixtures/base";

function Note(props: ComponentProps<typeof SectionHeader>) {
  return (
    <div data-dev-note className="contents">
      <SectionHeader {...props} />
    </div>
  );
}

function Group({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-3 border-b border-border px-4 py-4">
      <h2 data-dev-note className="text-xs font-medium text-secondary">
        {title}
      </h2>
      {children}
    </section>
  );
}

const SAMPLE_MD = `# 登录超时排查总结

第一段中文说明。已经定位到连接池在高峰期未及时回收空闲连接，导致部分请求在 2 秒后触发超时。

第二段连续段落。调整了超时阈值与重试退避策略，并在本地和预发环境完成回归验证。

## 核心改动

### 服务端连接配置

- 将超时上限从 5 秒收紧到 2 秒
- 增加 \`timeoutMs\` 校验与空连接清理
- 补充单元与集成回归测试

1. 核对连接池指标
2. 运行完整验证套件

> 说明：仅对只读查询开启自动重试，写请求保持幂等请求号校验。

| 检查项 | 耗时 | 结果 | 说明 |
| --- | --- | --- | --- |
| 类型检查 | 2 秒 | 通过 | 无新增告警 |
| 单元测试 | 5 秒 | 通过 | 覆盖 564 条用例 |
| 端到端扫描 | 18 秒 | 通过 | 浅深双主题全尺寸检查 |

\`\`\`ts
export async function findSession(token: string) {
  return db.sessions.find(token, { timeoutMs: 2_000 });
}
\`\`\`

---

参考资料：[协议文档](https://example.com) · [危险脚本](javascript:alert(1))
`;

const LONG_OUTPUT = Array.from({ length: 16 }, (_, i) =>
  i === 15
    ? "Tests: 16 passed, 16 total"
    : `PASS src/session-${String(i + 1).padStart(2, "0")}.test.ts (${(i % 5) * 11 + 14} ms)`,
).join("\n");

const DIFF_CODE = `@@ -14,7 +14,9 @@
 export async function login(req: Request) {
-  const session = await db.sessions.find(req.token);
+  const session = await db.sessions.find(req.token, {
+    timeoutMs: 2_000,
+  });
   if (!session) throw new HttpError(401);`;

const SHEET_ITEMS = Array.from({ length: 12 }, (_, idx) => idx + 1);

/** Showcase of all 15 surface primitives in light and dark themes. */
export function SurfacesShowcase() {
  const [selectedCard, setSelectedCard] = useState<"waiting" | "openable">("openable");
  const [selectedRow, setSelectedRow] = useState("acme");
  const [sheetAuto, setSheetAuto] = useState(false);
  const [sheetStart, setSheetStart] = useState(false);
  const [confirmDanger, setConfirmDanger] = useState(false);
  const [confirmPrimary, setConfirmPrimary] = useState(false);
  const [lightbox, setLightbox] = useState(false);
  const [revealOpen, setRevealOpen] = useState(true);
  const [revealStep, setRevealStep] = useState(1);
  const [noticeErrorVisible, setNoticeErrorVisible] = useState(true);
  const [noticeStatus, setNoticeStatus] = useState("等待操作");

  return (
    <div className="min-h-dvh bg-bg text-text">
      <div className="mx-auto flex max-w-3xl flex-col pb-8">
        <Group title="SectionHeader：xs 最小高度、中文字重、计数与右侧控件对齐">
          <div className="flex flex-col gap-2 rounded-lg border border-border bg-surface p-3">
            <SectionHeader
              inset
              title="进行中的任务"
              count={4}
              trailing={
                <Button size="sm" variant="ghost">
                  全部展开
                </Button>
              }
            />
            <SectionHeader title="已归档会话" count={12} trailing="最近 7 天" />
          </div>
        </Group>

        <Group title="Tray + Card：托盘（rounded-tray 18）配卡片（rounded-lg 12、发丝边、顶边 1px 高光与轻阴影）">
          <Tray title="本机 · my-mac" trailing={<span className="tabular-nums">2 个项目工作中</span>}>
            <Card>
              <div className="flex flex-col gap-1">
                <p className="text-base font-medium text-text">托盘里的默认卡片</p>
                <p className="text-sm text-secondary">底是浅灰/深石托盘，内容是白卡片，靠细边、顶边高光与淡阴影浮起。</p>
              </div>
            </Card>
            <Card padding="sm">
              <p className="text-sm text-text">紧凑内边距卡片：用于内联信息块或表单容器。</p>
            </Card>
          </Tray>
          <div className="grid gap-3">
            <Card
              selected={selectedCard === "openable"}
              onOpen={() => setSelectedCard("openable")}
              label="打开修登录超时卡片"
              trailing={
                <Button size="sm" variant="outline" onClick={() => setSelectedCard("openable")}>
                  查看详情
                </Button>
              }
            >
              <div className="flex flex-col gap-1">
                <p className="text-base font-medium text-text">可点击卡片（悬停与按下高亮覆盖在实底上）</p>
                <p className="text-sm text-secondary">点击卡片任意空白打开，右侧操作按钮独立响应。</p>
              </div>
            </Card>
            <Card
              accent="waiting"
              selected={selectedCard === "waiting"}
              onOpen={() => setSelectedCard("waiting")}
              label="处理权限请求卡片"
              trailing={
                <div className="flex gap-2">
                  <Button size="sm" variant="ghost">
                    拒绝
                  </Button>
                  <Button size="sm" variant="secondary">
                    允许这一次
                  </Button>
                </div>
              }
            >
              <div className="flex flex-col gap-1">
                <p className="flex items-center gap-2 text-base font-medium text-text">
                  <Icons.PermissionIcon aria-hidden className="size-4 shrink-0 text-waiting-text" />
                  <span>要运行命令：清理过期索引</span>
                </p>
                <p className="text-sm text-secondary">
                  <StatusDot tone="waiting" /> 待回答 · acme-api · 2 分钟前
                </p>
              </div>
            </Card>
            <Card accent="waiting" padding="sm">
              <div className="flex flex-col gap-1">
                <p className="flex items-center gap-2 text-sm font-medium text-text">
                  <Icons.QuestionIcon aria-hidden className="size-4 shrink-0 text-waiting-text" />
                  <span>Leader 求助：是否合并两条历史迁移脚本？</span>
                </p>
                <p className="text-xs text-secondary">仅等待态（未选中）：柔和等待边框与浅红光环，同时保留图标与文字提示。</p>
              </div>
            </Card>
          </div>
        </Group>

        <Group title="ListRow（3.5 行结构）：固定前导槽、data-row-title 对齐与单一尾部控件">
          <div className="grid gap-4 md:grid-cols-2">
            <div className="flex flex-col rounded-lg border-hairline border-border bg-surface py-1">
              <Note title="固定 16 px 标记前导槽（无标记也占位，标题左缘对齐）" />
              <ul>
                <li>
                  <ListRow
                    leadingSlot="mark"
                    leading={<StatusDot tone="waiting" />}
                    title="修登录超时"
                    subtitle="待批准 · 允许运行测试"
                    time="刚刚"
                    chevron
                    selected={selectedRow === "acme"}
                    label="修登录超时，待批准"
                    onOpen={() => setSelectedRow("acme")}
                  />
                </li>
                <li>
                  <ListRow
                    leadingSlot="mark"
                    leading={<StatusDot tone="working" />}
                    title="结账骨架屏"
                    subtitle="工作中 · 正在跑单测"
                    time="2 分钟"
                    chevron
                    selected={selectedRow === "shop"}
                    label="结账骨架屏，工作中"
                    onOpen={() => setSelectedRow("shop")}
                  />
                </li>
                <li>
                  <ListRow
                    leadingSlot="mark"
                    title="同步冲突检测"
                    subtitle="空闲 · 无前导标记仍对齐"
                    time="18 分钟"
                    chevron
                    selected={selectedRow === "nested"}
                    label="同步冲突检测，空闲"
                    onOpen={() => setSelectedRow("nested")}
                  />
                </li>
              </ul>
            </div>

            <div className="flex flex-col gap-2">
              <Note inset title="带分割线的卡片（全宽铺满）" />
              <Card padding="none">
                <ul className="divide-y divide-border">
                  <li>
                    <ListRow
                      size="lg"
                      avatar={<ProjectAvatar project="acme-api" repoAvatar={SAMPLE_PNG_BLUE} />}
                      title="acme-api Keeper"
                      qualifier="my-mac"
                      subtitle={<StateLabel tone="working">2 个 Leader 工作中</StateLabel>}
                      detail="正在修登录超时，并检查连接池配置"
                      aside={<StateCounts waiting={1} working={2} fresh={0} />}
                      label="acme-api Keeper · my-mac"
                      onOpen={() => {}}
                    />
                  </li>
                  <li>
                    <ListRow
                      avatar={<SessionAvatar project="acme-api" agent="claude" model="claude-opus-5-5" emoji="🔧" persona={SAMPLE_PNG_WARM} />}
                      title="修登录超时"
                      subtitle="acme-api · Claude · 压测通过"
                      time="14:28"
                      tone="working"
                      label="修登录超时"
                      onOpen={() => {}}
                      trailing={
                        <Menu trigger={<IconButton icon={Icons.MoreIcon} label="修登录超时的更多操作" size="sm" noTooltip />}>
                          <MenuItem icon={Icons.RenameIcon}>改名字</MenuItem>
                          <MenuSeparator />
                          <MenuItem icon={Icons.EndSessionIcon} danger>
                            结束会话
                          </MenuItem>
                        </Menu>
                      }
                    />
                  </li>
                  <li>
                    <ListRow leadingSlot="avatar" title="其他会话 · 3 个会话" chevron label="其他会话，3 个会话" onOpen={() => {}} />
                  </li>
                </ul>
              </Card>
            </div>
          </div>
        </Group>

        <Group title="Sheet、ConfirmDialog 与 Lightbox：遮罩、标题栏、按钮与圆角图版">
          <div className="flex flex-wrap gap-2">
            <Button onClick={() => setSheetAuto(true)}>打开自适应面板</Button>
            <Button onClick={() => setSheetStart(true)}>打开左侧抽屉</Button>
            <Button variant="danger" onClick={() => setConfirmDanger(true)}>
              危险确认框
            </Button>
            <Button variant="secondary" onClick={() => setConfirmPrimary(true)}>
              主确认框
            </Button>
            <Button variant="secondary" onClick={() => setLightbox(true)}>
              预览大图
            </Button>
          </div>
          <Sheet open={sheetAuto} onOpenChange={setSheetAuto} title="任务与会话说明">
            <div className="flex flex-col gap-3">
              <p className="text-sm text-secondary">窄屏从底部滑出并带顶部抓手，宽屏从右侧滑入；仅正文区域可滚动。</p>
              {SHEET_ITEMS.map((num) => (
                <div key={`sheet-row-${num}`} className="rounded-md border border-border bg-surface p-3 text-sm text-text">
                  第 {num} 条记录：检查连接池回收时间并确认单测稳定。
                </div>
              ))}
            </div>
          </Sheet>
          <Sheet open={sheetStart} onOpenChange={setSheetStart} side="start" title="导航菜单">
            <ul className="-mx-4 flex flex-col">
              <li>
                <ListRow avatar={<ProjectAvatar project="acme-api" size="sm" />} title="acme-api" chevron label="打开项目 acme-api" onOpen={() => setSheetStart(false)} />
              </li>
              <li>
                <ListRow avatar={<ProjectAvatar project="web-shop" size="sm" />} title="web-shop" chevron label="打开项目 web-shop" onOpen={() => setSheetStart(false)} />
              </li>
            </ul>
          </Sheet>
          <ConfirmDialog
            open={confirmDanger}
            onOpenChange={setConfirmDanger}
            title="结束「修登录超时」？"
            description="agent 会立刻停下当前工作，对话记录仍会保留，之后可随时恢复。"
            confirmLabel="结束"
            onConfirm={() => {}}
          />
          <ConfirmDialog
            open={confirmPrimary}
            onOpenChange={setConfirmPrimary}
            title="重开会话换成 Opus 5.5？"
            description="会先退出当前进程，再带着新模型继续这段对话。"
            confirmLabel="重开"
            tone="primary"
            onConfirm={() => {}}
          />
          <Lightbox
            open={lightbox}
            onOpenChange={setLightbox}
            src={SAMPLE_PNG_BLUE}
            title="auth-audit.png"
            downloadName="auth-audit.png"
          />
        </Group>

        <Group title="Notice：中性卡片底色 + 语义图标、入场动效与轻量重连/关闭按钮">
          <div className="flex flex-col gap-2">
            {noticeErrorVisible ? (
              <Notice tone="error" onDismiss={() => setNoticeErrorVisible(false)}>
                没允许成：目标会话已经结束，请刷新后再查看。
              </Notice>
            ) : (
              <Button size="sm" variant="ghost" onClick={() => setNoticeErrorVisible(true)}>
                重新显示错误提示
              </Button>
            )}
            <Notice tone="error" onRetry={() => setNoticeStatus("已触发图标重试")} retryLabel="重试发送">
              没发出去：连不上 Firelink（{noticeStatus}）
            </Notice>
            <Notice tone="error" onRetry={() => setNoticeStatus("已触发文字重试")} retryText="继续等待">
              连接超时，请确认手机端的审批提示。
            </Notice>
            <Notice tone="warning" onOpen={() => setNoticeStatus("已点击整行提示")}>
              dev-box 离线，上面 2 个会话暂时无法操作
            </Notice>
            <Notice tone="info">下次定时唤醒：15:00</Notice>
            <Notice tone="progress">正在同步仓库账本…</Notice>
            <Notice tone="done">已保存 1 条沉淀</Notice>
          </div>
        </Group>

        <Group title="Disclosure 与 Reveal：quiet/row 外观、90° 旋转箭头与高度折叠过渡">
          <div className="flex flex-col gap-3">
            <Disclosure look="row" defaultOpen summary={<span>修登录超时 · 14:31–15:20</span>}>
              <div className="flex flex-col gap-2 pt-1 pl-4">
                <Disclosure look="quiet" defaultOpen summary={<span>查了 3 个文件 · 跑了 1 次测试</span>}>
                  <p className="py-1 pl-5 text-xs text-secondary">已完成全部断言验证，无剩余告警。</p>
                </Disclosure>
              </div>
            </Disclosure>
            <Card padding="none">
              <div className="flex items-center justify-between gap-2 px-4 py-2">
                <span className="text-sm text-text">原位展开区域（收起时保留最后内容，不闪空）</span>
                <div className="flex gap-1">
                  <Button size="sm" variant="ghost" onClick={() => setRevealStep((s) => s + 1)}>
                    切换内容
                  </Button>
                  <Button size="sm" variant="secondary" onClick={() => setRevealOpen((v) => !v)}>
                    {revealOpen ? "收起" : "展开"}
                  </Button>
                </div>
              </div>
              <Reveal open={revealOpen}>
                <div className="border-t border-border bg-surface-sunken px-4 py-3 text-sm text-secondary">
                  第 {revealStep} 步回答：允许运行 <code className="font-mono text-text">npm test</code> 并保留日志。
                </div>
              </Reveal>
            </Card>
          </div>
        </Group>

        <Group title="CodeBlock、Markdown 与 LazyMarkdown：正文字阶 text-md、代码块与表格滚动">
          <div className="flex flex-col gap-4">
            <CodeBlock
              kind="diff"
              caption="src/db/sessions.ts"
              label="src/db/sessions.ts 的改动"
              code={DIFF_CODE}
            />
            <CodeBlock
              tone="secondary"
              caption="npm test 输出"
              label="npm test 的输出"
              code={LONG_OUTPUT}
            />
            <div className="rounded-lg border border-border bg-surface p-4">
              <Markdown>{SAMPLE_MD}</Markdown>
            </div>
            <div className="rounded-lg border border-border bg-surface p-4">
              <Note inset title="LazyMarkdown 渲染示例" />
              <LazyMarkdown>{"支持按需加载 `Markdown` 文档，加载期间以相同 `text-md` 字阶展示纯文本，不发生高度跳动。"}</LazyMarkdown>
            </div>
          </div>
        </Group>

        <Group title="EmptyState 与 Avatars：图标衬底、圆角方形项目/会话头像与圆形 Fire Keeper 头像">
          <div className="grid gap-4">
            <div className="rounded-lg border border-border bg-surface">
              <EmptyState
                icon={Icons.AskKeeperIcon}
                title="还没有进行中的任务"
                detail="告诉 Fire Keeper 你的目标，它会帮你拆解并转交给对应项目的 Keeper。"
                action={<Button variant="primary">开一个 Fire Keeper</Button>}
              />
            </div>
            <div className="flex flex-wrap items-end gap-4 rounded-lg border border-border bg-surface p-4">
              <span className="flex flex-col items-center gap-1 text-xs text-secondary">
                <ProjectAvatar project="acme-api" repoAvatar={SAMPLE_PNG_BLUE} size="xs" />
                <span data-dev-note>xs</span>
              </span>
              <span className="flex flex-col items-center gap-1 text-xs text-secondary">
                <ProjectAvatar project="acme-api" repoAvatar={SAMPLE_PNG_BLUE} size="sm" />
                <span data-dev-note>sm</span>
              </span>
              <span className="flex flex-col items-center gap-1 text-xs text-secondary">
                <ProjectAvatar project="web-shop" size="md" />
                <span data-dev-note>md</span>
              </span>
              <span className="flex flex-col items-center gap-1 text-xs text-secondary">
                <ProjectAvatar project="notes" size="lg" />
                <span data-dev-note>lg</span>
              </span>
              <span className="flex flex-col items-center gap-1 text-xs text-secondary">
                <SessionAvatar project="acme-api" agent="claude" model="claude-opus-5-5" emoji="🧩" persona={SAMPLE_PNG_WARM} size="md" />
                会话
              </span>
              <span className="flex flex-col items-center gap-1 text-xs text-secondary">
                <SuperAgentAvatar size="md" />
                默认头像
              </span>
              <span className="flex flex-col items-center gap-1 text-xs text-secondary">
                <FireKeeperAvatar size="sm" avatar={null} />
                默认圆标
              </span>
              <span className="flex flex-col items-center gap-1 text-xs text-secondary">
                <FireKeeperAvatar size="lg" avatar={{ imageId: "demo", url: SAMPLE_PNG_WARM }} />
                自定义大图
              </span>
            </div>
          </div>
        </Group>
      </div>
    </div>
  );
}
