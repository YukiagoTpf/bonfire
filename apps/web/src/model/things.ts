import type { Role, TurnCause, TurnView } from "./types";

/**
 * 按事分组 (docs/layout.md 11.3): one thing is a turn you started plus the
 * turns that follow it without you (background tasks, wake-ups, the agent
 * going on, the team), up to your next words. Turns before your first
 * words are a thing of their own, titled by what started them.
 */
export interface Thing {
  id: string;
  title: string;
  startedAt: number;
  endedAt?: number;
  running: boolean;
  turns: TurnView[];
}

export interface ResultLine {
  turnId: string;
  cause: TurnCause;
  text: string;
  unseen: boolean;
}

const firstLine = (text: string) => text.split("\n", 1)[0]?.trim() ?? "";

/** The digest's two halves: "<asked> → <came of it>". */
function digestParts(digest: string | undefined): { asked?: string; result?: string } {
  if (!digest) return {};
  const at = digest.indexOf("→");
  if (at < 0) return { result: digest.trim() };
  return { asked: digest.slice(0, at).trim(), result: digest.slice(at + 1).trim() };
}

function teamTitle(role: Role, turns: TurnView[], keeperWord: string): string {
  if (role === "leader") return `${keeperWord} 派的任务`;
  if (role === "worker") return "Leader 派的任务";
  return resultOf(turns[0]) || "开头";
}

/** What a turn came to: the digest's second half, else the first sentence of its last words. */
export function resultOf(turn: TurnView | undefined): string {
  if (!turn) return "";
  const { result } = digestParts(turn.digest);
  if (result) return result;
  const lastText = turn.blocks.findLast((b) => b.kind === "text");
  if (lastText?.kind !== "text") return "";
  const sentence = firstLine(lastText.text).split(/(?<=[。！？.!?])/u)[0] ?? "";
  return sentence.replace(/[*`#>]/gu, "").trim();
}

export function groupThings(turns: TurnView[], role: Role, keeperWord = "Keeper"): Thing[] {
  const things: Thing[] = [];
  for (const turn of turns) {
    const current = things.at(-1);
    if (turn.cause === "you" || !current) {
      things.push({
        id: turn.id,
        title: "",
        startedAt: turn.startedAt,
        running: false,
        turns: [turn],
      });
    } else {
      current.turns.push(turn);
    }
  }
  for (const thing of things) {
    const first = thing.turns[0];
    const last = thing.turns.at(-1);
    if (!first || !last) continue;
    thing.running = thing.turns.some((t) => t.state === "running");
    thing.endedAt = thing.running ? undefined : last.endedAt;
    if (first.cause === "you") {
      thing.title = digestParts(first.digest).asked || firstLine(first.prompt) || first.attachments?.[0]?.name || (first.attachments?.length ? "附件" : "");
    } else if (first.cause === "team") thing.title = teamTitle(role, thing.turns, keeperWord);
    else thing.title = firstLine(first.prompt);
  }
  return things;
}

/** A thing's result lines, at most `max`; the rest are counted. */
export function resultLines(thing: Thing, max = 3): { lines: ResultLine[]; more: number } {
  const all = thing.turns
    .map((turn) => ({ turnId: turn.id, cause: turn.cause, text: resultOf(turn), unseen: Boolean(turn.unseen) }))
    .filter((line) => line.text !== "");
  return { lines: all.slice(-max), more: Math.max(0, all.length - max) };
}

/** The last two things are open unless the user said otherwise (11.3). */
export function openByDefault(things: Thing[]): Set<string> {
  return new Set(things.slice(-2).map((t) => t.id));
}
