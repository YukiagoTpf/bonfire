import { describe, expect, it, vi } from "vitest";

import { BackStack } from "./back";

describe("BackStack", () => {
  it("closes one overlay at a time before falling back to page navigation", () => {
    const stack = new BackStack();
    expect(stack.back()).toBe(false);
    const page = vi.fn(() => true);
    const closeSheet = vi.fn(() => { offSheet(); return true; });
    const closeMenu = vi.fn(() => { offMenu(); return true; });
    const offSheet = stack.register(closeSheet);
    const offMenu = stack.register(closeMenu);
    const offPage = stack.register(page, "page");
    expect(stack.back()).toBe(true);
    expect(closeMenu).toHaveBeenCalledOnce();
    expect(closeSheet).not.toHaveBeenCalled();
    expect(page).not.toHaveBeenCalled();
    expect(stack.back()).toBe(true);
    expect(closeSheet).toHaveBeenCalledOnce();
    expect(stack.back()).toBe(true);
    expect(page).toHaveBeenCalledOnce();
    offPage();
    expect(stack.back()).toBe(false);
  });
});
