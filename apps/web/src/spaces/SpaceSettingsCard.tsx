import { useId, useState, type FormEvent } from "react";

import { failureText } from "@/model/transport";
import { parseKindleInput } from "@/net/pairing";
import { Badge } from "@/ui/Badge";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { cn } from "@/ui/cn";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { Field } from "@/ui/Field";
import { AddIcon, DeleteIcon, PastePairingIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Input } from "@/ui/Input";
import { Notice, type NoticeTone } from "@/ui/Notice";
import { SectionHeader } from "@/ui/SectionHeader";
import { Sheet } from "@/ui/Sheet";

import { useSpaceManager, useSpaces } from "./context";
import { SpaceBadge, spaceColorClass, SpaceGlyph } from "./SpaceBadge";
import { DEFAULT_EXTRA_APPEARANCE, hostLabelOf } from "./storage";
import {
  SPACE_COLORS,
  SPACE_ICONS,
  type SpaceAppearance,
  type SpaceColor,
  type SpaceIcon,
  type SpaceSummary,
} from "./types";

function AppearancePicker({
  icon,
  color,
  onIcon,
  onColor,
}: {
  icon: SpaceIcon;
  color: SpaceColor;
  onIcon: (next: SpaceIcon) => void;
  onColor: (next: SpaceColor) => void;
}) {
  return (
    <div className="flex flex-col gap-3">
      <fieldset className="flex flex-col gap-2 border-0 p-0">
        <legend className="mb-1.5 text-xs text-secondary">图标</legend>
        <div className="flex flex-wrap gap-2">
          {SPACE_ICONS.map((item) => {
            const active = icon === item.id;
            return (
              <button
                key={item.id}
                type="button"
                aria-label={`图标 ${item.label}`}
                aria-pressed={active}
                onClick={() => onIcon(item.id)}
                className={cn(
                  "press inline-flex h-ctl-sm cursor-pointer items-center gap-1.5 rounded-full border px-3 text-sm transition-colors duration-fast outline-none focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus",
                  active
                    ? "border-border-strong bg-selected font-medium text-text"
                    : "border-transparent text-secondary hover:bg-hover hover:text-text active:bg-selected",
                )}
              >
                <SpaceGlyph icon={item.id} className="size-4 shrink-0" />
                <span>{item.label}</span>
              </button>
            );
          })}
        </div>
      </fieldset>
      <fieldset className="flex flex-col gap-2 border-0 p-0">
        <legend className="mb-1.5 text-xs text-secondary">颜色</legend>
        <div className="flex flex-wrap gap-2">
          {SPACE_COLORS.map((item) => {
            const active = color === item.id;
            return (
              <button
                key={item.id}
                type="button"
                aria-label={`颜色 ${item.label}`}
                aria-pressed={active}
                onClick={() => onColor(item.id)}
                className={cn(
                  "press inline-flex h-ctl-sm cursor-pointer items-center gap-1.5 rounded-full border px-3 text-sm transition-colors duration-fast outline-none focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus",
                  active
                    ? "border-border-strong bg-selected font-medium text-text"
                    : "border-transparent text-secondary hover:bg-hover hover:text-text active:bg-selected",
                )}
              >
                <span aria-hidden className={cn("size-3.5 rounded-full", spaceColorClass(item.id))} />
                <span>{item.label}</span>
              </button>
            );
          })}
        </div>
      </fieldset>
    </div>
  );
}

function spaceSubtitle(space: SpaceSummary, isActive: boolean): { text: string; warn?: boolean } {
  if (space.isServing) {
    return { text: isActive ? "主空间" : "主空间" };
  }
  const host = space.url ? hostLabelOf(space.url) : "";
  if (space.authError) {
    return { text: space.authError, warn: true };
  }
  if (space.reachability === "unreachable") {
    return { text: host ? `现在连不上 · ${host}` : "现在连不上", warn: true };
  }
  if (space.reachability === "checking") {
    return { text: host ? `正在检查连接 · ${host}` : "正在检查连接" };
  }
  return { text: host };
}

/**
 * Settings section for managing spaces (docs/spaces.md §2.3, §3.1):
 * lists the serving hub first, then every configured extra space (marking
 * unreachable ones with 「现在连不上」), supports 「添加空间」 cross-origin
 * pairing, icon/colour editing, and local-only removal.
 */
export function SpaceSettingsCard({ initialAddOpen = false }: { initialAddOpen?: boolean }) {
  const spaces = useSpaces();
  const manager = useSpaceManager();
  const [addOpen, setAddOpen] = useState(initialAddOpen);
  const [editing, setEditing] = useState<SpaceSummary | null>(null);
  const [removing, setRemoving] = useState<SpaceSummary | null>(null);
  const [notice, setNotice] = useState<{ tone: NoticeTone; text: string } | null>(null);

  if (!spaces || !manager) return null;

  return (
    <section aria-label="空间" className="flex flex-col gap-2">
      <SectionHeader
        inset
        title="空间"
        count={spaces.all.length > 1 ? spaces.all.length : undefined}
        trailing={
          <Button size="sm" variant="secondary" onClick={() => setAddOpen(true)}>
            <AddIcon aria-hidden className="size-4" />
            添加空间
          </Button>
        }
      />

      <Card padding="none">
        <ul className="divide-y divide-border">
          {spaces.all.map((space) => {
            const isActive = space.id === spaces.activeId;
            const sub = spaceSubtitle(space, isActive);
            const canSwitch = !isActive && (space.isServing || space.reachability === "reachable");
            return (
              <li key={space.id} data-space-row={space.id} className="flex min-h-ctl-row items-center gap-3 px-4 py-2">
                {canSwitch ? (
                  <button
                    type="button"
                    onClick={() => manager.selectSpace(space.id)}
                    className="flex min-w-0 flex-1 cursor-pointer items-center gap-3 rounded-md py-1 text-left outline-none hover:bg-hover active:bg-selected focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
                  >
                    <SpaceBadge icon={space.icon} color={space.color} size="sm" />
                    <span className="flex min-w-0 flex-1 flex-col">
                      <span className="flex items-center gap-2">
                        <span className="truncate text-base font-medium text-text">{space.name}</span>
                      </span>
                      {sub.text ? (
                        <span className={cn("truncate text-sm", sub.warn ? "text-warning" : "text-secondary")}>{sub.text}</span>
                      ) : null}
                    </span>
                  </button>
                ) : (
                  <div className="flex min-w-0 flex-1 items-center gap-3 py-1">
                    <SpaceBadge icon={space.icon} color={space.color} size="sm" muted={!space.isServing && space.reachability !== "reachable"} />
                    <div className="flex min-w-0 flex-1 flex-col">
                      <div className="flex items-center gap-2">
                        <span className="truncate text-base font-medium text-text">{space.name}</span>
                        {isActive ? <Badge tone="neutral">当前</Badge> : null}
                      </div>
                      {sub.text ? (
                        <span className={cn("truncate text-sm", sub.warn ? "text-warning" : "text-secondary")}>{sub.text}</span>
                      ) : null}
                    </div>
                  </div>
                )}
                <div className="flex shrink-0 items-center gap-1">
                  <Button
                    size="sm"
                    variant="ghost"
                    aria-label={`编辑空间 ${space.name} 的外观`}
                    onClick={() => setEditing(space)}
                  >
                    外观
                  </Button>
                  {!space.isServing ? (
                    <IconButton
                      icon={DeleteIcon}
                      size="sm"
                      label={`移除空间 ${space.name}`}
                      onClick={() => setRemoving(space)}
                    />
                  ) : null}
                </div>
              </li>
            );
          })}
        </ul>
      </Card>

      <p className="px-1 text-xs text-secondary">每个空间对应一台 Firelink，数据互相隔离；连不上时不会出现在侧栏。</p>

      {notice ? (
        <Notice tone={notice.tone} onDismiss={() => setNotice(null)}>
          {notice.text}
        </Notice>
      ) : null}

      <AddSpaceSheet
        open={addOpen}
        onOpenChange={setAddOpen}
        onAdded={(name) => {
          setAddOpen(false);
          setNotice({ tone: "done", text: `已添加空间「${name}」` });
        }}
      />

      {editing ? (
        <EditAppearanceSheet
          space={editing}
          onClose={() => setEditing(null)}
          onSave={(appearance) => {
            manager.updateAppearance(editing.id, appearance);
            setEditing(null);
            setNotice({ tone: "done", text: `已更新「${editing.name}」的外观` });
          }}
        />
      ) : null}

      <ConfirmDialog
        open={removing !== null}
        onOpenChange={(open) => {
          if (!open) setRemoving(null);
        }}
        title={removing ? `从本浏览器移除「${removing.name}」？` : ""}
        description="只会清除本浏览器保存的空间地址和凭据，不影响这台 Firelink 或其它设备。"
        confirmLabel="移除空间"
        onConfirm={() => {
          if (!removing) return;
          const name = removing.name;
          manager.removeSpace(removing.id);
          setRemoving(null);
          setNotice({ tone: "done", text: `已从本浏览器移除「${name}」` });
        }}
      />
    </section>
  );
}

function AddSpaceSheet({
  open,
  onOpenChange,
  onAdded,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onAdded: (name: string) => void;
}) {
  const manager = useSpaceManager();
  const urlId = useId();
  const codeId = useId();
  const [url, setUrl] = useState("");
  const [code, setCode] = useState("");
  const [icon, setIcon] = useState<SpaceIcon>(DEFAULT_EXTRA_APPEARANCE.icon);
  const [color, setColor] = useState<SpaceColor>(DEFAULT_EXTRA_APPEARANCE.color);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const reset = () => {
    setUrl("");
    setCode("");
    setIcon(DEFAULT_EXTRA_APPEARANCE.icon);
    setColor(DEFAULT_EXTRA_APPEARANCE.color);
    setError(null);
  };

  const handleClose = (next: boolean) => {
    if (busy) return;
    if (!next) reset();
    onOpenChange(next);
  };

  const onInputChange = (field: "url" | "code", value: string) => {
    const parsed = parseKindleInput(value);
    if (parsed.url && parsed.code) {
      setUrl(parsed.url);
      setCode(parsed.code);
      return;
    }
    if (field === "url") setUrl(value);
    else setCode(value);
  };

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (!manager || busy) return;
    setBusy(true);
    setError(null);
    try {
      const added = await manager.pairAndAddSpace({ url, code, icon, color });
      reset();
      onAdded(added.hubName);
    } catch (err) {
      setError(failureText("添加空间失败", err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Sheet open={open} onOpenChange={handleClose} title="添加空间">
      <form onSubmit={(e) => void submit(e)} className="flex flex-col gap-4">
        <p className="text-sm text-secondary">
          在目标服务器上运行 <code className="font-mono text-text">firelink kindle device 名字</code>，并在该服务器配置{" "}
          <code className="font-mono text-text">[web] allowed_origins</code> 允许当前网页来源。
        </p>

        <Field id={urlId} label="Firelink 地址" disabled={busy}>
          <Input
            mono
            type="text"
            autoComplete="off"
            spellCheck={false}
            value={url}
            onChange={(e) => onInputChange("url", e.target.value)}
            placeholder="https://work.example.com:8443"
          />
        </Field>

        <Field id={codeId} label="一次性配对码" disabled={busy}>
          <Input
            mono
            type="text"
            autoComplete="off"
            spellCheck={false}
            value={code}
            leading={<PastePairingIcon />}
            onChange={(e) => onInputChange("code", e.target.value)}
            placeholder="配对码或配对链接"
          />
        </Field>

        <AppearancePicker icon={icon} color={color} onIcon={setIcon} onColor={setColor} />

        {error ? (
          <Notice tone="error" onDismiss={() => setError(null)}>
            {error}
          </Notice>
        ) : null}

        <div className="flex items-center justify-end gap-2 pt-1">
          <Button type="button" variant="ghost" disabled={busy} onClick={() => handleClose(false)}>
            取消
          </Button>
          <Button type="submit" variant="primary" busy={busy} disabled={!url.trim() || !code.trim()}>
            配对并添加
          </Button>
        </div>
      </form>
    </Sheet>
  );
}

function EditAppearanceSheet({
  space,
  onClose,
  onSave,
}: {
  space: SpaceSummary;
  onClose: () => void;
  onSave: (appearance: SpaceAppearance) => void;
}) {
  const [icon, setIcon] = useState<SpaceIcon>(space.icon);
  const [color, setColor] = useState<SpaceColor>(space.color);

  return (
    <Sheet open onOpenChange={(open) => { if (!open) onClose(); }} title={`编辑「${space.name}」外观`}>
      <div className="flex flex-col gap-4">
        <div className="flex items-center gap-3 rounded-lg bg-surface-sunken px-3 py-2">
          <SpaceBadge icon={icon} color={color} size="md" />
          <span className="truncate text-base font-medium text-text">{space.name}</span>
        </div>
        <AppearancePicker icon={icon} color={color} onIcon={setIcon} onColor={setColor} />
        <div className="flex items-center justify-end gap-2 pt-1">
          <Button type="button" variant="ghost" onClick={onClose}>
            取消
          </Button>
          <Button type="button" variant="primary" onClick={() => onSave({ icon, color })}>
            保存
          </Button>
        </div>
      </div>
    </Sheet>
  );
}
