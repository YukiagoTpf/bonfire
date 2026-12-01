import { safeMediaUrl } from "./attachments";
import { FIRE_KEEPER_FAMILY } from "./avatarImage";

/** Built-in model families matching iOS `PersonaFamilies` and docs/protocol.md §5.3. */
export const OTHER_FAMILY = "other" as const;

export const PERSONA_FAMILIES = [
  "claude",
  "gpt",
  "deepseek",
  "gemini",
  "kimi",
  "qwen",
  "glm",
  "grok",
  "mistral",
  "llama",
  "minimax",
  "doubao",
  OTHER_FAMILY,
] as const;

export type PersonaFamily = (typeof PERSONA_FAMILIES)[number];

const FAMILY_NAMES = new Map<string, string>([
  ["claude", "Claude"], ["gpt", "GPT"], ["deepseek", "DeepSeek"], ["gemini", "Gemini"],
  ["kimi", "Kimi"], ["qwen", "Qwen"], ["glm", "GLM"], ["grok", "Grok"],
  ["mistral", "Mistral"], ["llama", "Llama"], ["minimax", "MiniMax"], ["doubao", "豆包"],
  [OTHER_FAMILY, "其它模型"], [FIRE_KEEPER_FAMILY, "Fire Keeper"],
]);

export function personaFamilyName(family: string): string {
  return FAMILY_NAMES.get(family) ?? family;
}

const VALID_FAMILY = /^[a-z0-9][a-z0-9._-]{0,31}$/u;
const SAFE_PERSONA_PATH = /^\/v1\/personas\/[a-z0-9][a-z0-9._-]{0,31}(?:\?[^#]*)?$/u;
const SAFE_DATA_IMAGE = /^data:image\/(?:png|jpeg|webp);base64,[A-Za-z0-9+/=]+$/u;

const PREFIX_TABLE: ReadonlyArray<{ family: PersonaFamily; prefixes: readonly string[] }> = [
  { family: "claude", prefixes: ["claude", "opus", "sonnet", "haiku"] },
  { family: "gpt", prefixes: ["gpt", "chatgpt", "codex"] },
  { family: "deepseek", prefixes: ["deepseek"] },
  { family: "gemini", prefixes: ["gemini", "gemma"] },
  { family: "kimi", prefixes: ["kimi", "moonshot"] },
  { family: "qwen", prefixes: ["qwen", "qwq"] },
  { family: "glm", prefixes: ["glm", "chatglm", "codegeex"] },
  { family: "grok", prefixes: ["grok"] },
  { family: "mistral", prefixes: ["mistral", "codestral", "devstral", "magistral", "ministral", "pixtral"] },
  { family: "llama", prefixes: ["llama", "codellama"] },
  { family: "minimax", prefixes: ["minimax", "abab"] },
  { family: "doubao", prefixes: ["doubao", "seed"] },
];

const PROVIDERS: Readonly<Record<string, PersonaFamily>> = {
  anthropic: "claude",
  openai: "gpt",
  google: "gemini",
};

const SUBSTRING_WORDS: ReadonlyArray<readonly [string, PersonaFamily]> = [
  ["claude", "claude"],
  ["anthropic", "claude"],
  ["gpt", "gpt"],
  ["openai", "gpt"],
  ["deepseek", "deepseek"],
  ["gemini", "gemini"],
  ["kimi", "kimi"],
  ["moonshot", "kimi"],
  ["qwen", "qwen"],
  ["glm", "glm"],
  ["zhipu", "glm"],
  ["grok", "grok"],
  ["minimax", "minimax"],
  ["mistral", "mistral"],
  ["llama", "llama"],
  ["doubao", "doubao"],
];

function bareModel(model: string): string {
  let s = model.trim().toLowerCase();
  const bracket = s.lastIndexOf("[");
  if (bracket >= 0 && s.endsWith("]")) {
    s = s.slice(0, bracket).trim();
  }
  return s;
}

function familyByPrefix(segment: string): PersonaFamily | undefined {
  if (!segment) return undefined;
  for (const row of PREFIX_TABLE) {
    if (row.prefixes.some((p) => segment.startsWith(p))) return row.family;
    if (row.family === "gpt" && /^o[0-9]/u.test(segment)) return "gpt";
    if (row.family === "doubao" && /^ep-[0-9]/u.test(segment)) return "doubao";
  }
  return undefined;
}

/**
 * Maps a session's `model` and `agent` to a persona family key, matching iOS
 * `PersonaFamilies.family(model:agent:)` and docs/protocol.md §5.3.
 */
export function modelFamily(model: string, agent: string): PersonaFamily {
  const m = bareModel(model);
  if (!m || m === "default") {
    switch (agent.trim().toLowerCase()) {
      case "claude":
        return "claude";
      case "codex":
        return "gpt";
      default:
        return OTHER_FAMILY;
    }
  }
  const parts = m.split("/");
  const last = parts[parts.length - 1] ?? "";
  const direct = familyByPrefix(last);
  if (direct) return direct;

  for (let i = parts.length - 2; i >= 0; i--) {
    const seg = parts[i] ?? "";
    const provider = PROVIDERS[seg] ?? familyByPrefix(seg);
    if (provider) return provider;
  }

  for (const [word, family] of SUBSTRING_WORDS) {
    if (m.includes(word)) return family;
  }
  return OTHER_FAMILY;
}

/** True when `family` matches the hub's persona key rules (protocol §5.3). */
export function isValidPersonaFamily(family: string): boolean {
  return VALID_FAMILY.test(family);
}

/** Cache-busted `/v1/personas/{family}?v={imageId}` URL; undefined if invalid. */
export function personaImageUrl(family: string, imageId: string): string | undefined {
  if (!isValidPersonaFamily(family) || !imageId.trim()) return undefined;
  return `/v1/personas/${family}?v=${encodeURIComponent(imageId.trim())}`;
}

/**
 * Accepts only same-origin `/v1/personas/{family}`, `blob:` URLs, or raster
 * PNG/JPEG/WebP `data:` URLs (for fixtures). Rejects `fire_keeper` misuse only
 * at the caller when needed; blocks external origins, traversal, and SVG.
 */
export function safePersonaUrl(url: string | undefined): string | undefined {
  const trimmed = url?.trim();
  if (!trimmed) return undefined;
  if (SAFE_PERSONA_PATH.test(trimmed)) return trimmed;
  if (trimmed.startsWith("blob:")) return trimmed;
  if (SAFE_DATA_IMAGE.test(trimmed)) return trimmed;
  return undefined;
}

/** Safe repo avatar URL (`/v1/blobs/{id}?session=...`, `blob:`, or fixture raster `data:`). */
export function safeRepoAvatarUrl(url: string | undefined): string | undefined {
  return safeMediaUrl(url?.trim());
}

/** True when a persona family is for session faces (not the reserved Fire Keeper key). */
export function isModelPersonaFamily(family: string): boolean {
  return isValidPersonaFamily(family) && family !== FIRE_KEEPER_FAMILY;
}

/**
 * Picks a project's repo avatar from its sessions, matching iOS `Project.face`
 * (`Projects.swift:85-87`): the session with a valid `repoAvatar` and the
 * greatest `updatedAt` (tie-broken by id for determinism).
 */
export function pickProjectRepoAvatar(
  sessions: ReadonlyArray<{ id: string; updatedAt: number; repoAvatar?: string }>,
): string | undefined {
  let best: { id: string; updatedAt: number; url: string } | undefined;
  for (const s of sessions) {
    const url = safeRepoAvatarUrl(s.repoAvatar);
    if (!url) continue;
    if (!best || s.updatedAt > best.updatedAt || (s.updatedAt === best.updatedAt && s.id > best.id)) {
      best = { id: s.id, updatedAt: s.updatedAt, url };
    }
  }
  return best?.url;
}
