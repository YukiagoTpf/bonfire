// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { useDesktopLocalMachine } from "./localMachine";

const home = { hubId: "home-hub", machineId: "my-mac" };
const remote = { hubId: "remote-hub", machineId: "my-mac" };

function Probe({
  bridge, hubId, machineId,
}: {
  bridge?: Parameters<typeof useDesktopLocalMachine>[0];
  hubId?: string;
  machineId?: string;
}) {
  const local = useDesktopLocalMachine(bridge, hubId, machineId);
  return <output>{local ? `${local.hubId}/${local.machineId}` : "unknown"}</output>;
}

describe("useDesktopLocalMachine", () => {
  let root: Root;
  let host: HTMLDivElement;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    host = document.createElement("div");
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    vi.unstubAllGlobals();
  });

  it("returns undefined without the desktop method, a paired daemon, or a successful read", async () => {
    await act(async () => root.render(<Probe {...home} />));
    expect(host.textContent).toBe("unknown");
    await act(async () => root.render(<Probe bridge={{}} {...home} />));
    expect(host.textContent).toBe("unknown");

    const getLocalMachine = vi.fn(async () => home);
    await act(async () => root.render(<Probe bridge={{ getLocalMachine }} />));
    expect(getLocalMachine).not.toHaveBeenCalled();
    expect(host.textContent).toBe("unknown");

    getLocalMachine.mockRejectedValueOnce(new Error("unavailable"));
    await act(async () => root.render(<Probe bridge={{ getLocalMachine }} {...home} />));
    expect(host.textContent).toBe("unknown");
  });

  it("updates when pairing changes and ignores a superseded bridge reply", async () => {
    let resolveLate!: (value: typeof home) => void;
    const late = new Promise<typeof home>((resolve) => { resolveLate = resolve; });
    const getLocalMachine = vi.fn(() => late).mockResolvedValueOnce(home);
    const bridge = { getLocalMachine };
    await act(async () => root.render(<Probe bridge={bridge} {...home} />));
    expect(host.textContent).toBe("home-hub/my-mac");
    await act(async () => root.render(<Probe bridge={bridge} {...home} />));
    expect(getLocalMachine).toHaveBeenCalledTimes(1);

    await act(async () => root.render(<Probe bridge={bridge} {...remote} />));
    expect(host.textContent).toBe("unknown");
    await act(async () => root.render(<Probe bridge={bridge} />));
    await act(async () => resolveLate(remote));
    expect(host.textContent).toBe("unknown");

    getLocalMachine.mockResolvedValueOnce(remote);
    await act(async () => root.render(<Probe bridge={bridge} {...remote} />));
    expect(host.textContent).toBe("remote-hub/my-mac");
  });
});
