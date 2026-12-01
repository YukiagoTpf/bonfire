// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { Demo } from "@/dev/gallery/Demo";
import { TransportProvider } from "@/model/hub";
import { LiveRegionProvider } from "@/ui/LiveRegion";

import { InviteSheet } from "./InviteSheet";
import { MachinePage } from "./MachinePage";
import { ManagePage } from "./ManagePage";
import { SetupList, setupItemStatus, setupProblemsCount } from "./SetupList";

describe("Machine update & SetupList", () => {
  let root: Root;
  let host: HTMLDivElement;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.unstubAllGlobals();
  });

  it("classifies SetupList items into ok, problem (with fix), and non-blocking missing", () => {
    const devBox = SCENARIOS["android-parity"].snapshot().machines[1]!;
    expect(setupProblemsCount(devBox)).toBe(2);
    expect(setupItemStatus(devBox.setup![0]!)).toBe("problem");
    expect(setupItemStatus(devBox.setup![1]!)).toBe("ok");
    expect(setupItemStatus({ name: "Codex", ok: false, detail: "没装", fix: "" })).toBe("missing");

    const html = renderToStaticMarkup(
      <SetupList
        items={[
          ...devBox.setup!,
          { name: "Pi", ok: false, detail: "没装", fix: "" },
        ]}
      />,
    );
    expect(html).toContain('data-setup-status="problem"');
    expect(html).toContain('data-setup-status="ok"');
    expect(html).toContain('data-setup-status="missing"');
    expect(html).toContain("运行 herdr update，升到 0.9.2 以上");
    expect(html).toContain('aria-label="复制herdr 修复命令"');

    const checkingHtml = renderToStaticMarkup(<SetupList items={undefined} checking />);
    expect(checkingHtml).toContain("正在检查这台电脑…");
  });

  it("shows 旧版 and N 项没就绪 tags in ManagePage and MachinePage, and invokes updateMachine", async () => {
    const manageHtml = renderToStaticMarkup(
      <Demo scenario={SCENARIOS["android-parity"]}>
        <LiveRegionProvider>
          <ManagePage onBack={() => {}} short={false} />
        </LiveRegionProvider>
      </Demo>,
    );
    expect(manageHtml).toContain("旧版");
    expect(manageHtml).toContain("build 100");
    expect(manageHtml).toContain("2 项没就绪");

    const transport = new FakeTransport(SCENARIOS["android-parity"]);
    const spy = vi.spyOn(transport, "updateMachine");
    await act(async () => {
      root.render(
        <TransportProvider transport={transport}>
          <LiveRegionProvider>
            <MachinePage name="my-mac" short={false} onBack={() => {}} />
          </LiveRegionProvider>
        </TransportProvider>,
      );
    });

    const btn = Array.from(host.querySelectorAll("button")).find((b) => b.textContent?.includes("更新到 build 103"));
    expect(btn).toBeDefined();
    expect(host.textContent).toContain("旧版");

    await act(async () => {
      btn!.click();
      await Promise.resolve();
    });
    expect(spy).toHaveBeenCalledWith("m-1");
    expect(host.textContent).toContain("正在更新");
  });

  it("renders SetupList for dev-box problems and post-join InviteSheet computer setup", () => {
    const devBoxHtml = renderToStaticMarkup(
      <Demo scenario={SCENARIOS["android-parity"]}>
        <LiveRegionProvider>
          <MachinePage name="dev-box" short={false} onBack={() => {}} />
        </LiveRegionProvider>
      </Demo>,
    );
    expect(devBoxHtml).toContain("就绪情况");
    expect(devBoxHtml).toContain("2 项没就绪");
    expect(devBoxHtml).toContain("运行 herdr integration install codex");

    const devBox = SCENARIOS["android-parity"].snapshot().machines[1]!;
    act(() => {
      root.render(
        <Demo scenario={SCENARIOS["android-parity"]}>
          <InviteSheet kind="machine" onClose={() => {}} joinedMachine={devBox} />
        </Demo>,
      );
    });
    const sheetText = document.body.textContent ?? "";
    expect(sheetText).toContain("dev-box 连上了");
    expect(sheetText).toContain("2 项没就绪");
    expect(sheetText).toContain("运行 herdr update，升到 0.9.2 以上");
  });
});
