import { useId, useState, type ReactNode } from "react";

import { useHub, useTransport } from "@/model/hub";
import {
  canRemoveProject,
  REMOVE_PROJECT_CONFIRM_BODY,
  removeProjectConfirmTitle,
} from "@/model/removeProject";
import { failureText } from "@/model/transport";
import type { ProjectView } from "@/model/types";
import { Button } from "@/ui/Button";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { Field } from "@/ui/Field";
import { DeleteIcon, LeaderIcon, PinIcon, RenameIcon, TerminalIcon, UnpinIcon } from "@/ui/icons";
import { Input } from "@/ui/Input";
import { useAnnounce } from "@/ui/LiveRegion";
import { MenuItem, MenuSeparator } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";
import { Sheet } from "@/ui/Sheet";
import { useToast } from "@/ui/Toast";

const NAME_MAX = 128;

/** Rename canonical project sheet (owner only, docs/layout.md §12.7). */
export function RenameProjectSheet({
  project,
  open,
  onOpenChange,
}: {
  project: ProjectView;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const announce = useAnnounce();
  const inputId = useId();
  const [name, setName] = useState(project.name);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const trimmed = name.trim();
  const len = [...trimmed].length;
  const valid = len >= 1 && len <= NAME_MAX;

  const submit = async () => {
    if (busy || !valid) return;
    if (!hub.hub.connected) {
      setError("现在离线，连上 Firelink 后再改名");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await transport.renameProject(project.id, trimmed);
      announce(`项目已改名为 ${trimmed}`);
      onOpenChange(false);
    } catch (e: unknown) {
      setError(failureText("没改名成", e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Sheet open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next); }} title="改项目名">
      <div className="flex flex-col gap-4">
        <Field
          id={inputId}
          label="项目名字"
          error={len > NAME_MAX ? `项目名最多 ${NAME_MAX} 字` : undefined}
          disabled={busy}
        >
          <Input
            type="text"
            value={name}
            onChange={(e) => {
              setName(e.target.value);
              if (error) setError(null);
            }}
            placeholder="输入新的项目名"
          />
        </Field>
        {error ? (
          <Notice tone="error" onDismiss={() => setError(null)}>
            {error}
          </Notice>
        ) : null}
        <div className="flex items-center justify-end gap-2">
          <Button variant="ghost" disabled={busy} onClick={() => onOpenChange(false)}>
            取消
          </Button>
          <Button variant="primary" busy={busy} disabled={!valid || !hub.hub.connected} onClick={() => void submit()}>
            保存项目名
          </Button>
        </div>
      </div>
    </Sheet>
  );
}

/** Confirmation dialog for archiving/removing a canonical project from the fleet (protocol §5.9). */
export function RemoveProjectDialog({
  project,
  open,
  onOpenChange,
  onRemoved,
}: {
  project: ProjectView;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onRemoved?: (projectId: string) => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const announce = useAnnounce();
  const toast = useToast();

  return (
    <ConfirmDialog
      open={open}
      onOpenChange={onOpenChange}
      title={removeProjectConfirmTitle(project.name)}
      description={REMOVE_PROJECT_CONFIRM_BODY}
      confirmLabel="移除"
      tone="danger"
      onConfirm={async () => {
        if (!hub.hub.connected) {
          toast.error(failureText("没移除成", new Error("连不上 Firelink，再试一次")));
          return;
        }
        try {
          await transport.removeProject(project.id);
          announce(`已移除项目 ${project.name}`);
          onRemoved?.(project.id);
        } catch (e: unknown) {
          toast.error(failureText("没移除成", e));
        }
      }}
    />
  );
}

export type ProjectActionSheet = "rename" | "remove" | null;

/** Shared project menu items across ProjectPage, ProjectScreen, RootList, and Sidebar. */
export function ProjectMenuItems({
  project,
  topItems,
  onStart,
  onRename,
  onRemove,
}: {
  project: ProjectView;
  topItems?: ReactNode;
  onStart?: (role: "leader" | "session") => void;
  onRename: () => void;
  onRemove: () => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const canRename = hub.hub.caps.ledger && hub.hub.role === "owner";
  const canRemove = canRemoveProject(hub.hub);

  return (
    <>
      {topItems}
      {onStart ? (
        <>
          <MenuItem icon={LeaderIcon} disabled={!hub.hub.connected} onSelect={() => onStart("leader")}>
            开 Leader
          </MenuItem>
          <MenuItem icon={TerminalIcon} disabled={!hub.hub.connected} onSelect={() => onStart("session")}>
            开会话
          </MenuItem>
          <MenuSeparator />
        </>
      ) : null}
      <MenuItem
        icon={project.pinned ? UnpinIcon : PinIcon}
        onSelect={() => transport.setProjectPinned(project.id, !project.pinned)}
      >
        {project.pinned ? "取消置顶" : "置顶项目"}
      </MenuItem>
      {canRename || canRemove ? (
        <>
          <MenuSeparator />
          {canRename ? (
            <MenuItem icon={RenameIcon} disabled={!hub.hub.connected} onSelect={onRename}>
              改项目名
            </MenuItem>
          ) : null}
          {canRemove ? (
            <MenuItem icon={DeleteIcon} danger disabled={!hub.hub.connected} onSelect={onRemove}>
              移除项目
            </MenuItem>
          ) : null}
        </>
      ) : null}
    </>
  );
}
