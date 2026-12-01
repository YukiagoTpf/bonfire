import type { SetupItem } from "@/model/types";
import type { SetupCheck } from "@/protocol/bonfire/v1/types_pb";

const agentNames = new Map([
  ["claude", "Claude Code"], ["codex", "Codex"], ["pi", "Pi"], ["agy", "Antigravity CLI"],
]);

function supportedHerdr(version: string): boolean {
  const match = /([0-9]+)\.([0-9]+)\.([0-9]+)/u.exec(version);
  if (!match) return false;
  const [, major, minor, patch] = match.map(Number);
  return major! > 0 || minor! > 9 || (minor === 9 && patch! >= 2);
}

export function setupItems(check: SetupCheck): SetupItem[] {
  const herdr = check.herdrVersion.trim();
  let status: Pick<SetupItem, "detail" | "fix">;
  if (check.herdrOk) status = { detail: herdr || "在运行", fix: "" };
  else if (!herdr) status = { detail: "没找到", fix: "装 herdr 0.9.2 以上，再在电脑上运行 bonfire install" };
  else if (supportedHerdr(herdr)) status = { detail: `${herdr} · 没在运行`, fix: "在终端里打开 herdr，agent 都在它里面跑" };
  else status = { detail: herdr, fix: "运行 herdr update，升到 0.9.2 以上" };
  const items: SetupItem[] = [{ name: "herdr", ok: check.herdrOk, ...status }];
  for (const agent of check.agents) {
    const name = agentNames.get(agent.name) ?? agent.name;
    const version = agent.version.trim() || "已装";
    if (!agent.found) items.push({ name, ok: false, detail: "没装", fix: "" });
    else if (agent.hooksOk) items.push({ name, ok: true, detail: version, fix: "" });
    else {
      const integration = agent.name === "agy" ? "antigravity-cli" : agent.name;
      items.push({ name, ok: false, detail: `${version} · herdr 集成没装好`, fix: `运行 herdr integration install ${integration}` });
    }
  }
  if (check.agents.length && check.agents.every((agent) => !agent.found)) {
    items.push({ name: "agent", ok: false, detail: "一个都没装", fix: "装 Claude Code、Codex、Pi 或 Antigravity CLI，再在电脑上运行 bonfire install" });
  }
  return items;
}
