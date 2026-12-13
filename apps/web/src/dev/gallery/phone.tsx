import { useMemo, useState } from "react";

import { useHub } from "@/model/hub";
import { DecisionSheet } from "@/screens/main/layoutH/DecisionSheet";
import { FoldH } from "@/screens/main/layoutH/FoldH";
import { NewTaskSheet } from "@/screens/main/layoutH/NewTaskSheet";
import { PhoneH } from "@/screens/main/layoutH/PhoneH";
import { buildPhoneHomeModel } from "@/screens/main/layoutH/phoneModel";
import { TaskScreen } from "@/screens/main/layoutH/TaskScreen";
import { WorkerSheet } from "@/screens/main/layoutH/WorkerSheet";

import { PHONE_V7_LEGACY_SCENARIO, PHONE_V7_SCENARIO } from "../fixtures/phoneV7";
import { Demo } from "./Demo";
import type { GalleryState } from "./registry";

const noop = () => undefined;

function PhoneWorkerSheetFrame({ initialWorkerId }: { initialWorkerId: string | null }) {
  const hub = useHub();
  const model = useMemo(() => buildPhoneHomeModel(hub), [hub]);
  const task = model.tasks.find((t) => t.id === "t-auth")!;
  const [open, setOpen] = useState(true);
  const [workerId, setWorkerId] = useState<string | null>(initialWorkerId);
  const leaderNames = useMemo(
    () =>
      new Map([
        ["claude:l-plan", "方案和实现"],
        ["codex:l-review", "审每个 diff"],
      ]),
    [],
  );

  return (
    <div className="relative h-dvh bg-bg">
      <TaskScreen
        task={task}
        safeTop
        safeBottom
        canFinish
        onBack={noop}
        onOpenSession={noop}
        onOpenProject={noop}
      />
      <WorkerSheet
        open={open}
        onOpenChange={setOpen}
        workers={task.workers}
        activeWorkerId={workerId}
        onSelectWorker={setWorkerId}
        multiLeader
        leaderNames={leaderNames}
        machineName="my-mac"
        canAddWorker
        canFinish
        safeBottom
        onAddWorker={noop}
        onFinishWorker={noop}
      />
    </div>
  );
}

function PhoneNewTaskFrame() {
  const [open, setOpen] = useState(true);
  return (
    <div className="relative h-dvh bg-bg">
      <PhoneH initial={{ page: "fire-keeper" }} />
      <NewTaskSheet
        open={open}
        mode={{ kind: "task", projectId: "acme-api", machineId: "m-1" }}
        onOpenChange={setOpen}
        onOpen={noop}
        onOpenAddProject={noop}
      />
    </div>
  );
}

function PhoneDecisionFrame() {
  const [open, setOpen] = useState(true);
  return (
    <div className="relative h-dvh bg-bg">
      <PhoneH initial={{ page: "fire-keeper" }} />
      <DecisionSheet
        open={open}
        initialKey="codex:w-migrate:ix-drop-legacy"
        onOpenChange={setOpen}
        onOpenSession={noop}
      />
    </div>
  );
}

export const PHONE_STATES: Record<string, GalleryState> = {
  home: {
    title: "首页：全部电脑（14.1）",
    render: () => (
      <Demo scenario={PHONE_V7_SCENARIO}>
        <PhoneH initial={{ page: "fire-keeper" }} />
      </Demo>
    ),
  },
  task: {
    title: "任务页：两个 Leader（14.2）",
    render: () => (
      <Demo scenario={PHONE_V7_SCENARIO}>
        <PhoneH initial={{ page: "agents", session: "claude:l-plan" }} />
      </Demo>
    ),
  },
  "worker-list": {
    title: "Worker 底部面板：列表（14.2）",
    render: () => (
      <Demo scenario={PHONE_V7_SCENARIO}>
        <PhoneWorkerSheetFrame initialWorkerId={null} />
      </Demo>
    ),
  },
  "worker-conv": {
    title: "Worker 底部面板：对话（14.2）",
    render: () => (
      <Demo scenario={PHONE_V7_SCENARIO}>
        <PhoneWorkerSheetFrame initialWorkerId="codex:w-migrate" />
      </Demo>
    ),
  },
  "new-task": {
    title: "新建任务面板（14.3）",
    render: () => (
      <Demo scenario={PHONE_V7_SCENARIO}>
        <PhoneNewTaskFrame />
      </Demo>
    ),
  },
  decision: {
    title: "待处理：决定面板（14.4）",
    render: () => (
      <Demo scenario={PHONE_V7_SCENARIO}>
        <PhoneDecisionFrame />
      </Demo>
    ),
  },
  fold: {
    title: "折叠屏 / iPad 双栏：左首页 + 右任务页（14.6）",
    render: () => (
      <Demo scenario={PHONE_V7_SCENARIO}>
        <FoldH initial={{ page: "agents", session: "claude:l-plan" }} />
      </Demo>
    ),
  },
  "fold-worker": {
    title: "折叠屏 / iPad 双栏：右栏内嵌 Worker 对话（14.6）",
    render: () => (
      <Demo scenario={PHONE_V7_SCENARIO}>
        <FoldH initial={{ page: "agents", session: "codex:w-migrate" }} />
      </Demo>
    ),
  },
  legacy: {
    title: "旧 Firelink 降级态（无任务分组）",
    render: () => (
      <Demo scenario={PHONE_V7_LEGACY_SCENARIO}>
        <PhoneH initial={{ page: "fire-keeper" }} />
      </Demo>
    ),
  },
};
