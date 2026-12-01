import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { Field, mergeDescribedBy } from "./Field";
import { Input } from "./Input";
import { Select } from "./Select";
import { Textarea } from "./Textarea";

describe("Field", () => {
  it("wires label htmlFor, control id, description and aria-describedby for Input", () => {
    const html = renderToStaticMarkup(
      <Field id="hub-url" label="服务器地址" description="输入 HTTPS 地址">
        <Input />
      </Field>,
    );
    expect(html).toContain('for="hub-url"');
    expect(html).toContain('id="hub-url"');
    expect(html).toContain('id="hub-url-description"');
    expect(html).toContain('aria-describedby="hub-url-description"');
    expect(html).not.toContain('aria-invalid="true"');
  });

  it("marks control aria-invalid and links error role=alert with alert icon", () => {
    const html = renderToStaticMarkup(
      <Field id="secret" label="访问密钥" description="仅存本机" error="密钥不能为空" required>
        <Input />
      </Field>,
    );
    expect(html).toContain('aria-invalid="true"');
    expect(html).toContain('required=""');
    expect(html).toContain('id="secret-error"');
    expect(html).toContain('role="alert"');
    expect(html).toContain('aria-describedby="secret-description secret-error"');
    expect(html).toContain("密钥不能为空");
    expect(html).toContain("<svg");
  });

  it("propagates ids, disabled and error state to Textarea and Select", () => {
    const taHtml = renderToStaticMarkup(
      <Field id="notes" label="说明" error="内容过长" disabled>
        <Textarea />
      </Field>,
    );
    expect(taHtml).toContain('for="notes"');
    expect(taHtml).toContain('id="notes"');
    expect(taHtml).toContain('disabled=""');
    expect(taHtml).toContain('aria-invalid="true"');
    expect(taHtml).toContain('aria-describedby="notes-error"');

    const selHtml = renderToStaticMarkup(
      <Field id="model" label="默认模型" description="可随时更改" error="请选择模型">
        <Select options={[{ value: "claude", label: "Claude" }]} />
      </Field>,
    );
    expect(selHtml).toContain('for="model"');
    expect(selHtml).toContain('id="model"');
    expect(selHtml).toContain('aria-invalid="true"');
    expect(selHtml).toContain('aria-describedby="model-description model-error"');
  });

  it("merges and deduplicates aria-describedby tokens", () => {
    expect(mergeDescribedBy(undefined, "")).toBeUndefined();
    expect(mergeDescribedBy("a-desc", "a-err", "a-desc extra")).toBe("a-desc a-err extra");
  });
});
