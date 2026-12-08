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

/**
 * Mockup-only Chinese-to-English glossary used in Phase 1 so pure-Chinese demo
 * prompts (e.g. 「给结账页加上优惠券输入和校验」 -> `checkout-coupon-validate`)
 * produce readable branch previews.
 *
 * IMPORTANT (Phase 2 production rule): the real implementation must NOT depend
 * on a fixed Chinese word list. When the first message contains no ASCII words,
 * it should fall back directly to `<role>-<MMDD>-<4 hex>` (e.g.
 * `leader-1124-a3f9`) and keep the branch name editable in the popover.
 */
const ZH_GLOSSARY: ReadonlyArray<readonly [string, string]> = [
  ["开始页", "start-page"],
  ["优惠券", "coupon"],
  ["工作区", "workspace"],
  ["工作流", "workflow"],
  ["输入框", "composer"],
  ["侧边栏", "sidebar"],
  ["快捷键", "shortcut"],
  ["数据库", "db"],
  ["稳定性", "stability"],
  ["兼容性", "compat"],
  ["连接池", "pool"],
  ["状态栏", "statusbar"],
  ["工具栏", "toolbar"],
  ["命令行", "cli"],
  ["自动化", "auto"],
  ["修复", "fix"],
  ["登录", "login"],
  ["超时", "timeout"],
  ["结账", "checkout"],
  ["校验", "validate"],
  ["验证", "verify"],
  ["测试", "test"],
  ["压测", "bench"],
  ["优化", "perf"],
  ["提速", "speedup"],
  ["重构", "refactor"],
  ["文档", "docs"],
  ["样式", "style"],
  ["界面", "ui"],
  ["页面", "page"],
  ["接口", "api"],
  ["缓存", "cache"],
  ["索引", "index"],
  ["配置", "config"],
  ["权限", "auth"],
  ["搜索", "search"],
  ["上传", "upload"],
  ["下载", "download"],
  ["列表", "list"],
  ["详情", "detail"],
  ["设置", "settings"],
  ["菜单", "menu"],
  ["弹窗", "dialog"],
  ["面板", "sheet"],
  ["通知", "notify"],
  ["同步", "sync"],
  ["构建", "build"],
  ["发布", "release"],
  ["日志", "log"],
  ["监控", "monitor"],
  ["重连", "reconnect"],
  ["支付", "pay"],
  ["订单", "order"],
  ["用户", "user"],
  ["会话", "session"],
  ["任务", "task"],
  ["按钮", "button"],
  ["表格", "table"],
  ["导航", "nav"],
  ["迁移", "migrate"],
  ["升级", "upgrade"],
  ["插件", "plugin"],
  ["账本", "ledger"],
  ["看板", "board"],
  ["头像", "avatar"],
  ["附件", "attach"],
  ["图片", "image"],
  ["错误", "error"],
  ["报错", "error"],
  ["崩溃", "crash"],
  ["性能", "perf"],
  ["内存", "memory"],
  ["安全", "security"],
  ["清理", "cleanup"],
  ["删除", "remove"],
  ["新增", "add"],
  ["支持", "support"],
  ["拆分", "split"],
  ["合并", "merge"],
  ["修", "fix"],
];

interface PositionedToken {
  index: number;
  end: number;
  token: string;
}

function formatMonthDay(nowMs: number): string {
  const date = new Date(nowMs);
  const month = String(date.getMonth() + 1).padStart(2, "0");
  const day = String(date.getDate()).padStart(2, "0");
  return `${month}${day}`;
}

/** Deterministic 4-hex suffix (FNV-1a 16-bit folded) for non-ASCII fallback slugs. */
function shortHexHash(input: string): string {
  let hash = 0x811c9dc5;
  for (let i = 0; i < input.length; i += 1) {
    hash ^= input.charCodeAt(i);
    hash = Math.imul(hash, 0x01000193) >>> 0;
  }
  const folded = ((hash >>> 16) ^ (hash & 0xffff)) & 0xffff;
  return folded.toString(16).padStart(4, "0");
}

/**
 * First non-empty line of the message, capped to one sentence so it can double
 * as the initial Leader task title and slug source.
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
 * Derives a short ASCII worktree branch slug from the first message.
 *
 * Rule (Phase 1 mockup):
 * 1. Inspect the first non-empty line of the message.
 * 2. Collect ASCII alphanumeric words (skipping short English stopwords) and,
 *    for the Phase 1 mockup only, matched Chinese phrases from `ZH_GLOSSARY`
 *    in source order without overlapping spans.
 * 3. Deduplicate tokens, keep up to 3 tokens, join with `-`, and cap at 28
 *    ASCII characters.
 * 4. If nothing matches (empty input or unmatched Chinese prose), fall back to
 *    `<role>-<MMDD>-<4 hex>` (e.g. `leader-1124-9c4e`).
 *
 * Phase 2 production rule: drop `ZH_GLOSSARY` so branch naming never depends on
 * a fixed Chinese word list — extract ASCII words when present, otherwise fall
 * back directly to `<role>-<MMDD>-<4 hex>`, keeping the field editable in the
 * worktree popover.
 */
export function worktreeSlug(
  firstMessage: string,
  options: { role?: StartRole; now?: number } = {},
): string {
  const role = options.role ?? "leader";
  const line = firstMessage
    .split(/\r?\n/u)
    .map((part) => part.trim())
    .find((part) => part.length > 0);
  const stamp = formatMonthDay(options.now ?? Date.now());
  const fallback = `${role}-${stamp}-${shortHexHash(line ?? `${role}:${stamp}`)}`;
  if (!line) return fallback;

  const found: PositionedToken[] = [];
  const occupied = (start: number, end: number) =>
    found.some((item) => start < item.end && end > item.index);

  // 1. ASCII words/identifiers (at least 2 chars, or a single letter followed by digits).
  for (const match of line.matchAll(/[A-Za-z0-9]+(?:[-_][A-Za-z0-9]+)*/gu)) {
    const raw = match[0];
    const index = match.index ?? 0;
    const end = index + raw.length;
    const parts = raw
      .toLowerCase()
      .split(/[-_]+/u)
      .filter((part) => part.length >= 2 && !EN_STOPWORDS.has(part) && !/^\d+$/u.test(part));
    if (parts.length === 0) continue;
    found.push({ index, end, token: parts.join("-") });
  }

  // 2. Curated Chinese engineering keywords (longest phrases first, non-overlapping).
  for (const [phrase, ascii] of ZH_GLOSSARY) {
    let offset = 0;
    while (offset < line.length) {
      const idx = line.indexOf(phrase, offset);
      if (idx < 0) break;
      const end = idx + phrase.length;
      if (!occupied(idx, end)) {
        found.push({ index: idx, end, token: ascii });
      }
      offset = end;
    }
  }

  if (found.length === 0) return fallback;

  found.sort((a, b) => a.index - b.index);
  const tokens: string[] = [];
  const seen = new Set<string>();
  for (const item of found) {
    for (const part of item.token.split("-")) {
      if (!part || seen.has(part)) continue;
      seen.add(part);
      tokens.push(part);
      if (tokens.length >= MAX_SLUG_TOKENS) break;
    }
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
