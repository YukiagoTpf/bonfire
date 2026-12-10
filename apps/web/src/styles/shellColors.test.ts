import { readFileSync } from "node:fs";

import { describe, expect, it } from "vitest";

const read = (file: string) => readFileSync(new URL(file, import.meta.url), "utf8");
const tokens = read("./tokens.css");
const nativeDesktop = read("../../../desktop/src/main.cjs");
const lightTokens = tokens.match(/^:root \{([\s\S]*?)^\}/m)?.[1] ?? "";
const darkTokens = tokens.match(/^:root\[data-theme="dark"\] \{([\s\S]*?)^\}/m)?.[1] ?? "";

function token(block: string, name: string) {
  const color = block.match(new RegExp(`--${name}:\\s*(#[0-9a-f]{6});`, "i"))?.[1];
  if (!color) throw new Error(`Missing hex token --${name}`);
  return color.toLowerCase();
}

describe.each([
  { theme: "light", block: lightTokens, qualifier: "" },
  { theme: "dark", block: darkTokens, qualifier: "-night" },
])("$theme shell palette", ({ theme, block, qualifier }) => {
  const tray = token(block, "tray");
  const text = token(block, "text");
  const index = theme === "dark" ? 0 : 1;
  const resources = read(`../../../android/app/src/main/res/values${qualifier}/themes.xml`);

  it("keeps Electron's window and title bar colors on the tray and text tokens", () => {
    const overlay = nativeDesktop.match(/function titleBarOverlay\(\) \{([\s\S]*?)^\}/m)?.[1] ?? "";
    const colors = [...overlay.matchAll(/\{ color: '(#[0-9a-f]{6})', symbolColor: '(#[0-9a-f]{6})'/gi)];
    expect(colors[index]?.slice(1).map((color) => color.toLowerCase())).toEqual([tray, text]);
  });

  it("keeps Android's window and status palette on the web tokens", () => {
    for (const [resource, name] of Object.entries({
      shell_background: "tray",
      shell_ember: "ember",
      widget_waiting_dot: "waiting-dot",
      widget_waiting_text: "waiting-text",
      widget_new_dot: "new-dot",
    })) {
      const color = resources.match(new RegExp(`<color name="${resource}">(#[0-9a-f]{6})</color>`, "i"))?.[1];
      expect(color?.toLowerCase(), resource).toBe(token(block, name));
    }
    expect(token(block, "ember")).toBe(token(block, "working-dot"));
  });

  it.each(["desktop", "android"])("paints the tray in %s before JavaScript applies the theme", (platform) => {
    const head = read(`../../${platform}.html`).match(/<head>([\s\S]*?)<\/head>/)?.[1];
    const css = head?.match(/<style>([\s\S]*?)<\/style>/)?.[1] ?? "";
    const color = theme === "dark"
      ? css.match(/@media \(prefers-color-scheme: dark\)\s*\{\s*html:not\(\[data-theme\]\)\s*\{\s*background-color:\s*(#[0-9a-f]{6});/i)
      : css.match(/html\s*\{\s*background-color:\s*var\(--tray,\s*(#[0-9a-f]{6})\);/i);
    expect(color?.[1]?.toLowerCase()).toBe(tray);
  });
});
