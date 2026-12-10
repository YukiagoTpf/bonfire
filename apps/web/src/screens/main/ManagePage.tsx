import { use, useRef, useState, type ChangeEvent } from "react";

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
import { Badge } from "@/ui/Badge";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { FireKeeperAvatar } from "@/ui/FireKeeperAvatar";
import { AddIcon, ComputerIcon, FaceIcon, HomeRulesIcon, PluginIcon, UpdateIcon } from "@/ui/icons";
import { ListRow } from "@/ui/ListRow";
import { Notice, type NoticeTone } from "@/ui/Notice";
import { StateLabel } from "@/ui/StatusDot";

import { LazyPluginsPage } from "../plugins/LazyPluginsPage";
import type { PluginsInitial } from "../plugins/PluginsPage";
import { FirelinkUpdateSheet, firelinkUpdateLabel, hasFirelinkUpdate } from "./FirelinkUpdateSheet";
import { HomeRulesPage } from "./HomeRulesPage";
import { BoardEntryRow } from "../board/BoardEntryRow";
import { InviteSheet } from "./InviteSheet";
import { MachinePage } from "./MachinePage";
import { PersonasPage } from "./PersonasPage";
import { PlatformSettings } from "./platformSettings";
import { Glyph, SubPage } from "./SubPage";

export { Glyph, SubPage } from "./SubPage";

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
  initialPersonas = false,
  onOpenMachine,
  onOpenBoard,
  onStartMachine,
}: {
  onBack: () => void;
  backLabel?: string;
  short: boolean;
  initialPlugins?: PluginsInitial | true;
  initialAddSpace?: boolean;
  initialFirelinkUpdate?: boolean;
  initialPersonas?: boolean;
  onOpenMachine?: (name: string) => void;
  onOpenBoard?: (boardId: string) => void;
  onStartMachine?: (machineId: string) => void;
}) {
  const hub = useHub();
  const platform = use(PlatformSettings);
  const showPlugins = canManagePlugins(hub.hub);
  const [pluginsOpen, setPluginsOpen] = useState(() => Boolean(initialPlugins) && showPlugins);
  const [invite, setInvite] = useState<InviteTarget>();
  const [rulesOpen, setRulesOpen] = useState(false);
  const [personasOpen, setPersonasOpen] = useState(initialPersonas);
  const [machineName, setMachineName] = useState<string | null>(null);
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

  if (personasOpen) {
    return (
      <div key="personas" className="h-full min-h-0 motion-fade">
        <PersonasPage short={short} backLabel="管理" onBack={() => setPersonasOpen(false)} />
      </div>
    );
  }

  if (machineName && !onOpenMachine) {
    return (
      <div key={`machine:${machineName}`} className="h-full min-h-0 motion-fade">
        <MachinePage name={machineName} backLabel="管理" short={short} onOpenBoard={onOpenBoard} onStartMachine={onStartMachine} onBack={() => setMachineName(null)} />
      </div>
    );
  }

  const openMachine = onOpenMachine ?? setMachineName;

  return (
    <div key="manage" className="h-full min-h-0 motion-fade">
      <SubPage title="管理" onBack={onBack} backLabel={backLabel} short={short}>
        <div className="flex flex-col gap-6">
          <FireKeeperAvatarCard />
          {platform ? platform.section : <SpaceSettingsCard initialAddOpen={initialAddSpace} />}
          {hub.machines.length > 0 ? (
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
                          <span className="flex flex-wrap items-center gap-1.5">
                            <StateLabel tone={m.online ? "new" : "offline"}>{m.online ? "在线" : "离线"}</StateLabel>
                            {m.build > 0 ? <span className="text-xs text-tertiary tabular-nums">{`· build ${m.build}`}</span> : null}
                          </span>
                        }
                        meta={
                          m.behind || m.setupProblems > 0 ? (
                            <>
                              {m.behind ? <Badge tone="warning">旧版</Badge> : null}
                              {m.setupProblems > 0 ? <Badge tone="warning">{`${m.setupProblems} 项没就绪`}</Badge> : null}
                            </>
                          ) : undefined
                        }
                        chevron
                        label={[
                          m.name,
                          m.online ? "在线" : "离线",
                          m.build > 0 ? `build ${m.build}` : "",
                          m.behind ? "旧版" : "",
                          m.setupProblems > 0 ? `${m.setupProblems} 项没就绪` : "",
                        ]
                          .filter(Boolean)
                          .join("，")}
                        onOpen={() => openMachine(m.name)}
                      />
                    </li>
                  ))}
                </ul>
              </div>
            </section>
          ) : null}
          {hub.boards.length > 0 && onOpenBoard ? (
            <section aria-label="看板" className="flex flex-col gap-1.5">
              <h2 className="px-1 text-xs font-medium text-secondary">看板</h2>
              <div className="rounded-lg bg-surface-sunken py-1">
                <ul className="flex flex-col gap-0.5">
                  {hub.boards.map((board) => (
                    <li key={board.id} data-board-row={board.id}>
                      <BoardEntryRow board={board} showMachine onOpen={onOpenBoard} />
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
              <li>
                <ListRow avatar={<Glyph icon={FaceIcon} />} title="头像" chevron label="头像" onOpen={() => setPersonasOpen(true)} />
              </li>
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
 * /v1/personas/fire_keeper. Devices with `hub.hub.canEditPersonas` can pick an
 * image (center-cropped to 512×512 under 512 KB) or restore the default app
 * icon; read-only devices see the avatar with no change control (ui-guidelines 1.11).
 */
function FireKeeperAvatarCard() {
  const hub = useHub();
  const transport = useTransport();
  const fileRef = useRef<HTMLInputElement>(null);
  const [busy, setBusy] = useState<"upload" | "delete" | null>(null);
  const [notice, setNotice] = useState<{ tone: NoticeTone; text: string } | null>(null);

  const canEdit = hub.hub.canEditPersonas;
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
          {canEdit ? (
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
