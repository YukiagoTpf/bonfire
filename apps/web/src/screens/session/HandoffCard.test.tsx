import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import type { HandoffView } from "@/model/types";

import { HandoffCard } from "./HandoffCard";

function renderCard(handoff: HandoffView, role: "owner" | "limited" = "owner") {
  const base = SCENARIOS.default.snapshot();
  const snap = { ...base, hub: { ...base.hub, role } };
  const transport = new FakeTransport({ title: "test", snapshot: () => snap });
  return renderToStaticMarkup(
    <TransportProvider transport={transport}>
      <LiveRegionProvider>
        <HandoffCard handoff={handoff} onOpenSession={() => undefined} onOpenProject={() => undefined} />
      </LiveRegionProvider>
    </TransportProvider>,
  );
}

describe("HandoffCard (4 states + owner gate)", () => {
  const base: HandoffView = { id: "h-1", projectId: "acme-api", text: "给登录接口补 2 秒超时", state: "draft", createdAt: 1000 };

  it("renders draft with send button for owner and read-only note for non-owner", () => {
    const ownerHtml = renderCard(base, "owner");
    expect(ownerHtml).toContain("发给 acme-api Keeper");
    const limitedHtml = renderCard(base, "limited");
    expect(limitedHtml).toContain("需由 owner 确认发送");
    expect(limitedHtml).not.toContain("发给 acme-api Keeper");
  });

  it("renders sending with busy spinner and keeps the send label", () => {
    const html = renderCard({ ...base, state: "sending" }, "owner");
    expect(html).toContain('aria-busy="true"');
    expect(html).toContain("发给 acme-api Keeper");
  });

  it("renders sent folded into one clickable line", () => {
    const html = renderCard({ ...base, state: "sent", smithId: "claude:k-acme" }, "owner");
    expect(html).toContain("已交给 acme-api Keeper");
    expect(html).not.toContain("发给 acme-api Keeper");
  });

  it("renders failed with error notice, no retry button, and optional Keeper link", () => {
    const html = renderCard({ ...base, state: "failed", error: "电脑离线", smithId: "claude:k-acme" }, "owner");
    expect(html).toContain("没交成：电脑离线");
    expect(html).toContain("去 acme-api Keeper 看看");
    expect(html).not.toContain("重试");
    expect(html).not.toContain("发给 acme-api Keeper");
  });
});
