import { useState } from "react";

import { AndroidSettings, UpdateBanner } from "@/android/AndroidSettings";
import { createAndroidBridge, type AndroidSettings as SettingsData, type AndroidUpdate, type AndroidWebMessage } from "@/android/bridge";
import { PairForm } from "@/desktop/PairForm";
import { MainScreen } from "@/screens/main/MainScreen";
import { PlatformSettings } from "@/screens/main/platformSettings";

import { SCENARIOS } from "../fixtures/scenarios";
import { Demo } from "./Demo";

function fakeBridge() {
  const settings: SettingsData = {
    turnDone: "TURN_DONE_PUSH_LONG", muteNeedsYou: false, pushAtComputer: false, liveNotification: true,
    pushStatus: "推送可用", pushAvailable: true, notificationsAllowed: false,
    version: { name: "0.0.0", build: 10, commit: "" },
  };
  const available = { state: "available", build: 12 };
  const endpoint: AndroidWebMessage = {
    postMessage(message) {
      const { t, id, op, a } = JSON.parse(message);
      if (t !== "req") return;
      const reply = (v: unknown) => queueMicrotask(() => endpoint.onmessage?.({ data: JSON.stringify({ t: "res", id, ok: true, v }) }));
      switch (op) {
        case "scanQr": return reply("bonfire://kindle?hub=https%3A%2F%2Fhub.example.com&code=example");
        case "pair": return reply({ space: { id: "example", label: "示例空间" } });
        case "setSetting": Object.assign(settings, { [a.key]: a.value }); return reply(settings);
        case "settings": return reply(settings);
        case "checkUpdate": return reply(available);
        case "installUpdate": return reply({ ...available, state: "downloading", progress: 0.46 });
      }
    },
  };
  return createAndroidBridge(endpoint);
}

export function AndroidDemo({ state }: { state: "pairing" | "settings" | "update" }) {
  const [bridge] = useState(fakeBridge);
  const [update, setUpdate] = useState<AndroidUpdate>({ state: "available", build: 12 });
  if (state === "pairing") {
    return (
      <main data-android-review="" className="flex min-h-dvh items-center justify-center bg-bg p-6">
        <PairForm bridge={bridge} scanQr={bridge.scanQr} />
      </main>
    );
  }
  const banner = <UpdateBanner update={update} install={() => void bridge.installUpdate().then(setUpdate)} />;
  if (state === "update") return <main data-android-review="" className="mx-auto w-full max-w-md p-6">{banner}</main>;
  const section = <AndroidSettings bridge={bridge} foreground checkUpdate={() => void bridge.checkUpdate()} />;
  return (
    <div data-android-review="">
      <Demo scenario={SCENARIOS.default}>
        <PlatformSettings value={{ section, rootNotice: null }}>
          <MainScreen initial={{ page: "fire-keeper", manage: true }} />
        </PlatformSettings>
      </Demo>
    </div>
  );
}
