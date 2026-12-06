// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";

import { copyText } from "./clipboard";

const text = "第一行\nsecond line";
const writeText = vi.fn<(value: string) => Promise<void>>();
const execCommand = vi.fn<(command: string) => boolean>();

beforeEach(() => {
  vi.stubGlobal("isSecureContext", true);
  vi.stubGlobal("navigator", { clipboard: { writeText } });
  Object.defineProperty(document, "execCommand", { configurable: true, value: execCommand });
  writeText.mockReset().mockResolvedValue(undefined);
  execCommand.mockReset().mockReturnValue(false);
});

afterEach(() => {
  Reflect.deleteProperty(document, "execCommand");
  document.body.replaceChildren();
  vi.unstubAllGlobals();
});

it("uses a successful desktop write without invoking either browser fallback", async () => {
  const desktop = vi.fn().mockResolvedValue(true);
  vi.stubGlobal("bonfireDesktop", { copyText: desktop });
  expect(await copyText(text)).toBe(true);
  expect(desktop).toHaveBeenCalledWith(text);
  expect(writeText).not.toHaveBeenCalled();
  expect(execCommand).not.toHaveBeenCalled();
});

it.each([
  { copyText: vi.fn().mockResolvedValue(false) },
  { copyText: vi.fn().mockRejectedValue(new Error("closed")) },
  {},
])("uses the secure browser clipboard when the bridge cannot write", async (desktop) => {
  vi.stubGlobal("bonfireDesktop", desktop);
  expect(await copyText(text)).toBe(true);
  expect(writeText).toHaveBeenCalledWith(text);
  expect(execCommand).not.toHaveBeenCalled();
});

it("copies the complete text after a browser rejection and restores focus and the backwards selection", async () => {
  writeText.mockRejectedValue(new Error("permission denied"));
  const dialog = document.body.appendChild(document.createElement("div"));
  dialog.setAttribute("role", "dialog");
  const button = dialog.appendChild(document.createElement("button"));
  const original = dialog.appendChild(document.createTextNode("abcdef"));
  button.focus();
  const selection = document.getSelection()!;
  selection.setBaseAndExtent(original, 4, original, 1);
  execCommand.mockImplementation((command) => {
    const area = dialog.querySelector("textarea");
    expect(command).toBe("copy");
    expect(area).toBeInstanceOf(HTMLTextAreaElement);
    expect(document.activeElement).toBe(area);
    expect(area?.value.slice(area.selectionStart, area.selectionEnd)).toBe(text);
    return true;
  });
  expect(await copyText(text)).toBe(true);
  expect(document.querySelector("textarea")).toBeNull();
  expect(document.activeElement).toBe(button);
  expect(selection.toString()).toBe("bcd");
  expect([selection.anchorOffset, selection.focusOffset]).toEqual([4, 1]);
});

it.each(["input", "textarea"] as const)("restores the %s selection even when the last fallback throws", async (tag) => {
  vi.stubGlobal("isSecureContext", false);
  const field = document.body.appendChild(document.createElement(tag));
  field.value = "abcdef";
  field.focus();
  field.setSelectionRange(1, 4, "backward");
  execCommand.mockImplementation(() => { throw new Error("copy unavailable"); });
  expect(await copyText(text)).toBe(false);
  expect(writeText).not.toHaveBeenCalled();
  expect(execCommand).toHaveBeenCalledWith("copy");
  expect(document.body.children).toHaveLength(1);
  expect(document.activeElement).toBe(field);
  expect([field.selectionStart, field.selectionEnd, field.selectionDirection]).toEqual([1, 4, "backward"]);
});

it("returns false when all three writes fail", async () => {
  vi.stubGlobal("bonfireDesktop", { copyText: vi.fn().mockResolvedValue(false) });
  writeText.mockRejectedValue(new Error("permission denied"));
  expect(await copyText(text)).toBe(false);
  expect(execCommand).toHaveBeenCalledWith("copy");
  expect(document.body.childElementCount).toBe(0);
});
