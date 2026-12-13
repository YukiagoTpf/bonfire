// @vitest-environment jsdom
import { cleanup, fireEvent, render, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { Demo } from "@/dev/gallery/Demo";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { RootList } from "./RootList";

const noop = () => {};

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test("quiet-only computers disclose projects independently and keep completed tasks reachable", () => {
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal("matchMedia", () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  const snap = SCENARIOS.default.snapshot();
  const leader = snap.sessions.find((s) => s.id === "claude:l-login")!;
  snap.sessions = [
    { ...leader, machineId: "m-1", projectId: "acme-api", attention: "quiet", doneAt: snap.now, ended: true },
    { ...leader, id: "solo", machineId: "m-1", role: "solo", project: "", projectId: undefined, attention: "quiet" },
  ];
  snap.tasks = [];
  snap.details = {};
  snap.projects = snap.projects.filter((p) => p.id === "acme-api");
  const onDone = vi.fn();
  const { container } = render(
    <Demo scenario={{ title: "quiet projects", snapshot: () => snap }}>
      <LiveRegionProvider>
        <RootList
          onOpenFireKeeper={noop}
          onJumpAsk={noop}
          onOpenProject={noop}
          onOpenDoneTasks={onDone}
          onOpenSession={noop}
          onOpenSolo={noop}
          onDispatch={noop}
          onManage={noop}
          onOpenPlugins={noop}
        />
      </LiveRegionProvider>
    </Demo>,
  );
  const group = container.querySelector<HTMLElement>('[data-machine-group="m-1"]')!;
  const toggle = within(group).getByRole("button", { name: "my-mac 其他项目 1" });
  const remote = container.querySelector('[data-quiet-projects-row="m-2"]');
  expect(toggle.getAttribute("aria-expanded")).toBe("false");
  expect(group.querySelector("[data-project-block]")).toBeNull();
  fireEvent.click(toggle);
  expect(toggle.getAttribute("aria-expanded")).toBe("true");
  expect(remote?.getAttribute("aria-expanded")).toBe("false");
  expect(group.textContent).toMatch(/其他项目 1.*acme-api.*已完成 1.*其他会话 1/u);
  fireEvent.click(within(group).getByRole("button", { name: "acme-api 已完成 1" }));
  expect(onDone).toHaveBeenCalledWith("m-1", "acme-api");
  fireEvent.click(toggle);
  expect(group.querySelector("[data-project-block]")).toBeNull();
});
