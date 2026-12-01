import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import type { DesktopBridge } from "./bridge";
import { PairForm } from "./PairForm";

const stubBridge: Pick<DesktopBridge, "startSignIn" | "waitForSignIn" | "cancelSignIn" | "pair"> = {
  startSignIn: async () => null,
  waitForSignIn: async () => "expired",
  cancelSignIn: async () => {},
  pair: async () => {},
};

describe("PairForm", () => {
  it("renders standalone centred sign-in card with ember halo, Field+Input mono, lg primary Button, and Disclosure rows", () => {
    const html = renderToStaticMarkup(<PairForm bridge={stubBridge} />);
    expect(html).toContain("max-w-dialog");
    expect(html).toContain("rounded-xl");
    expect(html).toContain("shadow-card");
    expect(html).toContain("bg-surface");
    expect(html).toContain("ember-halo");
    expect(html).toContain("bonfire-mark");
    expect(html).toContain("<h1");
    expect(html).toContain("text-xl font-medium");
    expect(html).toContain("连接 Firelink");
    expect(html).toContain("Firelink 地址");
    expect(html).toContain("font-mono");
    expect(html).toContain("h-ctl-lg");
    expect(html).toContain("申请登录");
    expect(html).toContain("用配对码登录");
    expect(html).toContain("高级选项");
    expect(html).toContain("motion-fade");
    expect(html).not.toContain("data-desktop-input");
  });

  it("omits outer card shadow/border and uses h2 when rendered inside a sheet", () => {
    const html = renderToStaticMarkup(<PairForm bridge={stubBridge} inSheet />);
    expect(html).toContain('data-in-sheet="true"');
    expect(html).toContain("<h2");
    expect(html).not.toContain("shadow-card");
    expect(html).not.toContain("ember-halo");
  });

  it("renders requesting phase with Spinner when local target is supplied", () => {
    const html = renderToStaticMarkup(
      <PairForm bridge={stubBridge} local={{ address: "https://hub.example.com", pin: "" }} />,
    );
    expect(html).toContain('data-desktop-sign-in="requesting"');
    expect(html).toContain("正在申请登录");
    expect(html).toContain("data-essential-motion");
  });
});
