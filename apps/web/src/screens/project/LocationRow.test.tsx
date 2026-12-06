// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { TooltipProvider } from "@/ui/Tooltip";
import { ProjectPage } from "./ProjectPage";

it("shows the failed copy label on the clicked project location when copying is unavailable", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const desktopWrite = vi.fn().mockResolvedValueOnce(false).mockResolvedValueOnce(true);
  vi.stubGlobal("bonfireDesktop", { copyText: desktopWrite });
  vi.stubGlobal("isSecureContext", false);
  const transport = new FakeTransport(SCENARIOS.default);
  const host = document.body.appendChild(document.createElement("div"));
  const root = createRoot(host);
  try {
    await act(async () => root.render(
      <TooltipProvider>
        <TransportProvider transport={transport}>
          <ProjectPage projectId="acme-api" mode="tab" onOpenSession={() => {}} />
        </TransportProvider>
      </TooltipProvider>,
    ));
    const [first, second] = host.querySelectorAll<HTMLButtonElement>('ul[aria-label="项目位置"] button[aria-label^="复制路径 "]');
    if (!first || !second) throw new Error("expected two project locations");
    await act(async () => first.click());
    expect(first.getAttribute("aria-label")).toBe("没复制成，可手动选中复制");
    expect(second.getAttribute("aria-label")).toMatch(/^复制路径 /u);
    await act(async () => first.click());
    expect(first.getAttribute("aria-label")).toBe("已复制路径");
    expect(desktopWrite.mock.calls).toEqual([["/home/me/acme-api"], ["/home/me/acme-api"]]);
  } finally {
    act(() => root.unmount());
    host.remove();
    vi.unstubAllGlobals();
  }
});
