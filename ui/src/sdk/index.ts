export { defineFeature } from './feature'
export { BOARD_ID, FOREMAN, INSPECTOR, STEWARD } from './feature'
export type { FeatureNav, FeaturePage, FeatureUi } from './feature'

export { AgentAsk, bindLabel } from '../app/agent-ask'
export { leaderRuns, runActs, RunBody, runGroups, runOfKey } from '../app/desk-runs'
export { DeskAskBox, DeskRecord } from '../app/desk-record'
export {
  actItems,
  DeskGroups,
  deskRow,
  DeskShell,
  jumpCaps,
  uniqueItems,
  useDeskArm,
  viewRows,
} from '../app/desk-shell'
export type {
  DeskAsker,
  DeskCmds,
  DeskGroup,
  DeskItem,
  DeskLanding,
  DeskOffer,
  DeskPicking,
  DeskViewRows,
} from '../app/desk-shell'
export { useDesk, useDeskKept } from '../app/use-desk'
export type { Desk, RecordTab } from '../app/use-desk'
export { pillOf } from '../app/header'
export { flashTo, leaveHeld, useAnchorFlash } from '../app/hooks'
export { edge, unavailable } from '../app/key-echo'
export { useItemFlash, useNavNow } from '../app/nav-marks'
export { NavRow } from '../app/nav-row'
export { backToPin, openFromPin, pinOrigin, takePinReturn, type PinOrigin } from '../app/pin-return'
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
  SettingProposal,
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
  fileHref,
  forgetDevice,
  pollPairing,
  startPairing,
  getCalls,
  getConfig,
  getDeliveries,
  getDeliveryWindow,
  getDiff,
  getIssue,
  getIssueBanter,
  getIssueDiff,
  getReview,
  getReviewDiff,
  getSubscriptions,
  getSubscriptionWindow,
  getTableRows,
  getTables,
  getTask,
  isDry,
  MAC_ONLY,
  noteInstruction,
  phoneWhy,
  RefusedRead,
  rejectInstruction,
  run,
  runNamed,
  sentByMe,
  subscribePush,
  testPush,
  unsentCount,
} from '../lib/api'
export type { Sent } from '../lib/api'
export { commitStats } from '../lib/commit-trail'
export { pageFetch } from '../lib/credential'
export { keepPicks, picksOf } from '../lib/desk-picks'
export { draftStats } from '../lib/drafts'
export { Before, useBefore } from '../lib/before'
export {
  entryTransport,
  fullPhone,
  installed,
  onTailnet,
  pairFixture,
  passkeyState,
  PUSH_ROW,
  pushKey,
  pushManager,
  pushState,
  rowOf,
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
  featureOff,
  garageAnchor,
  garageMoves,
  landedCheck,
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
  commentAsked,
  yourMove,
  approvalsOf,
  onUser,
  waitingMoves,
} from '../lib/board'
export type { ApprovalState, ApprovalView, IssueGroups, LandedCheck, Offer } from '../lib/board'
export {
  actKey,
  answerConfirm,
  blockersOf,
  commentCount,
  doneText,
  feedStamp,
  hasCost,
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
export { garageKinds, KINDS, kindOf, SENIOR, takeOf, TONE, type Kind } from '../lib/garage'
export { windowLabel, windowRank } from '../lib/limit-window'
export { plainLine } from '../lib/markdown'
export { agentName, roleName } from '../lib/names'
export { releaseState } from '../lib/release'
export { reportOnce } from '../lib/page-errors'
export { planCounts, usePlans, type Plan as AgentPlan } from '../lib/plans'
export { usePoll } from '../lib/poll'
export { critterStage, roleByCritter, roleInfo, setRegistry, stages, stepRole, stepStage } from '../lib/registry'
export { memberOf, members, setTeam } from '../lib/roster'
export {
  BRIDGE_AT,
  go,
  goHash,
  href,
  LayoutContext,
  layoutOf,
  NARROW_AT,
  openWideAt,
  PanelContext,
  replaceRoute,
  setSearch,
  useAnchor,
  useInsideKeys,
  useOpensWide,
  usePanel,
  useRoute,
  useSearch,
  useWidth,
} from '../lib/route'
export { isSettingsPage, listPage, routeOf, type ListPage } from '../lib/hash'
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
  hasPersistent,
  startUpdate,
  useAvailable,
  useBoard,
  useBoardKey,
  useHealth,
  useLoadedBoard,
  useNow,
  usePageClock,
  usePersistent,
  useRestart,
  useSteward,
  sameList,
} from '../lib/store'
export { setFold, useFold } from '../lib/fold'
export { useTextScale } from '../lib/text-size'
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
  ReleaseRow,
  RepoFact,
  ReviewDetail,
  RolloutRow,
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
  FILTER_ID,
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
export { useDeskHealth } from '../pages/leader/health'
export { GainWord, gotWords, overWords } from '../pages/leader/health-gain'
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
export { LeaderBanterPage, LeaderBoardPage, LeaderConversation, LeaderPage } from '../pages/leader/page'
export { RunControl } from '../pages/leader/run-control'
export { StepCard } from '../pages/leader/step-card'
export { StepMenu, StepNote } from '../pages/leader/step-actions'
export {
  ciChip,
  CISpot,
  CommandsSpot,
  deliveriesChip,
  DeliveriesSpot,
  deploySpot,
  devkubeChip,
  DevkubeSpot,
  DoerTalk,
  liveOf,
  movingDeliveries,
  MREventsSpot,
  talkChip,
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
  PLANS_ROUTE,
  plansHref,
  RUNTIME_ROUTE,
  SETTINGS_ROUTE,
  type BlockView,
} from '../pages/patrol/feature-pages'
export { GROUP_ICON, PlanMark, planOfIssue, plansMeta } from '../pages/plan-mark'
export { FeaturesView, useFeaturesMode } from '../pages/patrol/features'
export { RecordPane } from '../pages/patrol/record'
export { PatrolRow, Reason } from '../pages/patrol/row'
export { SettingChangeLine } from '../pages/patrol/setting-line'
export {
  Findings,
  FindingsBar,
  focusFindings,
  postOff,
  useFindingPicks,
  type FindingPicks,
} from '../pages/review/findings'
export { area, bytes, field, FormShell, IssueForm } from '../pages/steward/issue-form'
export { Doer as IssueDoer, Lanes, LANES_MAX as STEWARD_LANES_MAX, stageNow } from '../pages/steward/lanes'
export type { Placed } from '../pages/steward/lanes'
export {
  AskLines,
  boardColumns,
  breakageRefs,
  Bullets,
  ChangedNote,
  closed,
  DeputyDue,
  DeputyMark,
  first,
  heldForReason,
  inWork,
  judgeChip,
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
  useDue,
  useQueue,
} from '../pages/steward/shared'
export type { Counts as StewardCounts } from '../pages/steward/shared'
export { actorOf } from '../pages/task/actors'
export { Activity, useActivityCount } from '../pages/task/activity'
export { ChatOpen } from '../pages/task/chat-open'
export { chainsOf, TaskChains } from '../pages/task/chains'
export { DiffCard, useTreeDiff } from '../pages/task/diff-tab'
export { NextBlock } from '../pages/task/next'
export { AskPort, draftLine, type AskChoice } from '../pages/task/planner-ask'
export { PartAsk, PartAskBlock } from '../pages/task/part-asks'
export { treeId } from '../pages/task/repos'
export { RolloutAsk } from '../pages/task/rollout-ask'
export { LoadedTaskMove, TaskMove } from '../pages/task/task-move'
export {
  askAction,
  asleepOf,
  currentStep,
  deferred,
  deferredSay,
  partLabel,
  partOpen,
  partsLine,
  partStep,
  partStepLabel,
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
  busyStep,
} from '../pages/task/part-route'
export {
  askSay,
  Doer as PartDoer,
  partMarks,
  PartMiniLanes,
  PartStepCard,
  ranStep,
  ranWord,
  RouteStepper,
  saidOf,
} from '../pages/task/parts'
export { TaskFixture } from '../pages/task/shared'
export { NEW_BOX_FILING, NEW_BOX_HINTS, NEW_BOX_OPEN, NewBox } from '../pages/tasks/new-box'
export { ChatWRow, mrRow, releaseRow, rolloutRow, taskRow } from '../pages/tasks/rows'
export { TaskCard as TaskCardView } from '../pages/tasks/task-card'
export type { MotionFilter, ThemeFilter } from '../pages/kit/item'

export { ChatLine } from '../rows/chat-row'
export {
  chatActions,
  inlineItem,
  mrActions,
  releaseActions,
  researchActions,
  resultActs,
  rolloutActions,
  taskActions,
} from '../rows/items'
export type { Acts, Inline } from '../rows/items'
export { MrBadge, MRLine, mrState, mrTitle } from '../rows/mr-row'
export { ActBar, Meta, PTitle, RowFrame, Stamp, TaskKey, ToneText } from '../rows/parts'
export { ReleaseLine } from '../rows/release-row'
export { ResearchDoc, ResearchLine } from '../rows/research-row'
export { ReviewersWindow } from '../rows/reviewer-menu'
export { hasReport, RolloutLine, RolloutReport, rolloutState } from '../rows/rollout-row'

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
export { headBtn, headIcon, headPressed, Hero, HeroBox, type StandIn } from '../scene/hero'
export { LiveCritter } from '../scene/live-critter'
export { macSpot, MacSpotShown } from '../scene/mac-spot'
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
  type SpotChip,
  type SpotFit,
} from '../scene/spots'
export { useUserAct, youSpot } from '../scene/you-spot'

export { AgentList, AgentSelect } from '../ui/agent-select'
export { Banter } from '../ui/banter'
export { Md, useCopied, type MessageHref } from '../ui/chat'
export { ChatLaunch, Segments } from '../ui/chat-launch'
export { FormKeys } from '../ui/form-keys'
export { copyToClipboard } from '../ui/clipboard'
export {
  asCall,
  Cmd,
  oneOf,
  OpenBtn,
  KeyOutward,
  OutwardConfirm,
  ServerCmd,
  shortTarget,
  useArm,
  type CmdName,
  type CommandCall,
} from '../ui/cmd'
export { PAGE_COMMANDS, type CommandArgs } from '../api/manifest'
export { CommandBlock } from '../ui/command-block'
export { CommandErrors } from '../ui/command-errors'
export { Composer } from '../ui/composer'
export type { Draft } from '../ui/composer'
export { CopyText } from '../ui/copy-text'
export { CostChip } from '../ui/cost-chip'
export {
  DeskButton,
  DeskDialog,
  DeskFeedPane,
  DeskKeyButton,
  DeskMeter,
  DeskPane,
  DeskRow,
  DeskTabs,
  HaltCap,
  recordKey,
  type DeskAct,
  type DeskFeedProps,
} from '../ui/desk'
export { FOCUSABLE, nearest, RecordBox, useDeskKeys, useDeskLevel, useRecordRow } from '../ui/desk-keys'
export { fixable, PickList, type Pick as FindingPick } from '../rows/finding-picks'
export { MergeTagDialog } from '../rows/merge-tag-dialog'
export { Counts as DiffCounts, DiffView, patchCounts, patchFiles } from '../ui/diff'
export { DiffSection } from '../ui/diff-section'
export { Fields, type Field } from '../ui/fields'
export { FileList } from '../ui/file-list'
export { Fold } from '../ui/fold'
export { FullCard, useCardBoard } from '../ui/full-card'
export {
  ListDetail,
  PICKED,
  PickHint,
  useInListDetail,
  useListDesk,
  usePick,
  usePickHref,
  usePickRow,
  type ListDesk,
} from '../ui/list-detail'
export { LabelRow } from '../ui/label-row'
export { livePageAct, OpenLivePage } from '../ui/live-page'
export {
  ActLine,
  Age,
  ageOf,
  clockTime,
  Dot,
  fullDate,
  isUnbound,
  Kbd,
  RowAge,
  spanText,
  Tag,
  TypeIcon,
  Until,
} from '../ui/marks'
export { Actions, actMenu, Menu, type Act, type ActList, type MenuItem } from '../ui/menu'
export { ModeToggle, modeActs } from '../ui/mode-toggle'
export { MoveBlock } from '../ui/move-block'
export { dropLocks, useHeld, useHeldCommand, useHeldKeys } from '../ui/held'
export type { Over } from '../ui/held'
export { PageBody, PageTop } from '../ui/page-body'
export { goBack, HeadChips, PageHead, PageMenuContext } from '../ui/page-head'
export { Peek } from '../ui/peek'
export { RecordLink, recordHref } from '../ui/record-link'
export { RecordPeek } from '../ui/record-links'
export { useEdges } from '../ui/scroll-fade'
export { Empty, FlatBlocks, Section, titleClass } from '../ui/section'
export { DeskSkeleton, Skeleton } from '../ui/skeleton'
export { Spark } from '../ui/spark'
export { TabStrip, type TabItem } from '../ui/tab-strip'
export { plural, runTime } from '../ui/text'
export { dataUrl, Viewer } from '../ui/viewer'
export { FLASH, OpenLink, WideGrid, Widget, WRow, type CardMode } from '../ui/widget'
export {
  banterOrder,
  callKind,
  callOrder,
  callTitle,
  ShowMore,
  useShown,
  useTick,
  useWindow,
  type Order,
  type ReadWindow,
} from '../ui/windowed-list'

export type { Blocks as BusBlocks, Meta as BusMeta, QuestionBlock, Ref as BusRef } from '../api/bus'
export type { Plan } from '../api/contract'
export type { OpenView, QueriesView, QueryView, TargetView } from '../api/db'
export type {
  ContainerRow,
  DiskRow,
  DockerDiskView,
  DockerUsageView,
  NamespaceRow,
  PowerUnit,
  PowerView,
} from '../api/docker'
export type { HuntPackage, HuntRun, HuntView } from '../api/errors'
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
  WaitFeature,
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
  CallPage,
  CallRow,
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
  PluginVersion,
  SubscriptionPage,
  SubscriptionRow,
  SwitchRow,
  TableInfo,
  TablePage,
  TableRow,
  Verdict,
} from '../api/web'
