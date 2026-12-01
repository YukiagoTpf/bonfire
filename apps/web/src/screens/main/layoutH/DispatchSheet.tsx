import { useEffect, useRef, useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { projectById, projectKeepers, smithMachine } from "@/model/selectors";
import { NAMES } from "@/model/names";
import { failureText, putBack } from "@/model/transport";
import { Button } from "@/ui/Button";
import { EmptyState } from "@/ui/EmptyState";
import { enterAction } from "@/ui/enterToSend";
import { Field } from "@/ui/Field";
import { AskKeeperIcon } from "@/ui/icons";
import { Notice } from "@/ui/Notice";
import { Select } from "@/ui/Select";
import { Sheet } from "@/ui/Sheet";
import { Textarea } from "@/ui/Textarea";

import type { OpenSession } from "../parts";
import { useDispatchDraft } from "../place";

/**
 * 「派活」 from the bar (layout H): pick the project, write what to do, and
 * it goes to that project's Smith (one is opened when it has none). The
 * project starts at `project`, else the first. What happened is said here.
 */
export function DispatchSheet({ open, onOpenChange, onOpen, project: given }: { open: boolean; onOpenChange: (open: boolean) => void; onOpen: OpenSession; project?: string }) {
  const hub = useHub();
  const transport = useTransport();
  const [picked, setPicked] = useState<string | undefined>();
  const project = picked ?? given ?? hub.projects[0]?.id ?? "";
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ tone: "done" | "error"; text: string } | null>(null);
  // Kept by MainScreen: crossing 600 px (a Fold opened or closed) keeps what was written.
  const [draft, setDraft] = useDispatchDraft();
  const fieldRef = useRef<HTMLTextAreaElement>(null);
  const composing = useRef(false);
  const compositionEndedAt = useRef(0);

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
  const canSend = Boolean(project && trimmed.length > 0 && !busy);

  const submit = () => {
    if (!project || !trimmed || busy) return;
    const text = trimmed;
    setBusy(true);
    setResult(null);
    setDraft("");
    transport.askKeeper(project, text).then(
      (opened) => {
        // A Smith started for this opens right away; one that was running says where it went.
        if (opened && !keeper) {
          onOpenChange(false);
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

  return (
    <Sheet
      open={open}
      onOpenChange={(next) => {
        if (busy) return;
        if (!next) {
          setResult(null);
          setPicked(undefined);
        }
        onOpenChange(next);
      }}
      title="派活"
    >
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
        {project ? (
          <>
            <Field label={`派活给 ${name}`} description={where}>
              <Textarea
                ref={fieldRef}
                autoGrow
                maxRows={5}
                value={draft}
                onChange={(e) => {
                  setDraft(e.target.value);
                  if (result?.tone === "error") setResult(null);
                }}
                onCompositionStart={() => {
                  composing.current = true;
                }}
                onCompositionEnd={() => {
                  composing.current = false;
                  compositionEndedAt.current = performance.now();
                }}
                onKeyDown={(event) => {
                  const action = enterAction(
                    {
                      key: event.key,
                      shiftKey: event.shiftKey,
                      altKey: event.altKey,
                      isComposing: event.nativeEvent.isComposing,
                      keyCode: event.keyCode,
                      composing: composing.current,
                      msSinceCompositionEnd: performance.now() - compositionEndedAt.current,
                    },
                    false,
                  );
                  if (action) {
                    event.preventDefault();
                    submit();
                  }
                }}
                placeholder={`告诉 ${name} 要做什么`}
              />
            </Field>
            {result ? (
              <Notice
                tone={result.tone}
                onOpen={
                  result.tone === "done" && keeper
                    ? () => {
                        onOpenChange(false);
                        onOpen(keeper.id);
                      }
                    : undefined
                }
                onDismiss={() => setResult(null)}
              >
                {result.text}
              </Notice>
            ) : null}
            <div className="flex flex-col gap-2 md:flex-row md:items-center md:justify-end">
              <Button variant="ghost" size="lg" disabled={busy} onClick={() => onOpenChange(false)}>
                取消
              </Button>
              <Button type="submit" variant="primary" size="lg" busy={busy} disabled={!canSend}>
                {`发给 ${name}`}
              </Button>
            </div>
          </>
        ) : (
          <EmptyState icon={AskKeeperIcon} title="还没有项目" detail="先在电脑上开一个会话。" />
        )}
      </form>
    </Sheet>
  );
}
