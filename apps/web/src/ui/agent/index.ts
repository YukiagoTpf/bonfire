// Public barrel for Bonfire's agent components (design-system 6).
// Stable props & model mappers shared by phone home, desktop overview, session screens and gallery.

export { Activity, type ActivityItem, type ActivityProps, type ActivityTone } from "./Activity";
export {
  APPROVAL_HOLD_MS,
  ApprovalCard,
  ApprovalCommand,
  ApprovalDestructiveWarning,
  ApprovalReceipt,
  permissionInteractionToApprovalProps,
  type ApprovalCardProps,
  type ApprovalQuestion,
  type ApprovalQuestionAnswer,
  type ApprovalQuestionOption,
  type ApprovalScopeOption,
} from "./ApprovalCard";
export {
  Changes,
  parseUnifiedDiff,
  turnChangesToProps,
  type ChangeDiffLine,
  type ChangeFileItem,
  type ChangesProps,
} from "./Changes";
export {
  HearthFilament,
  type HearthFilamentProps,
  type HearthFilamentState,
} from "./HearthFilament";
export { MachineChip, machineChipProps, type MachineChipProps } from "./MachineChip";
export { Rhythm, type RhythmBar, type RhythmKind, type RhythmProps } from "./Rhythm";
export {
  attentionToStatus,
  homeMarkToStatus,
  STATUS_MARK_LABEL,
  StatusMark,
  type StatusMarkProps,
  type StatusMarkState,
} from "./StatusMark";
export {
  TaskList,
  todosToTaskItems,
  workflowStepsToTaskItems,
  type TaskListDetail,
  type TaskListItem,
  type TaskListProps,
  type TaskStepStatus,
} from "./TaskList";
export {
  taskCriteriaToProgress,
  TaskRing,
  todosToProgress,
  workflowToProgress,
  type TaskRingProps,
} from "./TaskRing";
export {
  computeTeamRollup,
  sessionsToTeamTree,
  TeamTree,
  type TeamRole,
  type TeamTreeCompletedItem,
  type TeamTreeNode,
  type TeamTreeProps,
} from "./TeamTree";
export { ThinkingLine, type ThinkingLineProps } from "./ThinkingLine";
export {
  DiffCounts,
  toolCallToTrailRow,
  ToolTrail,
  turnBlocksToToolTrail,
  type ToolTrailBatch,
  type ToolTrailEntry,
  type ToolTrailFile,
  type ToolTrailKind,
  type ToolTrailProps,
  type ToolTrailRow,
  type ToolTrailStatus,
} from "./ToolTrail";
