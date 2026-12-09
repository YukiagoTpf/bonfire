import type { StartRole } from "./startPrefs";

export const DEFAULT_BASE_BRANCH = "main";

const MAX_SLUG_TOKENS = 3;
const MAX_SLUG_LENGTH = 28;
const MAX_BRANCH_LENGTH = 48;

const EN_STOPWORDS = new Set([
  "a",
  "an",
  "and",
  "are",
  "as",
  "at",
  "be",
  "by",
  "for",
  "from",
  "in",
  "into",
  "is",
  "it",
  "of",
  "on",
  "or",
  "that",
  "the",
  "this",
  "to",
  "with",
]);

function formatMonthDay(nowMs: number): string {
  const date = new Date(nowMs);
  const month = String(date.getMonth() + 1).padStart(2, "0");
  const day = String(date.getDate()).padStart(2, "0");
  return `${month}${day}`;
}

/** Generates a 4-character lowercase hex suffix once per draft so fallback slugs do not flicker. */
export function randomHex4(): string {
  if (typeof crypto !== "undefined" && typeof crypto.getRandomValues === "function") {
    const bytes = new Uint8Array(2);
    crypto.getRandomValues(bytes);
    return ((bytes[0]! << 8) | bytes[1]!).toString(16).padStart(4, "0");
  }
  return Math.floor(Math.random() * 0x10000)
    .toString(16)
    .padStart(4, "0");
}

function normalizeHex4(raw: string | undefined): string {
  if (raw && /^[0-9a-f]{4}$/iu.test(raw)) return raw.toLowerCase();
  return randomHex4();
}

/**
 * First non-empty line of the message, capped to one sentence so it can double
 * as the initial Leader task title.
 */
export function firstSentenceTitle(message: string, fallback = "新任务"): string {
  const line = message
    .split(/\r?\n/u)
    .map((part) => part.trim())
    .find((part) => part.length > 0);
  if (!line) return fallback;
  const sentence = line.split(/[。！？!?]|(?:\.\s+)/u)[0]?.trim() || line;
  const chars = [...sentence];
  return chars.length > 60 ? `${chars.slice(0, 59).join("")}…` : sentence;
}

/**
 * Sanitizes a user-edited or generated branch name into safe ASCII git ref
 * characters: lowercase letters, digits, hyphens, dots and slashes, capped at
 * 48 characters.
 */
export function sanitizeBranchName(raw: string): string {
  const normalized = raw
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9/_.-]+/gu, "-")
    .replace(/\/+/gu, "/")
    .replace(/-+/gu, "-")
    .replace(/\.+/gu, ".")
    .replace(/^[-/.]+|[-/.]+$/gu, "");
  if (!normalized) return "";
  return normalized.slice(0, MAX_BRANCH_LENGTH).replace(/[-/.]+$/gu, "");
}

/**
 * Derives a short ASCII worktree branch slug from the first non-empty line
 * (Branch name rule A):
 * 1. Extract ASCII alphanumeric words (`[a-z0-9]`, lowercase), drop short
 *    English stopwords and pure numbers, deduplicate, keep up to 3 words,
 *    max 28 chars, joined by `-`.
 * 2. If none match (empty or non-ASCII message), fall back to
 *    `leader-<MMDD>-<4 random hex>` or `session-<MMDD>-<4 random hex>`.
 *    Pass `fallbackHex` generated once per draft so the fallback does not
 *    flicker while typing.
 */
export function worktreeSlug(
  firstMessage: string,
  options: { role?: StartRole; now?: number; fallbackHex?: string } = {},
): string {
  const role = options.role ?? "leader";
  const stamp = formatMonthDay(options.now ?? Date.now());
  const fallback = `${role}-${stamp}-${normalizeHex4(options.fallbackHex)}`;
  const line = firstMessage
    .split(/\r?\n/u)
    .map((part) => part.trim())
    .find((part) => part.length > 0);
  if (!line) return fallback;

  const tokens: string[] = [];
  const seen = new Set<string>();
  for (const match of line.matchAll(/[A-Za-z0-9]+/gu)) {
    const word = match[0].toLowerCase();
    if (word.length < 2 || EN_STOPWORDS.has(word) || /^\d+$/u.test(word) || seen.has(word)) {
      continue;
    }
    seen.add(word);
    tokens.push(word);
    if (tokens.length >= MAX_SLUG_TOKENS) break;
  }

  if (tokens.length === 0) return fallback;

  let slug = "";
  for (const token of tokens) {
    const next = slug ? `${slug}-${token}` : token;
    if (next.length > MAX_SLUG_LENGTH) break;
    slug = next;
  }
  return sanitizeBranchName(slug) || fallback;
}

/**
 * Formats `<repo>/.bonfire/worktrees/<name>` preserving the repository path's
 * separator style and collapsing slashes in the branch leaf to `-`.
 */
export function worktreePath(repoDir: string, branchName: string): string {
  const cleanDir = repoDir.replace(/[\\/]+$/u, "");
  const sep = cleanDir.includes("\\") && !cleanDir.includes("/") ? "\\" : "/";
  const leaf = sanitizeBranchName(branchName).replace(/\//gu, "-") || "worktree";
  if (!cleanDir) return `.bonfire${sep}worktrees${sep}${leaf}`;
  return `${cleanDir}${sep}.bonfire${sep}worktrees${sep}${leaf}`;
}
