import { readFileSync } from "node:fs";
import { describe, expect, it, test } from "vitest";

import { baseSnapshot, minutesAgo } from "@/dev/fixtures/base";

import {
  deriveCommandErrorCards,
  ERROR_OUTPUT_PREVIEW_LINES,
  extractErrorPreview,
  hubCommandErrorCards,
  retryCommandPrompt,
  type CommandErrorCardModel,
  type CommandErrorInput,
} from "./errorCard";

interface ErrorCardVector {
  name: string;
  input: CommandErrorInput;
  expected: CommandErrorCardModel[];
}

interface ErrorCardSuite {
  version: number;
  previewLines: number;
  cases: ErrorCardVector[];
}

const suite: ErrorCardSuite = JSON.parse(
  readFileSync(new URL("../../../../testdata/agent-ui/error-card.json", import.meta.url), "utf8"),
);

describe("command error card shared vectors (testdata/agent-ui/error-card.json)", () => {
  it("matches preview line limit declared in testdata", () => {
    expect(suite.previewLines).toBe(ERROR_OUTPUT_PREVIEW_LINES);
    expect(suite.cases.length).toBeGreaterThanOrEqual(15);
  });

  test.each(suite.cases)("$name", (vector) => {
    expect(deriveCommandErrorCards(vector.input)).toEqual(vector.expected);
  });
});

describe("hubCommandErrorCards & helpers", () => {
  it("produces no false-positive error cards on the default fixture snapshot", () => {
    const hub = baseSnapshot();
    for (const session of hub.sessions) {
      expect(hubCommandErrorCards(hub, session)).toEqual([]);
    }
  });

  it("extracts Worker command failures onto its Leader from HubSnapshot and builds clear retry prompts", () => {
    const hub = baseSnapshot();
    const leader = hub.sessions.find((s) => s.id === "claude:l-login")!;
    const worker = hub.sessions.find((s) => s.id === "claude:w-login-2")!;
    worker.attention = "quiet";
    worker.working = false;
    hub.details[worker.id] = {
      turns: [
        {
          id: "t-fail",
          cause: "team",
          prompt: "跑回归测试",
          startedAt: minutesAgo(3),
          endedAt: minutesAgo(2),
          state: "done",
          blocks: [
            {
              kind: "tools",
              id: "b-tools",
              calls: [
                {
                  id: "call-fail",
                  kind: "run",
                  summary: "npm test -- login-timeout",
                  failed: true,
                  output: "FAIL test/login-timeout.test.ts\nExpected 503, received 500",
                },
              ],
            },
          ],
        },
      ],
      queued: [],
      background: [],
    };

    const cards = hubCommandErrorCards(hub, leader);
    expect(cards).toHaveLength(1);
    expect(cards[0]).toMatchObject({
      key: "claude:w-login-2:t-fail:call-fail",
      fromWorker: true,
      title: "「补登录超时的回归测试」运行出错",
      command: "npm test -- login-timeout",
      retryLabel: "让 Leader 重试",
      retryTargetSessionId: leader.id,
      collapsedToPointer: false,
    });
    expect(retryCommandPrompt(cards[0]!)).toBe("「补登录超时的回归测试」运行 `npm test -- login-timeout` 出错了，看下报错并重试。");

    const collapsed = hubCommandErrorCards(hub, leader, { openWorkerId: worker.id });
    expect(collapsed[0]?.collapsedToPointer).toBe(true);

    const readOnlyHub = { ...hub, hub: { ...hub.hub, role: "readonly" as const } };
    expect(hubCommandErrorCards(readOnlyHub, leader)[0]?.retryLabel).toBeNull();
  });

  it("handles edge cases in extractErrorPreview", () => {
    expect(extractErrorPreview(undefined)).toBeNull();
    expect(extractErrorPreview("  \n\r\n  ")).toBeNull();
    expect(extractErrorPreview("a\nb\nc\nd\ne")).toBe("a\nb\nc\nd");
  });
});
