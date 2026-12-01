import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import type { Transport } from "@/model/transport";
import type { EnvView } from "@/model/types";

import NewSessionForm from "./NewSessionForm";

const stubTransport = {
  listLaunchers: async () => [{ name: "claude-main", agent: "claude" }],
  startSession: async () => {
    throw new Error("not used");
  },
} as unknown as Transport;

const ENVS: EnvView[] = [
  { machineId: "m-1", machineName: "my-mac", envId: "native", name: "本机", online: true, hostKind: "runtime", caps: ["ledger"] },
  { machineId: "m-1", machineName: "my-mac", envId: "wsl:Ubuntu", name: "wsl:Ubuntu", online: true, hostKind: "runtime", caps: [] },
];

describe("NewSessionForm", () => {
  it("renders Field+Select comboboxes, mono Input for working directory, and bottom-right buttons", () => {
    const html = renderToStaticMarkup(
      <NewSessionForm
        envs={ENVS}
        machineId="m-1"
        locations={[{ machineId: "m-1", machineName: "my-mac", envId: "native", dir: "/home/me/acme-api" }]}
        transport={stubTransport}
        close={() => {}}
        opened={() => {}}
      />,
    );
    expect(html).toContain("电脑与环境");
    expect(html).toContain("启动配置");
    expect(html).toContain("工作目录");
    expect(html).toContain('role="combobox"');
    expect(html).toContain("my-mac · 本机");
    expect(html).toContain("font-mono");
    expect(html).toContain('value="/home/me/acme-api"');
    expect(html).toContain("返回本机");
    expect(html).toContain("开启会话");
    expect(html).toContain("justify-end");
  });

  it("renders EmptyState when no launchable environments exist", () => {
    const html = renderToStaticMarkup(
      <NewSessionForm envs={[]} transport={stubTransport} close={() => {}} closeLabel="取消" opened={() => {}} />,
    );
    expect(html).toContain("没有可用的运行环境");
    expect(html).toContain("取消");
  });
});
