import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { Badge } from "./Badge";

describe("Badge", () => {
  it("defaults to neutral tone and maps state tones to existing token tints", () => {
    const neutral = renderToStaticMarkup(<Badge>默认</Badge>);
    expect(neutral).toContain("bg-surface-sunken");
    expect(neutral).toContain("text-secondary");
    expect(neutral).toContain("h-5");
    expect(neutral).toContain("text-2xs");

    expect(renderToStaticMarkup(<Badge tone="outline">描边</Badge>)).toContain("border-hairline border-border-input bg-surface-raised");
    expect(renderToStaticMarkup(<Badge tone="info">同步中</Badge>)).toContain("bg-surface text-link ring-1 ring-inset ring-focus/35");
    expect(renderToStaticMarkup(<Badge tone="warning">待确认</Badge>)).toContain("bg-surface text-warning ring-1 ring-inset ring-warning/40");
    expect(renderToStaticMarkup(<Badge tone="danger">失败</Badge>)).toContain("bg-surface text-danger ring-1 ring-inset ring-danger/35");
    expect(renderToStaticMarkup(<Badge tone="success">已就绪</Badge>)).toContain("bg-new-tint text-new-text");
  });

  it("supports Base UI render prop for custom host element", () => {
    const html = renderToStaticMarkup(<Badge render={<strong />}>重点</Badge>);
    expect(html).toContain("<strong");
    expect(html).toContain("重点");
  });
});
