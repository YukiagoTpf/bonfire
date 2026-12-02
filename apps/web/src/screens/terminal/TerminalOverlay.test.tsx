import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";
import { LocalMachine } from "@/model/localMachine";
import type { SessionView } from "@/model/types";

import { TerminalOverlay, useTerminalActions } from "./TerminalOverlay";

function Actions({ session }: { session: SessionView }) {
  const { focus, open } = useTerminalActions(session, () => {});
  return <>{open && <button type="button">Open terminal</button>}{focus && <button type="button">Return to computer</button>}</>;
}

function renderActions(id: string, spaceId?: string) {
  const transport = new FakeTransport(SCENARIOS.default);
  vi.spyOn(transport, "terminalAccess").mockReturnValue({ mirror: true, control: true, focus: true });
  const session = { ...transport.getSnapshot().sessions[0]!, id };
  const identity = { hubId: "home-hub", machineId: "my-mac" };
  const local = spaceId ? { spaceId, identity } : undefined;

  return renderToStaticMarkup(
    <TransportProvider transport={transport}>
      <LocalMachine value={local}>
        <TerminalOverlay><Actions session={session} /></TerminalOverlay>
      </LocalMachine>
    </TransportProvider>,
  );
}

describe("useTerminalActions", () => {
  it.each([
    ["my-mac/native/session", "home-hub"],
    ["my-mac/wsl:example/session", "home-hub"],
    ["home-hub:my-mac/native/session", "other-hub"],
  ])("keeps the terminal but omits focus for local session %s in %s", (id, hubId) => {
    const html = renderActions(id, hubId);
    expect(html).toContain("Open terminal");
    expect(html).not.toContain("Return to computer");
  });

  it.each([
    ["my-mac/native/session", undefined],
    ["my-mac/native/session", "other-hub"],
    ["my-mac-extra/native/session", "home-hub"],
    ["remote-hub:my-mac/native/session", "home-hub"],
  ])("keeps focus for session %s in %s", (id, hubId) => {
    expect(renderActions(id, hubId)).toContain("Return to computer");
  });
});
