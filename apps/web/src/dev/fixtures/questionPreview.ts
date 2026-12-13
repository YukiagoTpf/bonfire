import type { HubSnapshot, InteractionView } from "@/model/types";

import { baseSnapshot, minutesAgo } from "./base";
import type { Scenario } from "./scenarios";

export const QUESTION_PREVIEW_SESSION_ID = "claude:s-onboard";

const SINGLE_PREVIEW_QUESTION: Extract<InteractionView, { kind: "question" }> = {
  kind: "question",
  id: "ix-ask-preview",
  state: "pending",
  questions: [
    {
      header: "其他会话位置",
      question:
        "现在「其他会话」是每台电脑自己的一组（这台电脑上、不属于任何项目的会话），但小标题和「本机 · my-mac」一样顺着左边排、又没有箭头，看起来像和电脑平级。你想要哪种？",
      multiSelect: false,
      options: [
        {
          label: "留在电脑下，样子改成一行 (Recommended)",
          description:
            "每台电脑底下一行「其他会话 · 3」，样子和项目行一样（带图标、同样缩进），点开展开会话。一眼看出它属于这台电脑，不会和电脑标题混。",
          preview:
            "∨ 本机 · my-mac      8 个项目\n    bonfire\n    notes\n    …\n    ○ 其他会话            3  ›\n∨ my-pc              4 个项目\n    blog\n    …",
        },
        {
          label: "其他会话提到顶层",
          description: "其他会话和电脑平级，放在所有电脑下面；各台电脑的其他会话放在一起，每行写是哪台电脑。",
          preview:
            "∨ 本机 · my-mac      8 个项目\n    bonfire\n    …\n∨ my-pc              4 个项目\n    blog\n    …\n∨ 其他会话              3\n    整理周报   my-mac\n    写博客草稿…          my-mac",
        },
        {
          label: "只改缩进",
          description: "结构不动，只把「其他会话」小标题往里缩，和项目名对齐，看起来是电脑的下一级。",
          preview:
            "∨ 本机 · my-mac      8 个项目\n    bonfire\n    …\n    其他会话\n      整理周报\n      写博客草稿…",
        },
      ],
    },
  ],
};

const MULTI_PREVIEW_QUESTION: Extract<InteractionView, { kind: "question" }> = {
  kind: "question",
  id: "ix-ask-preview-multi",
  state: "pending",
  questions: [
    {
      header: "侧栏元素",
      question: "侧栏的项目树里希望同时保留哪些视觉线索？",
      multiSelect: true,
      options: [
        {
          label: "树引导线 (Recommended)",
          description: "在展开的项目下画一条淡色引导线，区分项目与子会话。",
          preview:
            "∨ 本机 · my-mac\n  bonfire\n  │ 正在跑单测\n  │ 改预览布局\n  notes",
        },
        {
          label: "其他会话计数角标",
          description: "在「其他会话」行尾显示工作中的会话数。",
          preview:
            "∨ 本机 · my-mac\n  bonfire\n  notes\n  ○ 其他会话            3  ›",
        },
        {
          label: "保持精简（不加额外标记）",
          description: "只保留项目名和状态点，减少视觉噪音。",
        },
      ],
    },
  ],
};

function buildQuestionPreviewSnapshot(interaction: Extract<InteractionView, { kind: "question" }>, askText: string): HubSnapshot {
  const snap = baseSnapshot();
  const session = snap.sessions.find((s) => s.id === QUESTION_PREVIEW_SESSION_ID);
  if (session) {
    session.title = "调整侧栏其他会话分组";
    session.brief = {
      goal: "调整侧栏其他会话分组",
      now: "已整理几种排法，可对照预览选择",
      ask: askText,
    };
    session.attention = "waiting";
    session.escalation = {
      text: askText,
      card: { sessionId: QUESTION_PREVIEW_SESSION_ID, interactionId: interaction.id },
      at: minutesAgo(2),
    };
  }
  const detail = snap.details[QUESTION_PREVIEW_SESSION_ID];
  if (detail) {
    detail.turns = [
      {
        id: "t-ask-preview",
        cause: "you",
        prompt: "侧栏里「其他会话」的位置有点和电脑平级，帮我看下怎么调整更清楚。",
        startedAt: minutesAgo(3),
        state: "running",
        blocks: [
          {
            kind: "text",
            id: "b-ask-preview-text",
            text: "看了当前侧栏的结构，整理了几种排法，可以对照预览选一种：",
          },
          {
            kind: "interaction",
            id: `b-${interaction.id}`,
            interaction: structuredClone(interaction),
          },
        ],
      },
    ];
  }
  return snap;
}

export const QUESTION_PREVIEW_SCENARIO: Scenario = {
  title: "提问卡（带选项预览）",
  snapshot: () => buildQuestionPreviewSnapshot(SINGLE_PREVIEW_QUESTION, "「其他会话」放在电脑下还是提到顶层？"),
  fake: {
    terminalSessionIds: [QUESTION_PREVIEW_SESSION_ID],
  },
};

export const QUESTION_PREVIEW_FAILED_SCENARIO: Scenario = {
  title: "提问卡（带预览：回答未确认 + 看终端）",
  snapshot: () => buildQuestionPreviewSnapshot(SINGLE_PREVIEW_QUESTION, "「其他会话」放在电脑下还是提到顶层？"),
  fake: {
    terminalSessionIds: [QUESTION_PREVIEW_SESSION_ID],
    respondOutcome: "not_confirmed",
  },
};

export const QUESTION_PREVIEW_MULTI_SCENARIO: Scenario = {
  title: "提问卡（多选带预览）",
  snapshot: () => buildQuestionPreviewSnapshot(MULTI_PREVIEW_QUESTION, "侧栏项目树里保留哪些视觉线索？"),
  fake: {
    terminalSessionIds: [QUESTION_PREVIEW_SESSION_ID],
  },
};
