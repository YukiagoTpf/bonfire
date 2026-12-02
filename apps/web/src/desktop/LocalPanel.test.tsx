// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { SCENARIOS } from "@/dev/fixtures/scenarios";
import type { HubSnapshot } from "@/model/types";
import { TooltipProvider } from "@/ui/Tooltip";

import LocalPanel from "./LocalPanel";

function snapshotWithEnvs(): HubSnapshot {
  const snap = SCENARIOS.default.snapshot();
  snap.envs = [
    { machineId: "m-1", machineName: "my-mac", envId: "native", name: "本机", online: true, hostState: "ready", launchable: true, hostKind: "runtime", caps: [] },
    { machineId: "m-1", machineName: "my-mac", envId: "herdr", name: "herdr", online: false, hostState: "down", launchable: true, hostKind: "herdr", caps: [] },
    { machineId: "m-1", machineName: "my-mac", envId: "herdr-starting", name: "herdr-boot", online: false, hostState: "starting", launchable: true, hostKind: "herdr", caps: [] },
    { machineId: "m-1", machineName: "my-mac", envId: "wsl:Ubuntu", name: "wsl:Ubuntu", online: false, hostState: "down", launchable: false, hostKind: "herdr", caps: [] },
  ];
  return snap;
}

describe("LocalPanel herdr env states", () => {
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

  it("shows 「herdr 未运行」 and 「正在启动 herdr…」 while staying launchable, and 「离线」 for non-launchable sleeping env", () => {
    const onNewSession = vi.fn();
    act(() => {
      root.render(
        <TooltipProvider>
          <LocalPanel
            open
            close={() => {}}
            local={{ state: "running", machineId: "m-1", version: "0.4.0", installed: true, running: true, ipcReachable: true, busy: false, action: null }}
            bridge={{ localAction: async () => {}, switchSpace: async () => {} }}
            snapshot={snapshotWithEnvs()}
            machineId="m-1"
            newSession={onNewSession}
          />
        </TooltipProvider>,
      );
    });

    const panel = document.body.querySelector("[data-desktop-local-panel]")!;
    expect(panel).not.toBeNull();
    expect(panel.textContent).toContain("herdr 未运行");
    expect(panel.textContent).toContain("正在启动 herdr…");

    const downBtn = document.body.querySelector<HTMLButtonElement>('button[aria-label="在 herdr 开启会话，herdr 未运行"]');
    expect(downBtn).not.toBeNull();
    act(() => downBtn!.click());
    expect(onNewSession).toHaveBeenCalledWith("m-1/herdr");

    const startingBtn = document.body.querySelector<HTMLButtonElement>('button[aria-label="在 herdr-boot 开启会话，正在启动 herdr…"]');
    expect(startingBtn).not.toBeNull();
    expect(startingBtn!.closest("li")?.querySelector("svg.animate-spin")).not.toBeNull();

    // Non-launchable sleeping WSL stays non-clickable and shows 「离线」.
    expect(document.body.querySelector('button[aria-label*="Ubuntu"]')).toBeNull();
    const wslRow = [...panel.querySelectorAll("li")].find((li) => li.textContent?.includes("Ubuntu"));
    expect(wslRow?.textContent).toContain("离线");
    expect(wslRow?.textContent).not.toContain("herdr 未运行");
  });
});
