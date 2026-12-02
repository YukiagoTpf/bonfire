// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { HostUnavailableError, hostProblemMessage, type Transport } from "@/model/transport";
import type { EnvView, SessionView } from "@/model/types";
import { TooltipProvider } from "@/ui/Tooltip";

import NewSessionForm from "./NewSessionForm";

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

const stubTransport = {
  listLaunchers: async () => [{ name: "claude-main", agent: "claude" }],
  startSession: async () => {
    throw new Error("not used");
  },
} as unknown as Transport;

const ENVS: EnvView[] = [
  { machineId: "m-1", machineName: "my-mac", envId: "native", name: "本机", online: true, hostState: "ready", launchable: true, hostKind: "runtime", caps: ["ledger"] },
  { machineId: "m-1", machineName: "my-mac", envId: "wsl:Ubuntu", name: "wsl:Ubuntu", online: true, hostState: "ready", launchable: true, hostKind: "runtime", caps: [] },
];

describe("NewSessionForm", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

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

  it("shows 「正在启动 herdr…」 with spinner when chosen env is HOST_STARTING", async () => {
    const startingEnv: EnvView = {
      machineId: "m-1",
      machineName: "my-mac",
      envId: "herdr",
      name: "herdr",
      online: false,
      hostState: "starting",
      launchable: true,
      hostKind: "herdr",
      caps: [],
    };
    await act(async () => {
      root.render(
        <TooltipProvider>
          <NewSessionForm envs={[startingEnv]} machineId="m-1" transport={stubTransport} close={() => {}} opened={() => {}} />
        </TooltipProvider>,
      );
      await Promise.resolve();
    });
    const status = host.querySelector('[role="status"]');
    expect(status?.textContent).toContain("正在启动 herdr…");
    expect(status?.querySelector("svg.animate-spin")).not.toBeNull();
    expect(host.querySelector('[role="alert"]')).toBeNull();
  });

  it("shows 「正在启动 herdr…」 while start on HOST_DOWN is in flight, proceeds once ready, and formats HostUnavailableError cleanly", async () => {
    const downEnv: EnvView = {
      machineId: "m-1",
      machineName: "my-mac",
      envId: "herdr",
      name: "herdr",
      online: false,
      hostState: "down",
      launchable: true,
      hostKind: "herdr",
      caps: [],
    };
    const pending = deferred<SessionView>();
    const transport = {
      listLaunchers: async () => [{ name: "claude-main", agent: "claude" }],
      startSession: vi.fn(() => pending.promise),
    } as unknown as Transport;
    const opened = vi.fn();

    const renderForm = (env: EnvView) => (
      <TooltipProvider>
        <NewSessionForm
          envs={[env]}
          machineId="m-1"
          locations={[{ machineId: "m-1", machineName: "my-mac", envId: "herdr", dir: "/home/me/acme-api" }]}
          transport={transport}
          close={() => {}}
          opened={opened}
        />
      </TooltipProvider>
    );

    await act(async () => {
      root.render(renderForm(downEnv));
      await Promise.resolve();
    });
    expect(host.textContent).not.toContain("正在启动 herdr…");

    const submit = () => host.querySelector<HTMLButtonElement>('button[type="submit"]')!;
    act(() => submit().click());
    expect(host.querySelector('[role="status"]')?.textContent).toContain("正在启动 herdr…");
    expect(host.querySelector('[role="alert"]')).toBeNull();

    // Once daemon finishes starting herdr, the form drops the herdr notice and proceeds as a normal start.
    act(() => {
      root.render(renderForm({ ...downEnv, online: true, hostState: "ready" }));
    });
    expect(host.querySelector('[role="status"]')).toBeNull();
    expect(submit().getAttribute("aria-busy")).toBe("true");

    await act(async () => {
      pending.resolve({ id: "m-1/herdr/claude:1" } as SessionView);
      await Promise.resolve();
    });
    expect(opened).toHaveBeenCalledWith("m-1/herdr/claude:1");

    // Failed start with HostUnavailableError shows plain sentence without 「没开成会话：」 prefix and keeps detail collapsed.
    const failTransport = {
      listLaunchers: async () => [{ name: "claude-main", agent: "claude" }],
      startSession: async () => {
        throw new HostUnavailableError(
          hostProblemMessage({ kind: "start_failed" }),
          "exit status 1: socket in use",
        );
      },
    } as unknown as Transport;
    await act(async () => {
      root.render(
        <TooltipProvider>
          <NewSessionForm
            envs={[downEnv]}
            machineId="m-1"
            locations={[{ machineId: "m-1", machineName: "my-mac", envId: "herdr", dir: "/home/me/acme-api" }]}
            transport={failTransport}
            close={() => {}}
            opened={() => {}}
          />
        </TooltipProvider>,
      );
      await Promise.resolve();
    });
    await act(async () => {
      submit().click();
      await Promise.resolve();
    });
    const alert = host.querySelector('[role="alert"]');
    expect(alert?.textContent).toBe("herdr 没能启动。在电脑上运行 herdr 看看报错，或查看 Bonfire 目录里的 herdr-server.log");
    expect(alert?.textContent).not.toContain("没开成会话");
    expect(alert?.textContent).not.toContain("exit status 1");
    expect(host.textContent).toContain("技术细节");
  });
});
