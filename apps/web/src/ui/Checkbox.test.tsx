import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { Checkbox } from "./Checkbox";

describe("Checkbox", () => {
  it("renders unchecked, checked and indeterminate states with proper aria-checked", () => {
    const unchecked = renderToStaticMarkup(<Checkbox aria-label="开启通知" checked={false} />);
    expect(unchecked).toContain('role="checkbox"');
    expect(unchecked).toContain('aria-checked="false"');
    expect(unchecked).toContain("pointer-coarse:before:-inset-3.5");

    const checked = renderToStaticMarkup(<Checkbox aria-label="开启通知" checked />);
    expect(checked).toContain('aria-checked="true"');
    expect(checked).toContain("data-checked");
    expect(checked).toContain("<svg");

    const mixed = renderToStaticMarkup(<Checkbox aria-label="部分选中" indeterminate checked={false} />);
    expect(mixed).toContain('aria-checked="mixed"');
    expect(mixed).toContain("data-indeterminate");
  });

  it("wraps checkbox and text inside a label so clicking label toggles it", () => {
    const html = renderToStaticMarkup(<Checkbox label="有卡片时提醒" description="包括权限与提问" disabled />);
    expect(html).toContain("<label");
    expect(html).toContain("有卡片时提醒");
    expect(html).toContain("包括权限与提问");
    expect(html).toContain("data-disabled");
  });
});
