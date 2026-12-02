import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { Demo } from "@/dev/gallery/Demo";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { TooltipProvider } from "@/ui/Tooltip";

import { FireKeeperPage } from "./FireKeeperPage";

describe("FireKeeperPage herdr swap errors", () => {
  it.each([
    ["fire-keeper-swap-herdr-missing", "这台电脑没装 herdr。装好 herdr 后再试"],
    ["fire-keeper-swap-herdr-too-old", "这台电脑的 herdr 太旧。在电脑上运行 herdr update 后再试"],
    ["fire-keeper-swap-herdr-down", "herdr 没在运行，在电脑上打开 herdr 后再试"],
  ] as const)("renders %s as plain swap error", (scenarioName, expected) => {
    const html = renderToStaticMarkup(
      <Demo scenario={SCENARIOS[scenarioName]}>
        <LiveRegionProvider>
          <TooltipProvider>
            <FireKeeperPage newChat={false} onDismissNewChat={() => {}} />
          </TooltipProvider>
        </LiveRegionProvider>
      </Demo>,
    );
    expect(html).toContain(expected);
  });
});
