import { useRef, useState, type ChangeEvent } from "react";

import { prepareSquareAvatar } from "@/model/avatarImage";
import { useHub, useMediaUrl, useTransport } from "@/model/hub";
import { isModelPersonaFamily, PERSONA_FAMILIES, personaFamilyName, safePersonaUrl } from "@/model/personas";
import { failureText } from "@/model/transport";
import type { HubSnapshot } from "@/model/types";
import { Badge } from "@/ui/Badge";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { DeleteIcon, ImageIcon, MoreIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Menu, MenuItem } from "@/ui/Menu";
import { Notice, type NoticeTone } from "@/ui/Notice";

import { SubPage } from "./SubPage";

/**
 * Ordered model family keys shown on 头像: all built-in `PERSONA_FAMILIES`
 * followed by sorted custom families stored in `hub.personas` (excluding
 * reserved `fire_keeper`).
 */
export function personaFamiliesList(personas: HubSnapshot["personas"] | undefined): string[] {
  const builtIn = new Set<string>(PERSONA_FAMILIES);
  const custom = Object.keys(personas ?? {})
    .filter((family) => !builtIn.has(family) && isModelPersonaFamily(family))
    .sort();
  return [...PERSONA_FAMILIES, ...custom];
}

function PersonaCircle({ family, url }: { family: string; url: string | undefined }) {
  const name = personaFamilyName(family);
  const media = useMediaUrl(safePersonaUrl(url));
  const [brokenUrl, setBrokenUrl] = useState<string | null>(null);
  const activeUrl = media.url && media.url !== brokenUrl ? media.url : undefined;
  const initial = [...name][0] ?? "?";

  if (activeUrl) {
    return (
      <img
        src={activeUrl}
        alt=""
        data-persona-image={family}
        onError={() => setBrokenUrl(activeUrl)}
        className="size-10 shrink-0 rounded-full object-cover"
      />
    );
  }
  return (
    <span
      aria-hidden
      data-persona-fallback={family}
      className="flex size-10 shrink-0 items-center justify-center rounded-full bg-surface-sunken text-sm font-medium text-secondary"
    >
      {initial}
    </span>
  );
}

/**
 * Model persona gallery & editor (docs/layout.md §5): lists all built-in and
 * custom model families; devices with `hub.hub.canEditPersonas` can upload a
 * cropped 512×512 image or restore default after confirmation; others see a
 * read-only list.
 */
export function PersonasPage({
  onBack,
  backLabel,
  short,
}: {
  onBack: () => void;
  backLabel?: string;
  short: boolean;
}) {
  const hub = useHub();
  const transport = useTransport();
  const fileRef = useRef<HTMLInputElement>(null);
  const pendingFamilyRef = useRef<string | null>(null);
  const [busyFamily, setBusyFamily] = useState<string | null>(null);
  const [confirmDelete, setConfirmDelete] = useState<string | null>(null);
  const [notice, setNotice] = useState<{ tone: NoticeTone; text: string } | null>(null);

  const canEdit = hub.hub.canEditPersonas;
  const families = personaFamiliesList(hub.personas);
  const disabled = busyFamily !== null || !hub.hub.connected;

  function openPicker(family: string) {
    if (!canEdit || disabled) return;
    pendingFamilyRef.current = family;
    fileRef.current?.click();
  }

  async function onPickFile(event: ChangeEvent<HTMLInputElement>) {
    const input = event.currentTarget;
    const file = input.files?.[0];
    const family = pendingFamilyRef.current;
    pendingFamilyRef.current = null;
    if (!file || !family) {
      input.value = "";
      return;
    }
    setBusyFamily(family);
    setNotice(null);
    try {
      const prepared = await prepareSquareAvatar(file);
      await transport.setPersona(family, prepared);
      setNotice({ tone: "done", text: `已更新 ${personaFamilyName(family)} 头像` });
    } catch (error) {
      setNotice({ tone: "error", text: failureText("没换成功", error) });
    } finally {
      input.value = "";
      setBusyFamily(null);
    }
  }

  async function onRestoreDefault(family: string) {
    setBusyFamily(family);
    setNotice(null);
    try {
      await transport.deletePersona(family);
      setNotice({ tone: "done", text: `已恢复 ${personaFamilyName(family)} 默认头像` });
    } catch (error) {
      setNotice({ tone: "error", text: failureText("没恢复成", error) });
    } finally {
      setBusyFamily(null);
    }
  }

  return (
    <SubPage title="头像" onBack={onBack} backLabel={backLabel} scrollKey="personas" short={short}>
      <div className="flex flex-col gap-4">
        <div className="flex items-center justify-between gap-2 px-1">
          <h2 className="text-xs font-medium text-secondary">模型人设图</h2>
          {!canEdit ? <Badge tone="neutral">只读</Badge> : null}
        </div>
        {!canEdit ? (
          <p className="px-1 text-xs text-secondary">当前设备只能查看头像，不能修改或恢复默认。</p>
        ) : null}
        {canEdit ? (
          <input
            ref={fileRef}
            type="file"
            accept="image/*"
            tabIndex={-1}
            aria-hidden="true"
            data-persona-file-input=""
            className="sr-only"
            onChange={(e) => void onPickFile(e)}
          />
        ) : null}
        {notice ? (
          <Notice tone={notice.tone} onDismiss={() => setNotice(null)}>
            {notice.text}
          </Notice>
        ) : null}
        <Card padding="none">
          <ul className="divide-y divide-border">
            {families.map((family) => {
              const persona = hub.personas?.[family];
              const name = personaFamilyName(family);
              const isBusy = busyFamily === family;
              return (
                <li key={family} data-persona-row={family} className="flex items-center gap-3 px-4 py-3">
                  <PersonaCircle family={family} url={persona?.url} />
                  <div className="min-w-0 flex-1">
                    <p className="truncate text-base font-medium text-text">{name}</p>
                    <p className="text-xs text-secondary">{persona ? "自定义头像" : "默认"}</p>
                  </div>
                  {canEdit ? (
                    persona ? (
                      <Menu
                        trigger={
                          <IconButton
                            icon={MoreIcon}
                            label={`${name} 头像操作`}
                            size="sm"
                            variant="ghost"
                            disabled={disabled}
                            busy={isBusy}
                            noTooltip
                          />
                        }
                      >
                        <MenuItem icon={ImageIcon} disabled={disabled} onSelect={() => openPicker(family)}>
                          更换头像
                        </MenuItem>
                        <MenuItem icon={DeleteIcon} danger disabled={disabled} onSelect={() => setConfirmDelete(family)}>
                          恢复默认
                        </MenuItem>
                      </Menu>
                    ) : (
                      <Button
                        size="sm"
                        variant="secondary"
                        busy={isBusy}
                        disabled={disabled}
                        onClick={() => openPicker(family)}
                      >
                        选择图片
                      </Button>
                    )
                  ) : null}
                </li>
              );
            })}
          </ul>
        </Card>
        <p className="px-1 text-xs text-secondary">按会话用的模型识别家族；自定义头像会同步到连着同一个 Firelink 的设备。</p>
      </div>
      <ConfirmDialog
        open={confirmDelete !== null}
        onOpenChange={(open) => {
          if (!open) setConfirmDelete(null);
        }}
        title={confirmDelete ? `恢复 ${personaFamilyName(confirmDelete)} 为默认头像？` : ""}
        description="会删除 Firelink 上的人设图，连着它的设备都不再显示。"
        confirmLabel="恢复默认"
        onConfirm={() => (confirmDelete ? onRestoreDefault(confirmDelete) : Promise.resolve())}
      />
    </SubPage>
  );
}
