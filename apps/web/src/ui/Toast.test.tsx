import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

import { createToastManager, resolveToastAddOptions, TOAST_LIMIT, TOAST_TIMEOUT_MS, ToastProvider } from "./Toast";

describe("Toast", () => {
  it("matches Notice auto-dismiss timing rules (5.10): done 2 s, info 4 s, error/warning/progress stay", () => {
    expect(TOAST_TIMEOUT_MS).toEqual({
      done: 2000,
      info: 4000,
      warning: 0,
      error: 0,
      progress: 0,
    });
    expect(TOAST_LIMIT).toBe(3);

    expect(resolveToastAddOptions({ title: "已保存", tone: "done" })).toMatchObject({
      timeout: 2000,
      priority: "low",
      type: "done",
    });
    expect(resolveToastAddOptions({ title: "已同步", tone: "info" })).toMatchObject({
      timeout: 4000,
      priority: "low",
      type: "info",
    });
    expect(resolveToastAddOptions({ title: "连接失败", tone: "error" })).toMatchObject({
      timeout: 0,
      priority: "high",
      type: "error",
    });
    expect(resolveToastAddOptions({ title: "已离线", tone: "warning" })).toMatchObject({
      timeout: 0,
      priority: "low",
      type: "warning",
    });
    expect(resolveToastAddOptions({ title: "自定义", tone: "done", timeout: 3500 }).timeout).toBe(3500);
  });

  it("emits add and close events through createToastManager and renders ToastProvider cleanly", () => {
    const manager = createToastManager();
    const events: Array<{ action: string; timeout?: number }> = [];
    const unsubscribe = manager[" subscribe"]((ev) => {
      events.push({ action: ev.action, timeout: (ev.options as { timeout?: number } | undefined)?.timeout });
    });

    const onClick = vi.fn();
    const id = manager.add(resolveToastAddOptions({ title: "设置已保存", tone: "done", action: { label: "撤销", onClick } }));
    expect(typeof id).toBe("string");
    manager.close(id);
    unsubscribe();

    expect(events).toEqual([
      { action: "add", timeout: 2000 },
      { action: "close", timeout: undefined },
    ]);

    const html = renderToStaticMarkup(
      <ToastProvider toastManager={manager}>
        <div>页面正文</div>
      </ToastProvider>,
    );
    expect(html).toContain("页面正文");
  });
});
