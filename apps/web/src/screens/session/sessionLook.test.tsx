import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { Composer } from "@/ui/Composer";
import { AttachmentStrip } from "@/ui/ComposerAttachments";
import { SessionPane, WorkerPane } from "../main/layoutI/Panes";
import { PinnedAsk } from "../main/layoutI/PinnedAsk";

import { ChatTimeline } from "./ChatTimeline";
import { ScrollToBottomButton } from "./EarlierTurns";
import { InteractionCard } from "./InteractionCard";
import { BackgroundTasks, QueuedList } from "./SessionParts";
import { SessionView } from "./SessionView";
import { Timeline } from "./Timeline";
import { ProcessSteps, WorkflowProgress } from "./ToolCalls";

describe("Session screens restyling", () => {
  it("renders Timeline with gap-6 turns, gap-3 turn body, bubble-out user prompt + hover copy, and muted interrupted line", () => {
    const snap = SCENARIOS.default.snapshot();
    const transport = new FakeTransport(SCENARIOS.default);
    const detail = snap.details["grok:s-research"];
    if (!detail) throw new Error("missing grok:s-research detail");

    const timelineProps = { turns: detail.turns, role: "solo" as const, live: false, now: snap.now, onRespond: async () => {} };
    const html = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <Timeline {...timelineProps} />
      </TransportProvider>,
    );
    expect(html).toContain("gap-6");
    expect(html).toContain("gap-4");
    expect(html).toContain("rounded-bubble");
    expect(html).toContain("bg-bubble-out");
    expect(html).toContain("text-md");
    expect(html).toContain('aria-label="复制消息"');
    expect(html).toContain("text-tertiary");
    expect(html).toContain("已中断");
  });

  it("renders ChatTimeline with bubbleless assistant prose, neutral user bubbles, text-md prose, and tertiary centred time separators", () => {
    const snap = SCENARIOS.default.snapshot();
    const transport = new FakeTransport(SCENARIOS.default);
    const detail = snap.details["claude:super"];
    if (!detail) throw new Error("missing claude:super detail");

    const html = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <LiveRegionProvider>
          <ChatTimeline turns={detail.turns} live={false} now={snap.now} onRespond={async () => {}} />
        </LiveRegionProvider>
      </TransportProvider>,
    );
    expect(html).not.toContain("bg-bubble-in");
    expect(html).toContain("bg-bubble-out");
    expect(html).toContain("rounded-bubble");
    expect(html).toContain("text-md");
    expect(html).toContain("text-center text-xs text-tertiary");
    expect(html).toContain("已处理");
  });

  it("renders ToolCalls with 24 px hover rows, batch rail, streaming run-box, diff tabular-nums, and Card sm WorkflowProgress without strike-through", () => {
    const transport = new FakeTransport(SCENARIOS.default);
    const stepsHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <ProcessSteps
          blocks={[
            {
              id: "t-1",
              kind: "tools",
              calls: [
                { id: "r-1", kind: "read", summary: "src/a.ts" },
                { id: "r-2", kind: "read", summary: "src/b.ts" },
                { id: "s-1", kind: "search", summary: "login" },
                { id: "c-1", kind: "edit", summary: "src/login.ts", added: 12, removed: 3, startedAt: 0, endedAt: 1200 },
                { id: "c-2", kind: "run", summary: "npm test", failed: true },
                { id: "c-3", kind: "run", summary: "npm run lint", running: true, output: "checking...", startedAt: 0 },
              ],
            },
          ]}
        />
      </TransportProvider>,
    );
    expect(stepsHtml).toContain("查看了 2 个文件，搜索 1 次");
    expect(stepsHtml).toContain("border-l border-border");
    expect(stepsHtml).toContain("min-h-ctl-xs");
    expect(stepsHtml).toContain("rounded-sm");
    expect(stepsHtml).toContain("hover:bg-hover");
    expect(stepsHtml).toContain("text-diff-added");
    expect(stepsHtml).toContain("text-diff-removed");
    expect(stepsHtml).toContain("出错");
    expect(stepsHtml).toContain("bg-surface-sunken");
    expect(stepsHtml).toContain("max-h-60");
    expect(stepsHtml).toContain("checking...");

    const wfHtml = renderToStaticMarkup(
      <WorkflowProgress
        name="慢查询巡检"
        steps={[
          { label: "auth 服务", state: "done" },
          { label: "billing 服务", state: "running" },
        ]}
      />,
    );
    expect(wfHtml).toContain("data-card");
    expect(wfHtml).toContain("text-sm");
    expect(wfHtml).not.toContain("line-through");
  });

  it("folds finished turns in Timeline with a Changes card, keeps running turn unfolded with activity shimmer, and keeps pending/error outside", () => {
    const snap = SCENARIOS.default.snapshot();
    const transport = new FakeTransport(SCENARIOS.default);
    const detail = snap.details["claude:l-login"];
    if (!detail) throw new Error("missing claude:l-login");

    const leaderProps = { turns: detail.turns, role: "leader" as const, live: true, now: snap.now, onRespond: async () => {} };
    const html = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <LiveRegionProvider>
          <Timeline {...leaderProps} />
        </LiveRegionProvider>
      </TransportProvider>,
    );
    expect(html).toContain("已处理");
    expect(html).toContain("改了 2 个文件");
    expect(html).toContain("src/db/sessions.ts");
    expect(html).toContain("test/login-timeout.test.ts");
    expect(html).toContain("motion-shimmer");

    const customProps = {
      turns: [
        {
          id: "turn-many",
          cause: "you" as const,
          prompt: "改四个文件",
          startedAt: 0,
          endedAt: 10_000,
          state: "done" as const,
          blocks: [
            {
              kind: "tools" as const,
              id: "t-many",
              calls: [
                { id: "e1", kind: "edit" as const, summary: "a.ts", added: 1, removed: 0 },
                { id: "e2", kind: "edit" as const, summary: "b.ts", added: 2, removed: 0 },
                { id: "e3", kind: "edit" as const, summary: "c.ts", added: 3, removed: 0 },
                { id: "e4", kind: "edit" as const, summary: "d.ts", added: 4, removed: 0 },
              ],
            },
            { kind: "notice" as const, id: "n-err", tone: "error" as const, text: "模型 API 出错" },
            {
              kind: "interaction" as const,
              id: "ix-p",
              interaction: { kind: "permission" as const, id: "p-1", tool: "shell", summary: "rm -rf tmp", scopes: ["once" as const], state: "pending" as const },
            },
          ],
        },
      ],
      role: "solo" as const,
      live: false,
      now: snap.now,
      onRespond: async () => {},
    };
    const customHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <LiveRegionProvider>
          <Timeline {...customProps} />
        </LiveRegionProvider>
      </TransportProvider>,
    );
    expect(customHtml).toContain("改了 4 个文件");
    expect(customHtml).toContain("还有 1 个");
    expect(customHtml).toContain("模型 API 出错");
    expect(customHtml).toContain('data-pending-card="permission"');
    expect(customHtml).toContain("rm -rf tmp");
  });

  it("renders BackgroundTasks compact rows without grey box and QueuedList soft muted rounded-bubble without dashed outline", () => {
    const snap = SCENARIOS.default.snapshot();
    const transport = new FakeTransport(SCENARIOS.default);
    const session = snap.sessions.find((s) => s.id === "claude:l-login");
    const detail = snap.details["claude:l-login"];
    if (!session || !detail) throw new Error("missing claude:l-login");

    const bgHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <BackgroundTasks session={session} tasks={detail.background} onError={() => {}} />
      </TransportProvider>,
    );
    expect(bgHtml).not.toContain("bg-surface-sunken");
    expect(bgHtml).toContain("group-hover/bg:opacity-100");
    expect(bgHtml).toContain("停止后台任务");

    const qHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <QueuedList session={session} queued={detail.queued} onError={() => {}} />
      </TransportProvider>,
    );
    expect(qHtml).toContain("rounded-bubble");
    expect(qHtml).not.toContain("border-dashed");
    expect(qHtml).toContain("bg-bubble-out/65");
    expect(qHtml).toContain("text-tertiary");
    expect(qHtml).toContain("group-hover/queued:opacity-100");
  });

  it("renders neutral InteractionCard with a single waiting dot cue and no red card border", () => {
    const html = renderToStaticMarkup(
      <LiveRegionProvider>
        <InteractionCard
          interaction={{ kind: "permission", id: "p-1", tool: "shell", summary: "npm test", scopes: ["once"], state: "pending" }}
          onRespond={async () => {}}
        />
      </LiveRegionProvider>,
    );
    expect(html).not.toContain("border-waiting");
    expect(html).not.toContain("ring-waiting");
    expect(html).toContain("bg-waiting");
    expect(html).toContain("要你回答");
    expect(html).toContain("text-base font-medium");
    expect(html).toContain("$ ");
    expect(html).toContain("npm test");

    const editHtml = renderToStaticMarkup(
      <LiveRegionProvider>
        <InteractionCard
          interaction={{ kind: "permission", id: "p-2", tool: "edit", summary: "src/app.ts", scopes: ["once"], state: "pending" }}
          onRespond={async () => {}}
        />
      </LiveRegionProvider>,
    );
    expect(editHtml).toContain("要改文件");
    expect(editHtml).toContain("src/app.ts");
    expect(editHtml).toContain('aria-label="复制要改的文件"');
  });

  it("renders floating ScrollToBottomButton with smooth enter/exit state and inert hidden wrapper", () => {
    const hidden = renderToStaticMarkup(<ScrollToBottomButton visible={false} onClick={() => {}} />);
    expect(hidden).toContain('aria-hidden="true"');
    expect(hidden).toContain("inert");
    expect(hidden).toContain("invisible");
    expect(hidden).toContain("opacity-0");

    const shown = renderToStaticMarkup(<ScrollToBottomButton visible onClick={() => {}} />);
    expect(shown).toContain('aria-label="到最新"');
    expect(shown).toContain("visible");
    expect(shown).toContain("opacity-100");
    expect(shown).toContain("rounded-full");
    expect(shown).toContain("shadow-popover");
  });

  it("uses a soft fade above the session composer instead of a double-edge hairline, keeps outer focus ring on attachment thumbs, and avoids redundant PinnedAsk outer headers", () => {
    const transport = new FakeTransport(SCENARIOS.default);
    const chatHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <LiveRegionProvider>
          <SessionView sessionId="claude:super" chat header={false} />
        </LiveRegionProvider>
      </TransportProvider>,
    );
    expect(chatHtml).toContain("bg-linear-to-t from-bg to-transparent");
    expect(chatHtml).not.toContain("relative border-t border-border bg-bg");

    const stripHtml = renderToStaticMarkup(
      <AttachmentStrip
        attachments={[{ id: "a1", name: "shot.png", size: 1200, state: "done", previewUrl: "data:image/png;base64,AA==" }]}
      />,
    );
    expect(stripHtml).toContain("focus-visible:ring-2");
    expect(stripHtml).toContain("focus-visible:ring-offset-2");
    expect(stripHtml).toContain("focus-visible:ring-focus/45");

    const snap = SCENARIOS.default.snapshot();
    const ownAsker = snap.sessions.find((s) => s.id === "claude:s-plan");
    if (!ownAsker) throw new Error("missing claude:s-plan fixture");
    const pinnedHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <LiveRegionProvider>
          <PinnedAsk session={ownAsker} onOpenWorker={() => {}} />
        </LiveRegionProvider>
      </TransportProvider>,
    );
    expect(pinnedHtml).toContain("data-edge-fade");
    // Only the card's own header cue is shown (no duplicate outer "要你回答" header line).
    expect(pinnedHtml.match(/>要你回答</gu)?.length).toBe(1);
  });

  it("wires ScrollToBottomButton and soft fade in layout I SessionPane and WorkerPane", () => {
    const snap = SCENARIOS.default.snapshot();
    const transport = new FakeTransport(SCENARIOS.default);
    const leader = snap.sessions.find((s) => s.id === "claude:l-login");
    const worker = snap.sessions.find((s) => s.role === "worker" && s.parentId === "claude:l-login");
    if (!leader || !worker) throw new Error("missing leader/worker fixture");

    const sessionHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <LiveRegionProvider>
          <SessionPane
            session={leader}
            workerFocused={false}
            onWorker={() => {}}
            onWorkerFocus={() => {}}
            onOpen={() => {}}
          />
        </LiveRegionProvider>
      </TransportProvider>,
    );
    expect(sessionHtml).toContain("data-scroll-bottom");
    expect(sessionHtml).toContain('aria-label="到最新"');
    expect(sessionHtml).toContain("bg-linear-to-t from-bg to-transparent");
    expect(sessionHtml).toContain("2 个 Worker");

    const workerHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <LiveRegionProvider>
          <WorkerPane worker={worker} onClose={() => {}} />
        </LiveRegionProvider>
      </TransportProvider>,
    );
    expect(workerHtml).toContain("data-scroll-bottom");
    expect(workerHtml).toContain('aria-label="到最新"');
  });

  it("renders Composer above slot between notice and box, and places Fire Keeper suggestions above input while keeping non-chat pills in toolbar", () => {
    const composerHtml = renderToStaticMarkup(
      <Composer
        value=""
        onChange={() => {}}
        onSend={() => {}}
        placeholder="说点什么"
        notice={<div>提示行</div>}
        above={<div>上方建议</div>}
        toolbar={<div>底部胶囊</div>}
      />,
    );
    const noticeAt = composerHtml.indexOf("提示行");
    const aboveAt = composerHtml.indexOf("上方建议");
    const fieldAt = composerHtml.indexOf("<textarea");
    const toolbarAt = composerHtml.indexOf("底部胶囊");
    expect(noticeAt).toBeGreaterThan(-1);
    expect(aboveAt).toBeGreaterThan(noticeAt);
    expect(fieldAt).toBeGreaterThan(aboveAt);
    expect(toolbarAt).toBeGreaterThan(fieldAt);

    const transport = new FakeTransport(SCENARIOS.default);
    const chatHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <LiveRegionProvider>
          <SessionView sessionId="claude:super" chat header={false} />
        </LiveRegionProvider>
      </TransportProvider>,
    );
    const suggestionsAt = chatHtml.indexOf('aria-label="建议回复"');
    const chatTextareaAt = chatHtml.indexOf("<textarea");
    expect(suggestionsAt).toBeGreaterThan(-1);
    expect(chatTextareaAt).toBeGreaterThan(suggestionsAt);
    expect(chatHtml).toContain("rounded-full");

    const leaderHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <LiveRegionProvider>
          <SessionView sessionId="claude:l-login" />
        </LiveRegionProvider>
      </TransportProvider>,
    );
    const leaderTextareaAt = leaderHtml.indexOf("<textarea");
    const modelPillAt = leaderHtml.indexOf("Opus 5.5");
    expect(leaderTextareaAt).toBeGreaterThan(-1);
    expect(modelPillAt).toBeGreaterThan(leaderTextareaAt);
  });
});
