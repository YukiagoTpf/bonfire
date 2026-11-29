import { describe, expect, it } from "vitest";

import type { HubPluginToolApprovalView } from "@/model/types";

import {
  applyHubPluginToolApproval,
  hubPluginApprovalNoticeText,
  liveHubPluginApprovals,
  prettyPluginArgs,
  replaceHubPluginApprovals,
} from "./hubPluginData";

function approval(overrides: Partial<HubPluginToolApprovalView> = {}): HubPluginToolApprovalView {
  return {
    id: "appr-1",
    pluginId: "hub-echo",
    command: "echo",
    args: ['{"text":"hello"}'],
    sessionKey: "m-1/native/claude:super",
    expiresAtMs: 1_700_000_180_000,
    pending: true,
    ...overrides,
  };
}

describe("hub plugin approval store", () => {
  it("dedupes pending events by id", () => {
    let list: HubPluginToolApprovalView[] = [];
    list = applyHubPluginToolApproval(list, approval({ command: "echo" }));
    list = applyHubPluginToolApproval(list, approval({ command: "ping", args: ["1"] }));
    expect(list).toHaveLength(1);
    expect(list[0]?.command).toBe("ping");
    expect(list[0]?.args).toEqual(["1"]);
  });

  it("removes a card on a finish event (decision or timeout)", () => {
    let list = applyHubPluginToolApproval([], approval());
    list = applyHubPluginToolApproval(list, { id: "appr-1", pluginId: "", command: "", args: [], sessionKey: "", expiresAtMs: 0, pending: false });
    expect(list).toHaveLength(0);
  });

  it("treats a lost race as a finish: the card is already gone", () => {
    let list = applyHubPluginToolApproval([], approval());
    list = applyHubPluginToolApproval(list, approval({ pending: false, pluginId: "", command: "", args: [] }));
    expect(list).toHaveLength(0);
    list = applyHubPluginToolApproval(list, approval({ pending: false }));
    expect(list).toHaveLength(0);
  });

  it("replaces the page and drops duplicate ids", () => {
    const page = replaceHubPluginApprovals([
      approval({ id: "a" }),
      approval({ id: "a", command: "dup" }),
      approval({ id: "b" }),
      approval({ id: "c", pending: false }),
      approval({ id: "" }),
    ]);
    expect(page.map((item) => item.id)).toEqual(["a", "b"]);
    expect(page[0]?.command).toBe("echo");
  });

  it("hides expired cards against nowMs", () => {
    const list = [approval({ expiresAtMs: 100 }), approval({ id: "appr-2", expiresAtMs: 200 })];
    expect(liveHubPluginApprovals(list, 100).map((item) => item.id)).toEqual(["appr-2"]);
    expect(liveHubPluginApprovals(list, 200)).toEqual([]);
  });
});

describe("prettyPluginArgs and notice text", () => {
  it("pretty-prints JSON args without truncating", () => {
    const long = { text: "x".repeat(400), nested: { n: 2, ok: true } };
    const pretty = prettyPluginArgs([JSON.stringify(long), "plain"]);
    expect(pretty).toContain('"text"');
    expect(pretty).toContain("x".repeat(400));
    expect(pretty).toContain("plain");
    expect(pretty).toContain("\n");
  });

  it("keeps invalid JSON as a string in the array", () => {
    expect(prettyPluginArgs(["not-json"])).toBe(JSON.stringify(["not-json"], null, 2));
    expect(prettyPluginArgs([])).toBe("[]");
  });

  it("names one plugin and counts several", () => {
    expect(hubPluginApprovalNoticeText([])).toBeNull();
    expect(hubPluginApprovalNoticeText([approval()])).toBe("Firelink 插件 hub-echo 要你批准 1 个操作");
    expect(hubPluginApprovalNoticeText([approval(), approval({ id: "appr-2" })])).toBe("Firelink 插件要你批准 2 个操作");
  });
});
