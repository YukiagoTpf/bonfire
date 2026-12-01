import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { Switch } from "./Switch";

describe("Switch", () => {
  it("renders off and on switch states with spring thumb and press widening classes", () => {
    const off = renderToStaticMarkup(<Switch aria-label="经中转连接" checked={false} />);
    expect(off).toContain('role="switch"');
    expect(off).toContain('aria-checked="false"');
    expect(off).toContain("ease-spring");
    expect(off).toContain("group-active/switch:not-data-[disabled]:w-4.5");

    const on = renderToStaticMarkup(<Switch aria-label="经中转连接" checked />);
    expect(on).toContain('aria-checked="true"');
    expect(on).toContain("data-checked");
  });

  it("wraps label and description for click-to-toggle and propagates disabled", () => {
    const html = renderToStaticMarkup(<Switch label="自动静音" description="前台使用时关闭推送" disabled />);
    expect(html).toContain("<label");
    expect(html).toContain("自动静音");
    expect(html).toContain("前台使用时关闭推送");
    expect(html).toContain("data-disabled");
  });
});
