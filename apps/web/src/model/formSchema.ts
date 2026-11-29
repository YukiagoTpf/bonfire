// JSON Schema parsing, validation and summary for FormRequest cards
// (docs/protocol.md §7.1–7.2). Covers flat MCP/ACP elicitation object
// schemas (string, number, integer, boolean, enum/oneOf single-select,
// array-of-enum multi-select) and fails closed on malformed, oversized
// or unsupported nested schemas.

const MAX_SCHEMA_BYTES = 64 * 1024;
const MAX_FIELDS = 50;
const MAX_OPTIONS = 100;
const MAX_SUMMARY_ITEMS = 4;

const FORBIDDEN_KEYS = new Set(["__proto__", "constructor", "prototype"]);
const STRING_FORMATS = new Set(["email", "uri", "date", "date-time", "password"] as const);
type StringFormat = "email" | "uri" | "date" | "date-time" | "password";

export interface FormOption {
  value: string;
  label: string;
}

interface BaseField {
  name: string;
  label: string;
  description?: string;
  required: boolean;
}

export type FormField =
  | (BaseField & {
      kind: "string";
      format?: StringFormat;
      minLength?: number;
      maxLength?: number;
      defaultValue?: string;
    })
  | (BaseField & {
      kind: "number" | "integer";
      minimum?: number;
      maximum?: number;
      defaultValue?: number;
    })
  | (BaseField & {
      kind: "boolean";
      defaultValue?: boolean;
    })
  | (BaseField & {
      kind: "select";
      options: FormOption[];
      defaultValue?: string;
    })
  | (BaseField & {
      kind: "multiselect";
      options: FormOption[];
      minItems?: number;
      maxItems?: number;
      defaultValue?: string[];
    });

export type FormParseResult = { ok: true; fields: FormField[] } | { ok: false; reason: string };

export type FormValues = Record<string, string | boolean | string[]>;

export type FormValidationResult =
  | { ok: true; content: Record<string, unknown>; contentJson: string }
  | { ok: false; errors: Record<string, string> };

const UNSUPPORTED_MSG = "这个表单包含暂不支持的字段，请在电脑上处理，或在这里拒绝。";

function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

function finiteNumber(v: unknown): number | undefined {
  return typeof v === "number" && Number.isFinite(v) ? v : undefined;
}

function readStringOptions(obj: Record<string, unknown>): FormOption[] | null | "invalid" {
  if (obj.enum !== undefined) {
    if (!Array.isArray(obj.enum) || obj.enum.length === 0 || obj.enum.length > MAX_OPTIONS) return "invalid";
    const names = Array.isArray(obj.enumNames) ? obj.enumNames : [];
    const options: FormOption[] = [];
    for (let i = 0; i < obj.enum.length; i++) {
      const value = obj.enum[i];
      if (typeof value !== "string") return "invalid";
      const rawName = names[i];
      options.push({ value, label: typeof rawName === "string" && rawName.trim() ? rawName.trim() : value });
    }
    return options;
  }
  const variants = obj.oneOf !== undefined ? obj.oneOf : obj.anyOf;
  if (variants !== undefined) {
    if (!Array.isArray(variants) || variants.length === 0 || variants.length > MAX_OPTIONS) return "invalid";
    const options: FormOption[] = [];
    for (const entry of variants) {
      if (!isRecord(entry) || typeof entry.const !== "string") return "invalid";
      const label = typeof entry.title === "string" && entry.title.trim() ? entry.title.trim() : entry.const;
      options.push({ value: entry.const, label });
    }
    return options;
  }
  return null;
}

/** Parses a FormRequest JSON Schema into renderable fields, failing closed on bounds or unsupported types. */
export function parseFormSchema(schemaJson: string): FormParseResult {
  if (schemaJson.length > MAX_SCHEMA_BYTES || new TextEncoder().encode(schemaJson).byteLength > MAX_SCHEMA_BYTES) {
    return { ok: false, reason: "这个表单结构太大，暂不支持在这里填写，请在电脑上处理。" };
  }
  if (!schemaJson.trim()) return { ok: true, fields: [] };
  let raw: unknown;
  try {
    raw = JSON.parse(schemaJson);
  } catch {
    return { ok: false, reason: "表单结构有误，暂不支持在这里填写，请在电脑上处理。" };
  }
  if (!isRecord(raw)) return { ok: false, reason: UNSUPPORTED_MSG };
  if (raw.type !== undefined && raw.type !== "object") return { ok: false, reason: UNSUPPORTED_MSG };
  if (raw.properties === undefined) return { ok: true, fields: [] };
  if (!isRecord(raw.properties)) return { ok: false, reason: UNSUPPORTED_MSG };

  const entries = Object.entries(raw.properties);
  if (entries.length > MAX_FIELDS) {
    return { ok: false, reason: "这个表单字段太多，暂不支持在这里填写，请在电脑上处理。" };
  }

  const requiredSet = new Set<string>(
    Array.isArray(raw.required) ? raw.required.filter((item): item is string => typeof item === "string") : [],
  );

  const fields: FormField[] = [];
  for (const [name, prop] of entries) {
    if (!name || FORBIDDEN_KEYS.has(name) || !isRecord(prop)) return { ok: false, reason: UNSUPPORTED_MSG };
    const label = typeof prop.title === "string" && prop.title.trim() ? prop.title.trim() : name;
    const description = typeof prop.description === "string" && prop.description.trim() ? prop.description.trim() : undefined;
    const base: BaseField = { name, label, ...(description ? { description } : {}), required: requiredSet.has(name) };

    const type = prop.type;
    if (type === "string" || (type === undefined && (prop.enum !== undefined || prop.oneOf !== undefined || prop.anyOf !== undefined))) {
      const options = readStringOptions(prop);
      if (options === "invalid") return { ok: false, reason: UNSUPPORTED_MSG };
      if (options) {
        const defaultValue = typeof prop.default === "string" && options.some((o) => o.value === prop.default) ? prop.default : undefined;
        fields.push({ ...base, kind: "select", options, ...(defaultValue !== undefined ? { defaultValue } : {}) });
        continue;
      }
      const fmt = typeof prop.format === "string" && STRING_FORMATS.has(prop.format as StringFormat) ? (prop.format as StringFormat) : undefined;
      const minLength = finiteNumber(prop.minLength);
      const maxLength = finiteNumber(prop.maxLength);
      const defaultValue = typeof prop.default === "string" ? prop.default : undefined;
      fields.push({
        ...base,
        kind: "string",
        ...(fmt ? { format: fmt } : {}),
        ...(minLength !== undefined ? { minLength } : {}),
        ...(maxLength !== undefined ? { maxLength } : {}),
        ...(defaultValue !== undefined ? { defaultValue } : {}),
      });
      continue;
    }

    if (type === "number" || type === "integer") {
      const minimum = finiteNumber(prop.minimum);
      const maximum = finiteNumber(prop.maximum);
      const defaultValue = finiteNumber(prop.default);
      fields.push({
        ...base,
        kind: type,
        ...(minimum !== undefined ? { minimum } : {}),
        ...(maximum !== undefined ? { maximum } : {}),
        ...(defaultValue !== undefined ? { defaultValue } : {}),
      });
      continue;
    }

    if (type === "boolean") {
      const defaultValue = typeof prop.default === "boolean" ? prop.default : undefined;
      fields.push({ ...base, kind: "boolean", ...(defaultValue !== undefined ? { defaultValue } : {}) });
      continue;
    }

    if (type === "array") {
      if (!isRecord(prop.items)) return { ok: false, reason: UNSUPPORTED_MSG };
      if (prop.items.type !== undefined && prop.items.type !== "string") return { ok: false, reason: UNSUPPORTED_MSG };
      const options = readStringOptions(prop.items);
      if (!options || options === "invalid") return { ok: false, reason: UNSUPPORTED_MSG };
      const optionSet = new Set(options.map((o) => o.value));
      const defaultValue = Array.isArray(prop.default)
        ? prop.default.filter((item): item is string => typeof item === "string" && optionSet.has(item))
        : undefined;
      const minItems = finiteNumber(prop.minItems);
      const maxItems = finiteNumber(prop.maxItems);
      fields.push({
        ...base,
        kind: "multiselect",
        options,
        ...(minItems !== undefined ? { minItems } : {}),
        ...(maxItems !== undefined ? { maxItems } : {}),
        ...(defaultValue !== undefined ? { defaultValue } : {}),
      });
      continue;
    }

    return { ok: false, reason: UNSUPPORTED_MSG };
  }

  return { ok: true, fields };
}

/** Builds initial controlled input values from parsed field defaults. */
export function initialFormValues(fields: readonly FormField[]): FormValues {
  const values: FormValues = {};
  for (const field of fields) {
    switch (field.kind) {
      case "string":
      case "select":
        values[field.name] = field.defaultValue ?? "";
        break;
      case "number":
      case "integer":
        values[field.name] = field.defaultValue !== undefined ? String(field.defaultValue) : "";
        break;
      case "boolean":
        values[field.name] = field.defaultValue ?? false;
        break;
      case "multiselect":
        values[field.name] = field.defaultValue ? [...field.defaultValue] : [];
        break;
    }
  }
  return values;
}

const SIMPLE_EMAIL = /^[^\s@]+@[^\s@]+\.[^\s@]+$/u;

function isValidUri(value: string): boolean {
  try {
    const parsed = new URL(value);
    return parsed.protocol === "http:" || parsed.protocol === "https:";
  } catch {
    return false;
  }
}

/** Validates user input against parsed schema fields and produces the JSON object for FormDecision.content_json. */
export function validateFormValues(fields: readonly FormField[], values: FormValues): FormValidationResult {
  const errors: Record<string, string> = {};
  const content: Record<string, unknown> = {};

  for (const field of fields) {
    const raw = values[field.name];
    switch (field.kind) {
      case "string": {
        const text = typeof raw === "string" ? raw : "";
        if (!text.trim()) {
          if (field.required) errors[field.name] = `请填写「${field.label}」`;
          break;
        }
        if (field.minLength !== undefined && text.length < field.minLength) {
          errors[field.name] = `至少填 ${field.minLength} 个字`;
          break;
        }
        if (field.maxLength !== undefined && text.length > field.maxLength) {
          errors[field.name] = `最多填 ${field.maxLength} 个字`;
          break;
        }
        if (field.format === "email" && !SIMPLE_EMAIL.test(text.trim())) {
          errors[field.name] = "请输入有效的邮箱地址";
          break;
        }
        if (field.format === "uri" && !isValidUri(text.trim())) {
          errors[field.name] = "请输入有效的网址";
          break;
        }
        content[field.name] = text;
        break;
      }
      case "select": {
        const text = typeof raw === "string" ? raw : "";
        if (!text) {
          if (field.required) errors[field.name] = `请选择「${field.label}」`;
          break;
        }
        if (!field.options.some((o) => o.value === text)) {
          errors[field.name] = "请选择列表中的一项";
          break;
        }
        content[field.name] = text;
        break;
      }
      case "number":
      case "integer": {
        const text = typeof raw === "string" ? raw.trim() : "";
        if (!text) {
          if (field.required) errors[field.name] = `请填写「${field.label}」`;
          break;
        }
        const n = Number(text);
        if (!Number.isFinite(n)) {
          errors[field.name] = "请输入数字";
          break;
        }
        if (field.kind === "integer" && !Number.isInteger(n)) {
          errors[field.name] = "请输入整数";
          break;
        }
        if (field.minimum !== undefined && n < field.minimum) {
          errors[field.name] = `不能小于 ${field.minimum}`;
          break;
        }
        if (field.maximum !== undefined && n > field.maximum) {
          errors[field.name] = `不能大于 ${field.maximum}`;
          break;
        }
        content[field.name] = n;
        break;
      }
      case "boolean": {
        content[field.name] = Boolean(raw);
        break;
      }
      case "multiselect": {
        const allowed = new Set(field.options.map((o) => o.value));
        const picked = Array.isArray(raw) ? raw.filter((v): v is string => typeof v === "string" && allowed.has(v)) : [];
        if (picked.length === 0) {
          if (field.required || (field.minItems !== undefined && field.minItems > 0)) {
            errors[field.name] = `请至少选 ${Math.max(1, field.minItems ?? 1)} 项`;
          }
          break;
        }
        if (field.minItems !== undefined && picked.length < field.minItems) {
          errors[field.name] = `请至少选 ${field.minItems} 项`;
          break;
        }
        if (field.maxItems !== undefined && picked.length > field.maxItems) {
          errors[field.name] = `最多选 ${field.maxItems} 项`;
          break;
        }
        content[field.name] = picked;
        break;
      }
    }
  }

  if (Object.keys(errors).length > 0) return { ok: false, errors };
  return { ok: true, content, contentJson: JSON.stringify(content) };
}

function formatValue(field: FormField | undefined, value: unknown): string {
  if (field?.kind === "string" && field.format === "password") return "••••";
  if (typeof value === "boolean") return value ? "是" : "否";
  if (typeof value === "number") return String(value);
  if (typeof value === "string") {
    if (field?.kind === "select") return field.options.find((o) => o.value === value)?.label ?? value;
    return value;
  }
  if (Array.isArray(value)) {
    return value
      .map((item) => {
        const s = String(item);
        return field?.kind === "multiselect" ? (field.options.find((o) => o.value === s)?.label ?? s) : s;
      })
      .join("、");
  }
  return "";
}

/** One-line summary of submitted form values for the resolved card line, redacting password fields. */
export function summarizeFormContent(schemaJson: string, contentJson: string | undefined): string {
  if (!contentJson?.trim()) return "";
  let raw: unknown;
  try {
    raw = JSON.parse(contentJson);
  } catch {
    return "";
  }
  if (!isRecord(raw)) return "";
  const parsed = parseFormSchema(schemaJson);
  const byName = new Map<string, FormField>(parsed.ok ? parsed.fields.map((f) => [f.name, f]) : []);
  const entries = Object.entries(raw).filter(([, v]) => v !== undefined && v !== null && v !== "");
  if (entries.length === 0) return "";
  const parts = entries.slice(0, MAX_SUMMARY_ITEMS).map(([key, value]) => {
    const field = byName.get(key);
    const label = field?.label ?? key;
    const shown = formatValue(field, value);
    return shown ? `${label}：${shown}` : label;
  });
  return entries.length > MAX_SUMMARY_ITEMS ? `${parts.join("；")} 等 ${entries.length} 项` : parts.join("；");
}
