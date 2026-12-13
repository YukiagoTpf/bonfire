import { useState } from "react";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { IInspector } from "@/screens/main/layoutI/Inspector";
import { BackgroundTaskHistory } from "@/screens/session/BackgroundHistory";
import { BackgroundTasks } from "@/screens/session/SessionParts";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { SectionHeader } from "@/ui/SectionHeader";

export function BackgroundTasksShowcase() {
  const [transport] = useState(() => new FakeTransport(SCENARIOS.default));
  const [lingerFinished, setLingerFinished] = useState(false);

  const snapshot = transport.getSnapshot();
  const leader = snapshot.sessions.find((s) => s.id === "claude:l-login")!;
  const keeper = snapshot.sessions.find((s) => s.id === "claude:k-acme")!;
  const leaderBaseTasks = snapshot.details["claude:l-login"]?.background ?? [];
  const keeperTasks = snapshot.details["claude:k-acme"]?.background ?? [];

  const barTasks = lingerFinished
    ? leaderBaseTasks.map((t) =>
        t.id === "bg-1"
          ? { ...t, state: "completed" as const, endedAt: snapshot.now, summary: "全量测试 248 个全部通过（exit code 0）" }
          : t,
      )
    : leaderBaseTasks;

  return (
    <TransportProvider transport={transport}>
      <div className="min-h-dvh bg-bg p-4 text-text">
        <div className="mx-auto flex max-w-4xl flex-col gap-6">
          <section className="flex flex-col gap-2">
            <div data-dev-note className="contents">
              <SectionHeader
                title="1. 时间线控制条：有任务工作中（点击按钮可演练 5 秒停留与悬停保活）"
                inset
                trailing={
                  <Button size="sm" variant="secondary" onClick={() => setLingerFinished((v) => !v)}>
                    {lingerFinished ? "切回工作中" : "模拟最后 1 个完成"}
                  </Button>
                }
              />
            </div>
            <Card padding="md" elevated={false}>
              <BackgroundTasks session={leader} tasks={barTasks} onError={() => {}} />
            </Card>
          </section>

          <section className="flex flex-col gap-2">
            <div data-dev-note className="contents">
              <SectionHeader title="2. 时间线控制条：仅有已结束任务（0 个工作中 → 不占位，彻底隐藏）" inset />
            </div>
            <Card padding="md" elevated={false}>
              <div className="flex flex-col gap-2">
                <BackgroundTasks session={keeper} tasks={keeperTasks} onError={() => {}} />
                <p data-dev-note className="text-xs text-tertiary">
                  上方 Keeper 会话已有 4 个已结束后台任务但 0 个工作中，控制条返回空节点。
                </p>
              </div>
            </Card>
          </section>

          <div className="grid grid-cols-1 gap-6 md:grid-cols-2">
            <section className="flex flex-col gap-2">
              <div data-dev-note className="contents">
                <SectionHeader title="3. 布局 I 检视栏（底部停靠 · 默认收起 · 上限 45%）" inset />
              </div>
              <div className="flex h-120 max-w-full justify-center overflow-hidden rounded-lg border border-border bg-surface-sunken">
                <IInspector session={leader} onOpen={() => {}} onClose={() => {}} />
              </div>
            </section>

            <section className="flex flex-col gap-2">
              <div data-dev-note className="contents">
                <SectionHeader title="4. 布局 H 手机检视抽屉内容（运行中置顶 + 最近 20 条）" inset />
              </div>
              <div className="rounded-xl border border-border bg-surface-raised p-4 shadow-dialog">
                <BackgroundTaskHistory session={leader} tasks={leaderBaseTasks} inset />
              </div>
            </section>
          </div>
        </div>
      </div>
    </TransportProvider>
  );
}
