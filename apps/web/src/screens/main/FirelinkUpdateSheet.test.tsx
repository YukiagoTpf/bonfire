// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { Demo } from "@/dev/gallery/Demo";
import { LiveRegionProvider } from "@/ui/LiveRegion";

import { FirelinkUpdateSheet, firelinkUpdateLabel, hasFirelinkUpdate } from "./FirelinkUpdateSheet";
import { ManagePage } from "./ManagePage";

describe("FirelinkUpdateSheet", () => {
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

  it("gates update visibility to owners with build > 0", () => {
    expect(hasFirelinkUpdate({ role: "owner", firelinkUpdate: { version: "0.4.0", build: 48 } })).toBe(true);
    expect(hasFirelinkUpdate({ role: "limited", firelinkUpdate: { version: "0.4.0", build: 48 } })).toBe(false);
    expect(hasFirelinkUpdate({ role: "readonly", firelinkUpdate: { version: "0.4.0", build: 48 } })).toBe(false);
    expect(hasFirelinkUpdate({ role: "owner", firelinkUpdate: { version: "0.4.0", build: 0 } })).toBe(false);
    expect(hasFirelinkUpdate({ role: "owner" })).toBe(false);
    expect(firelinkUpdateLabel({ version: "0.4.0", build: 48 })).toBe("0.4.0（build 48）");
    expect(firelinkUpdateLabel({ version: "", build: 48 })).toBe("build 48");
  });

  it("shows Firelink 有新版 row in ManagePage only for owners with a newer build", () => {
    const ownerHtml = renderToStaticMarkup(
      <Demo scenario={SCENARIOS["android-parity"]}>
        <LiveRegionProvider>
          <ManagePage onBack={() => {}} short={false} />
        </LiveRegionProvider>
      </Demo>,
    );
    expect(ownerHtml).toContain("Firelink 有新版");
    expect(ownerHtml).toContain("0.8.3（build 103）");

    const memberHtml = renderToStaticMarkup(
      <Demo
        scenario={{
          title: "limited-update",
          snapshot: () => {
            const snap = SCENARIOS["android-parity"].snapshot();
            return { ...snap, hub: { ...snap.hub, role: "limited" } };
          },
        }}
      >
        <LiveRegionProvider>
          <ManagePage onBack={() => {}} short={false} />
        </LiveRegionProvider>
      </Demo>,
    );
    expect(memberHtml).not.toContain("Firelink 有新版");
  });

  it("renders sheet with server version when connected, sudo firelink update copy button, and close action", () => {
    act(() => {
      root.render(
        <Demo scenario={SCENARIOS["android-parity"]}>
          <FirelinkUpdateSheet open onOpenChange={() => {}} />
        </Demo>,
      );
    });
    const text = document.body.textContent ?? "";
    expect(text).toContain("Firelink 有新版");
    expect(text).toContain("当前版本 0.8.2");
    expect(text).toContain("新版本 0.8.3（build 103）");
    expect(text).toContain("sudo firelink update");
    expect(text).toContain("好");
    expect(document.body.querySelector('button[aria-label="复制更新命令"]')).not.toBeNull();

    act(() => {
      root.render(
        <Demo
          key="offline"
          scenario={{
            title: "offline-update",
            snapshot: () => {
              const snap = SCENARIOS["android-parity"].snapshot();
              return { ...snap, hub: { ...snap.hub, connected: false } };
            },
          }}
        >
          <FirelinkUpdateSheet open onOpenChange={() => {}} />
        </Demo>,
      );
    });
    expect(document.body.textContent ?? "").not.toContain("当前版本");
  });
});
