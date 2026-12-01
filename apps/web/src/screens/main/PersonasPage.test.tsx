// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { Demo } from "@/dev/gallery/Demo";
import { TransportProvider } from "@/model/hub";
import { PERSONA_FAMILIES } from "@/model/personas";
import type { Transport } from "@/model/transport";
import { LiveRegionProvider } from "@/ui/LiveRegion";

import { ManagePage } from "./ManagePage";
import { PersonasPage, personaFamiliesList } from "./PersonasPage";

const testPersona = (family: string) => ({ family, imageId: "1", url: "data:image/png;base64,AA==", updatedAt: 1 });

describe("PersonasPage & FireKeeperAvatarCard gating", () => {
  let root: Root;
  let host: HTMLDivElement;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.unstubAllGlobals();
  });

  it("lists PERSONA_FAMILIES followed by sorted custom model families excluding fire_keeper", () => {
    const list = personaFamiliesList({
      fire_keeper: testPersona("fire_keeper"),
      zeta: testPersona("zeta"),
      alpha: testPersona("alpha"),
      claude: testPersona("claude"),
      "bad key!": testPersona("bad key!"),
    });
    expect(list.slice(0, PERSONA_FAMILIES.length)).toEqual([...PERSONA_FAMILIES]);
    expect(list.slice(PERSONA_FAMILIES.length)).toEqual(["alpha", "zeta"]);
    expect(list).not.toContain("fire_keeper");
    expect(list).not.toContain("bad key!");
  });

  it("gates both FireKeeperAvatarCard and PersonasPage strictly on hub.canEditPersonas", () => {
    const base = new FakeTransport(SCENARIOS["android-parity"]);
    const readOnlyOwner: Transport = Object.assign(Object.create(Object.getPrototypeOf(base)), base, {
      getSnapshot: () => {
        const snap = base.getSnapshot();
        return { ...snap, hub: { ...snap.hub, role: "owner" as const, canEditPersonas: false } };
      },
    });

    const manageReadOnly = renderToStaticMarkup(
      <TransportProvider transport={readOnlyOwner}>
        <LiveRegionProvider>
          <ManagePage onBack={() => {}} short={false} />
        </LiveRegionProvider>
      </TransportProvider>,
    );
    expect(manageReadOnly).toContain("头像");
    expect(manageReadOnly).not.toContain("更换头像");
    expect(manageReadOnly).not.toContain("恢复默认");

    const personasReadOnly = renderToStaticMarkup(
      <TransportProvider transport={readOnlyOwner}>
        <LiveRegionProvider>
          <PersonasPage onBack={() => {}} short={false} />
        </LiveRegionProvider>
      </TransportProvider>,
    );
    expect(personasReadOnly).toContain("只读");
    expect(personasReadOnly).not.toContain("选择图片");
    expect(personasReadOnly).not.toContain("data-persona-file-input");

    const editableHtml = renderToStaticMarkup(
      <Demo scenario={SCENARIOS["android-parity"]}>
        <LiveRegionProvider>
          <PersonasPage onBack={() => {}} short={false} />
        </LiveRegionProvider>
      </Demo>,
    );
    expect(editableHtml).not.toContain("只读");
    expect(editableHtml).toContain("选择图片");
    expect(editableHtml).toContain("data-persona-file-input");
  });

  it("opens 头像 from ManagePage and confirms before deleting a custom persona", async () => {
    const transport = new FakeTransport(SCENARIOS["android-parity"]);
    const deleteSpy = vi.spyOn(transport, "deletePersona").mockResolvedValue(undefined);

    await act(async () => {
      root.render(
        <TransportProvider transport={transport}>
          <LiveRegionProvider>
            <ManagePage onBack={() => {}} short={false} initialPersonas />
          </LiveRegionProvider>
        </TransportProvider>,
      );
    });

    expect(host.textContent).toContain("模型人设图");
    expect(host.textContent).toContain("Claude");

    const menuTrigger = host.querySelector('button[aria-label="Claude 头像操作"]') as HTMLButtonElement | null;
    expect(menuTrigger).not.toBeNull();
    await act(async () => {
      menuTrigger!.click();
      await Promise.resolve();
    });

    const menuDelete = Array.from(document.body.querySelectorAll('[role="menuitem"]')).find((el) => el.textContent?.includes("恢复默认")) as
      | HTMLElement
      | undefined;
    expect(menuDelete).toBeDefined();
    await act(async () => {
      menuDelete!.click();
      await Promise.resolve();
    });

    expect(document.body.textContent).toContain("恢复 Claude 为默认头像？");
    const confirmBtn = Array.from(document.body.querySelectorAll("button")).find((b) => b.textContent === "恢复默认");
    expect(confirmBtn).toBeDefined();
    await act(async () => {
      confirmBtn!.click();
      await Promise.resolve();
    });

    expect(deleteSpy).toHaveBeenCalledWith("claude");
    expect(host.textContent).toContain("已恢复 Claude 默认头像");
  });
});
