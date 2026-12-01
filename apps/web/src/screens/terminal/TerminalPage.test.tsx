import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { AGENT_SHOWCASE } from "@/dev/fixtures/base";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";

import { TerminalDock, TerminalDockProvider, TerminalOverlay } from "./TerminalOverlay";
import TerminalPage, { buildTerminalTheme, withAlpha } from "./TerminalPage";

const terminalCss = readFileSync(fileURLToPath(new URL("./terminal.css", import.meta.url)), "utf8");

describe("terminal.css", () => {
  it("uses CSS tokens instead of raw hex values", () => {
    expect(terminalCss).not.toMatch(/#[0-9a-f]{3,8}/iu);
    expect(terminalCss).toContain("var(--surface-sunken)");
  });
});

describe("buildTerminalTheme", () => {
  const lightVars: Record<string, string> = {
    "--text": "#18181b",
    "--text-secondary": "#5f636b",
    "--surface-sunken": "#f7f7f8",
    "--focus": "#2563eb",
    "--link": "#1d4ed8",
    "--danger": "#d1242f",
    "--warning": "#9a6700",
    "--diff-added": "#1a7f37",
    "--diff-removed": "#cf222e",
    "--new-text": "#1c7547",
    "--working-text": "#9a5b00",
    "--project-1": "#0891b2",
    "--project-2": "#0369a1",
    "--project-5": "#9333ea",
    "--project-6": "#c026d3",
  };

  const darkVars: Record<string, string> = {
    "--text": "#f4f4f5",
    "--surface-sunken": "#121214",
    "--surface-raised": "#252529",
    "--focus": "#60a5fa",
    "--link": "#8ab4ff",
    "--danger": "#ff7b72",
    "--warning": "#d29922",
    "--diff-added": "#3fb950",
    "--diff-removed": "#f85149",
    "--new-text": "#71d69f",
    "--working-text": "#f7c46a",
    "--idle-text": "#b2b5bc",
    "--offline-text": "#8e9199",
    "--project-1": "#0891b2",
    "--project-5": "#9333ea",
    "--project-6": "#c026d3",
  };

  it("derives light terminal colours from tokens", () => {
    const theme = buildTerminalTheme((name) => lightVars[name], false);
    expect(theme.foreground).toBe("#18181b");
    expect(theme.background).toBe("#f7f7f8");
    expect(theme.cursor).toBe("#18181b");
    expect(theme.cursorAccent).toBe("#f7f7f8");
    expect(theme.selectionBackground).toBe("rgba(37, 99, 235, 0.28)");
    expect(theme.green).toBe("#1a7f37");
    expect(theme.cyan).toBe("#0369a1");
  });

  it("derives dark terminal colours from tokens", () => {
    const theme = buildTerminalTheme((name) => darkVars[name], true);
    expect(theme.foreground).toBe("#f4f4f5");
    expect(theme.background).toBe("#121214");
    expect(theme.cursor).toBe("#f4f4f5");
    expect(theme.cursorAccent).toBe("#121214");
    expect(theme.selectionBackground).toBe("rgba(96, 165, 250, 0.28)");
    expect(theme.green).toBe("#3fb950");
    expect(theme.brightWhite).toBe("#f4f4f5");
  });

  it("handles rgb and missing values safely in withAlpha", () => {
    expect(withAlpha("rgb(37 99 235)", 0.28)).toBe("rgba(37, 99, 235, 0.28)");
    expect(withAlpha("#2563eb", 0.28)).toBe("rgba(37, 99, 235, 0.28)");
    expect(withAlpha(undefined, 0.28)).toBeUndefined();
  });
});

describe("TerminalPage & TerminalOverlay", () => {
  it("renders a 44 px pane header with Badge, ghost actions, more menu, and sunken monospace grid", () => {
    const transport = new FakeTransport(SCENARIOS.default);
    const session = SCENARIOS.default.snapshot().sessions.find((s) => s.id === AGENT_SHOWCASE.claude);
    if (!session) throw new Error("missing claude showcase session");

    const html = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <TerminalPage session={session} docked={false} onBack={() => {}} />
      </TransportProvider>,
    );

    expect(html).toContain("h-11");
    expect(html).toContain("text-base font-medium");
    expect(html).toContain("正在连接终端");
    expect(html).toContain("接管终端");
    expect(html).toContain("回到会话");
    expect(html).toContain("终端操作");
    expect(html).toContain("bg-surface-sunken");
    expect(html).toContain("font-mono");
  });

  it("renders TerminalOverlay with motion-fade in both dialog and docked modes", () => {
    const transport = new FakeTransport(SCENARIOS.default);
    const session = SCENARIOS.default.snapshot().sessions.find((s) => s.id === AGENT_SHOWCASE.claude);
    if (!session) throw new Error("missing claude showcase session");

    const dialogHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <TerminalOverlay initial={session}>
          <div>session body</div>
        </TerminalOverlay>
      </TransportProvider>,
    );
    expect(dialogHtml).toContain("<dialog");
    expect(dialogHtml).toContain("motion-fade");

    const dockedHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <TerminalDockProvider initial={session}>
          <TerminalDock sessionId={session.id}>
            <div>pane body</div>
          </TerminalDock>
        </TerminalDockProvider>
      </TransportProvider>,
    );
    expect(dockedHtml).toContain("motion-fade");
    expect(dockedHtml).not.toContain("<dialog");
  });
});
