import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { Field } from "./Field";
import { RadioGroup, RadioItem } from "./RadioGroup";

describe("RadioGroup", () => {
  it("renders radiogroup with checked indicator dot and disabled item", () => {
    const html = renderToStaticMarkup(
      <Field id="perm" label="权限策略" description="控制工具确认方式">
        <RadioGroup value="ask">
          <RadioItem value="ask" label="每次确认" description="最安全" />
          <RadioItem value="auto" label="自动通过" disabled />
        </RadioGroup>
      </Field>,
    );
    expect(html).toContain('role="radiogroup"');
    expect(html).toContain('aria-describedby="perm-description"');
    expect(html).toContain('role="radio"');
    expect(html).toContain('aria-checked="true"');
    expect(html).toContain('aria-checked="false"');
    expect(html).toContain("bg-on-ink");
    expect(html).toContain("data-disabled");
  });

  it("supports horizontal orientation", () => {
    const html = renderToStaticMarkup(
      <RadioGroup aria-label="密度" orientation="horizontal" value="compact">
        <RadioItem value="compact" label="紧凑" />
        <RadioItem value="comfortable" label="舒展" />
      </RadioGroup>,
    );
    expect(html).toContain("flex-wrap");
  });
});
