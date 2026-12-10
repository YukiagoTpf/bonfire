// One meaning, one icon (ui-guidelines 1.9). Pages import icons from here,
// never from lucide-react, so a meaning cannot drift to a look-alike. A new
// meaning gets a row in ui-guidelines 1.9 first.
import { Square, type LucideIcon, type LucideProps } from "lucide-react";
import { forwardRef } from "react";

export {
  // 1.9 table, in its order
  Ellipsis as MoreIcon,
  Plus as AddIcon,
  Trash2 as DeleteIcon,
  Image as ImageIcon,
  Copy as CopyIcon,
  Share as ShareIcon,
  ArrowUp as SendIcon,
  RotateCw as RetryIcon,
  X as CloseIcon,
  Check as DoneIcon,
  Monitor as ComputerIcon,
  Folder as ProjectIcon,
  SquareTerminal as TerminalIcon,
  TriangleAlert as AlertIcon,
  Info as InfoIcon,
  Sparkles as SuggestionIcon,
  WandSparkles as AutoModeIcon,
  Smile as FaceIcon,
  TextCursorInput as RenameIcon,
  CircleStop as EndSessionIcon,
  Timer as BackgroundTaskIcon,
  AlarmClock as WakeIcon,
  CornerDownRight as ContinuesIcon,
  Bot as SubagentIcon,
  Users as TeamIcon,
  Radio as MonitorTaskIcon,
  Eye as ReadOnlyIcon,
  Pin as PinIcon,
  PinOff as UnpinIcon,
  Diff as ChangesIcon,
  CircleArrowDown as UpdateIcon,
  BellOff as MuteIcon,
  Bell as UnmuteIcon,
  Archive as ArchiveIcon,
  ArchiveRestore as UnarchiveIcon,
  UserX as DisbandIcon,
  MessageCircle as AskKeeperIcon,
  ListFilter as HomeRulesIcon,
  Columns3 as BoardIcon,
  CircleDashed as SoloIcon,
  ArrowRightFromLine as MoveToHeadlessIcon,
  // Not in 1.9 yet (web only so far); see docs/web-ui.md
  ChevronRight as ForwardIcon,
  ChevronDown as ExpandIcon,
  ChevronLeft as BackIcon,
  Brain as ThinkingIcon,
  FilePen as EditFileIcon,
  FileText as ReadFileIcon,
  Search as SearchIcon,
  Globe as WebIcon,
  ListTodo as TodoIcon,
  Wrench as ToolIcon,
  ClipboardList as PlanIcon,
  CircleHelp as QuestionIcon,
  ShieldQuestion as PermissionIcon,
  Paperclip as AttachIcon,
  PanelRight as InspectorIcon,
  Workflow as WorkflowIcon,
  BookOpen as LedgerIcon,
  ScrollText as LogIcon,
  ListChecks as TaskIcon,
  GitCommitHorizontal as CommitIcon,
  GitBranch as BranchIcon,
  GitMerge as MergeIcon,
  Puzzle as PluginIcon,
  KeyRound as SecretIcon,
  Home as SpaceHomeIcon,
  Building2 as SpaceWorkIcon,
  Route as SpaceRelayIcon,
  // The user's Fire Keeper (docs/redesign.md section 8): it keeps ideas.
  Lightbulb as SuperAgentIcon,
  // The 「现在」 tab (the apps' flame: iOS `flame`, Android `LocalFireDepartment`).
  Flame as NowIcon,
  // 插话: a line to a working agent from a list row, without opening it (layout I's Leader board).
  MessageSquarePlus as InterjectIcon,
  // Layout I's desktop sidebar: 设置 at the foot.
  Settings as SettingsIcon,
  // CodeBlock wrap toggle (spec B).
  WrapText as WrapIcon,
  // TeamTree roles (design-system 6).
  Compass as LeaderIcon,
  Box as WorkerIcon,
  // Background task row stop button (ghost stop-in-circle glyph, not a bare solid square).
  CircleStop as StopTaskIcon,
} from "lucide-react";

export type { LucideIcon as Icon } from "lucide-react";

/** 中断这一轮、停止后台任务: a filled square (1.9 `stop.fill`). */
export const StopIcon = forwardRef<SVGSVGElement, LucideProps>(function StopIcon(props, ref) {
  return <Square ref={ref} fill="currentColor" {...props} />;
}) as LucideIcon;
