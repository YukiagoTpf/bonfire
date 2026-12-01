import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { Select, SelectGroup, SelectItem, SelectSeparator } from "./Select";

const OPTIONS = [
  { value: "12h", label: "安静 12 小时后", detail: "推荐" },
  { value: "24h", label: "安静 1 天后" },
  { value: "locked", label: "管理员锁定", disabled: true },
] as const;

describe("Select", () => {
  it("renders combobox trigger with selected label and trailing chevron", () => {
    const html = renderToStaticMarkup(<Select aria-label="自动归档" value="12h" options={OPTIONS} />);
    expect(html).toContain('role="combobox"');
    expect(html).toContain('aria-haspopup="listbox"');
    expect(html).toContain('aria-expanded="false"');
    expect(html).toContain("安静 12 小时后");
    expect(html).toContain("h-ctl-lg");
    expect(html).toContain("<svg");
  });

  it("renders placeholder when unset, compact sm size, invalid and disabled states", () => {
    const html = renderToStaticMarkup(
      <Select aria-label="模型" size="sm" value={null} placeholder="选择模型" options={OPTIONS} aria-invalid disabled />,
    );
    expect(html).toContain("选择模型");
    expect(html).toContain("h-ctl-md");
    expect(html).toContain('aria-invalid="true"');
    expect(html).toContain("data-disabled");
  });

  it("supports composable SelectGroup, SelectItem and SelectSeparator children", () => {
    const html = renderToStaticMarkup(
      <Select aria-label="运行时" value="claude">
        <SelectGroup label="主力">
          <SelectItem value="claude">Claude</SelectItem>
        </SelectGroup>
        <SelectSeparator />
        <SelectGroup label="其它">
          <SelectItem value="pi">Pi</SelectItem>
        </SelectGroup>
      </Select>,
    );
    expect(html).toContain('role="combobox"');
    expect(html).toContain("claude");
  });
});
