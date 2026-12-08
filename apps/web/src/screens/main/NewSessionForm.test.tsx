// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { RUNTIME_DISABLED_MESSAGE } from "@/model/machine";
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

  it("renders the machine picker, launcher and directory fields, and prefills the project directory", () => {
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
    expect(html).toContain("本机 · my-mac");
    expect(html).toContain("启动配置");
    expect(html).toContain("工作目录");
    expect(html).toContain('role="combobox"');
    expect(html).toContain("font-mono");
    expect(html).toContain('value="/home/me/acme-api"');
    expect(html).toContain("返回本机");
    expect(html).toContain("开启会话");
    expect(html).toContain("justify-end");
  });

  it("renders EmptyState when no machine is known", () => {
    const html = renderToStaticMarkup(
      <NewSessionForm envs={[]} transport={stubTransport} close={() => {}} closeLabel="取消" opened={() => {}} />,
    );
    expect(html).toContain("没有可用的电脑");
    expect(html).toContain("取消");
  });

  it("explains how to enable runtime and never offers herdr as a fallback", async () => {
    const herdrOnly: EnvView = {
      machineId: "m-1",
      machineName: "my-mac",
      envId: "native",
      name: "herdr",
      online: true,
      hostState: "ready",
      launchable: true,
      hostKind: "herdr",
      caps: ["folders"],
    };
    const listLaunchers = vi.fn(async () => []);
    const startSession = vi.fn();
    const transport = { listLaunchers, startSession } as unknown as Transport;
    await act(async () => {
      root.render(
        <TooltipProvider>
          <NewSessionForm envs={[herdrOnly]} machineId="m-1" transport={transport} close={() => {}} opened={() => {}} />
        </TooltipProvider>,
      );
      await Promise.resolve();
    });
    expect(host.textContent).toContain(RUNTIME_DISABLED_MESSAGE);
    expect(host.textContent).not.toContain("正在启动 herdr");
    expect(host.querySelector<HTMLButtonElement>('button[type="submit"]')?.disabled).toBe(true);
    expect(listLaunchers).not.toHaveBeenCalled();
    expect(startSession).not.toHaveBeenCalled();
  });

  it("starts in the runtime env for the selected machine", async () => {
    const runtime: EnvView = {
      machineId: "m-1", machineName: "my-mac", envId: "runtime", name: "runtime", online: true,
      hostState: "ready", launchable: true, hostKind: "runtime", caps: [],
    };
    const pending = deferred<SessionView>();
    const startSession = vi.fn(() => pending.promise);
    const transport = {
      listLaunchers: async () => [{ name: "claude-main", agent: "claude" }],
      startSession,
    } as unknown as Transport;
    const opened = vi.fn();

    await act(async () => {
      root.render(
        <TooltipProvider>
          <NewSessionForm
            envs={[runtime]}
            machineId="m-1"
            locations={[{ machineId: "m-1", machineName: "my-mac", envId: "native", dir: "/home/me/acme-api" }]}
            transport={transport}
            close={() => {}}
            opened={opened}
          />
        </TooltipProvider>,
      );
      await Promise.resolve();
    });
    const submit = () => host.querySelector<HTMLButtonElement>('button[type="submit"]')!;
    await act(async () => {
      submit().click();
      await Promise.resolve();
    });
    expect(startSession).toHaveBeenCalledWith({
      machineId: "m-1", envId: "runtime", cwd: "/home/me/acme-api", launcher: "claude-main",
    });
    expect(submit().getAttribute("aria-busy")).toBe("true");
    expect(host.querySelector('[role="alert"]')).toBeNull();

    await act(async () => {
      pending.resolve({ id: "m-1/runtime/claude:1" } as SessionView);
      await Promise.resolve();
    });
    expect(opened).toHaveBeenCalledWith("m-1/runtime/claude:1");
  });

  it("formats HostUnavailableError cleanly and keeps technical details collapsed", async () => {
    const runtime: EnvView = {
      machineId: "m-1", machineName: "my-mac", envId: "runtime", name: "runtime", online: true,
      hostState: "ready", launchable: true, hostKind: "runtime", caps: [],
    };
    const transport = {
      listLaunchers: async () => [{ name: "claude-main", agent: "claude" }],
      startSession: async () => {
        throw new HostUnavailableError(hostProblemMessage({ kind: "start_failed" }), "exit status 1: socket in use");
      },
    } as unknown as Transport;
    await act(async () => {
      root.render(
        <TooltipProvider>
          <NewSessionForm
            envs={[runtime]}
            machineId="m-1"
            locations={[{ machineId: "m-1", machineName: "my-mac", envId: "native", dir: "/home/me/acme-api" }]}
            transport={transport}
            close={() => {}}
            opened={() => {}}
          />
        </TooltipProvider>,
      );
      await Promise.resolve();
    });
    await act(async () => {
      host.querySelector<HTMLButtonElement>('button[type="submit"]')!.click();
      await Promise.resolve();
      await Promise.resolve();
    });
    const alert = host.querySelector('[role="alert"]');
    expect(alert?.textContent).toBe("herdr 没能启动。在电脑上运行 herdr 看看报错，或查看 Bonfire 目录里的 herdr-server.log");
    expect(alert?.textContent).not.toContain("没开成会话");
    expect(alert?.textContent).not.toContain("exit status 1");
    expect(host.textContent).toContain("技术细节");
  });
});
