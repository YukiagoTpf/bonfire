import { describe, expect, it, vi } from "vitest";

import { baseSnapshot } from "@/dev/fixtures/base";

import { answer, answerData, DESTRUCTIVE_FROM_ROW, answeredWords, failedWords, keeperRow, leaderCard, waitingCard } from "./cards";
import type { Transport } from "./transport";
import type { SessionView } from "./types";

const snapshot = baseSnapshot();
const get = (id: string) => snapshot.sessions.find((s) => s.id === id) as SessionView;

describe("card data", () => {
  it("a Leader's brief: goal, now; state and a running time, Workers not counted", () => {
    const data = leaderCard(snapshot, get("claude:l-login"));
    expect(data).toMatchObject({ title: "修登录超时", now: "压测通过，等 Worker 补完回归测试" });
    expect(data.state).toEqual({ tone: "working", text: "工作中", time: { since: get("claude:l-login").turnStartedAt, now: snapshot.now, style: "for" } });
    expect(JSON.stringify(leaderCard(snapshot, get("grok:l-ci")))).not.toMatch(/个 Worker|个出错/u);
    expect(JSON.stringify(waitingCard(snapshot, get("grok:l-ci"), "beside"))).not.toMatch(/个 Worker|个出错/u);
  });

  it("a brief always has a second line, so cards stay the same height", () => {
    const quiet = { ...get("claude:l-coupon"), brief: { goal: "理清优惠券叠加规则", now: "" } };
    expect(leaderCard(snapshot, quiet).now).toBe("规则理出来了，只有一处没定：满减和折扣券能不能叠加。代码现在允许，文档没写。问 Keeper 了。");
    const out = { ...get("claude:l-coupon"), ended: true, brief: { goal: "x", now: "y", outcome: "规则写进了文档" } };
    expect(leaderCard(snapshot, out).now).toBe("结果：规则写进了文档");
  });

  it("a Worker's request through its Leader names the Leader, not the Worker", () => {
    const data = waitingCard(snapshot, get("claude:l-index"), "home");
    expect(data.title).toBe("给 sessions 表加索引");
    // A permission says what it would run, the command apart, in monospace.
    expect(data.ask).toBe("要运行");
    expect(data.code).toContain("CREATE INDEX CONCURRENTLY");
    expect(data.meta).toMatchObject({ text: "acme-api", time: { style: "ago" } });
    // It changes a database: never allowed from a card, only opened (ui-guidelines 6.4).
    expect(data.answer).toEqual({ kind: "open", label: "打开会话" });
    expect(JSON.stringify(data)).not.toContain("w-index");
  });

  it("a Keeper's question says which Leader it comes from and offers its quick answers", () => {
    const data = waitingCard(snapshot, get("codex:k-shop"), "home");
    expect(data.meta.detail).toBe("来自 Leader 理清优惠券叠加规则");
    expect(data.answer).toEqual({ kind: "choose", choices: [{ label: "能叠加" }, { label: "只用力度大的那张" }] });
  });

  it("beside the home page the state shows with its dot", () => {
    expect(waitingCard(snapshot, get("grok:l-ci"), "beside").meta).toMatchObject({ tone: "waiting", text: "要你回答", time: { style: "ago" } });
    expect(waitingCard(snapshot, get("grok:l-ci"), "home").ask.startsWith("Leader 求助：")).toBe(true);
    expect(waitingCard(snapshot, get("grok:l-ci"), "home").files.map((f) => f.name)).toEqual(["ci-timing.png", "ci.yml"]);
  });

  it("names a non-shell permission for its own tool on a waiting card", () => {
    const withFetch = structuredClone(snapshot);
    for (const turn of withFetch.details["codex:w-index"]?.turns ?? []) {
      for (const block of turn.blocks) {
        if (block.kind === "interaction" && block.interaction.kind === "permission") {
          block.interaction.tool = "WebFetch";
          block.interaction.summary = "https://example.com";
        }
      }
    }
    expect(waitingCard(withFetch, get("claude:l-index"), "home")).toMatchObject({
      ask: "要用 WebFetch",
      code: "https://example.com",
    });
  });

  it("answers follow the card: a question's options (recommended first), a dialog's, a plan or form opens", () => {
    expect(answerData(snapshot, get("grok:l-ci"))).toEqual({ kind: "choose", choices: [{ label: "自建 S3", recommended: true }, { label: "GitHub Actions cache" }] });
    expect(answerData(snapshot, get("pi:s-notes"))).toEqual({ kind: "choose", choices: [{ label: "合成一篇" }, { label: "分开保留" }, { label: "这次不管" }] });
    expect(answerData(snapshot, get("claude:s-plan"))).toEqual({ kind: "open", label: "看计划" });
    const withForm = structuredClone(snapshot);
    const s = withForm.sessions.find((x) => x.id === "claude:s-slog")!;
    s.attention = "waiting";
    s.escalation = { text: "填写发布参数", card: { sessionId: s.id, interactionId: "ix-form-1" }, at: snapshot.now };
    withForm.details[s.id]?.turns[0]?.blocks.push({
      kind: "interaction",
      id: "b-form-1",
      interaction: { kind: "form", id: "ix-form-1", title: "发布参数", schemaJson: `{"type":"object"}`, state: "pending" },
    });
    expect(answerData(withForm, s)).toEqual({ kind: "open", label: "填写表单" });
  });

  it("a Keeper row: state words, latest words, faces of Leaders at work", () => {
    const data = keeperRow(snapshot, get("claude:k-acme"));
    expect(data.state).toMatchObject({ tone: "working", text: "1 个 Leader 在干" });
    expect(data.faces.map((f) => f.id)).toEqual(["claude:l-login"]);
  });

  it("a Keeper that waits shows its question and which Leader it came from (layout 11.2)", () => {
    const data = keeperRow(snapshot, get("codex:k-shop"));
    expect(data.state).toMatchObject({ tone: "waiting", text: "要你回答 · 1 个 Leader 在干", detail: "来自 Leader 理清优惠券叠加规则" });
    expect(data.words).toBe("满减和折扣券能不能叠加？代码里都能，产品文档没写。");
    expect(data.name).toBe("web-shop Keeper");
  });

});

describe("answer feedback", () => {
  it("says what went through, on the button and in place of the question (5.11)", () => {
    const data = waitingCard(snapshot, get("claude:l-index"), "home");
    expect(answeredWords(data, { kind: "allow" })).toEqual({ word: "已允许", line: `已允许这一次：${data.subject}` });
    expect(data.subject).toContain("CREATE INDEX CONCURRENTLY");
    expect(answeredWords(waitingCard(snapshot, get("grok:l-ci"), "home"), { kind: "choose", index: 0 })).toEqual({ word: "已回答", line: "已回答：自建 S3" });
  });
  it("uses the session page's words: a dialog's pick is 已选", () => {
    expect(answeredWords(waitingCard(snapshot, get("pi:s-notes"), "home"), { kind: "choose", index: 0 })).toEqual({ word: "已选", line: "已选：合成一篇" });
  });
  it("says what did not, then why", () => {
    const data = waitingCard(snapshot, get("claude:l-index"), "home");
    expect(failedWords(data, { kind: "allow" }, "连不上 Firelink，再点一次")).toBe("没允许成：连不上 Firelink，再点一次");
    expect(failedWords(waitingCard(snapshot, get("grok:l-ci"), "home"), { kind: "choose", index: 0 }, "x")).toBe("没回答成：x");
  });
});

const transport = () => ({ respond: vi.fn(async () => {}), send: vi.fn(async () => {}) }) as unknown as Transport & { respond: ReturnType<typeof vi.fn>; send: ReturnType<typeof vi.fn> };

describe("answer()", () => {

  it("allows a passed-up card in the session that holds it", async () => {
    const t = transport();
    // The fixture's card changes a database; the same card made undoable.
    const undoable = structuredClone(snapshot);
    for (const turn of undoable.details["codex:w-index"]?.turns ?? []) {
      for (const block of turn.blocks) if (block.kind === "interaction" && block.interaction.kind === "permission") block.interaction.destructive = false;
    }
    await answer(t, undoable, get("claude:l-index"), { kind: "allow" });
    expect(t.respond).toHaveBeenCalledWith("codex:w-index", "ix-index-staging", { kind: "permission", allow: true, scope: "once" });
  });

  it("a card that cannot be allowed just this once opens the session instead of 「允许」", () => {
    const noOnce = structuredClone(snapshot);
    for (const turn of noOnce.details["codex:w-index"]?.turns ?? []) {
      for (const block of turn.blocks) {
        if (block.kind === "interaction" && block.interaction.kind === "permission") {
          block.interaction.destructive = false;
          block.interaction.scopes = ["session"];
        }
      }
    }
    expect(answerData(noOnce, get("claude:l-index"))).toEqual({ kind: "open", label: "打开会话" });
  });

  it("never allows a permission that cannot be undone (6.4), whatever a row shows", async () => {
    const t = transport();
    await expect(answer(t, snapshot, get("claude:l-index"), { kind: "allow" })).rejects.toThrow(DESTRUCTIVE_FROM_ROW);
    expect(t.respond).not.toHaveBeenCalled();
  });

  it("does not allow from a row whose permission has no concrete subject", async () => {
    const t = transport();
    const withoutSubject = structuredClone(snapshot);
    for (const turn of withoutSubject.details["codex:w-index"]?.turns ?? []) {
      for (const block of turn.blocks) {
        if (block.kind === "interaction" && block.interaction.kind === "permission") {
          block.interaction.destructive = false;
          block.interaction.summary = "";
        }
      }
    }
    const leader = get("claude:l-index");
    expect(answerData(withoutSubject, leader)).toEqual({ kind: "open", label: "打开会话" });
    await expect(answer(t, withoutSubject, leader, { kind: "allow" })).rejects.toThrow();
    expect(t.respond).not.toHaveBeenCalled();
  });

  it("answers a question, a dialog by key, a cardless question by message", async () => {
    const t = transport();
    await answer(t, snapshot, get("grok:l-ci"), { kind: "choose", index: 0 });
    expect(t.respond).toHaveBeenCalledWith("grok:l-ci", "ix-grok-cache", { kind: "answer", text: "自建 S3" });
    await answer(t, snapshot, get("pi:s-notes"), { kind: "choose", index: 0 });
    expect(t.respond).toHaveBeenCalledWith("pi:s-notes", "ix-pi-merge", { kind: "dialog", key: "merge" });
    await answer(t, snapshot, get("codex:k-shop"), { kind: "choose", index: 0 });
    expect(t.send).toHaveBeenCalledWith("codex:k-shop", "能叠加");
  });
});
