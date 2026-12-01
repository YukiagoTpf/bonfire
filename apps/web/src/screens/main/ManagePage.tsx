import { use, useRef, useState, type ChangeEvent, type ReactNode } from "react";

import { useAccount } from "@/model/account";
import { canEditAttentionRules } from "@/model/attentionRules";
import { prepareSquareAvatar, resolveFireKeeperAvatar } from "@/model/avatarImage";
import { useHub, useTransport } from "@/model/hub";
import { canInvite } from "@/model/invites";
import { NAMES } from "@/model/names";
import { failureText } from "@/model/transport";
import type { InviteTarget } from "@/model/types";
import { canManagePlugins } from "@/net/pluginData";
import { SpaceSettingsCard, useActiveSpace } from "@/spaces";
import { BackButton } from "@/ui/BackButton";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { cn } from "@/ui/cn";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { FireKeeperAvatar } from "@/ui/FireKeeperAvatar";
import { AddIcon, BackIcon, ComputerIcon, HomeRulesIcon, PluginIcon, TerminalIcon, UpdateIcon, type Icon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { ListRow } from "@/ui/ListRow";
import { Notice, type NoticeTone } from "@/ui/Notice";
import { StateLabel } from "@/ui/StatusDot";

import { LazyPluginsPage } from "../plugins/LazyPluginsPage";
import type { PluginsInitial } from "../plugins/PluginsPage";
import { FirelinkUpdateSheet, firelinkUpdateLabel, hasFirelinkUpdate } from "./FirelinkUpdateSheet";
import { HomeRulesPage } from "./HomeRulesPage";
import { InviteSheet } from "./InviteSheet";
import "./layoutH/safeArea.css";
import { useScreenScroll } from "./layoutH/useScreenScroll";
import { useScrollEdgeKey } from "./layoutH/useScrollEdge";
import { PlatformSettings } from "./platformSettings";

/** Small icon badge for sidebar and management list rows. */
export function Glyph({ icon: IconGlyph }: { icon: Icon }) {
  return (
    <span aria-hidden className="flex size-7 items-center justify-center rounded-md bg-surface-sunken text-secondary">
      <IconGlyph className="size-4" />
    </span>
  );
}

/** A pushed page: back, its title, its content scrolling. */
export function SubPage({
  title,
  onBack,
  backLabel,
  scrollKey,
  short,
  children,
}: {
  title: string;
  onBack: () => void;
  backLabel?: string;
  scrollKey?: string;
  short: boolean;
  children: ReactNode;
}) {
  const { edge, onScrollCapture } = useScrollEdgeKey(scrollKey ?? title);
  const { scroller, onScroll } = useScreenScroll(scrollKey ?? `sub:${title}`);
  return (
    <div className="flex h-full min-h-0 flex-col bg-bg">
      <header
        data-safe-top=""
        className={cn(
          "shrink-0 border-b bg-bg transition-colors duration-fast ease-out",
          edge ? "border-border" : "border-transparent",
        )}
      >
        <div className={cn("flex items-center gap-2 px-2", short ? "min-h-11 py-1" : "min-h-12 py-1")}>
          {backLabel ? (
            <BackButton label={backLabel} ariaLabel={`返回 ${backLabel}`} onClick={onBack} maxWidth="sm" />
          ) : (
            <IconButton icon={BackIcon} label="返回" insetFocus onClick={onBack} />
          )}
          <h1 className="min-w-0 flex-1 truncate text-lg font-medium text-text">{title}</h1>
        </div>
      </header>
      <div
        ref={scroller}
        onScroll={onScroll}
        onScrollCapture={onScrollCapture}
        data-safe-bottom=""
        className="min-h-0 flex-1 overflow-y-auto px-4 py-6 sm:px-6"
      >
        <div className="mx-auto w-full max-w-chat">{children}</div>
      </div>
    </div>
  );
}

const MANAGE: ReadonlyArray<{ title: string; icon: Icon }> = [
  { title: "自己开一个会话", icon: TerminalIcon },
];
const INVITE_ROWS = [
  { kind: "machine", title: "添加电脑", icon: ComputerIcon },
  { kind: "device", title: "添加设备", icon: AddIcon },
] as const;

/** 管理: Fire Keeper avatar settings, computers, owner-only Plugins entry (1.11), management rows and sign-out. */
export function ManagePage({
  onBack,
  backLabel,
  short,
  initialPlugins,
  initialAddSpace = false,
  initialFirelinkUpdate = false,
  onOpenMachine,
}: {
  onBack: () => void;
  backLabel?: string;
  short: boolean;
  initialPlugins?: PluginsInitial | true;
  initialAddSpace?: boolean;
  initialFirelinkUpdate?: boolean;
  onOpenMachine?: (name: string) => void;
}) {
  const hub = useHub();
  const platform = use(PlatformSettings);
  const showPlugins = canManagePlugins(hub.hub);
  const [pluginsOpen, setPluginsOpen] = useState(() => Boolean(initialPlugins) && showPlugins);
  const [said, setSaid] = useState<string | null>(null);
  const [invite, setInvite] = useState<InviteTarget>();
  const [rulesOpen, setRulesOpen] = useState(false);
  const firelinkUpdate = hasFirelinkUpdate(hub.hub) ? hub.hub.firelinkUpdate : undefined;
  const [updateOpen, setUpdateOpen] = useState(initialFirelinkUpdate);
  const showInvites = canInvite(hub.hub);
  const showRules = canEditAttentionRules(hub.hub);

  if (pluginsOpen && showPlugins) {
    return (
      <div key="plugins" className="h-full min-h-0 motion-fade">
        <LazyPluginsPage
          short={short}
          initial={typeof initialPlugins === "object" ? initialPlugins : undefined}
          onBack={() => setPluginsOpen(false)}
        />
      </div>
    );
  }

  if (rulesOpen && showRules) {
    return <div key="rules" className="h-full min-h-0 motion-fade"><HomeRulesPage short={short} onBack={() => setRulesOpen(false)} /></div>;
  }

  return (
    <div key="manage" className="h-full min-h-0 motion-fade">
      <SubPage title="管理" onBack={onBack} backLabel={backLabel} short={short}>
        <div className="flex flex-col gap-6">
          <FireKeeperAvatarCard />
          {platform ? platform.section : <SpaceSettingsCard initialAddOpen={initialAddSpace} />}
          {onOpenMachine && hub.machines.length > 0 ? (
            <section aria-label="电脑" className="flex flex-col gap-1.5">
              <h2 className="px-1 text-xs font-medium text-secondary">电脑</h2>
              <div className="rounded-lg bg-surface-sunken py-1">
                <ul className="flex flex-col gap-0.5">
                  {hub.machines.map((m) => (
                    <li key={m.id}>
                      <ListRow
                        look="inset"
                        avatar={<Glyph icon={ComputerIcon} />}
                        title={m.name}
                        subtitle={
                          <StateLabel tone={m.online ? "new" : "offline"}>
                            {m.online ? "在线" : "离线"}
                          </StateLabel>
                        }
                        chevron
                        label={`${m.name}，${m.online ? "在线" : "离线"}`}
                        onOpen={() => onOpenMachine(m.name)}
                      />
                    </li>
                  ))}
                </ul>
              </div>
            </section>
          ) : null}
          <Card padding="none">
            <ul className="divide-y divide-border">
              {firelinkUpdate ? (
                <li>
                  <ListRow
                    avatar={<Glyph icon={UpdateIcon} />}
                    title="Firelink 有新版"
                    subtitle={firelinkUpdateLabel(firelinkUpdate)}
                    chevron
                    label={`Firelink 有新版，${firelinkUpdateLabel(firelinkUpdate)}`}
                    onOpen={() => setUpdateOpen(true)}
                  />
                </li>
              ) : null}
              {showPlugins ? (
                <li>
                  <ListRow
                    avatar={<Glyph icon={PluginIcon} />}
                    title="插件"
                    chevron
                    label="插件"
                    onOpen={() => setPluginsOpen(true)}
                  />
                </li>
              ) : null}
              {MANAGE.map((item) => (
                <li key={item.title}>
                  <ListRow avatar={<Glyph icon={item.icon} />} title={item.title} chevron label={item.title} onOpen={() => setSaid(item.title)} />
                </li>
              ))}
              {showRules ? (
                <li>
                  <ListRow avatar={<Glyph icon={HomeRulesIcon} />} title="Agents 规则" chevron label="Agents 规则" onOpen={() => setRulesOpen(true)} />
                </li>
              ) : null}
              {showInvites ? INVITE_ROWS.map((row) => (
                <li key={row.kind}>
                  <ListRow avatar={<Glyph icon={row.icon} />} title={row.title} chevron label={row.title} onOpen={() => setInvite(row.kind)} />
                </li>
              )) : null}
            </ul>
          </Card>
          {said ? (
            <Notice key={said} tone="info" onDismiss={() => setSaid(null)}>
              {`演示里还没有「${said}」这一页`}
            </Notice>
          ) : null}
          <RemoveFirelink />
        </div>
      </SubPage>
      {invite && showInvites ? <InviteSheet key={invite} kind={invite} onClose={() => setInvite(undefined)} /> : null}
      {firelinkUpdate ? <FirelinkUpdateSheet open={updateOpen} onOpenChange={setUpdateOpen} /> : null}
    </div>
  );
}

/**
 * Fire Keeper avatar setting (docs/layout.md 12.3): synced across devices via
 * /v1/personas/fire_keeper. Owner devices can pick an image (center-cropped to
 * 512×512 under 512 KB) or restore the default app icon; non-owner devices see
 * the avatar with no change control (ui-guidelines 1.11).
 */
function FireKeeperAvatarCard() {
  const hub = useHub();
  const transport = useTransport();
  const platform = use(PlatformSettings);
  const fileRef = useRef<HTMLInputElement>(null);
  const [busy, setBusy] = useState<"upload" | "delete" | null>(null);
  const [notice, setNotice] = useState<{ tone: NoticeTone; text: string } | null>(null);

  const isOwner = hub.hub.role === "owner" && !transport.crossOrigin && !platform;
  const hasCustom = resolveFireKeeperAvatar(hub.fireKeeperAvatar).kind === "custom";
  const disabled = busy !== null || !hub.hub.connected;

  const onPickFile = async (event: ChangeEvent<HTMLInputElement>) => {
    const input = event.currentTarget;
    const file = input.files?.[0];
    if (!file) return;
    setBusy("upload");
    setNotice(null);
    try {
      const prepared = await prepareSquareAvatar(file);
      await transport.uploadFireKeeperAvatar(prepared);
      setNotice({ tone: "done", text: `已更新 ${NAMES.superAgent} 头像` });
    } catch (e) {
      setNotice({ tone: "error", text: failureText("没换成功", e) });
    } finally {
      input.value = "";
      setBusy(null);
    }
  };

  const onRestoreDefault = async () => {
    setBusy("delete");
    setNotice(null);
    try {
      await transport.deleteFireKeeperAvatar();
      setNotice({ tone: "done", text: "已恢复默认头像" });
    } catch (e) {
      setNotice({ tone: "error", text: failureText("没恢复成", e) });
    } finally {
      setBusy(null);
    }
  };

  return (
    <Card>
      <div className="flex flex-col gap-3">
        <div className="flex flex-wrap items-center gap-3">
          <FireKeeperAvatar size="lg" />
          <div className="min-w-0 flex-1">
            <p className="text-base font-medium text-text">{`${NAMES.superAgent} 头像`}</p>
            <p className="text-sm text-secondary">{hasCustom ? "自定义头像" : "默认应用图标"}</p>
          </div>
          {isOwner ? (
            <div className="flex flex-wrap items-center gap-2">
              <input
                ref={fileRef}
                type="file"
                accept="image/*"
                tabIndex={-1}
                aria-hidden="true"
                data-fire-keeper-avatar-input=""
                className="sr-only"
                onChange={(e) => void onPickFile(e)}
              />
              <Button size="sm" variant="secondary" busy={busy === "upload"} disabled={disabled} onClick={() => fileRef.current?.click()}>
                更换头像
              </Button>
              {hasCustom ? (
                <Button size="sm" variant="ghost" busy={busy === "delete"} disabled={disabled} onClick={() => void onRestoreDefault()}>
                  恢复默认
                </Button>
              ) : null}
            </div>
          ) : null}
        </div>
        {notice ? (
          <Notice tone={notice.tone} onDismiss={() => setNotice(null)}>
            {notice.text}
          </Notice>
        ) : null}
      </div>
    </Card>
  );
}

/**
 * The web app's sign-out: revokes this browser on the Firelink and goes
 * back to pairing. Last on the page, red, asked first (ui-guidelines 1.5,
 * 6.1); a failure says so under it (5.10). Only where the app is paired.
 */
export function RemoveFirelink() {
  const account = useAccount();
  const activeSpace = useActiveSpace();
  const platform = use(PlatformSettings);
  const hub = useHub();
  const [asking, setAsking] = useState(false);
  const [error, setError] = useState<string | null>(null);
  if (!account || (!platform && activeSpace && !activeSpace.isServing)) return null;
  const device = platform ? "这台设备" : "这个浏览器";
  return (
    <div className="flex flex-col items-start gap-2">
      <Button variant="danger" onClick={() => setAsking(true)}>
        移除这个 Firelink
      </Button>
      {error ? (
        <Notice tone="error" onDismiss={() => setError(null)}>
          {`没移除成：${error}`}
        </Notice>
      ) : null}
      <ConfirmDialog
        open={asking}
        onOpenChange={setAsking}
        title={`从${device}移除 ${hub.hub.name}？`}
        description={`${device}上的配对会失效，再用要重新配对。电脑和别的设备不受影响。`}
        confirmLabel="移除"
        onConfirm={() =>
          account.signOut().catch((e: unknown) => {
            setError(e instanceof Error ? e.message : String(e));
          })
        }
      />
    </div>
  );
}
