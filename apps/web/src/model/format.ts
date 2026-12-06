// Numbers and times the way ui-guidelines 11.6 and 11.7 write them.

const pad = (n: number) => String(n).padStart(2, "0");

/** 14:31 */
export function clock(ms: number): string {
  const d = new Date(ms);
  return `${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/** 11/24 14:31 */
export function dateTime(ms: number): string {
  const d = new Date(ms);
  return `${pad(d.getMonth() + 1)}/${pad(d.getDate())} ${clock(ms)}`;
}

/** 25 分钟, 2 小时, 3 天 */
export function duration(ms: number): string {
  const minutes = Math.max(0, Math.round(ms / 60_000));
  if (minutes < 1) return "不到 1 分钟";
  if (minutes < 60) return `${minutes} 分钟`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours} 小时`;
  return `${Math.floor(hours / 24)} 天`;
}

/** Minute-granular elapsed duration for stalled sessions: 12 分钟, 1 小时 5 分钟. */
export function troubleMinutes(ms: number): string {
  const minutes = Math.max(0, Math.floor(ms / 60_000));
  if (minutes < 1) return "不到 1 分钟";
  if (minutes < 60) return `${minutes} 分钟`;
  const hours = Math.floor(minutes / 60);
  const rem = minutes % 60;
  return rem > 0 ? `${hours} 小时 ${rem} 分钟` : `${hours} 小时`;
}

/** 12 分钟没有进展 / 1 小时 5 分钟没有进展. */
export function stalledProgressText(ms: number): string {
  return `${troubleMinutes(ms)}没有进展`;
}

/** A step that runs, to the second: 12 秒, 1 分 3 秒, 1 小时 2 分. */
export function elapsed(ms: number): string {
  const seconds = Math.max(0, Math.floor(ms / 1000));
  if (seconds < 60) return `${seconds} 秒`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes} 分 ${seconds % 60} 秒`;
  return `${Math.floor(minutes / 60)} 小时 ${minutes % 60} 分`;
}

/**
 * A path cut in the middle so its end stays: 「src/…/auth.ts」 (CSS can
 * only cut the end). Anything else longer than `max` is cut at the end.
 */
export function middleTruncate(text: string, max: number): string {
  if (text.length <= max) return text;
  const parts = text.split("/");
  if (parts.length < 3) return `${text.slice(0, max - 1)}…`;
  const first = parts[0] ?? "";
  let tail = parts.at(-1) ?? "";
  for (let i = parts.length - 2; i > 0; i--) {
    const next = `${parts[i]}/${tail}`;
    if (first.length + 3 + next.length > max) break;
    tail = next;
  }
  return `${first}/…/${tail}`;
}

/** How long ago, from the time passed: 刚刚, 4 分钟前, 2 小时前, 3 天前. */
export function agoFor(ms: number): string {
  if (ms < 60_000) return "刚刚";
  return `${duration(ms)}前`;
}

/** 刚刚, 4 分钟前, 2 小时前, then the date. */
export function ago(ms: number, now: number): string {
  const diff = now - ms;
  if (diff < 60_000) return "刚刚";
  if (diff < 24 * 3_600_000) return `${duration(diff)}前`;
  return dateTime(ms);
}

/** Time on a row: today's clock, or the date. */
export function rowTime(ms: number, now: number): string {
  const a = new Date(ms);
  const b = new Date(now);
  const sameDay = a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate();
  return sameDay ? clock(ms) : dateTime(ms).slice(0, 5);
}

/** 90.00K, 1.00M (no 万). */
export function tokens(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(2)}K`;
  return String(n);
}

const compactTokenCount = (n: number) => tokens(n).replace(/\.00([KM])$/u, "$1");

export function compactedText(before?: number, after?: number): string {
  return before && after ? `已压缩上下文 · ${compactTokenCount(before)} → ${compactTokenCount(after)}` : "已压缩上下文";
}

/** 45% */
export function percent(fraction: number): string {
  return `${Math.round(fraction * 100)}%`;
}

/** How full a meter reads: quiet below 80 %, warning from 80 %, danger from 95 % (4.1). */
export function meterLevel(fraction: number): "normal" | "warning" | "danger" {
  return fraction >= 0.95 ? "danger" : fraction >= 0.8 ? "warning" : "normal";
}

/**
 * A model as people call it, as iOS shows it (Controls.swift modelName):
 * Claude's "claude-opus-5-5[1m]" is 「Opus 5.5 · 1M」; others stay as the
 * agent says (ui-guidelines 11.2). A provider in front ("<gateway>/…",
 * Pi's "deepseek/…") is taken off first. Only for showing: requests keep
 * the agent's id.
 */
export function modelName(model: string): string {
  let m = model.slice(model.lastIndexOf("/") + 1);
  const long = m.toLowerCase().endsWith("[1m]");
  if (long) m = m.slice(0, -4);
  if (m.startsWith("claude-")) {
    const parts = m.slice(7).split("-");
    // Numbers make the version; a date at the end does not count.
    const version = parts.filter((p) => p.length < 8 && /^\d+$/u.test(p)).join(".");
    const family = parts.find((p) => !/^\d+$/u.test(p));
    if (family) m = family.charAt(0).toUpperCase() + family.slice(1) + (version ? ` ${version}` : "");
  }
  return long ? `${m} · 1M` : m;
}
