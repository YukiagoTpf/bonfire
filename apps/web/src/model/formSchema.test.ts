import { describe, expect, it } from "vitest";

import { initialFormValues, parseFormSchema, summarizeFormContent, validateFormValues } from "./formSchema";

describe("parseFormSchema", () => {
  it("parses flat MCP/ACP elicitation object schemas with primitives, enums, oneOf and multiselect", () => {
    const schema = JSON.stringify({
      type: "object",
      required: ["env", "token"],
      properties: {
        env: { type: "string", title: "环境", oneOf: [{ const: "staging", title: "预发" }, { const: "prod", title: "线上" }], default: "staging" },
        token: { type: "string", title: "令牌", format: "password", minLength: 4 },
        retries: { type: "integer", title: "重试次数", minimum: 0, maximum: 5, default: 2 },
        dryRun: { type: "boolean", title: "仅演练", default: true },
        tags: { type: "array", title: "标签", items: { type: "string", enum: ["api", "web"] } },
      },
    });
    const parsed = parseFormSchema(schema);
    expect(parsed.ok).toBe(true);
    if (!parsed.ok) return;
    expect(parsed.fields.map((f) => [f.name, f.kind, f.required])).toEqual([
      ["env", "select", true],
      ["token", "string", true],
      ["retries", "integer", false],
      ["dryRun", "boolean", false],
      ["tags", "multiselect", false],
    ]);
    expect(initialFormValues(parsed.fields)).toEqual({
      env: "staging",
      token: "",
      retries: "2",
      dryRun: true,
      tags: [],
    });
  });

  it("allows an empty object schema with no properties", () => {
    const parsed = parseFormSchema(`{"type":"object"}`);
    expect(parsed).toEqual({ ok: true, fields: [] });
  });

  it("fails closed on malformed JSON, unsupported nested types, oversized schemas or too many fields", () => {
    expect(parseFormSchema("{bad").ok).toBe(false);
    expect(parseFormSchema(`{"type":"array"}`).ok).toBe(false);
    expect(parseFormSchema(`{"type":"object","properties":{"nested":{"type":"object"}}}`).ok).toBe(false);
    expect(parseFormSchema(`{"type":"object","properties":{"arr":{"type":"array","items":{"type":"object"}}}}`).ok).toBe(false);
    expect(parseFormSchema(" ".repeat(70_000)).ok).toBe(false);
    const props: Record<string, { type: string }> = {};
    for (let i = 0; i < 60; i++) props[`f${i}`] = { type: "string" };
    expect(parseFormSchema(JSON.stringify({ type: "object", properties: props })).ok).toBe(false);
  });
});

describe("validateFormValues", () => {
  it("validates required, range, length, integer and format constraints and omits empty optional fields", () => {
    const parsed = parseFormSchema(
      JSON.stringify({
        type: "object",
        required: ["email", "count"],
        properties: {
          email: { type: "string", title: "邮箱", format: "email" },
          count: { type: "integer", title: "数量", minimum: 1, maximum: 10 },
          note: { type: "string", title: "备注", minLength: 3 },
          confirm: { type: "boolean", title: "确认" },
        },
      }),
    );
    expect(parsed.ok).toBe(true);
    if (!parsed.ok) return;

    const bad = validateFormValues(parsed.fields, { email: "not-an-email", count: "1.5", note: "a", confirm: false });
    expect(bad.ok).toBe(false);
    if (!bad.ok) {
      expect(bad.errors.email).toBeTruthy();
      expect(bad.errors.count).toBeTruthy();
      expect(bad.errors.note).toBeTruthy();
    }

    const ok = validateFormValues(parsed.fields, { email: "dev@example.com", count: "3", note: "", confirm: true });
    expect(ok).toEqual({
      ok: true,
      content: { email: "dev@example.com", count: 3, confirm: true },
      contentJson: JSON.stringify({ email: "dev@example.com", count: 3, confirm: true }),
    });
  });

  it("summarizes submitted values using field titles and redacts password fields", () => {
    const schema = JSON.stringify({
      type: "object",
      properties: {
        env: { type: "string", title: "环境", oneOf: [{ const: "prod", title: "线上" }] },
        secret: { type: "string", title: "密钥", format: "password" },
        dryRun: { type: "boolean", title: "演练" },
      },
    });
    const summary = summarizeFormContent(schema, JSON.stringify({ env: "prod", secret: "super-secret", dryRun: true }));
    expect(summary).toContain("线上");
    expect(summary).toContain("••••");
    expect(summary).not.toContain("super-secret");
  });
});
