import { useState, type ReactNode } from "react";

import type { LeaderCardData, WaitingCardData } from "@/model/cards";
import { LeaderCard } from "@/screens/cards/LeaderCard";
import { WaitingCard } from "@/screens/cards/WaitingCard";
import { SectionHeader } from "@/ui/SectionHeader";

// The cards a Keeper's conversation shows inline, on their own, fed plain data: no hub, no
// transport. Each state of each card, including long words.

const LONG_ZH = "把整个结账流程从旧的多页表单迁到单页，同时保留旧地址的跳转、埋点和所有 A/B 实验的分流逻辑";
const LONG_EN = "Migrate the entire checkout flow from the legacy multi-page form to a single page";

const slow = () => new Promise<void>((resolve) => setTimeout(resolve, 800));
const fails = () => new Promise<void>((_, reject) => setTimeout(() => reject(new Error("连不上 Firelink，再点一次")), 800));
const noop = () => {};

function Shelf({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-3">
      {/* A note to the developer: the scan (e2e/) does not read it as words the user sees. */}
      <div data-dev-note className="contents">
        <SectionHeader title={title} />
      </div>
      <div className="flex flex-col gap-3 px-4">{children}</div>
    </section>
  );
}

// Times are written out: the gallery is a still picture (cards take running times as { since, now }).
const leaders: LeaderCardData[] = [
  { emoji: "🚨", title: "修登录超时", now: "压测通过，等 Worker 补完回归测试", state: { tone: "working", text: "工作中", time: { text: "25 分钟" } } },
  { emoji: "📖", title: "整理 11 月读书清单", now: "列好 12 本，按主题分了 4 组", state: { tone: "new", text: "新进展", time: { text: "14:05" } } },
  { emoji: "🎟️", title: "理清优惠券叠加规则", now: "结果：规则写进了文档，补了 6 个测试", state: { tone: "offline", text: "熄火", time: { text: "14:25" } } },
  { emoji: "🛒", title: LONG_ZH, now: LONG_EN, state: { tone: "working", text: "工作中", time: { text: "2 小时" } } },
];

const waiting: WaitingCardData[] = [
  { emoji: "🗂️", title: "给 sessions 表加索引", ask: "要运行", code: "psql \"$STAGING_URL\" -c 'CREATE INDEX CONCURRENTLY idx_sessions_token ON sessions (token)'", meta: { text: "acme-api", time: { text: "6 分钟前" } }, files: [], answer: { kind: "allow" } },
  { emoji: "📝", title: "改登录页文案", ask: "要改", code: "src/…/login/LoginForm.tsx", meta: { text: "web-shop", detail: "其他会话", time: { text: "2 分钟前" } }, files: [], answer: { kind: "allow" } },
  { title: "web-shop Keeper", ask: "满减和折扣券能不能叠加？", meta: { text: "web-shop", detail: "来自 Leader 理清优惠券叠加规则", time: { text: "5 分钟前" } }, files: [{ name: "coupon-rules.md", kind: "file" }], answer: { kind: "choose", choices: [{ label: "能叠加" }, { label: "只用力度大的那张" }] } },
  { emoji: "🧩", title: "重写限流中间件", ask: "计划写好了，批准吗？", meta: { text: "acme-api", detail: "其他会话", time: { text: "9 分钟前" } }, files: [], answer: { kind: "open", label: "看计划" } },
  { emoji: "⏱️", title: LONG_EN, ask: `Leader 求助：${LONG_ZH}`, meta: { tone: "waiting", text: "待回答", time: { text: "4 分钟前" } }, files: [{ name: "ci-timing.png", kind: "image" }, { name: "ci.yml", kind: "file" }], answer: { kind: "choose", choices: [{ label: "自建 S3", recommended: true }, { label: "GitHub Actions cache" }] } },
];

export function HomeCardsShowcase() {
  const [selected, setSelected] = useState("");
  return (
    <div className="min-h-dvh bg-bg pb-10 text-text">
      <div className="mx-auto flex max-w-md flex-col gap-4">
        <Shelf title="LeaderCard：三行都在；「● 工作中 · 25 分钟」，不数 Worker，时间不截；熄火写结果">
          {leaders.map((l) => (
            <LeaderCard key={l.title} data={l} selected={selected === l.title} onOpen={() => setSelected(l.title)} />
          ))}
        </Shelf>
        <Shelf title="WaitingCard：要运行的命令（等宽）/ 要改的文件（截中间）/ 回答（菜单，推荐在前）/ 看计划 / 带附件、在 Agents 页以外（带状态点）">
          {waiting.map((w) => (
            <WaitingCard key={w.title} data={w} selected={selected === w.title} onOpen={() => setSelected(w.title)} onAnswer={slow} />
          ))}
        </Shelf>
        <Shelf title="答完（5.11）：成功时按钮换成对勾、问题那行换成「已允许这一次：…」（和会话页同一种写法）；失败时卡不动，原因在卡下面">
          <WaitingCard
            data={{ emoji: "🗂️", title: "给 sessions 表加索引", ask: "要运行", code: "psql -c 'CREATE INDEX CONCURRENTLY …'", subject: "psql -c 'CREATE INDEX CONCURRENTLY …'", meta: { text: "acme-api", time: { text: "6 分钟前" } }, files: [], answer: { kind: "allow" } }}
            onOpen={noop}
            onAnswer={slow}
          />
          <WaitingCard
            data={{ emoji: "🧪", title: "跑一次全量回归", ask: "要运行", code: "npm run test:all", subject: "npm run test:all", meta: { text: "acme-api", time: { text: "1 分钟前" } }, files: [], answer: { kind: "allow" } }}
            onOpen={noop}
            onAnswer={fails}
          />
        </Shelf>
      </div>
    </div>
  );
}
