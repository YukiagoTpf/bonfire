import { useEffect, useRef, useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { RUNTIME_DISABLED_MESSAGE, RUNTIME_OFFLINE_MESSAGE } from "@/model/machine";
import { NAMES } from "@/model/names";
import { canOpenNewSession, projectById, projectKeepers, projectRuntimeIssue, smithMachine } from "@/model/selectors";
import { failureText, putBack } from "@/model/transport";
import { Button } from "@/ui/Button";
import { EmptyState } from "@/ui/EmptyState";
import { enterAction } from "@/ui/enterToSend";
import { Field } from "@/ui/Field";
import { AskKeeperIcon } from "@/ui/icons";
import { Notice } from "@/ui/Notice";
import { Select } from "@/ui/Select";
import { Sheet } from "@/ui/Sheet";
import { Tabs } from "@/ui/Tabs";
import { Textarea } from "@/ui/Textarea";
import { useComposerComposition } from "@/ui/useComposerComposition";

import type { OpenSession } from "../parts";
import { useDispatchDraft } from "../place";
import { StartPage, type StartPageSeed } from "../start/StartPage";

export type DesktopDispatchMode = "keeper" | "start";

/**
 * Desktop ⌘N / 「+」 dispatch side sheet (design-system 7.3, 7.4):
 * offers the same 「给 Keeper / 自己开」 choice as the phone dispatch sheet.
 *
 * TODO(S3): reuse S3's `useStartSession` hook once `wt/s3-web-phone` lands;
 * until then, 「自己开」 embeds today's `StartPage` entry directly.
 */
export function DesktopDispatchSheet({
  open,
  onOpenChange,
  onOpen,
  initialMode,
  seed,
  onOpenAddProject,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onOpen: OpenSession;
  initialMode?: DesktopDispatchMode;
  seed?: StartPageSeed;
  onOpenAddProject?: () => void;
}) {
  const hub = useHub();
  const canKeeper = Boolean(hub.hub.caps.teams && hub.projects.length > 0);
  const canStart = canOpenNewSession(hub);
  const [pickedMode, setPickedMode] = useState<DesktopDispatchMode | null>(null);
  const rawMode: DesktopDispatchMode = pickedMode ?? initialMode ?? (canKeeper ? "keeper" : "start");
  const effectiveMode: DesktopDispatchMode = rawMode === "keeper" && !canKeeper ? "start" : rawMode;
  const showModeTabs = canKeeper && canStart;

  const handleOpenChange = (next: boolean) => {
    if (!next) setPickedMode(null);
    onOpenChange(next);
  };

  return (
    <Sheet
      open={open}
      onOpenChange={handleOpenChange}
      title="派活"
      layout={effectiveMode === "start" ? "fill" : "scroll"}
      belowTitleBar
    >
      <div data-desktop-dispatch="" className="flex min-h-0 flex-1 flex-col gap-4">
        {showModeTabs ? (
          <Tabs
            label="派活方式"
            value={effectiveMode}
            onChange={(next) => setPickedMode(next as DesktopDispatchMode)}
            items={[
              { value: "keeper", label: "给 Keeper" },
              { value: "start", label: "自己开" },
            ]}
          />
        ) : null}
        {effectiveMode === "keeper" ? (
          <KeeperDispatchForm
            open={open}
            initialProject={seed?.projectId}
            onClose={() => handleOpenChange(false)}
            onOpen={onOpen}
          />
        ) : (
          <div className="flex min-h-0 flex-1 flex-col">
            <StartPage
              layout="fold"
              seed={seed}
              onStarted={(id) => {
                handleOpenChange(false);
                onOpen(id);
              }}
              onOpenAddProject={onOpenAddProject}
            />
          </div>
        )}
      </div>
    </Sheet>
  );
}

function KeeperDispatchForm({
  open,
  initialProject,
  onClose,
  onOpen,
}: {
  open: boolean;
  initialProject?: string;
  onClose: () => void;
  onOpen: OpenSession;
}) {
  const hub = useHub();
  const transport = useTransport();
  const [picked, setPicked] = useState<string | undefined>();
  const project = picked ?? initialProject ?? hub.projects[0]?.id ?? "";
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ tone: "done" | "error"; text: string } | null>(null);
  const [draft, setDraft] = useDispatchDraft();
  const fieldRef = useRef<HTMLTextAreaElement>(null);
  const composition = useComposerComposition(draft);

  useEffect(() => {
    if (open && project) fieldRef.current?.focus();
  }, [open, project]);

  const keeper = project ? projectKeepers(hub, project)[0] : undefined;
  const projectName = projectById(hub, project)?.name ?? project;
  const name = NAMES.keeper(projectName);
  const where = keeper
    ? `${keeper.machine} · ${keeper.attention === "working" ? "工作中，等这轮结束再发" : "空闲"}`
    : `还没有 ${name}，会在 ${smithMachine(hub, project) ?? "这台电脑"} 上开一个`;
  const trimmed = draft.trim();
  const runtimeIssue = project && !keeper ? projectRuntimeIssue(hub, project) : undefined;
  const blockingMessage = runtimeIssue === "missing"
    ? RUNTIME_DISABLED_MESSAGE
    : runtimeIssue === "offline" ? RUNTIME_OFFLINE_MESSAGE : undefined;
  const canSend = Boolean(project && trimmed.length > 0 && !busy) && !blockingMessage;

  const submit = () => {
    if (!canSend) return;
    const text = trimmed;
    setBusy(true);
    setResult(null);
    setDraft("");
    transport.askKeeper(project, text).then(
      (opened) => {
        if (opened && !keeper) {
          onClose();
          onOpen(opened);
          return;
        }
        setResult({ tone: "done", text: `已发给 ${name}` });
      },
      (e: unknown) => {
        if (putBack(e)) setDraft(text);
        setResult({ tone: "error", text: failureText("没发出去", e) });
      },
    ).finally(() => setBusy(false));
  };

  if (!project) {
    return <EmptyState icon={AskKeeperIcon} title="还没有项目" detail="先添加一个项目或切到「自己开」。" />;
  }

  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        submit();
      }}
      className="flex flex-col gap-4"
    >
      {hub.projects.length > 1 ? (
        <Field label="项目" disabled={busy}>
          <Select
            value={project}
            onValueChange={(next) => {
              setPicked(next);
              setResult(null);
            }}
            options={hub.projects.map((p) => ({ value: p.id, label: p.name }))}
          />
        </Field>
      ) : null}
      <Field label={`派活给 ${name}`} description={where}>
        <Textarea
          ref={fieldRef}
          autoGrow
          maxRows={6}
          value={draft}
          onChange={(event) => {
            composition.markEdit(event.currentTarget.value);
            setDraft(event.currentTarget.value);
            if (result?.tone === "error") setResult(null);
          }}
          {...composition.handlers}
          onKeyDown={(event) => {
            const action = enterAction(composition.keyDown(event), false);
            if (action) {
              event.preventDefault();
              submit();
            }
          }}
          placeholder={`告诉 ${name} 要做什么`}
        />
      </Field>
      {blockingMessage ? <Notice tone="warning">{blockingMessage}</Notice> : null}
      {result ? (
        <Notice
          tone={result.tone}
          onOpen={
            result.tone === "done" && keeper
              ? () => {
                  onClose();
                  onOpen(keeper.id);
                }
              : undefined
          }
          onDismiss={() => setResult(null)}
        >
          {result.text}
        </Notice>
      ) : null}
      <div className="flex flex-wrap items-center justify-end gap-2">
        <Button variant="ghost" size="lg" disabled={busy} onClick={onClose}>
          取消
        </Button>
        <Button type="submit" variant="primary" size="lg" busy={busy} disabled={!canSend}>
          发送
        </Button>
      </div>
    </form>
  );
}
