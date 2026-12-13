<!-- generated, edit design/components.json -->
# 多端 agent 组件

修改[登记表](../design/components.json)后运行 `node scripts/generate-components-doc.mjs`。状态和例外见[多端准则](multiplatform.md)。
React 路径相对 `apps/web/src/`，Swift 路径相对 `apps/apple/Bonfire/`，gallery 名接在 `/dev/gallery/` 后。破折号表示尚无对应项。
待补项列出现有实现和可查看的相近状态。预览只登记实际的 SwiftUI 预览名。

| 组件 | React | Swift | 共用数据 | gallery | iOS 预览 | 状态 | 说明 | ID |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 状态标记 | ui/agent/StatusMark.tsx、model/home.ts | UI/Components.swift、UI/SessionChildrenViews.swift、Data/HomeModel.swift | testdata/home-model/vectors.json | agent/live | — | ok | — | stateMark |
| 轮次折行和展开步骤 | ui/agent/ToolTrail.tsx、ui/agent/FoldPanel.tsx、screens/session/Timeline.tsx、screens/session/ToolCalls.tsx、model/process.ts | UI/ProcessStepsView.swift、UI/TurnView.swift、Data/Process.swift | testdata/agent-ui/turn-vectors.json | agent/work、session/claude | — | ok | — | turn |
| 子 agent 行 | screens/session/ToolCalls.tsx | UI/ProcessStepsView.swift、Data/ProcessSubagent.swift | — | session/claude、render/gaps | — | ok | — | subagent |
| Worker 卡 | screens/main/layoutI/WorkerCard.tsx、screens/main/layoutI/WorkerPanel.tsx、screens/session/WorkerDisclosure.tsx、screens/session/WorkerPane.tsx、screens/main/layoutH/PhoneWorkerCard.tsx | UI/SessionTeam.swift、UI/SessionChildrenViews.swift、UI/LayoutH/TaskWorkerCardView.swift、Data/TaskPresentation.swift | — | session/claude | — | ok | — | workerCard |
| 已完成 Worker 折叠行 | screens/main/layoutI/WorkerCard.tsx、screens/main/layoutI/WorkerPanel.tsx、ui/agent/TeamTree.tsx、screens/main/layoutH/PhoneWorkerCard.tsx | UI/SessionChildrenViews.swift、UI/LayoutH/TaskWorkerCardView.swift | — | agent/team | — | ok | — | completedWorkers |
| 在等 Worker 行 | screens/main/layoutI/WorkerCard.tsx、screens/main/layoutI/TaskWorkspace.tsx、screens/main/layoutH/PhoneWorkerCard.tsx | UI/LayoutH/TaskWorkerCardView.swift、Data/TaskPresentation.swift | — | — | — | ok | — | waitingForWorkers |
| 思考行 | ui/agent/ThinkingLine.tsx、screens/session/Timeline.tsx、screens/session/ChatTimeline.tsx | UI/AgentComponents.swift、UI/ProcessStepsView.swift、UI/TurnView.swift | — | agent/live、session/streaming | — | ok | — | thinking |
| 来源气泡 | screens/session/Timeline.tsx、screens/main/layoutI/TaskWorkspace.tsx、screens/main/layoutI/WorkerPanel.tsx、screens/main/layoutH/PhoneWorkerCard.tsx | UI/SessionTeam.swift、UI/TurnView.swift、UI/LayoutH/TaskWorkerCardView.swift | — | session/claude、session/codex | — | ok | — | origin |
| 改动卡 | ui/agent/Changes.tsx、screens/session/Timeline.tsx | UI/ProcessStepsView.swift、UI/TurnView.swift | — | agent/work | — | ok | — | changes |
| 批准卡和危险操作两步确认 | ui/agent/ApprovalCard.tsx、screens/session/InteractionCard.tsx | UI/InteractionPanel.swift | — | agent/decisions、session/codex、session/destructive | — | ok | — | approval |
| 计划卡 | screens/session/InteractionCard.tsx | UI/InteractionPanel.swift | — | session/plan | — | ok | — | plan |
| 提问卡 | screens/session/InteractionCard.tsx | UI/InteractionPanel.swift | — | session/questions | — | ok | — | question |
| 出错卡 | ui/agent/ApprovalCard.tsx、model/errorCard.ts、screens/main/layoutI/PinnedAsk.tsx、screens/session/TroubleNotice.tsx | Data/CommandErrorCard.swift、UI/Agent/CommandErrorCardView.swift、Data/SessionCardDock.swift、UI/SessionCardDockView.swift、UI/Controls.swift、UI/ProcessStepsView.swift | testdata/agent-ui/error-card.json | agent/decisions、session/command-error、session/worker-command-error | — | ok | — | error |
| 回执行 | ui/agent/ApprovalCard.tsx、screens/session/InteractionCard.tsx、screens/cards/AnsweredLine.tsx、model/answered.ts | UI/SessionCardDockView.swift、UI/LayoutH/DecisionSheet.swift、Data/SessionCardDock.swift | — | agent/decisions | — | ok | — | receipt |
| 输入框 | ui/Composer.tsx、screens/main/layoutI/SendBox.tsx、screens/session/SessionView.tsx | UI/SessionView.swift | — | primitives/composer | — | ok | — | composer |
| 模型、强度和权限三栏 | screens/session/ModelPill.tsx、screens/main/layoutI/DesktopStartControls.tsx、screens/main/layoutI/SendBox.tsx、screens/session/SessionView.tsx | UI/Agent/ModelAndPermissionPicker.swift、Data/SessionOptionsRules.swift、UI/ComposerOptionsSheet.swift、UI/Controls.swift、UI/SessionView.swift、UI/LayoutH/NewTaskSheet.swift | — | session/claude | — | ok | — | model |
| 权限胶囊 | screens/session/ModelPill.tsx、screens/main/layoutI/DesktopStartControls.tsx、screens/main/layoutI/SendBox.tsx、screens/session/SessionView.tsx | UI/Agent/ModelAndPermissionPicker.swift、Data/SessionOptionsRules.swift、UI/SessionView.swift、UI/ComposerOptionsSheet.swift、UI/LayoutH/NewTaskSheet.swift | — | session/codex | — | ok | — | permission |
| 上下文环 | ui/ContextRing.tsx | UI/AgentComponents.swift、UI/SessionView.swift | — | session/context-warning、session/context-danger | — | ok | — | contextRing |
| 炉丝 | ui/agent/HearthFilament.tsx、ui/Composer.tsx | UI/LayoutH/HomeComponents.swift、UI/SessionView.swift | — | agent/live | — | ok | — | filament |
| 任务行 | screens/main/layoutH/SwipeableTaskRow.tsx、screens/main/layoutI/Sidebar.tsx、model/tasks.ts | UI/LayoutH/PhoneHomeViews.swift、Data/TaskModel.swift | testdata/task-model/vectors.json | — | — | ok | — | taskRow |
| 任务卡 | screens/main/layoutI/TaskCard.tsx、screens/main/layoutI/WelcomePage.tsx、model/tasks.ts | — | — | — | — | pending | 桌面端已实现两列任务卡并接入 testdata/task-model/vectors.json；iOS 尚未接入。 | taskCard |
| Worker 计数胶囊 | screens/main/layoutI/WorkerCard.tsx、screens/main/layoutI/TaskWorkspace.tsx、screens/session/WorkerDisclosure.tsx、screens/main/layoutH/PhoneWorkerCard.tsx | UI/SessionChildrenViews.swift、UI/LayoutH/TaskWorkerCardView.swift、UI/LayoutH/TaskPage.swift | — | session/claude | — | ok | — | workerCount |
| 节奏条 | ui/agent/Rhythm.tsx | UI/Agent/RhythmView.swift | — | agent/activity | — | ok | — | rhythm |
| 任务环 | ui/agent/TaskRing.tsx、screens/main/layoutH/HomeMarks.tsx | UI/LayoutH/HomeComponents.swift | — | agent/team | — | ok | — | taskRing |
| 清单 | ui/agent/TaskList.tsx、screens/main/layoutI/Inspector.tsx | UI/Agent/TaskListView.swift、UI/SessionInspector.swift、UI/LayoutH/ProjectLedgerView.swift | — | agent/team | — | ok | — | taskList |
| 团队树 | ui/agent/TeamTree.tsx | UI/SessionChildrenViews.swift | — | agent/team | — | ok | — | teamTree |
| 团队动态 | ui/agent/Activity.tsx | UI/SessionChildrenViews.swift | — | agent/activity | — | ok | — | activity |
| 电脑胶囊 | ui/agent/MachineChip.tsx | UI/MachineGroupHeader.swift、UI/LayoutH/PhoneHomeViews.swift | testdata/task-model/phone-home.json | agent/live | — | ok | — | machineChip |
