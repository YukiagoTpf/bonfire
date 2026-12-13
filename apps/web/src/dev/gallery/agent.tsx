import { useState, type ReactNode } from "react";

import {
  Activity,
  ApprovalCard,
  ApprovalReceipt,
  Changes,
  MachineChip,
  Rhythm,
  STATUS_MARK_LABEL,
  StatusMark,
  TaskList,
  TaskRing,
  TeamTree,
  ThinkingLine,
  ToolTrail,
  type ActivityItem,
  type StatusMarkState,
  type TeamTreeNode,
} from "@/ui/agent";
import { Button } from "@/ui/Button";
import { Card, Tray } from "@/ui/Card";
import { Composer } from "@/ui/Composer";
import { Pill } from "@/ui/Pill";

// Showcase for all agent components under `src/ui/agent/` (design-system 6).
// Developer notes carry `data-dev-note=""` so e2e/scan.spec.ts ignores them as UI copy.

function Page({ children }: { children: ReactNode }) {
  return <div className="min-h-dvh bg-bg text-text">{children}</div>;
}

function Shelf({ title, note, children }: { title: string; note?: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-3 border-b border-border px-4 py-5">
      <div data-dev-note="" className="flex flex-col gap-0.5">
        <h2 className="text-sm font-medium text-text">{title}</h2>
        {note ? <p className="text-xs text-secondary">{note}</p> : null}
      </div>
      <div className="grid grid-cols-1 items-start gap-4 md:grid-cols-2">{children}</div>
    </section>
  );
}

function DemoBox({ label, action, children }: { label: string; action?: ReactNode; children: ReactNode }) {
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <div className="flex items-center justify-between gap-2">
        <span data-dev-note="" className="text-xs font-medium text-tertiary">
          {label}
        </span>
        {action}
      </div>
      {children}
    </div>
  );
}

const DIFF_FILES = [
  {
    id: "f-token",
    path: "internal/auth/token.go",
    added: 34,
    removed: 9,
    defaultOpen: true,
    hunk: "@@ -78,6 +78,10 @@ func (s *Store) Refresh(ctx context.Context) error",
    lines: [
      { ln: "78", type: "ctx" as const, code: "func (s *Store) Refresh(ctx context.Context) error {" },
      { ln: "79", type: "del" as const, code: "  tok, err := s.client.Renew(ctx, s.current)" },
      { ln: "79", type: "add" as const, code: "  s.mu.Lock()" },
      { ln: "80", type: "add" as const, code: "  defer s.mu.Unlock()" },
      { ln: "81", type: "add" as const, code: "  tok, err := s.client.Renew(ctx, s.current)" },
      { ln: "82", type: "ctx" as const, code: "  if err != nil { return err }" },
    ],
  },
  {
    id: "f-test",
    path: "internal/auth/token_test.go",
    added: 48,
    removed: 0,
    hunk: "@@ -1,0 +1,48 @@ TestRefreshConcurrent",
    lines: [
      { ln: "12", type: "add" as const, code: "func TestRefreshConcurrent(t *testing.T) {" },
      { ln: "13", type: "add" as const, code: "  // 16 goroutines racing token refresh" },
      { ln: "14", type: "add" as const, code: "}" },
    ],
  },
  { id: "f-doc", path: "docs/auth.md", added: 6, removed: 2 },
];

/** 1. ToolTrail & Changes */
export function AgentWorkShowcase() {
  return (
    <Page>
      <Shelf
        title="工具调用轨迹（ToolTrail）"
        note="折成一行摘要；展开显示读/改/跑/搜行；出错行自动展开且日志限高 220 px 渐隐；末尾附文件增删胶囊。"
      >
        <DemoBox label="已完成（展开态 + 文件胶囊）">
          <ToolTrail
            summary="已处理 1 分 12 秒 · 4 次工具调用"
            defaultOpen
            rows={[
              {
                id: "r1",
                kind: "search",
                chip: "RefreshToken internal/auth",
                duration: "0.2 秒",
                detail:
                  "internal/auth/token.go:42  func (s *Store) Current()\ninternal/auth/token.go:78  func (s *Store) Refresh(ctx)",
              },
              {
                id: "r2",
                kind: "read",
                chip: "internal/auth/token.go",
                duration: "0.1 秒",
                detail: "读取 164 行 · 发现并发刷新缺少单飞锁保护",
              },
              {
                id: "r3",
                kind: "edit",
                chip: "internal/auth/token.go",
                duration: "0.3 秒",
                detail: "+ s.mu.Lock()\n+ defer s.mu.Unlock()\n+ return s.refreshLocked(ctx)",
              },
              {
                id: "r4",
                kind: "run",
                chip: "go test -race ./internal/auth",
                duration: "1.4 秒",
                detail: "PASS\nok  acme-api/internal/auth  1.42s",
              },
            ]}
            files={[
              { name: "auth.go", add: 34, del: 9 },
              { name: "auth_test.go", add: 48, del: 0 },
            ]}
            moreFiles={2}
          />
        </DemoBox>
        <DemoBox label="运行中 + 出错行自动展开（限高 220 px）">
          <ToolTrail
            summary="处理中 · 3 次工具调用"
            failedCount={1}
            defaultOpen
            rows={[
              { id: "l1", kind: "read", chip: "internal/session/holder.go", duration: "0.1 秒" },
              {
                id: "l2",
                kind: "run",
                chip: "go test -race ./internal/auth",
                status: "error",
                duration: "0.5 秒",
                detail: [
                  "=== RUN   TestRefreshConcurrent",
                  "WARNING: DATA RACE",
                  "Write at 0x00c00018a040 by goroutine 14:",
                  "  acme-api/internal/auth.(*Store).Refresh()",
                  "      /home/me/acme-api/internal/auth/token.go:84 +0x12c",
                  "--- FAIL: TestRefreshConcurrent (0.18s)",
                  "    token_test.go:58: expected 200, got 401 unauthorized",
                  "FAIL  acme-api/internal/auth  0.51s",
                  "goroutine 14 [running]:",
                  "testing.tRunner.func1.2(...)",
                  "internal/auth/token_test.go:44",
                ].join("\n"),
              },
              {
                id: "l3",
                kind: "run",
                chip: "go test -count=5 -race ./internal/auth",
                status: "running",
                duration: "4.2 秒",
              },
            ]}
          />
        </DemoBox>
      </Shelf>
      <Shelf
        title="文件改动与行内 Diff（Changes）"
        note="用于回合末尾与检视栏：展示增删行数，点文件行原地展开精简 diff 表。"
      >
        <DemoBox label="展开一个文件的行内 Diff">
          <Changes files={DIFF_FILES} />
        </DemoBox>
        <DemoBox label="默认折叠列表">
          <Changes files={DIFF_FILES.map((f) => ({ ...f, defaultOpen: false }))} />
        </DemoBox>
      </Shelf>
    </Page>
  );
}

const TREE_NODES: readonly TeamTreeNode[] = [
  {
    id: "k-acme",
    role: "keeper",
    title: "acme-api Keeper",
    status: "idle",
    elapsed: "2 分钟",
    defaultOpen: true,
    children: [
      {
        id: "l-auth",
        role: "leader",
        title: "修登录超时",
        status: "working",
        elapsed: "14 分钟",
        defaultOpen: true,
        children: [
          { id: "w-1", role: "worker", title: "补单飞锁与测试", status: "needs", elapsed: "3 分钟" },
          { id: "w-2", role: "worker", title: "跑并发回归", status: "error", elapsed: "1 分钟" },
        ],
      },
      {
        id: "l-mon",
        role: "leader",
        title: "补慢查询监控指标",
        status: "working",
        elapsed: "6 分钟",
        defaultOpen: false,
        children: [{ id: "w-3", role: "worker", title: "接监控埋点", status: "working", elapsed: "6 分钟" }],
      },
    ],
  },
];

const TREE_COMPLETED = [
  { id: "c1", title: "升级测试镜像", elapsed: "2 小时前" },
  { id: "c2", title: "修复重连后重复订阅", elapsed: "昨天" },
  { id: "c3", title: "清理旧配置字段", elapsed: "昨天" },
  { id: "c4", title: "补充 TLS 指纹单测", elapsed: "2 天前" },
];

/** 2. TaskRing, TaskList & TeamTree */
export function AgentTeamShowcase() {
  const [selectedFull, setSelectedFull] = useState("l-auth");
  const [selectedCompact, setSelectedCompact] = useState("l-auth");

  return (
    <Page>
      <Shelf
        title="任务进度环与步骤清单（TaskRing / TaskList）"
        note="在干活时使用余烬色；当前步骤带旋转编号环，已完成步骤用墨色对勾，可展开子项细节。"
      >
        <DemoBox label="独立进度环与进行中清单">
          <div className="flex flex-col gap-3">
            <Tray>
              <Card padding="sm">
                <div className="flex flex-wrap items-center gap-4">
                  <TaskRing done={3} total={5} active />
                  <TaskRing done={5} total={5} />
                  <TaskRing done={0} total={4} label="0/4 待开始" />
                </div>
              </Card>
            </Tray>
            <TaskList
              title="修登录超时 · 验收清单"
              items={[
                { id: "t1", step: 1, label: "复现并发竞态", status: "done", meta: "已完成" },
                {
                  id: "t2",
                  step: 2,
                  label: "补充刷新单飞锁",
                  status: "done",
                  meta: "2 个文件",
                  defaultOpen: true,
                  details: [
                    { label: "token.go", meta: "+34 −9" },
                    { label: "token_test.go", meta: "+48" },
                  ],
                },
                { id: "t3", step: 3, label: "跑 5 轮并发回归测试", status: "running", meta: "进行中" },
                { id: "t4", step: 4, label: "写入账本沉淀并提交证据", status: "pending", meta: "待执行" },
              ]}
            />
          </div>
        </DemoBox>
        <DemoBox label="含失败步骤的清单">
          <TaskList
            title="结账压测 · 验收清单"
            items={[
              { id: "e1", step: 1, label: "准备 1000 笔回放样本", status: "done", meta: "已完成" },
              {
                id: "e2",
                step: 2,
                label: "执行基准压测",
                status: "error",
                meta: "失败",
                defaultOpen: true,
                details: [{ label: "尾延迟超出阈值", meta: "重试中" }],
              },
              { id: "e3", step: 3, label: "导出对比报告", status: "pending", meta: "待执行" },
            ]}
          />
        </DemoBox>
      </Shelf>
      <Shelf
        title="团队层级树（TeamTree：完整 3 层与侧栏 2 层 compact）"
        note="完整态含 1 px 引导线与子级出错/待处理自动上报；侧栏 compact 态严格 2 层（Keeper + Leader），在 Leader 行显示 Worker 个数。"
      >
        <DemoBox label="完整态（3 层展开，子级状态上报）">
          <TeamTree
            nodes={TREE_NODES}
            selectedId={selectedFull}
            onSelect={setSelectedFull}
            completed={TREE_COMPLETED}
          />
        </DemoBox>
        <DemoBox label="侧栏 compact 态（2 层，Leader 行显 Worker 计数）">
          <TeamTree
            variant="compact"
            nodes={TREE_NODES}
            selectedId={selectedCompact}
            onSelect={setSelectedCompact}
            completed={TREE_COMPLETED}
          />
        </DemoBox>
      </Shelf>
    </Page>
  );
}

const INITIAL_ACTIVITY: readonly ActivityItem[] = [
  {
    id: "act-1",
    actor: "压测节点",
    action: "跑了",
    target: "go test -race ./internal/auth",
    mono: true,
    suffix: "· 失败",
    tone: "error",
    time: "刚刚",
  },
  {
    id: "act-2",
    actor: "修复节点",
    action: "等待批准运行",
    target: "npm run bench:login",
    mono: true,
    tone: "needs",
    time: "1 分钟前",
  },
  {
    id: "act-3",
    actor: "Leader",
    action: "改了",
    target: "internal/auth/token.go",
    mono: true,
    suffix: "+34 −9",
    tone: "working",
    time: "3 分钟前",
  },
  {
    id: "act-4",
    actor: "Keeper",
    action: "派了 Leader 处理",
    target: "修登录超时",
    tone: "neutral",
    time: "14 分钟前",
  },
];

/** 3. Activity & Rhythm */
export function AgentActivityShowcase() {
  const [liveItems, setLiveItems] = useState<readonly ActivityItem[]>(INITIAL_ACTIVITY);
  const [seq, setSeq] = useState(5);

  const pushLive = () => {
    const id = `act-${seq}`;
    setSeq((n) => n + 1);
    setLiveItems((prev) => [
      {
        id,
        actor: "Leader",
        action: "通过了",
        target: "go test -count=5 ./internal/auth",
        mono: true,
        tone: "working",
        time: "刚刚",
        live: true,
      },
      ...prev.slice(0, 5),
    ]);
  };

  return (
    <Page>
      <Shelf
        title="团队动态时间线（Activity）"
        note="谁、做了什么、对象、时间；最新在上，新的一条以 motion-appear 轻柔浮入。"
      >
        <DemoBox
          label="实时动态流"
          action={
            <Button size="sm" variant="outline" onClick={pushLive}>
              模拟新动态
            </Button>
          }
        >
          <Activity title="acme-api 实时动态" items={liveItems} />
        </DemoBox>
        <DemoBox label="安静项目的历史流水">
          <Activity
            title="web-shop 最近流水"
            items={[
              { id: "c1", actor: "Leader", action: "完成了", target: "结账接口并发限流", time: "2 小时前" },
              { id: "c2", actor: "Keeper", action: "写入账本沉淀", target: "连接池超时约定", time: "昨天" },
            ]}
          />
        </DemoBox>
      </Shelf>
      <Shelf
        title="活动节奏条（Rhythm：sm 与 lg）"
        note="近 10 分钟按思考/读/跑/改分四档高度；进行中尾巴用余烬色，失败用红色；悬停读单步说明。"
      >
        <DemoBox label="紧凑款（sm：列表行与项目行）">
          <Tray>
            <Card padding="sm">
              <div className="flex flex-col gap-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="text-sm font-medium text-text">修登录超时</span>
                  <Rhythm
                    caption="进行中"
                    bars={[
                      { kind: "think", label: "梳理链路" },
                      { kind: "read", label: "读 token.go" },
                      { kind: "read", label: "读 holder.go" },
                      { kind: "edit", label: "补单飞锁" },
                      { kind: "run", label: "跑竞态测试", live: true },
                    ]}
                  />
                </div>
                <div className="flex flex-wrap items-center justify-between gap-2 border-t-hairline border-border pt-3">
                  <span className="text-sm font-medium text-text">结账压测（含失败）</span>
                  <Rhythm
                    caption="含失败步骤"
                    bars={[
                      { kind: "read", label: "读样本" },
                      { kind: "run", label: "首轮压测" },
                      { kind: "error", label: "超时失败" },
                      { kind: "edit", label: "调优超时" },
                      { kind: "run", label: "重试中", live: true },
                    ]}
                  />
                </div>
              </div>
            </Card>
          </Tray>
        </DemoBox>
        <DemoBox label="大号款（lg：桌面本机总览卡）">
          <Tray>
            <Card padding="sm">
              <div className="flex flex-col gap-3">
                <span className="text-sm font-medium text-text">acme-api · 桌面本机总览</span>
                <Rhythm
                  size="lg"
                  caption="近 10 分钟 · 14 步"
                  bars={[
                    { kind: "think", label: "分析日志" },
                    { kind: "read", label: "读路由配置" },
                    { kind: "read", label: "读令牌存储" },
                    { kind: "think", label: "制定方案" },
                    { kind: "edit", label: "修改 token.go" },
                    { kind: "edit", label: "补充单测" },
                    { kind: "run", label: "运行单测" },
                    { kind: "error", label: "竞态失败" },
                    { kind: "edit", label: "收紧锁范围" },
                    { kind: "run", label: "复跑竞态测试" },
                    { kind: "read", label: "核对 diff" },
                    { kind: "run", label: "跑完整校验", live: true },
                  ]}
                />
              </div>
            </Card>
          </Tray>
        </DemoBox>
      </Shelf>
    </Page>
  );
}

/** 4. ApprovalCard (all 4 variants + resolved receipt) */
export function AgentDecisionsShowcase() {
  const [permKey, setPermKey] = useState(0);
  const [destKey, setDestKey] = useState(0);
  const [qKey, setQKey] = useState(0);
  const [errKey, setErrKey] = useState(0);

  return (
    <Page>
      <Shelf
        title="审批卡、破坏性确认、提问卡与出错卡（ApprovalCard）"
        note="卡片区所有按钮均为浅色；点操作后锁住显示对勾并停留 900 ms，随后收成单行回执。"
      >
        <DemoBox
          label="权限审批（含范围菜单）"
          action={
            <Button size="sm" variant="ghost" onClick={() => setPermKey((k) => k + 1)}>
              重置
            </Button>
          }
        >
          <ApprovalCard
            key={permKey}
            variant="permission"
            title="允许运行命令"
            subtitle="acme-api · 修登录超时"
            command="npm run bench:login"
            onHandBack={() => undefined}
          />
        </DemoBox>
        <DemoBox
          label="破坏性命令（无一键放行、无范围菜单）"
          action={
            <Button size="sm" variant="ghost" onClick={() => setDestKey((k) => k + 1)}>
              重置
            </Button>
          }
        >
          <ApprovalCard
            key={destKey}
            variant="destructive"
            title="「清理测试数据」申请运行命令"
            subtitle="web-shop · 清理测试数据"
            command="psql -c 'DROP SCHEMA staging CASCADE'"
            reason="会清空本地测试库"
            onAllow={() => undefined}
            onDeny={() => undefined}
            onHandBack={() => undefined}
          />
        </DemoBox>
        <DemoBox
          label="多题提问卡（分页圆点 + 自己写）"
          action={
            <Button size="sm" variant="ghost" onClick={() => setQKey((k) => k + 1)}>
              重置
            </Button>
          }
        >
          <ApprovalCard
            key={qKey}
            variant="question"
            questions={[
              {
                id: "q1",
                title: "并发刷新的锁策略选哪种？",
                options: [
                  { id: "sf", label: "合并并发刷新，复用结果", recommended: true },
                  { id: "mutex", label: "互斥串行刷新" },
                ],
              },
              {
                id: "q2",
                title: "重试超时上限设多少？",
                options: [
                  { id: "5s", label: "5 秒", recommended: true },
                  { id: "15s", label: "15 秒" },
                ],
              },
            ]}
          />
        </DemoBox>
        <DemoBox
          label="出错卡（红三角，浅色操作按钮）"
          action={
            <Button size="sm" variant="ghost" onClick={() => setErrKey((k) => k + 1)}>
              重置
            </Button>
          }
        >
          <ApprovalCard
            key={errKey}
            variant="error"
            title="回归测试 Worker 出错"
            subtitle="acme-api · 修登录超时"
            command="go test -race ./internal/auth"
            outputPreview={"WARNING: DATA RACE\n--- FAIL: TestRefreshConcurrent (0.18s)"}
            onInspect={() => undefined}
            onRetry={() => undefined}
          />
        </DemoBox>
      </Shelf>
      <section className="flex flex-col gap-3 px-4 py-5">
        <span data-dev-note="" className="text-xs font-medium text-tertiary">
          已处理单行回执（ApprovalReceipt）
        </span>
        <div className="flex max-w-xl flex-col gap-1.5">
          <ApprovalReceipt text="已允许这一次：npm run bench:login" time="14:32" />
          <ApprovalReceipt text="已拒绝：psql -c 'DROP SCHEMA staging CASCADE'" time="14:33" />
          <ApprovalReceipt text="已批准计划" time="14:34" />
          <ApprovalReceipt text="已交给电脑处理" time="14:35" />
        </div>
      </section>
    </Page>
  );
}

const STAGES = ["正在分析上下文", "定位并发刷新竞态", "准备补丁与回归用例", "核对测试结果"] as const;
const ALL_STATUSES: readonly StatusMarkState[] = [
  "needs",
  "error",
  "working",
  "unread",
  "done",
  "online",
  "offline",
  "idle",
];

/** 5. ThinkingLine, Composer Hearth Filament, StatusMark & MachineChip */
export function AgentLiveShowcase() {
  const [stageIdx, setStageIdx] = useState(0);
  const [workDraft, setWorkDraft] = useState("");
  const [needsDraft, setNeedsDraft] = useState("");
  const [idleDraft, setIdleDraft] = useState("");

  return (
    <Page>
      <Shelf
        title="思考行（ThinkingLine）"
        note="运行态复用 OrbitSpinner（含余烬核心）与无抖动滚轮文案；落定态显示「思考了 N 秒」并可展开思考轨迹。"
      >
        <DemoBox
          label="实时思考态"
          action={
            <Button
              size="sm"
              variant="outline"
              onClick={() => setStageIdx((i) => (i + 1) % STAGES.length)}
            >
              切换阶段文案
            </Button>
          }
        >
          <Tray>
            <Card padding="sm">
              <ThinkingLine state="live" stage={STAGES[stageIdx]!} />
            </Card>
          </Tray>
        </DemoBox>
        <DemoBox label="落定态（点击展开思考轨迹）">
          <Tray>
            <Card padding="sm">
              <ThinkingLine
                state="settled"
                seconds={12}
                defaultOpen
                trace={[
                  "1. 排查并发请求触发重复刷新的路径",
                  "2. 在刷新入口增加单飞锁，避免并发覆盖有效令牌",
                  "3. 补充 16 并发竞态单测验证无数据竞争",
                ]}
              />
            </Card>
          </Tray>
        </DemoBox>
      </Shelf>
      <Shelf
        title="输入框与火塘灯丝（Composer + HearthFilament）"
        note="工作中顶缘燃起余烬呼吸灯丝（空框显示停止）；待处理时顶缘常亮红线（不动）；空闲淡出。"
      >
        <DemoBox label="工作中（余烬呼吸灯丝 + 空框停止键）">
          <Composer
            value={workDraft}
            onChange={setWorkDraft}
            onSend={() => undefined}
            onInterrupt={() => undefined}
            working
            placeholder="忙时默认等这轮结束发送…"
          />
        </DemoBox>
        <DemoBox label="待处理（常亮红线）与桌面空闲态">
          <div className="flex flex-col gap-3">
            <Composer
              value={needsDraft}
              onChange={setNeedsDraft}
              onSend={() => undefined}
              needs
              placeholder="先回答上方卡片，或补充一句…"
            />
            <Composer
              value={idleDraft}
              onChange={setIdleDraft}
              onSend={() => undefined}
              placeholder="发消息"
              toolbar={<Pill label="模型">Opus 5.5 · high</Pill>}
            />
          </div>
        </DemoBox>
      </Shelf>
      <Shelf
        title="状态标记与电脑胶囊（StatusMark / MachineChip）"
        note="16×16 固定图标槽，换状态文字不跳；颜色只表达状态，绝不装饰。"
      >
        <DemoBox label="全套状态标记（16×16 固定槽）">
          <Tray>
            <Card padding="sm">
              <div className="flex flex-wrap items-center gap-2">
                {ALL_STATUSES.map((st) => (
                  <span
                    key={st}
                    className="inline-flex items-center gap-1.5 rounded-md border-hairline border-border bg-surface px-2 py-1 text-xs text-text shadow-xs"
                  >
                    <StatusMark state={st} />
                    <span>{STATUS_MARK_LABEL[st]}</span>
                  </span>
                ))}
              </div>
            </Card>
          </Tray>
        </DemoBox>
        <DemoBox label="电脑状态胶囊（在线工作中 / 在线空闲 / 离线）">
          <Tray>
            <Card padding="sm">
              <div className="flex flex-wrap items-center gap-2">
                <MachineChip name="my-mac" online running={2} onClick={() => undefined} />
                <MachineChip name="dev-box" online running={0} />
                <MachineChip name="build-box" online={false} />
              </div>
            </Card>
          </Tray>
        </DemoBox>
      </Shelf>
    </Page>
  );
}
