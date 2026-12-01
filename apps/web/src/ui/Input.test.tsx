import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { CloseIcon, SearchIcon } from "./icons";
import { IconButton } from "./IconButton";
import { Input } from "./Input";

describe("Input", () => {
  it("renders default lg and compact md sizes with mono option", () => {
    const md = renderToStaticMarkup(<Input placeholder="搜索" />);
    expect(md).toContain("h-ctl-lg");
    expect(md).toContain("text-base");
    expect(md).not.toContain("font-mono");

    const smMono = renderToStaticMarkup(<Input size="sm" mono value="/home/me/project" readOnly />);
    expect(smMono).toContain("h-ctl-md");
    expect(smMono).toContain("text-sm");
    expect(smMono).toContain("font-mono");
  });

  it("renders leading icon and trailing slot inside a shared frame", () => {
    const html = renderToStaticMarkup(
      <Input
        aria-label="筛选"
        leading={<SearchIcon />}
        trailing={<IconButton icon={CloseIcon} label="清空筛选" size="sm" noTooltip />}
      />,
    );
    expect(html).toContain("<div");
    expect(html).toContain("<input");
    expect(html).toContain('aria-label="筛选"');
    expect(html).toContain('aria-label="清空筛选"');
  });

  it("forwards aria-invalid and disabled states", () => {
    const html = renderToStaticMarkup(<Input aria-invalid disabled />);
    expect(html).toContain('aria-invalid="true"');
    expect(html).toContain('disabled=""');
  });
});
