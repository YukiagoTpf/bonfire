import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { Button } from "./Button";
import { Popover } from "./Popover";

describe("Popover", () => {
  it("renders trigger via Base UI render prop with dialog popup aria attributes", () => {
    const html = renderToStaticMarkup(
      <Popover title="快捷操作" description="常用按键" trigger={<Button>打开浮层</Button>}>
        <p>说明正文</p>
      </Popover>,
    );
    expect(html).toContain("<button");
    expect(html).toContain("打开浮层");
    expect(html).toContain('aria-haspopup="dialog"');
    expect(html).toContain('aria-expanded="false"');
  });

  it("forwards custom trigger props and keeps the trigger a native button", () => {
    const html = renderToStaticMarkup(
      <Popover title="说明" side="top" align="end" trigger={<Button variant="ghost" size="sm">查看详情</Button>}>
        <p>浮层内容</p>
      </Popover>,
    );
    expect(html).toContain('type="button"');
    expect(html).toContain('aria-haspopup="dialog"');
    expect(html).toContain("查看详情");
  });
});
