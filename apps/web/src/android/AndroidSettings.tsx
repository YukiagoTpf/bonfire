import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";

import { Card } from "@/ui/Card";
import { Field } from "@/ui/Field";
import { ListRow } from "@/ui/ListRow";
import { Notice } from "@/ui/Notice";
import { Select } from "@/ui/Select";
import { Switch } from "@/ui/Switch";

import type { AndroidBridge, AndroidSettings as SettingsData, AndroidUpdate, TurnDone } from "./bridge";

const turnDoneOptions: Array<{ value: TurnDone; label: string }> = [
  { value: "TURN_DONE_PUSH_ALWAYS", label: "每一轮" },
  { value: "TURN_DONE_PUSH_LONG", label: "仅长轮次" },
  { value: "TURN_DONE_PUSH_NEVER", label: "从不" },
];

export function UpdateBanner({ update, install, busy = false }: {
  update: AndroidUpdate;
  install: () => void;
  busy?: boolean;
}) {
  const label = update.build ? `更新到 build ${update.build}` : "安装更新";
  switch (update.state) {
    case "available":
    case "ready": return update.message
      ? <Notice tone="info" onRetry={busy ? undefined : install} retryText={label}>{update.message}</Notice>
      : <Notice tone="info" onOpen={busy ? undefined : install}>{label}</Notice>;
    case "downloading": {
      const progress = typeof update.progress === "number" ? ` · ${Math.floor(update.progress * 100)}%` : "";
      return <Notice tone="progress">{`正在下载更新${progress}`}</Notice>;
    }
    case "failed": return <Notice tone="error" onRetry={busy ? undefined : install} retryText="重试">{update.message || "更新失败"}</Notice>;
    case "none": return null;
  }
}

export function AndroidSettings({ bridge, foreground, updateBanner, checkUpdate }: {
  bridge: Pick<AndroidBridge, "settings" | "setSetting" | "notificationSettings">;
  foreground: boolean;
  updateBanner?: ReactNode;
  checkUpdate: () => void;
}) {
  const [settings, setSettings] = useState<SettingsData>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const revision = useRef(0);
  const pending = useRef(false);
  const load = useCallback(() => {
    const at = ++revision.current;
    void bridge.settings().then((next) => {
      if (at === revision.current && !pending.current) {
        setSettings(next);
        setError("");
      }
    }).catch(() => {
      if (at === revision.current) setError("无法读取 Android 设置");
    });
  }, [bridge]);
  useEffect(() => { if (foreground) load(); }, [foreground, load]);

  const change = <K extends "turnDone" | "muteNeedsYou" | "pushAtComputer" | "liveNotification">(key: K, value: SettingsData[K]) => {
    if (pending.current) return;
    pending.current = true;
    revision.current += 1;
    setBusy(true);
    setError("");
    void bridge.setSetting(key, value).then(setSettings).catch((reason: unknown) => {
      setError(reason instanceof Error ? reason.message : "无法保存设置");
    }).finally(() => {
      pending.current = false;
      setBusy(false);
    });
  };

  return (
    <section aria-label="Android 设置" className="flex flex-col gap-2">
      <h2 className="px-1 text-xs font-medium text-secondary">Android 设置</h2>
      {error && <Notice tone="error" onRetry={load} retryText="刷新">{error}</Notice>}
      {settings ? (
        <Card padding="none">
          <div className="flex flex-col gap-4 px-4 py-3">
            <Field label="轮次结束时推送" description={settings.pushStatus} disabled={busy || !settings.pushAvailable}>
              <Select options={turnDoneOptions}
                value={settings.turnDone === "TURN_DONE_PUSH_UNSPECIFIED" ? "TURN_DONE_PUSH_LONG" : settings.turnDone}
                onValueChange={(value) => change("turnDone", value)} />
            </Field>
            <Switch label="静音「需要你」推送" checked={settings.muteNeedsYou} disabled={busy || !settings.pushAvailable}
              onCheckedChange={(value) => change("muteNeedsYou", value)} />
            <Switch label="电脑使用中也推送轮次结束" checked={settings.pushAtComputer} disabled={busy || !settings.pushAvailable}
              onCheckedChange={(value) => change("pushAtComputer", value)} />
            <Switch label="常驻通知" checked={settings.liveNotification} disabled={busy}
              onCheckedChange={(value) => change("liveNotification", value)} />
          </div>
          <div className="divide-y divide-border border-t border-border">
            <ListRow title="打开系统通知设置" subtitle={settings.notificationsAllowed ? "通知权限已开启" : "通知权限未开启"}
              label={`打开系统通知设置，${settings.notificationsAllowed ? "通知权限已开启" : "通知权限未开启"}`}
              onOpen={() => {
                try { bridge.notificationSettings(); } catch { setError("无法打开系统通知设置"); }
              }} chevron />
            <ListRow title="检查更新" subtitle={[`版本 ${settings.version.name}`, `build ${settings.version.build}`, settings.version.commit].filter(Boolean).join(" · ")}
              label="检查更新" onOpen={checkUpdate} />
          </div>
        </Card>
      ) : !error && <Notice tone="progress">正在读取 Android 设置</Notice>}
      {updateBanner}
    </section>
  );
}
