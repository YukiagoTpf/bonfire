import { describe, expect, it } from "vitest";

import { answeredLine, failedLine, resolutionLine } from "./answered";
import type { InteractionView } from "./types";

type Permission = Extract<InteractionView, { kind: "permission" }>;
const permission: Permission = { kind: "permission", id: "p", tool: "shell", summary: "npm test", scopes: ["once", "session", "always"], alwaysNote: "以 npm 开头的命令", state: "pending" };

// ui-guidelines 5.11, 6.4: one wording everywhere, with the scope.
describe("answered lines", () => {
  it("say which scope was allowed, in the buttons' words", () => {
    expect(resolutionLine(permission, { kind: "permission", allow: true, scope: "once" })).toBe("已允许这一次：npm test");
    expect(resolutionLine(permission, { kind: "permission", allow: true, scope: "session" })).toBe("已在这个会话里都允许：npm test");
    expect(resolutionLine(permission, { kind: "permission", allow: true, scope: "always" })).toBe("已设为以后都允许：以 npm 开头的命令");
  });
  it("say it was denied, with the reason given", () => {
    expect(resolutionLine(permission, { kind: "permission", allow: false, message: "先跑单测" })).toBe("已拒绝：npm test（先跑单测）");
  });
  it("read the same from the Firelink's answered card as predicted from the answer", () => {
    expect(answeredLine({ ...permission, state: "allowed", scope: "once" })).toBe(resolutionLine(permission, { kind: "permission", allow: true, scope: "once" }));
  });
  it("cover questions, plans and dialogs", () => {
    expect(resolutionLine({ kind: "question", id: "q", questions: [], state: "pending" }, { kind: "answer", text: "自建 S3" })).toBe("已回答：自建 S3");
    expect(resolutionLine({ kind: "plan", id: "p", markdown: "", state: "pending" }, { kind: "plan", approve: false })).toBe("已打回计划");
    expect(resolutionLine({ kind: "dialog", id: "d", title: "", options: [{ key: "merge", label: "合成一篇" }], state: "pending" }, { kind: "dialog", key: "merge" })).toBe("已选：合成一篇");
  });
  it("say what did not go through, then why", () => {
    expect(failedLine({ kind: "permission", allow: true, scope: "once" }, "连不上 Firelink，再点一次")).toBe("没允许成：连不上 Firelink，再点一次");
    expect(failedLine({ kind: "answer", text: "x" }, "y")).toBe("没回答成：y");
  });
});
