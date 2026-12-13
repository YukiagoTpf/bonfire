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
  const other = within(group).getByRole("button", { name: "my-mac 其他会话 1" });
  expect(other.getAttribute("aria-expanded")).toBe("false");
  fireEvent.click(other);
  expect(group.querySelector("[data-other-session]")).not.toBeNull();
  expect(group.textContent).not.toContain("全部 1 个其他会话");
});

test("other sessions show five by attention, retain explicit collapse and link to the full machine list", () => {
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal("matchMedia", () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  const snap = SCENARIOS.default.snapshot();
  const base = snap.sessions.find((s) => s.role === "solo")!;
  snap.sessions = Array.from({ length: 7 }, (_, i) => ({
    ...base, machineId: "m-1", id: `other-${i}`, projectId: "acme-api", project: "acme-api",
    attention: i === 0 ? "working" : "quiet", updatedAt: snap.now - 1000 + i,
    pendingCards: 0, turnStartedAt: undefined, ended: false,
  }));
  snap.tasks = [];
  snap.details = {};
  const onOpen = vi.fn();
  const onAll = vi.fn();
  const { container } = render(
    <Demo scenario={{ title: "other sessions", snapshot: () => snap }}>
      <LiveRegionProvider>
        <RootList
          onOpenFireKeeper={noop}
          onJumpAsk={noop}
          onOpenProject={noop}
          onOpenSession={onOpen}
          onOpenSolo={onAll}
          onDispatch={noop}
          onManage={noop}
          onOpenPlugins={noop}
        />
      </LiveRegionProvider>
    </Demo>,
  );
  const group = container.querySelector<HTMLElement>('[data-machine-group="m-1"]')!;
  const toggle = within(group).getByRole("button", { name: "my-mac 其他会话 7" });
  expect(toggle.getAttribute("aria-expanded")).toBe("true");
  expect(within(toggle).getByLabelText("1 个工作中")).toBeTruthy();
  const rows = group.querySelectorAll("[data-other-session]");
  expect(Array.from(rows, (row) => row.getAttribute("data-other-session"))).toEqual(
    ["other-0", "other-6", "other-5", "other-4", "other-3"],
  );
  fireEvent.click(rows[0]!);
  expect(onOpen).toHaveBeenCalledWith("other-0");
  fireEvent.click(toggle);
  expect(toggle.getAttribute("aria-expanded")).toBe("false");
  expect(within(toggle).getByLabelText("1 个工作中")).toBeTruthy();
  expect(group.querySelector("[data-other-session]")).toBeNull();
  fireEvent.click(toggle);
  fireEvent.click(within(group).getByRole("button", { name: "全部 7 个其他会话" }));
  expect(onAll).toHaveBeenCalledWith("m-1");
});
