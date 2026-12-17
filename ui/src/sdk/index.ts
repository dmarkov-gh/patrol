export { defineFeature } from './feature'
export { FOREMAN, INSPECTOR, STEWARD } from './feature'
export type { FeatureNav, FeaturePage, FeatureUi } from './feature'

export { AgentAsk, bindLabel } from '../app/agent-ask'
export { pillOf } from '../app/header'
export { flashTo, useAnchorFlash } from '../app/hooks'
export { useItemFlash, useNavNow } from '../app/nav-marks'
export { NavRow } from '../app/nav-row'
export { goHash, openWideAt, PairContext, usePair } from '../app/wide-link'
export { OfferAnswer, OfferRequests, requestCount, StartTask } from '../app/your-move'

export { Crew, StopBtn } from '../crew/crew-section'
export { issueOf, openSession, ownerOrder, sessionPage } from '../crew/families'
export { agentTip, listTip, modelLine, moodText, sessionLabel, shellTip, tipOf } from '../crew/tiles'

export { isUserMessage } from '../features/bus'
export { Author, authorName, MENU_BTN, MenuLabel } from '../features/issues'
export { reposOf } from '../features/prompts'
export {
  boardProposals,
  isOpen,
  ProposalActions,
  ProposalMark,
  proposalDiff,
  ProposalSummary,
} from '../features/security'

export {
  addInstruction,
  addPasskey,
  answerAsk,
  approveInstruction,
  approvePairing,
  cancelPairing,
  claimPairing,
  commentIssue,
  commentTask,
  deleteInstruction,
  deliveryQuery,
  editInstruction,
  forgetDevice,
  pollPairing,
  startPairing,
  getConfig,
  getDeliveries,
  getDeliveryWindow,
  getDiff,
  getIssue,
  getIssueBanter,
  getIssueDiff,
  getPhoneIssue,
  getReview,
  getSubscriptions,
  getSubscriptionWindow,
  getTableRows,
  getTables,
  getTask,
  isDry,
  noteInstruction,
  phoneShotUrl,
  phoneWhy,
  RefusedRead,
  rejectInstruction,
  run,
  runNamed,
  sendAnswer,
  sendCommand,
  sendComment,
  sendIssue,
  sendTaskAnswer,
  sentByMe,
  unsentCount,
} from '../lib/api'
export type { Seen, Sent } from '../lib/api'
export { commitStats } from '../lib/commit-trail'
export { draftStats } from '../lib/drafts'
export { Before, useBefore } from '../lib/before'
export {
  entryTransport,
  installed,
  onTailnet,
  pairFixture,
  passkeyState,
  tailnetLogin,
  tailnetToken,
  useConfirmUntil,
} from '../lib/entry'
export type { Transport } from '../lib/entry'
export {
  accountKey,
  allTasks,
  askOf,
  askWord,
  awaySince,
  checksOf,
  clockOf,
  garageAnchor,
  garageMoves,
  instructionWaiting,
  itemMovesOf,
  jobDown,
  limitWhy,
  match,
  moveOf,
  mrAnchor,
  isOffer,
  offersOf,
  openIssueGroups,
  phaseOf,
  plannerAskOf,
  refId,
  releaseAnchor,
  rolloutAnchor,
  rolloutChoosing,
  unlinked,
  youIssues,
  yourMove,
  approvalsOf,
  onUser,
  waitingMoves,
} from '../lib/board'
export type { ApprovalState, ApprovalView, IssueGroups, Offer } from '../lib/board'
export {
  actKey,
  blockersOf,
  commentCount,
  feedStamp,
  isGroom,
  isResult,
  kilo,
  mrTextsDraft,
  openAsk,
  RETRY_STEPS,
  retryStep,
  span,
  stepActs,
  toIssueRow,
  totalsOf,
} from '../lib/cards'
export type { Ask, StepAct } from '../lib/cards'
export { DEVKUBE_PREFIX, devkubeAnchor, type DevkubeRow } from '../lib/devkube'
export { errorText } from '../lib/error'
export { isNoteCopy } from '../lib/events'
export { garageKinds, KINDS, kindOf, takeOf, TONE, type Kind } from '../lib/garage'
export { windowLabel, windowRank } from '../lib/limit-window'
export { plainLine } from '../lib/markdown'
export { agentName, roleName } from '../lib/names'
export { reportOnce } from '../lib/page-errors'
export { usePoll } from '../lib/poll'
export { critterStage, roleByCritter, roleInfo, setRegistry, stages, stepRole, stepStage } from '../lib/registry'
export { memberOf, members, setTeam } from '../lib/roster'
export {
  go,
  href,
  NARROW_AT,
  PanelContext,
  replaceRoute,
  setSearch,
  useAnchor,
  usePanel,
  useRoute,
  useSearch,
  useWidth,
  WIDE_MIN,
} from '../lib/route'
export { routeOf } from '../lib/hash'
export { controlTip, tipped, useControlTip } from '../lib/controls'
export type { ControlRow } from '../api/web'
export { ruleId } from '../lib/rule'
export { CHATS_ANCHOR, CREW_ANCHOR } from '../lib/sessions'
export { STATE_WORD } from '../lib/state'
export { fixtureState } from '../fixtures/fixture'
export {
  BoardFixture,
  reloadPhase,
  setPersistent,
  startUpdate,
  useAvailable,
  useBoard,
  useBoardKey,
  useHealth,
  useLoadedBoard,
  useNow,
  usePageClock,
  usePersistent,
  useSteward,
  sameList,
} from '../lib/store'
export { setFold, useFold } from '../lib/fold'
export { applyTheme } from '../lib/theme'
export { ISSUE_CATEGORIES } from '../lib/types'
export type {
  AgentRow,
  AreaCard,
  Board,
  ChangeRow,
  CommandRow,
  Diff,
  InstructionMark,
  InstructionReader,
  InstructionRow,
  InstructionTarget,
  InstructionUse,
  FeedComment,
  FeedLine,
  IssueCategory,
  IssueRow,
  Job,
  Move,
  MRRow,
  PlannerAsk,
  Proposal,
  RepoFact,
  ReviewDetail,
  RuleRow,
  Security,
  SessionRow,
  StewardView,
  TalkRow,
  TaskCard,
  TaskDetail,
  TaskGroup,
  TaskRow,
  Tone,
  UserAct,
  WorktreeFact,
  WorktreeSetupFact,
} from '../lib/types'

export type { OpenEpic, TaskQueueRow } from '../api/web'
export { director } from '../live/director'
export { useJournal } from '../live/journal'
export { moodWith, useLiveMoods } from '../live/reactions'

export { areaOf } from '../pages/areas/areas'
export {
  DesignSplit,
  movingTasks,
  partAsks,
  releaseWaits,
  shipAsks,
  shipTasks,
  taskMoves,
  yourMove as foremanYourMove,
} from '../features/tasks'
export type { ShipTask } from '../features/tasks'
export {
  closedCards,
  COLUMNS,
  doersOf,
  findingCounts,
  gateWord,
  levelOf,
  mrIid,
  mrRef,
  outcome,
  pipelineWord,
  reviewCard,
  reviewCards,
  ruleActed,
  shortRepo,
  STAGES,
  stateWord,
} from '../pages/inspector/cards'
export { MultiSelect } from '../pages/instructions/multi-select'
export { FoldRows, matchRow, QueuedFold } from '../pages/leader/board'
export { shownRows } from '../lib/rows'
export type { QueuedRow, StepperGroup } from '../pages/leader/board'
export { MiniBoard, rowsOf } from '../pages/leader/mini-board'
export type { MiniRow } from '../pages/leader/mini-board'
export { ApprovalDiamond, CompactLane, REF, StageTrack } from '../pages/leader/compact'
export type { DotTone, Track } from '../pages/leader/compact'
export { banterAnchor } from '../pages/leader/conversation'
export type { TalkEvent } from '../pages/leader/conversation'
export { AskRow, LeaderHero, leaderMood, quietSay } from '../pages/leader/hero'
export { CommentView, Event as FeedEvent, ItemTalk, routed, useItemBanter, Who } from '../pages/leader/item-feed'
export type { Files, TextRow } from '../pages/leader/item-feed'
export { ItemHead } from '../pages/leader/item-head'
export { DecidedLine, decidedWait, ItemHero } from '../pages/leader/item-hero'
export {
  GroomBody,
  GroomChangeList,
  PlanBody,
  SpecBody,
  textAnchor,
  TextBlock,
  TextLinks,
  useItemDocs,
} from '../pages/leader/item-texts'
export { StageLanes, trackOf, useDoerSize } from '../pages/leader/lanes'
export type { StageLane } from '../pages/leader/lanes'
export { intakeOn, leaderCritter, leaderName, leaderOf, leaderWord } from '../pages/leader/leader'
export type { Word } from '../pages/leader/leader'
export { LeaderBanterPage, LeaderBoardPage, LeaderPage } from '../pages/leader/page'
export { RunControl } from '../pages/leader/run-control'
export { StepMenu, StepNote } from '../pages/leader/step-actions'
export {
  CISpot,
  CommandsSpot,
  DeliveriesSpot,
  deploySpot,
  DevkubeSpot,
  liveOf,
  movingDeliveries,
  MREventsSpot,
  TalkSpot,
} from '../pages/live-spots'
export { checkAnchor, configAnchor } from '../pages/patrol/anchors'
export { checkTone } from '../pages/patrol/checks'
export { featureHref, FeatureIcon, FeaturePicks, jobTone } from '../pages/patrol/feature-map'
export {
  CRITTERS_ROUTE,
  ENGINE_ID,
  ENGINE_ROUTE,
  GARAGE_ROUTE,
  memberHref,
  pageLabel,
  pageRoute,
  RUNTIME_ROUTE,
  type BlockView,
} from '../pages/patrol/feature-pages'
export { FeaturesView, useFeaturesMode } from '../pages/patrol/features'
export { RecordPane } from '../pages/patrol/record'
export { PatrolRow, Reason } from '../pages/patrol/row'
export { Findings } from '../pages/review/findings'
export { area, bytes, field, FormShell, IssueForm } from '../pages/steward/issue-form'
export { Doer as IssueDoer, Lanes, LANES_MAX as STEWARD_LANES_MAX, stageNow } from '../pages/steward/lanes'
export type { Placed } from '../pages/steward/lanes'
export {
  AskLines,
  boardColumns,
  breakageRefs,
  Bullets,
  closed,
  first,
  heldForReason,
  inWork,
  moveChip,
  relatedOf,
  skippedStages,
  slotWaitText,
  stageRun,
  stagesOfAll,
  stateLabel,
  stateTone,
  stepText,
  stewardAsked,
  StuckMark,
  stuckOf,
  useQueue,
} from '../pages/steward/shared'
export type { Counts as StewardCounts } from '../pages/steward/shared'
export { actorOf } from '../pages/task/actors'
export { ChatOpen } from '../pages/task/chat-open'
export { TaskChains } from '../pages/task/chains'
export { PartAsk, PartAskBlock } from '../pages/task/part-asks'
export { LoadedTaskMove, TaskMove } from '../pages/task/task-move'
export {
  askAction,
  asleepOf,
  currentStep,
  partLabel,
  partOpen,
  partsLine,
  partTo,
  partTone,
  repoName,
  resumable,
  runningStep,
  skippableSteps,
  stepLabel,
  stepName,
  TASK_STAGES,
  waitSay,
  waitsFor,
  waitsForYou,
  workingStep,
} from '../pages/task/part-route'
export { Doer as PartDoer, PartMiniLanes, RouteStepper } from '../pages/task/parts'
export { TaskFixture } from '../pages/task/shared'
export { NEW_BOX_OPEN, NewBox } from '../pages/tasks/new-box'
export { ChatWRow, mrRow, releaseRow, rolloutRow, taskRow } from '../pages/tasks/rows'
export { TaskCard as TaskCardView } from '../pages/tasks/task-card'
export type { MotionFilter, ThemeFilter } from '../pages/kit/item'

export { ChatLine } from '../rows/chat-row'
export { inlineItem, taskActions } from '../rows/items'
export type { Inline } from '../rows/items'
export { MrBadge, MRLine } from '../rows/mr-row'
export { Meta, PTitle, RowFrame, Stamp, TaskKey, ToneText } from '../rows/parts'
export { ReleaseLine } from '../rows/release-row'
export { ResearchDoc, ResearchLine } from '../rows/research-row'
export { RolloutLine } from '../rows/rollout-row'

export type { SlotItem } from '../scene/beats'
export {
  agentKind,
  BODIES,
  CAST,
  Critter,
  HEADS,
  moodOf,
  reviewCritter,
  sessionCritter,
  stepOf,
  type Pose,
} from '../scene/critter'
export { headBtn, headIcon, headPressed, Hero } from '../scene/hero'
export { LiveCritter } from '../scene/live-critter'
export { Query, type SceneAct, type SceneJob } from '../scene/scene'
export { SET_MEMBERS, SPOT_KINDS, spotOf, spotSet, type SpotKindKey, type SpotSet } from '../scene/spot-kinds'
export {
  aloneFit,
  Crowd,
  FullSpot,
  gridLayout,
  GridSpots,
  Lane,
  LINES,
  MiniStrip,
  perRowOf,
  roomOf,
  Spot,
  SpotCell,
  Spots,
  useSpotRoom,
  type Face,
  type GridSpot,
  type Say,
  type SpotFit,
} from '../scene/spots'
export { useUserAct, youSpot } from '../scene/you-spot'

export { AgentList, AgentSelect } from '../ui/agent-select'
export { Banter } from '../ui/banter'
export { Md, useCopied, type MessageHref } from '../ui/chat'
export { ChatLaunch } from '../ui/chat-launch'
export { copyToClipboard } from '../ui/clipboard'
export { asCall, Cmd, oneOf, OpenBtn, ServerCmd, shortTarget, useArm, type CmdName, type CommandCall } from '../ui/cmd'
export { PAGE_COMMANDS, type CommandArgs } from '../api/manifest'
export { CommandBlock } from '../ui/command-block'
export { CommandErrors } from '../ui/command-errors'
export { Composer } from '../ui/composer'
export type { Draft } from '../ui/composer'
export { CopyText } from '../ui/copy-text'
export { Counts as DiffCounts, DiffView, patchCounts, patchFiles } from '../ui/diff'
export { Fields, type Field } from '../ui/fields'
export { FileList } from '../ui/file-list'
export { Fold } from '../ui/fold'
export { FullCard, useCardBoard } from '../ui/full-card'
export { ListDetail, PICKED, PickHint, useInListDetail, usePick, usePickHref } from '../ui/list-detail'
export {
  ActLine,
  Age,
  ageOf,
  clockTime,
  Dot,
  isUnbound,
  Kbd,
  RowAge,
  spanText,
  Tag,
  TypeIcon,
  Until,
} from '../ui/marks'
export { Actions, Menu, type Act, type ActList, type MenuItem } from '../ui/menu'
export { ModeToggle, modeActs } from '../ui/mode-toggle'
export { MoveBlock } from '../ui/move-block'
export { dropLocks, useHeld, useHeldCommand } from '../ui/held'
export type { Over } from '../ui/held'
export { HeadChips, PageHead, PageMenuContext } from '../ui/page-head'
export { Peek } from '../ui/peek'
export { RecordLink, recordHref } from '../ui/record-link'
export { RecordPeek } from '../ui/record-links'
export { useEdges } from '../ui/scroll-fade'
export { Empty, Section, titleClass } from '../ui/section'
export { Skeleton } from '../ui/skeleton'
export { Spark } from '../ui/spark'
export { TabStrip, type TabItem } from '../ui/tab-strip'
export { plural } from '../ui/text'
export { dataUrl, Viewer } from '../ui/viewer'
export { FLASH, OpenLink, WideGrid, Widget, WRow, type CardMode } from '../ui/widget'
export { banterOrder, ShowMore, useShown, useTick, useWindow, type Order, type ReadWindow } from '../ui/windowed-list'

export type { Blocks as BusBlocks, Meta as BusMeta, QuestionBlock, Ref as BusRef } from '../api/bus'
export type { Plan } from '../api/contract'
export type {
  ContainerRow,
  DiskRow,
  DockerDiskView,
  DockerUsageView,
  NamespaceRow,
  PowerUnit,
  PowerView,
} from '../api/docker'
export type { Outcome } from '../api/events'
export type { Event } from '../api/journal'
export type { LoadPoint, LoadProc, MachineView, WorstMinute } from '../api/machine'
export type {
  ClaimView,
  DeviceView,
  LANCheckView,
  LANEntryView,
  LANStepView,
  LANView,
  PairingView,
  RemoteView,
} from '../api/remote'
export {
  PartCount,
  PartCritter,
  PartDots,
  PartLine,
  PartMark,
  PartMeter,
  PartRecord,
  PartRings,
  PinFeature,
  PinPage as PinPageKind,
  PinRecord,
} from '../api/features'
export type { PinBody, PinDot, PinGauge, PinPart, PinSpan as PinRun } from '../api/features'
export type { PinAction, PinsView, PinView } from '../api/pins'
export type { Entry, Opened } from '../api/profile'
export type { Member } from '../api/roster'
export {
  ColAuthor,
  ColCommented,
  ColNew,
  ColPick,
  ColReviewing,
  ColVerdict,
  LevelApprove,
  LevelComment,
  LevelReview,
  WaitMR,
  WaitUserAction,
} from '../api/tracker'
export type { DocVersion, ItemSummary, ItemView, PartSpec, Step, StepHead } from '../api/tracker'
export type { Day as VitalsDay, Point as VitalsPoint, Pool, Query as VitalsQuery, Reading } from '../api/vitals'
export type {
  AccountUsage,
  AccountWindow,
  AwakeHolder,
  AwakeView,
  BanterEntry,
  BanterPage,
  Cause,
  CheckRow,
  ConfigRow,
  ConfigSection,
  ConfigView,
  DeliveryCause,
  DeliveryCounts,
  DeliveryPage,
  DeliveryRow,
  DeliveryStep,
  DiskClass,
  FeatureRow,
  MechanicRun,
  MechanicTake,
  MREventRow,
  PendingDesign,
  PhoneIssue,
  PhoneLand,
  PhoneOption,
  PhoneQuestion,
  PhoneReport,
  PhoneReview,
  PhoneShot,
  PhoneStep,
  PluginVersion,
  SubscriptionPage,
  SubscriptionRow,
  TableInfo,
  TablePage,
  TableRow,
  Verdict,
} from '../api/web'
