import type { Page } from "@playwright/test";

/** Focusable elements with no accessible name, from Chromium's accessibility tree. */
export async function unnamedFocusables(page: Page): Promise<string[]> {
  const cdp = await page.context().newCDPSession(page);
  try {
    const { nodes } = (await cdp.send("Accessibility.getFullAXTree")) as {
      nodes: Array<{
        ignored: boolean;
        role?: { value?: string };
        name?: { value?: string };
        properties?: Array<{ name: string; value: { value?: unknown } }>;
        backendDOMNodeId?: number;
      }>;
    };
    const found: string[] = [];
    for (const node of nodes) {
      if (node.ignored) continue;
      const focusable = node.properties?.some((p) => p.name === "focusable" && p.value.value === true);
      if (!focusable || (node.name?.value ?? "").trim()) continue;
      const role = node.role?.value ?? "?";
      if (role === "RootWebArea") continue;
      let html = "";
      if (node.backendDOMNodeId !== undefined) {
        const { outerHTML } = (await cdp.send("DOM.getOuterHTML", { backendNodeId: node.backendDOMNodeId })) as { outerHTML: string };
        html = outerHTML.slice(0, 120);
      }
      found.push(`${role}: ${html}`);
    }
    return found;
  } finally {
    await cdp.detach();
  }
}
