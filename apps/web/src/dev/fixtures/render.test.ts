import { describe, expect, it } from "vitest";

import { currentActivity } from "@/model/activity";
import type { AgentKind, Block } from "@/model/types";

import { NOW } from "./base";
import { RENDER_SCENARIOS } from "./render";

const AGENTS: AgentKind[] = ["claude", "codex", "pi", "agy", "grok"];

function fixture(state: keyof typeof RENDER_SCENARIOS) {
  const scene = RENDER_SCENARIOS[state];
  const snapshot = scene.snapshot();
  return { snapshot, turns: snapshot.details[scene.sessionId]!.turns };
}

function calls(blocks: Block[]) {
  return blocks.flatMap((block) => block.kind === "tools" ? block.calls : []);
}

describe("render review fixtures", () => {
  it.each(AGENTS)("keeps a completed trace and a stable running batch for %s", (agent) => {
    const { snapshot, turns } = fixture(agent);
    expect(snapshot.sessions.map((session) => [session.agent, session.role])).toEqual([[agent, "solo"]]);
    expect(turns.map((turn) => turn.state)).toEqual(["done", "done", "interrupted", "done", "running"]);
    const [explore, edit, , failed, live] = turns;
    expect(explore!.blocks[0]).toMatchObject({ kind: "thinking", text: expect.any(String) });
    expect(calls(explore!.blocks).filter((call) => call.kind === "read")).toHaveLength(2);
    expect(calls(explore!.blocks).filter((call) => call.kind === "search")).toHaveLength(2);
    expect(calls(edit!.blocks).some((call) => call.failed)).toBe(true);
    expect(failed!.blocks.some((block) => block.kind === "notice" && block.tone === "error")).toBe(true);
    const activity = currentActivity(live!);
    expect(snapshot.now - activity.since!).toBe(12_000);
    expect(snapshot.now).toBe(NOW);
    expect(fixture(agent).turns).toEqual(turns);
    expect(calls(live!.blocks).filter((call) => call.kind === "run")).toHaveLength(3);
  });

  it("preserves producer differences for edit rows, durations and live output", () => {
    const codex = fixture("codex").turns;
    const doneCalls = codex.flatMap((turn) => calls(turn.blocks)).filter((call) => call.endedAt !== undefined);
    expect(doneCalls.every((call) => call.startedAt === call.endedAt)).toBe(true);
    const codexEdits = doneCalls.filter((call) => call.kind === "edit");
    expect(codexEdits.map((call) => call.id)).toEqual(["patch-catalog", "patch-catalog#1", "patch-catalog#2"]);
    expect(codexEdits.every((call) => call.diff?.startsWith("@@") && call.added)).toBe(true);
    expect(codex[0]!.blocks[0]).toMatchObject({ text: expect.stringContaining("Summary:") });

    const edits = (agent: AgentKind) => calls(fixture(agent).turns[1]!.blocks).filter((call) => call.kind === "edit");
    expect(edits("agy")).toHaveLength(2);
    expect(edits("agy").every((call) => call.output && call.diff === undefined && call.added === undefined && call.removed === undefined)).toBe(true);
    expect(edits("pi").every((call) => call.diff && call.added)).toBe(true);
    const grokLive = calls(fixture("grok").turns.at(-1)!.blocks).find((call) => call.running);
    expect(grokLive?.output).toContain("[bench] running sample 28/50");
  });

  it("exposes the long Markdown answer in Fire Keeper chat and includes gaps in the session timeline", () => {
    const { snapshot, turns } = fixture("elements");
    expect(snapshot.sessions[0]!.role).toBe("super");
    const answer = turns.at(-1)?.blocks.at(-1);
    if (answer?.kind !== "text") throw new Error("missing Markdown answer");
    const fences = [...answer.text.matchAll(/^```(\S+)\n([\s\S]*?)\n```$/gmu)];
    expect(fences.map((match) => match[1])).toEqual(expect.arrayContaining([
      "bash", "ts", "tsx", "go", "python", "json", "yaml", "diff", "rust", "swift", "sql", "unknown-lang",
    ]));
    expect(fences.some((match) => match[2]?.split("\n").length === 60)).toBe(true);
    expect(fences.some((match) => (match[2]?.length ?? 0) > 220 && !match[2]?.includes("\n"))).toBe(true);

    const gaps = fixture("gaps").turns.flatMap((turn) => turn.blocks);
    expect(gaps).toEqual(expect.arrayContaining([
      expect.objectContaining({ kind: "rawNotice", payload: expect.any(String) }),
      expect.objectContaining({ kind: "notice", tone: "error" }),
      expect.objectContaining({ kind: "subagent", state: "failed", calls: expect.any(Array) }),
      expect.objectContaining({ kind: "subagent", state: "running", calls: expect.any(Array) }),
      expect.objectContaining({ kind: "workflow", steps: expect.arrayContaining([expect.objectContaining({ state: "failed" })]) }),
      expect.objectContaining({ kind: "handoff" }),
    ]));
    const question = gaps.find((block) => block.kind === "interaction");
    expect(question).toMatchObject({ interaction: { kind: "question", state: "pending", questions: [{ options: [
      expect.objectContaining({ preview: expect.any(String) }),
      expect.objectContaining({ preview: expect.any(String) }),
    ] }] } });
    const media = gaps.find((block) => block.kind === "files");
    expect(media).toMatchObject({ files: [
      { mime: "image/png" },
      { mime: "image/png", url: "data:image/png;base64,AA==" },
      { mime: "video/webm", url: expect.stringMatching(/^blob:/u) },
    ] });
  });
});
