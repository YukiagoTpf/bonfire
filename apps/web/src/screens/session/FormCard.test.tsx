import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { FormCard } from "./FormCard";

describe("FormCard", () => {
  it("renders inputs with associated labels and accept/decline/cancel buttons", () => {
    const html = renderToStaticMarkup(
      <FormCard
        interaction={{
          kind: "form",
          id: "ix-form-1",
          title: "部署参数",
          message: "填完后开始发布",
          schemaJson: JSON.stringify({
            type: "object",
            required: ["env"],
            properties: {
              env: { type: "string", title: "目标环境", enum: ["staging", "prod"], enumNames: ["预发", "线上"], default: "staging" },
              dryRun: { type: "boolean", title: "只做演练" },
            },
          }),
          state: "pending",
        }}
        busy={null}
        act={() => async () => {}}
      />,
    );
    expect(html).toContain("部署参数");
    expect(html).toContain("填完后开始发布");
    expect(html).toContain("目标环境");
    expect(html).toContain("预发");
    expect(html).toContain("只做演练");
    expect(html).toContain("提交表单");
    expect(html).toContain("拒绝");
    expect(html).toContain("取消");
  });

  it("fails closed on unsupported schema and keeps only decline and cancel", () => {
    const html = renderToStaticMarkup(
      <FormCard
        interaction={{
          kind: "form",
          id: "ix-form-2",
          title: "复杂配置",
          schemaJson: JSON.stringify({
            type: "object",
            properties: { nested: { type: "object", properties: { a: { type: "string" } } } },
          }),
          state: "pending",
        }}
        busy={null}
        act={() => async () => {}}
      />,
    );
    expect(html).toContain("暂不支持");
    expect(html).not.toContain("提交表单");
    expect(html).toContain("拒绝");
    expect(html).toContain("取消");
  });
});
