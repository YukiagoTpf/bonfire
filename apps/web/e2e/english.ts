// Which English a user may see (ui-guidelines 11.2, 11.8): the names of
// things (Bonfire's own and the agents'), the agents' own words (models,
// effort, permission modes), keys, and whatever the agent or the user
// wrote (titles, prompts, commands, answers), which the fixtures hold.
// Anything else in English on a screen is a missed translation.

import { readdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

/**
 * Words allowed anywhere, case-insensitive. The start is the list the
 * daemon's error-message audit uses (agent and launcher names, the CLI's
 * commands); then Bonfire's names, the team's roles, the agents' own
 * settings words and key names (ui-guidelines 11.2, 11.8).
 */
export const ALLOWED_WORDS = new Set(
  [
    // The daemon's audit list.
    "bonfire",
    "herdr",
    "android",
    "build",
    "update",
    "doctor",
    "agent",
    "claude",
    "codex",
    "pi",
    "grok",
    "agy",
    "pdf",
    // Bonfire's names and the team (11.8).
    "firelink",
    "keeper",
    "leader",
    "worker",
    "code",
    // The UI's names (11.8, docs/layout.md section 12): the Fire Keeper,
    // 「acme-api Keeper」, the Agents page and its 「Agents 规则」.
    "fire",
    "smith",
    "agents",
    // The agents' own words (11.2).
    "token",
    "gpt",
    "deepseek",
    "gemini",
    "kimi",
    "qwen",
    "glm",
    "mistral",
    "llama",
    "minimax",
    "low",
    "medium",
    "high",
    "xhigh",
    "max",
    "off",
    "auto",
    "plan",
    "accept",
    "edits",
    "default",
    "ask",
    "don't",
    "bypass",
    "permissions",
    // Units after numbers (11.6): 90.00K, 1.00M, file sizes (B, KB, MB, GB).
    "k",
    "m",
    "b",
    "kb",
    "mb",
    "gb",
    // A Leader's Workers after their count: 3W (LeaderStatusLine).
    "w",
    // Keys, in hover labels.
    "esc",
    "tab",
    "c",
    "enter",
    "alt",
    "shift",
    // The Fire Keeper's shortcut: ⌘J, Ctrl+J (ShellPager).
    "ctrl",
    "j",
    // L3 ledger & Fire Keeper roles/sources (docs/layout.md §12.7).
    "git",
    "worktree",
    "owner",
    // P1b machine plugins (docs/layout.md §12.8).
    "mcp",
    "tls",
    "https",
    "wss",
    "sha",
    // Platform and product names shown by sign-in and invite sheets.
    "macOS",
    "Linux",
    "Windows",
    "PowerShell",
    "iPad",
    // herdr diagnostics log filename (herdr-server.log).
    "server",
    "log",
    // Path example in AddProjectSheet placeholder (~/code/app).
    "app",
    // Headless move confirm sheet copy (handoff.md).
    "handoff",
    "md",
    // What agents and users wrote in the gallery's own samples
    // (src/dev/gallery/), which are not in the fixtures.
    "bun",
    "rules",
    "html",
    "overloaded",
  ].map((w) => w.toLowerCase()),
);

const FIXTURES = fileURLToPath(new URL("../src/dev/fixtures/", import.meta.url));

/** Every word in the fixtures' strings: what agents and users wrote, which is theirs to keep. */
export function fixtureWords(): Set<string> {
  const words = new Set<string>();
  for (const file of readdirSync(FIXTURES)) {
    if (!file.endsWith(".ts")) continue;
    const source = readFileSync(FIXTURES + file, "utf8");
    for (const literal of source.match(/"(?:[^"\\\n]|\\.)*"|`(?:[^`\\]|\\.)*`|'(?:[^'\\\n]|\\.)*'/gu) ?? []) {
      for (const word of literal.match(/[A-Za-z][A-Za-z0-9]*(?:'[A-Za-z]+)?/gu) ?? []) words.add(word.toLowerCase());
    }
  }
  return words;
}
