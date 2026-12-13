import { create } from "@bufbuild/protobuf";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { waitingCard } from "@/model/cards";
import { TransportProvider } from "@/model/hub";
import type { InteractionView, SessionView } from "@/model/types";
import { sessionDetail, interactionView, turnView } from "@/net/mapping";
import { EMPTY_FLEET } from "@/net/fleet";
import { EMPTY_SESSION } from "@/net/sessionData";
import { InteractionSchema, InteractionState, InteractionVia, ItemKind, ItemSchema, SessionSummarySchema, TurnSchema, TurnState } from "@/protocol/bonfire/v1/types_pb";

import { AskPanel } from "../main/layoutH/AskPanel";
import { ChatTimeline } from "./ChatTimeline";
import { InteractionCard } from "./InteractionCard";
import { BackgroundTasks } from "./SessionParts";
import { Timeline } from "./Timeline";

const respond = async () => {};
const renderCard = (interaction: InteractionView) => renderToStaticMarkup(<InteractionCard interaction={interaction} onRespond={respond} />);

describe("runtime session rendering", () => {
  it.each([
    ["write_file", "要改文件", "要改的文件"],
    ["Bash", "要运行命令", "要运行的命令"],
    ["WebFetch", "要用 WebFetch", "内容"],
  ])("labels %s with the tool's actual action", (toolName, heading, label) => {
    const interaction = interactionView(create(InteractionSchema, {
      id: "permission",
      state: InteractionState.PENDING,
      content: { case: "permission", value: { toolName, summary: "具体操作" } },
    }))!;
    const html = renderCard(interaction);
    expect(html).toContain(heading);
    expect(html).toContain(`aria-label="复制${label}"`);
  });

  it("uses the same non-shell wording in the expanded waiting row", () => {
    const snapshot = structuredClone(SCENARIOS.default.snapshot());
    const session = snapshot.sessions.find((s) => s.id === "claude:l-index")!;
    const permission = snapshot.details["codex:w-index"]?.turns
      .flatMap((turn) => turn.blocks)
      .find((block) => block.kind === "interaction" && block.interaction.kind === "permission");
    if (permission?.kind !== "interaction" || permission.interaction.kind !== "permission") throw new Error("Missing permission fixture");
    permission.interaction.tool = "WebFetch";
    permission.interaction.summary = "https://example.com";
    const data = waitingCard(snapshot, session, "home");
    const html = renderToStaticMarkup(
      <AskPanel
        ask={{ session, question: "fetch", data, permission: permission.interaction, destructive: false, onAnswer: respond, letGo: () => {} }}
        onOpen={() => {}}
        onClose={() => {}}
      />,
    );
    expect(html).toContain("要用 WebFetch");
    expect(html).toContain('aria-label="复制内容"');
    expect(html).not.toContain("要运行");
  });

  it("offers default approval when no edit mode is available", () => {
    const html = renderCard({ kind: "plan", id: "plan", markdown: "Ship this", state: "pending" });
    expect(html).toContain("批准，逐个确认");
    expect(html).not.toContain("批准，accept edits");
  });

  it("leaves denial available on a runtime permission without options and omits handBack", () => {
    const interaction = interactionView(create(InteractionSchema, {
      id: "p1",
      via: InteractionVia.RUNTIME,
      state: InteractionState.PENDING,
      content: { case: "permission", value: { toolName: "exec", summary: "npm test" } },
    }))!;
    const html = renderCard(interaction);
    expect(html).toContain("拒绝");
    expect(html).not.toContain("允许这一次");
    expect(html).not.toContain("交给电脑处理");

    const hookInteraction = interactionView(create(InteractionSchema, {
      id: "p2",
      via: InteractionVia.HOOK,
      state: InteractionState.PENDING,
      content: { case: "permission", value: { toolName: "Bash", summary: "npm test" } },
    }))!;
    expect(renderCard(hookInteraction)).toContain("交给电脑处理");
  });

  it("requires a separate scope choice when only a broad permission is available", () => {
    const html = renderCard({ kind: "permission", id: "p1", tool: "shell", summary: "npm test", scopes: ["session"], state: "pending" });
    expect(html).toContain("选择允许范围");
    expect(html).not.toContain(">这个会话里都允许<");
  });

  it("renders question previews in the dedicated preview panes and keeps indentation", () => {
    const interaction = interactionView(create(InteractionSchema, {
      id: "question",
      state: InteractionState.PENDING,
      content: {
        case: "question",
        value: { questions: [{ question: "Use which layout?", options: [{ label: "Plain" }, { label: "Tree (Recommended)", preview: "root\n  <leaf>" }] }] },
      },
    }))!;
    const html = renderCard(interaction);
    // Options render together before the preview panes (never inline between options).
    expect(html).toMatch(/Tree[\s\S]*?Plain[\s\S]*?data-preview-pane="wide"[\s\S]*?<pre[^>]*>[\s\S]*?root\n  &lt;leaf&gt;/u);
    expect(html).toContain('data-preview-pane="narrow"');
    expect(html).toContain("看预览");
    expect(html).not.toContain("显示全部");
  });

  it.each([true, false])("renders raw notices as muted rows (has payload: %s)", (hasPayload) => {
    const item = create(ItemSchema, { seq: 1n, kind: ItemKind.NOTICE, noticeKind: "raw:transport", rawJson: hasPayload ? '{"detail":"<event>"}' : "" });
    const turn = create(TurnSchema, { turnId: "raw", seqFrom: 1n, seqTo: 1n, state: TurnState.DONE });
    const turns = [turnView(turn, { ...EMPTY_SESSION, items: new Map([[1, item]]) }, 0)];
    const props = { turns, now: 0, live: false, onRespond: respond };
    const timelineProps = props;
    for (const html of [
      renderToStaticMarkup(<Timeline {...timelineProps} />),
      renderToStaticMarkup(<ChatTimeline {...props} />),
    ]) {
      expect(html).toContain("未识别的事件：transport");
      expect(html).not.toContain('role="status"');
      if (hasPayload) {
        expect(html).toContain('aria-expanded="false"');
        expect(html).toMatch(/<pre[^>]*>[\s\S]*?&lt;event&gt;[\s\S]*?<\/pre>/u);
      } else expect(html).not.toContain("<pre");
    }
  });

  it("distinguishes workflow and schedule background tasks", () => {
    const base = SCENARIOS.default.snapshot();
    const first = base.sessions[0] as SessionView;
    const session = { ...first, caps: { ...first.caps, backgroundTasks: true } };
    const transport = new FakeTransport({ title: "test", snapshot: () => base });
    const summary = create(SessionSummarySchema, {
      background: [
        { toolUseId: "w", kind: "workflow", description: "Build docs", state: "running" },
        { toolUseId: "s", kind: "schedule", description: "Check inbox", state: "running" },
        { toolUseId: "d", kind: "shell", description: "Old command", state: "completed" },
      ],
    });
    const { background } = sessionDetail(summary, undefined, EMPTY_FLEET, new Map(), false);
    const html = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <BackgroundTasks session={session} tasks={background} onError={() => {}} />
      </TransportProvider>,
    );
    expect(html).toContain("后台任务 · 2 个工作中");
    expect(html).toMatch(/工作流.*Build docs/u);
    expect(html).toMatch(/定时任务.*Check inbox/u);
    expect(html).not.toContain("Old command");
  });
});
