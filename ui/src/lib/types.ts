import { CategoryBug, CategoryFriction, CategoryKnowledge, CategoryPermission, CategorySecurity } from '../api/tracker'

import type { ItemView } from './cards'
import type * as db from '../api/db'
import type * as docker from '../api/docker'
import type * as errors from '../api/errors'
import type * as events from '../api/events'
import type * as issues from '../api/issues'
import type * as machine from '../api/machine'
import type * as page from '../api/page'
import type * as pins from '../api/pins'
import type * as remote from '../api/remote'
import type * as web from '../api/web'
import type * as tracker from '../api/tracker'

export type {
  Act as CommandAct,
  ActState,
  AgentRow,
  AheadCommit,
  Alert,
  AreaCard,
  ChangeRow,
  CardFile,
  ChatRow,
  CheckChip,
  Commit,
  CommandRow,
  Diff,
  PlannerAsk,
  EndedRow,
  EventRow,
  FeedComment,
  FeedLine,
  Job,
  JobState,
  JournalEvent,
  LeaderCard,
  MailRow,
  Move,
  MRRow,
  Proposal,
  ReleaseRow,
  RepoFact,
  ResearchRow,
  RolloutRow,
  RuleRow,
  RunsRow,
  Said,
  Security,
  SecurityRow,
  SessionRow,
  SharedFile,
  ShellRow,
  TalkRow,
  TaskCard,
  TaskDetail,
  TaskGroup,
  TaskRow,
  Tone,
  Tree as TreeCount,
  UserAct,
  InstructionMark,
  InstructionReader,
  InstructionRow,
  InstructionTarget,
  InstructionUse,
  WorktreeFact,
  WorktreeRow,
  WorktreeSetupFact,
} from '../api/web'
export type { ReviewFinding as Finding, ReviewDetail } from '../api/web'
export type { Kind as SessionKind, State as SessionState } from '../api/session'

export const ISSUE_CATEGORIES = [
  CategoryBug,
  CategoryFriction,
  CategoryPermission,
  CategoryKnowledge,
  CategorySecurity,
] as const
export type IssueCategory = (typeof ISSUE_CATEGORIES)[number]
export type IssueState = 'new' | 'open' | 'working' | 'asking' | 'landed' | 'done' | 'wontfix' | 'split' | 'merged'

// The board as the page uses it: normalize lays the steward's leader card out for the steward's pages, its cards as issue
// rows (see toIssueRow) and its intake as held.
export type StewardView = web.LeaderCard & {
  issues: IssueRow[]
  held: boolean
  // The steward's own lines under the Board's Queued and Closed.
  says?: { queued?: string[]; closed?: string[] }
}
export type Board = web.Dashboard & {
  db_queries?: db.QueriesView
  hunt?: errors.HuntView
  power?: docker.PowerView
  docker_usage?: docker.DockerUsageView
  docker_disk?: docker.DockerDiskView
  machine?: machine.MachineView
  remote?: remote.RemoteView
  pins?: pins.PinsView
  text_size?: page.TextSizeView
  pin_catalog?: pins.PinView[]
  outcomes?: events.Outcome[]
  patrol_release?: issues.PatrolRelease
  patrol_pulls?: issues.PatrolPull[]
} & { steward: StewardView }

// A board card; the issue page fills docs, steps and asks from the full record.
export type IssueFlow = tracker.ItemSummary & Partial<Pick<ItemView, 'docs' | 'steps' | 'asks'>>

export type IssueRow = {
  id: number
  category: IssueCategory
  text: string
  task?: string
  source: string
  age: string
  at: number
  state: IssueState
  note?: string
  closed?: string
  closed_at?: number
  proposal?: string
  proposal_plain?: string
  result_plain?: string
  changed_note?: string
  awaits_build?: boolean
  answer?: string
  transcript?: string
  groom?: string
  size?: string
  merged_into?: number
  stage?: string
  result?: string
  move?: 'user' | 'steward'
  images?: number
  flow?: IssueFlow
  ask?: tracker.Ask
  grooming?: boolean
}
// A file of a banter row; `local` marks the echo of one the user just sent.
export type Attachment = web.Attachment & { local?: boolean; text?: string } // text: a document with no URL
