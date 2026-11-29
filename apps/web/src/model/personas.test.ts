import { describe, expect, it } from "vitest";

import {
  isValidPersonaFamily,
  modelFamily,
  personaImageUrl,
  pickProjectRepoAvatar,
  safePersonaUrl,
  safeRepoAvatarUrl,
} from "./personas";

describe("modelFamily (docs/protocol.md §5.3)", () => {
  it("matches all 12 model families by prefix after stripping [context] and provider prefixes", () => {
    const cases: Array<[string, string, string]> = [
      ["claude-opus-5-5", "claude", "claude"],
      ["claude-opus-5-5[1m]", "claude", "claude"],
      ["Sonnet 5.5", "claude", "claude"],
      ["haiku-5-5", "claude", "claude"],
      ["gpt-5.4", "codex", "gpt"],
      ["chatgpt-4o", "pi", "gpt"],
      ["codex-mini", "codex", "gpt"],
      ["o3", "codex", "gpt"],
      ["o4-mini", "pi", "gpt"],
      ["deepseek/deepseek-v4-pro", "pi", "deepseek"],
      ["google/gemini-2.5-pro", "pi", "gemini"],
      ["gemma-3-27b", "pi", "gemini"],
      ["moonshot/kimi-k2", "pi", "kimi"],
      ["moonshot/k2", "pi", "kimi"],
      ["qwen3-coder", "pi", "qwen"],
      ["qwq-32b", "pi", "qwen"],
      ["zhipu/glm-4.7", "pi", "glm"],
      ["chatglm-4", "pi", "glm"],
      ["codegeex-4", "pi", "glm"],
      ["grok-4", "grok", "grok"],
      ["mistral-large", "pi", "mistral"],
      ["codestral-latest", "pi", "mistral"],
      ["devstral-small", "pi", "mistral"],
      ["llama-3.3-70b", "pi", "llama"],
      ["codellama-34b", "pi", "llama"],
      ["minimax-m1", "pi", "minimax"],
      ["abab6.5s", "pi", "minimax"],
      ["doubao-1.5-pro", "pi", "doubao"],
      ["seed-1.6", "pi", "doubao"],
      ["ep-20261129-abc", "pi", "doubao"],
    ];
    for (const [model, agent, want] of cases) {
      expect(modelFamily(model, agent), `${model} (${agent})`).toBe(want);
    }
  });

  it("checks provider segments nearest-first and falls back to substring matching", () => {
    expect(modelFamily("openrouter/anthropic/custom-model", "pi")).toBe("claude");
    expect(modelFamily("openrouter/openai/custom-model", "pi")).toBe("gpt");
    expect(modelFamily("openrouter/google/custom-model", "pi")).toBe("gemini");
    expect(modelFamily("us.anthropic.claude-sonnet-4-20250514-v1:0", "claude")).toBe("claude");
    expect(modelFamily("azure.openai.my-deployment", "pi")).toBe("gpt");
    expect(modelFamily("vendor.zhipu.custom", "pi")).toBe("glm");
  });

  it("falls back to agent when model is empty or default, and to other for unknown models", () => {
    expect(modelFamily("", "claude")).toBe("claude");
    expect(modelFamily("default", "claude")).toBe("claude");
    expect(modelFamily("", "codex")).toBe("gpt");
    expect(modelFamily("DEFAULT", "codex")).toBe("gpt");
    expect(modelFamily("", "pi")).toBe("other");
    expect(modelFamily("default", "pi")).toBe("other");
    // Unrecognized gateway model under Claude Code must NOT be treated as claude.
    expect(modelFamily("my-custom-local-model", "claude")).toBe("other");
    expect(modelFamily("o-not-a-digit", "pi")).toBe("other");
    expect(modelFamily("ep-not-digit", "pi")).toBe("other");
  });
});

describe("persona and repo avatar URL helpers", () => {
  it("validates persona family keys and builds cache-busted /v1/personas URLs", () => {
    expect(isValidPersonaFamily("claude")).toBe(true);
    expect(isValidPersonaFamily("fire_keeper")).toBe(true);
    expect(isValidPersonaFamily("other")).toBe(true);
    expect(isValidPersonaFamily("")).toBe(false);
    expect(isValidPersonaFamily("../etc")).toBe(false);
    expect(isValidPersonaFamily("Claude")).toBe(false);
    expect(isValidPersonaFamily("a".repeat(33))).toBe(false);

    expect(personaImageUrl("claude", "0123456789abcdef0123456789abcdef")).toBe(
      "/v1/personas/claude?v=0123456789abcdef0123456789abcdef",
    );
    expect(personaImageUrl("../bad", "abc")).toBeUndefined();
    expect(personaImageUrl("claude", "")).toBeUndefined();
  });

  it("accepts only safe persona and repo avatar URLs", () => {
    expect(safePersonaUrl("/v1/personas/claude?v=abc123")).toBe("/v1/personas/claude?v=abc123");
    expect(safePersonaUrl("blob:https://hub.example.com/1")).toBe("blob:https://hub.example.com/1");
    expect(safePersonaUrl("data:image/png;base64,AA==")).toBe("data:image/png;base64,AA==");
    expect(safePersonaUrl("https://evil.example.com/x.png")).toBeUndefined();
    expect(safePersonaUrl("/v1/personas/../secret")).toBeUndefined();
    expect(safePersonaUrl("data:image/svg+xml;base64,AA==")).toBeUndefined();
    expect(safePersonaUrl("javascript:alert(1)")).toBeUndefined();

    const blob = `/v1/blobs/${"a".repeat(32)}?session=m1%2Fnative%2Fclaude%3Aa`;
    expect(safeRepoAvatarUrl(blob)).toBe(blob);
    expect(safeRepoAvatarUrl("data:image/webp;base64,AA==")).toBe("data:image/webp;base64,AA==");
    expect(safeRepoAvatarUrl("https://evil.example.com/logo.png")).toBeUndefined();
    expect(safeRepoAvatarUrl("data:image/svg+xml;base64,AA==")).toBeUndefined();
  });

  it("picks the most recently updated session's repoAvatar for a project (iOS Project.face)", () => {
    const older = `/v1/blobs/${"1".repeat(32)}?session=s1`;
    const newer = `/v1/blobs/${"2".repeat(32)}?session=s2`;
    expect(
      pickProjectRepoAvatar([
        { id: "s1", updatedAt: 100, repoAvatar: older },
        { id: "s3", updatedAt: 300, repoAvatar: undefined },
        { id: "s2", updatedAt: 200, repoAvatar: newer },
      ]),
    ).toBe(newer);
    expect(pickProjectRepoAvatar([{ id: "s1", updatedAt: 100 }])).toBeUndefined();
  });
});
