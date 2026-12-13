import { useRef, useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { RUNTIME_DISABLED_MESSAGE, RUNTIME_OFFLINE_MESSAGE } from "@/model/machine";
import { NAMES } from "@/model/names";
import { canOpenNewSession, projectById, projectRuntimeIssue, smithMachine } from "@/model/selectors";
import { appendWithdrawn, failureText, putBack, type Transport } from "@/model/transport";
import { useSpaceDraft } from "@/spaces";
import { Button } from "@/ui/Button";
import { Composer } from "@/ui/Composer";
import { EmptyState } from "@/ui/EmptyState";
import { Notice } from "@/ui/Notice";
import { Sheet } from "@/ui/Sheet";

import NewSessionForm from "./NewSessionForm";
import { useForm } from "./useForm";

// AskKeeper has no client message ID. Keep one request in flight per project
// in this transport, even if the user leaves the pane and mounts it again.
const starting = new WeakMap<Transport, Set<string>>();

export function StartSmithComposer({ projectId, machineKey, onStarted }: {
  projectId: string;
  /** Selected machine/filesystem group when a legacy project has several locations. */
  machineKey?: string;
  onStarted?: (sessionId: string) => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const [draft, setDraft] = useSpaceDraft(`nosmith:${projectId}`);
  const latestDraft = useRef(draft);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const smith = NAMES.keeperWord;
  const machine = smithMachine(hub, projectId, machineKey);
  const where = machine ? `在 ${machine} 上` : "在这个项目的电脑上";
  const runtimeIssue = projectRuntimeIssue(hub, projectId, machineKey);
  const blockingMessage = runtimeIssue === "missing"
    ? RUNTIME_DISABLED_MESSAGE
    : runtimeIssue === "offline" ? RUNTIME_OFFLINE_MESSAGE : undefined;

  const start = async (text: string, projects: Set<string>) => {
    let sessionId: string | undefined;
    try {
      if (blockingMessage) {
        // Let the composer clear the sent text before putting it back.
        await Promise.resolve();
        setDraft((current) => appendWithdrawn(current, text));
        setError(blockingMessage);
        return;
      }
      sessionId = await transport.askKeeper(projectId, text, ...(machineKey ? [machineKey] : []));
    } catch (e) {
      if (putBack(e)) setDraft((current) => appendWithdrawn(current, text));
      setError(failureText("没开成", e));
    } finally {
      projects.delete(projectId);
      setBusy(false);
    }
    if (!sessionId) return;
    if (latestDraft.current && transport.drafts) {
      const next = latestDraft.current;
      transport.drafts.edit(sessionId, (current) => appendWithdrawn(current, next));
      setDraft("");
    }
    onStarted?.(sessionId);
  };

  return (
    <div className="[&_textarea:placeholder-shown]:truncate">
      <Composer
        value={draft}
        onChange={(value) => {
          latestDraft.current = value;
          setDraft(value);
        }}
        placeholder={`跟 ${smith} 说要做什么（会${where}开一个）`}
        sendLabel={`发给 ${smith}，开一个新的`}
        sending={busy}
        notice={busy ? <Notice tone="info">{`正在开 ${smith}，可能要一分钟`}</Notice> : error ? (
          <Notice tone="error" onDismiss={() => setError(undefined)}>{error}</Notice>
        ) : blockingMessage ? (
          <Notice tone="warning">{blockingMessage}</Notice>
        ) : null}
        onSend={(text) => {
          const projects = starting.get(transport) ?? new Set<string>();
          if (projects.has(projectId)) return false;
          projects.add(projectId);
          starting.set(transport, projects);
          setBusy(true);
          setError(undefined);
          void start(text, projects);
        }}
      />
    </div>
  );
}

export function NoSmith({ project, projectId, machineKey, safeBottom = false, onStarted, onSessionCreated }: {
  project: string;
  projectId: string;
  machineKey?: string;
  safeBottom?: boolean;
  onStarted?: (sessionId: string) => void;
  onSessionCreated?: (sessionId: string) => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const localMachine = useLocalMachine()?.machineId;
  const [launching, setLaunching] = useState(false);
  const newSessionLabel = useForm() === "pc" ? "新建任务" : "新建会话";

  const canLaunch = canOpenNewSession(hub);
  const locations = projectById(hub, projectId)?.locations;

  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="grid min-h-0 flex-1 place-items-center overflow-y-auto px-4 sm:px-6">
        <EmptyState title={`${project} 还没有 ${NAMES.keeperWord}`} detail="它把要做的事拆成任务、开 Leader。" />
      </div>
      <div
        data-safe-composer={safeBottom ? "" : undefined}
        className={safeBottom ? "mx-auto w-full max-w-chat px-4 pt-2 sm:px-6" : "mx-auto w-full max-w-chat px-4 pt-2 pb-3 sm:px-6"}
      >
        <StartSmithComposer projectId={projectId} machineKey={machineKey} onStarted={onStarted} />
        {canLaunch ? (
          <div className="mt-2 flex justify-center">
            <Button variant="secondary" size="sm" onClick={() => setLaunching(true)}>
              {newSessionLabel}
            </Button>
          </div>
        ) : null}
      </div>
      {canLaunch ? (
        <Sheet open={launching} onOpenChange={setLaunching} title={newSessionLabel}>
          {launching ? (
            <NewSessionForm
              envs={hub.envs}
              machines={hub.machines}
              machineId={localMachine}
              initialEnvKey={machineKey}
              locations={locations}
              transport={transport}
              close={() => setLaunching(false)}
              closeLabel="取消"
              opened={(id) => {
                setLaunching(false);
                (onSessionCreated ?? onStarted)?.(id);
              }}
            />
          ) : null}
        </Sheet>
      ) : null}
    </div>
  );
}
