import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { Composer } from "@/ui/Composer";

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
    expect(html).toContain("gap-3");
    expect(html).toContain("rounded-bubble");
    expect(html).toContain("bg-bubble-out");
    expect(html).toContain("text-md");
    expect(html).toContain('aria-label="复制消息"');
    expect(html).toContain("text-tertiary");
    expect(html).toContain("已中断");
  });

  it("renders ChatTimeline with flat tonal bubbles, text-md prose, and tertiary centred time separators", () => {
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
    expect(html).toContain("bg-bubble-in");
    expect(html).toContain("bg-bubble-out");
    expect(html).toContain("rounded-bubble");
    expect(html).toContain("text-md");
    expect(html).toContain("text-center text-xs text-tertiary");
  });

  it("renders ToolCalls with frameless hover rows, left rail, diff tabular-nums, and Card sm WorkflowProgress without strike-through", () => {
    const transport = new FakeTransport(SCENARIOS.default);
    const stepsHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <ProcessSteps
          blocks={[
            {
              id: "t-1",
              kind: "tools",
              calls: [
                { id: "c-1", kind: "edit", summary: "src/login.ts", added: 12, removed: 3, startedAt: 0, endedAt: 1200 },
                { id: "c-2", kind: "run", summary: "npm test", failed: true },
              ],
            },
          ]}
        />
      </TransportProvider>,
    );
    expect(stepsHtml).toContain("ml-1.5");
    expect(stepsHtml).toContain("pl-3");
    expect(stepsHtml).toContain("min-h-ctl-xs");
    expect(stepsHtml).toContain("hover:bg-hover");
    expect(stepsHtml).toContain("text-diff-added");
    expect(stepsHtml).toContain("text-diff-removed");
    expect(stepsHtml).toContain("出错");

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

  it("renders BackgroundTasks hover stop ghost button and QueuedList dashed rounded-bubble without floating side chrome", () => {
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
    expect(bgHtml).toContain("group-hover/bg:opacity-100");
    expect(bgHtml).toContain("停止后台任务");

    const qHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <QueuedList session={session} queued={detail.queued} onError={() => {}} />
      </TransportProvider>,
    );
    expect(qHtml).toContain("rounded-bubble");
    expect(qHtml).toContain("border-dashed");
    expect(qHtml).toContain("bg-transparent");
    expect(qHtml).toContain("text-tertiary");
    expect(qHtml).toContain("group-hover/queued:opacity-100");
  });

  it("renders calm InteractionCard with 1 px waiting edge, no thick ring, and header waiting cue", () => {
    const html = renderToStaticMarkup(
      <LiveRegionProvider>
        <InteractionCard
          interaction={{ kind: "permission", id: "p-1", tool: "Bash", summary: "npm test", scopes: ["once"], state: "pending" }}
          onRespond={async () => {}}
        />
      </LiveRegionProvider>,
    );
    expect(html).toContain("border-waiting/40");
    expect(html).not.toContain("ring-waiting");
    expect(html).toContain("要你回答");
    expect(html).toContain("text-base font-medium");
  });

  it("renders floating ScrollToBottomButton only when scrolled up", () => {
    expect(renderToStaticMarkup(<ScrollToBottomButton visible={false} onClick={() => {}} />)).toBe("");
    const shown = renderToStaticMarkup(<ScrollToBottomButton visible onClick={() => {}} />);
    expect(shown).toContain('aria-label="到最新"');
    expect(shown).toContain("rounded-full");
    expect(shown).toContain("shadow-popover");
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
