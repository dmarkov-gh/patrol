import {
  Activity,
  Bot,
  CircleDot,
  Clapperboard,
  ClipboardList,
  Columns3,
  Contact,
  LayoutPanelTop,
  Palette,
  RectangleEllipsis,
  Rows3,
  Type,
  Users,
  type LucideIcon,
} from 'lucide-react'

import { pageRoute } from '../../sdk'
import { KIT_PAGE, LEGACY } from './kit-route'

import type { MotionFilter, ThemeFilter, Tone } from '../../sdk'

export type GroupId = string

export { isGroup, isKit, kitRoute, KIT_PAGE, KIT_ROUTE } from './kit-route'

// `covers`: the exports the demo renders besides the one the name starts with.
export type Named = { name: string; note: string; covers?: string[] }

export const SURFACES: Named[] = [
  { name: '--bg', note: 'page' },
  { name: '--panel', note: 'cards, sidebar' },
  { name: '--raised', note: 'inputs, code, tiles' },
  { name: '--hover', note: 'row hover, chips' },
  { name: '--line', note: 'separators' },
  { name: '--fg', note: 'body text' },
  { name: '--mute', note: 'meta, 4.5:1 on panel' },
  { name: '--faint', note: 'timestamps' },
]

export type ToneItem = Named & { tone: Tone; sample: string }

export const TONES: ToneItem[] = [
  { name: 'work', tone: 'work', note: 'running', sample: 'working' },
  { name: 'you', tone: 'you', note: 'waits for the user', sample: 'asks you' },
  { name: 'fail', tone: 'fail', note: 'failed or destructive', sample: 'failed' },
  { name: 'done', tone: 'done', note: 'succeeded', sample: 'landed' },
  { name: 'claude', tone: 'claude', note: "Claude's own, review should", sample: 'should' },
  { name: 'team', tone: 'team', note: 'department chips', sample: 'team' },
  { name: 'idle', tone: 'idle', note: 'parked, paused, closed', sample: 'idle' },
  { name: 'accent', tone: 'accent', note: 'links, keys, selection', sample: 'link' },
]

type TypeItem = Named & { spec: string; cls: string; sample: string }

export const TYPES: TypeItem[] = [
  { name: 'body', spec: '13px', cls: 'text-body', sample: 'Gate env -S arguments', note: '13px' },
  {
    name: 'page title',
    spec: '15px font-semibold',
    cls: 'text-15 font-semibold tracking-tight',
    sample: 'Design walk',
    note: 'PageHead',
  },
  {
    name: 'row title',
    spec: '13px font-medium',
    cls: 'text-title font-medium',
    sample: 'Split env -S in the gate',
    note: '13px font-medium, two-line clamp',
  },
  {
    name: 'meta',
    spec: '11.5px text-mute',
    cls: 'text-meta text-mute',
    sample: 'working · DEMO-101 · pictures',
    note: '11.5px mute, joined by " · "',
  },
  {
    name: 'timestamp',
    spec: '11px text-faint',
    cls: 'text-time text-faint',
    sample: '12m',
    note: '11px faint; ages read 5m, 3h, 2d',
  },
  {
    name: 'section title',
    spec: '11px uppercase tracking-wide text-mute',
    cls: 'text-label font-semibold tracking-wide text-mute uppercase',
    sample: 'In progress',
    note: 'every small uppercase label',
  },
  {
    name: 'mono',
    spec: 'font-mono',
    cls: 'font-mono text-body',
    sample: 'DEMO-101 · !92 pictures · v1.4.2',
    note: 'keys, ids, repos, refs',
  },
  {
    name: 'state word',
    spec: '12px font-medium, in its tone',
    cls: 't-work tone text-12 font-medium',
    sample: 'working',
    note: 'a state, never a verb',
  },
]

export const CONTROL_SECTIONS: { id: string; title: string; items: Named[] }[] = [
  {
    id: 'actions',
    title: 'Actions',
    items: [
      {
        name: 'Cmd',
        note: 'sm h-7 · md h-8 · one box in every phase; a failed command’s reason shows as a CommandErrors alert',
        covers: ['CommandErrors', 'ServerCmd'],
      },
      { name: 'Cmd · solid', note: 'one solid primary per row at most' },
      { name: 'Cmd · tone you', note: 'the second press keeps the action’s tone; untoned: you when safe, else fail' },
      {
        name: 'Cmd · frozen step',
        note: 'a held item or part: a Frozen line with the step it waits to start, text only; its task or item has the run control',
      },
      {
        name: 'Cmd · run control',
        note: 'an issue’s, review’s or task’s run as one icon, ■ while it runs and ▶ while held; a click opens Stop or Start and Auto (∞, the intake decides) over it, Esc and a click outside close it',
        covers: ['RunControl', 'RunToggle'],
      },
      {
        name: 'Menu',
        note: 'the more-menu; Ellipsis only here; Actions draws the buttons of one action list and a ⋯ that lists them first',
        covers: ['Actions'],
      },
      { name: 'ModeToggle', note: 'a view switch, one icon per mode' },
      {
        name: 'TabStrip',
        note: 'a detail page’s one-line tab strip: label, count, tone; fades only on the hiding edge; arrows, Home, End',
      },
      { name: 'Switch', note: 'an on/off setting: label, then the track; accent while on', covers: ['SwitchButton'] },
      { name: 'OpenBtn', note: 'an external link as an icon button; its row stays on the page' },
    ],
  },
  {
    id: 'hints',
    title: 'Hints and inputs',
    items: [
      { name: 'Tip', note: 'the page layer for every title', covers: ['Tips'] },
      { name: 'Composer', note: 'a note with files; ⌘↵ sends; locked it shows the reason' },
      {
        name: 'PlannerQuestion',
        note: 'the planner’s question: a Cmd per option, the answer field on its own line, Send and the planner state below; Write… in the menu; every control inert with the reason while the research chat is open; the desk’s question menu (DeskMenu with a body: the whole question over its options by letter) and Lookout’s AskSheet open on a click',
        covers: ['AskSheet'],
      },
      {
        name: 'CommandBlock',
        note: 'a command to run: one raised mono block holding the cd and the command in the configured shell, wrapping, with a Copy button that writes exactly that text',
      },
      {
        name: 'Blocks',
        note: 'a message body as its blocks: text as markdown, refs as links, facts as key/value, commands with Copy, the meta footer on one line, its text cut from the tail, with the files as one +N files chip and a popover; QuestionAnswer is a question’s options and its text field, a reply option and Send inert until text is typed',
        covers: ['QuestionAnswer'],
      },
      {
        name: 'AgentAsk',
        note: 'an agent’s ask: CommandBlock, then Done, Refuse and the AskReply field below them everywhere, the menu included; an issue’s ask shows #id and its step above the same block; your open approval takes one field over outline Approve, Rework and Wontfix, the last two inert while it is empty; a decision takes a button per option, the agent’s pick marked with a word, then Refuse and the field, with no Done; an ask about the page shows its URL as a link or its shots as thumbnails above the command',
      },
      {
        name: 'AskReply',
        note: 'the one-line reply field of an ask: Send and Enter post `area-ask ID reply`, the draft lives in localStorage and clears after a send, clicks and keys stay inside a menu row; a decision’s option buttons stand above it, a long label over several lines, and typed text goes along with the option pressed',
      },
      {
        name: 'ChatLaunch',
        note: 'the one way to start a chat: a minimal button whose popover has segmented Mode and Browser, two Model and Effort selects, a segmented Conversation choice when an old conversation exists (Continue at every open, Fresh opens a new one), a Starts with block (model with its floor and ceiling, a Fresh start line without an old conversation, MCP, skills in full, context files) and a Cancel / Start footer; ChatLaunchPanel is that body on its own',
        covers: ['ChatLaunchPanel'],
      },
      {
        name: 'ChatOpen',
        note: 'a task’s research chat: a ChatLaunch with a browser choice, inert while the planner runs; Focus and Close while open',
      },
      {
        name: 'CostChip',
        note: 'a head’s usage as one chip of tokens and minutes; hover, click or Enter opens a panel of labelled values with a hint each: tokens, active time, rounds, asks with their wait (an open ask’s still grows), expert calls; none without usage',
        covers: ['CostPanel'],
      },
      {
        name: 'OutcomeToast',
        note: 'a failed command’s toast body: the command and its target, a link for an issue, task or MR; the error cut to one line, Show all opening it whole in a scrolling box',
      },
    ],
  },
  {
    id: 'marks',
    title: 'Marks',
    items: [
      { name: 'Dot', note: 'a state dot; pulse = running' },
      { name: 'Nav marks', note: 'count badge top-right, intake dot bottom-right' },
      { name: 'TypeIcon', note: 'what a row is, tinted by state' },
      { name: 'Tag', note: 'a chip, in a tone or mute' },
      {
        name: 'Age',
        note: 'now · 5m · 3h · 2d, full date in the tip; Until counts down, RowAge falls back to the server’s text',
        covers: ['Until', 'RowAge'],
      },
      {
        name: 'CtxMark',
        note: 'context near the limit: a triangle; planner near the clear: an hourglass',
      },
      { name: 'ActLine', note: 'a command’s state under its row; done only when kept' },
      { name: 'WideMark', note: 'a page that opens in Bridge' },
      { name: 'Kbd', note: 'a key hint' },
      { name: 'Ring', note: 'a share of a limit; fail past it, muted when only reported' },
    ],
  },
  {
    id: 'containers',
    title: 'Containers',
    items: [
      { name: 'Section', note: 'folded card; fixed on a sub-page' },
      {
        name: 'MoveBlock',
        note: 'a detail page’s your-move block: the you ring, the author line, an indented body; bare inside a frame the page owns',
        covers: ['MoveFrame'],
      },
      {
        name: 'Banter',
        note: 'a detail page’s last section: the one Composer on top, the newest window of rows first, a loading line, an error line or the empty text; ShowMore is the Show more M under a windowed list',
        covers: ['ShowMore'],
      },
      {
        name: 'Widget',
        note: 'a wide card, 15.5rem high; Pane takes its content’s height',
        covers: ['WRow', 'CardHead', 'Pane', 'WideGrid'],
      },
      {
        name: 'FullCard',
        note: 'a wide card’s open icon and See all link, and its own page: PageHead, a Skeleton before its request answers, the card in full mode',
        covers: ['FullPage', 'OpenLink', 'CollapseLink', 'SeeAll', 'DeskSkeleton', 'PageSkeleton'],
      },
      {
        name: 'NextBlock',
        note: 'a task’s Next checklist: open, rollout armed, closing as done or dropped, held by the planner, closed items shown by the head icon; open Next items of a done task under an inert Release with their count, of a task closed in Jira with no Release',
        covers: ['OpenItem', 'ClosedItem'],
      },
      {
        name: 'PageHead',
        note: 'a page’s head, two modes: flat, with back, crumbs, title and buttons on line 1 and meta chips on line 2; stacked, with crumbs, lead and buttons on line 1, the whole title on line 2 and meta chips on line 3',
        covers: ['HeadChips', 'PageTop', 'PageBody'],
      },
      {
        name: 'ItemHead',
        note: 'an item page’s four-line head: crumbs and buttons with ⋯ last, the whole title, one nowrap line of chips (the kept ones stay, the rest go into the info popover at the line’s end with the totals), the stepper with its facts',
        covers: ['ChipLine', 'InfoChip'],
      },
      {
        name: 'TextBlock',
        note: 'one of an item’s texts as a banter row at its time: Filed, Groom vN, Spec, Plan vN with its changes since the version before (older ones folded to the head line), Draft, MR, Patch note, a review’s MR description, Summary, Posted and Verdict; TextLinks, the line of links under the head',
        covers: ['GroomBody', 'GroomChangeList', 'PlanBody', 'SpecBody', 'TextLinks'],
      },
      { name: 'Empty', note: 'an empty list' },
      { name: 'Fold', note: 'a long text clipped by height: Show all / Show less' },
      {
        name: 'RecordLink',
        note: 'a reference to a record: its id in mono, the kind muted beside a letter id and said once in a word id (`item 63`); Peek with state and age or a custom `card` (RecordPeek reads a record on open, RecordPeekCard draws its key fields and link counts), above a row target, struck when the record is gone',
        covers: ['RecordPeek', 'RecordPeekCard'],
      },
      {
        name: 'Fields',
        note: 'every field of a record, folded: refs as RecordLink, times as ages, JSON folded with Copy, empty ones behind Show empty N',
      },
      {
        name: 'RecordLinks',
        note: 'the references a record holds and the rows that reference it, by table and column, Show more N reading the rest',
      },
      {
        name: 'Timeline',
        note: 'an entity’s history: pages, live events, chatter off; each event one banter line with its deliveries, Chatter an icon toggle',
      },
      {
        name: 'ListDetail',
        note: 'a record list with its record beside it: the list full width until a row is picked, then a 34rem list column and the record on the right in Bridge; the picked row has a left accent, ↑/↓ move and Esc clears the pick, the pick is the hash anchor, a record gone from the list shows deleted; in a desk both columns scroll inside its record, the keys are the desk’s, Esc closes the record onto its row and the pick is written on the list’s own address; Lookout draws the list only',
        covers: ['PickHint', 'PaneHead', 'RecordDeleted', 'RecordPane'],
      },
      {
        name: 'RemoteChats',
        note: 'a paired phone’s running chats with Remote Control, each with its link into claude.ai/code; pick and the name until the id is known; a collapsed count row that opens the list',
      },
    ],
  },
  {
    id: 'documents',
    title: 'Documents',
    items: [
      {
        name: 'Viewer',
        note: 'an overlay over attachments: step or swipe, zoom an image, Esc closes; shots of one view switch variants, stand side by side and pick a view and width',
      },
      {
        name: 'DiffView',
        note: 'a branch’s diff at full width: a file tree beside the cards, bare inside a row, a file list in the panel, DiffPane in the wide tab',
        covers: ['DiffPane', 'Counts', 'FileTree'],
      },
      { name: 'FileList', note: 'a message’s files: thumbnails, names, one sending' },
      { name: 'UploadThumbs', note: 'the files a form will send, each with a remove button' },
      { name: 'Md', note: 'markdown: headings, lists, links and a code block with Copy' },
      {
        name: 'ScrollFade',
        note: 'a fade over the edge a scroll area has more behind',
        covers: ['TopFade', 'BottomFade'],
      },
    ],
  },
  {
    id: 'shared',
    title: 'Shared',
    items: [
      {
        name: 'Next spot',
        note: 'a next-kind spot in the leader hero grid: 30 s before a job, deep pass or triage the timer, name and what it does; starting and the elapsed time while it runs; it goes a moment after the end',
        covers: ['NextCards'],
      },
      {
        name: 'LeaderHero',
        note: 'a leader’s hero in each state word: working, asks you, idle, finishing, stopping, resting; folded to one row on a Bridge desk; the intake toggle on and paused',
        covers: ['StateWord', 'IntakeToggle', 'LaneLine'],
      },
      {
        name: 'StageLanes',
        note: 'a Board row in two lines (ref, title, end; run toggle, StageTrack, one wait word), the track with a diamond on its line for each approval; the hero’s parts as a ref and a wordless track, 4 then +N on the mini board; the part rows on the task page as a stage grid',
        covers: ['StageCell', 'StageTrack', 'CompactLane', 'ApprovalDiamond'],
      },
      {
        name: 'RouteStepper · PartLanes',
        note: 'a part’s StageTrack row, and a row per part',
        covers: ['ToolMark'],
      },
      {
        name: 'Leader Board',
        note: 'the hero’s mini board link (counts of the groups, hover statistics); Your move, In work, Queued (Not started, new reviews) and Closed folded to 5 with the search in the head, tickers under it; the held and crowded boards at 430px and wide; the run toggle in its states',
        covers: [
          'ExpandedStepper',
          'StepperCard',
          'StepperPage',
          'QueuedRows',
          'QueuedItem',
          'QueuedFold',
          'Peek',
          'FoldRows',
          'MiniBoard',
          'rowsOf',
          'PartsTree',
        ],
      },
      {
        name: 'AskRow',
        note: 'a your-move row of a leader’s hero; every row is one truncated line, an optional stage chip sits between the text and the verb; the idle tone marks a row that is not the user’s move',
      },
      { name: 'Run spot', note: 'the leader on a run, reading a message, or its queue alone' },
      { name: 'You spot', note: 'the user’s last act on the leader’s items, for a minute' },
      {
        name: 'Inbox spot',
        note: 'new issues drop in as cards, 4 then +N; patrol waits while it stops',
        covers: ['InboxSpot'],
      },
      {
        name: 'Talk spot',
        note: 'a call to patrol, its answer or refusal, a message in; older lines when the spot is tall',
        covers: ['TalkSpot', 'DoerTalk'],
      },
      { name: 'CISpot', note: 'failed pipelines as chips, else the running ones' },
      {
        name: 'DeploySpot',
        note: 'rollouts and releases in flight; a rollout choosing its checks pulses',
      },
      { name: 'CommandsSpot', note: 'patrol’s commands in flight on the leader’s items' },
      {
        name: 'Conversation',
        note: 'the leader’s messages and runs, newest first, with a divider where its context was reset: empty, a failed run, a run going on, long text, a reset by a long name',
        covers: ['LeaderConversation', 'ResetTurn'],
      },
      {
        name: 'LeaderPage',
        note: 'one leader page: hero with the mini board, banter; wide, the Board card above the banter; the Board page',
        covers: ['LeaderBoardPage'],
      },
    ],
  },
  {
    id: 'issues',
    title: 'Issues',
    items: [
      {
        name: 'Hero',
        note: 'the steward’s hero on the board: issue rows, your-move rows, inbox; its crew run and the doers over a stage',
        covers: ['StewardHero', 'StewardStage', 'OutsideSpot', 'CrewRun', 'Doer', 'DoerRow'],
      },
      {
        name: 'IssueDesk',
        note: 'the Issues page in Bridge under its hero, on the shared desk: the views issues (modes open and closed under the tabs), log and deputy, the picked issue with its question, texts, diff and feed; a question the designer’s chat holds, a Start that is off with its reason, a pull request to take, empty groups',
      },
      {
        name: 'Lanes',
        note: 'a row per issue in work, its doers over their stage, 4 then +N in work',
      },
      {
        name: 'IssueCard',
        note: 'an issue’s page: the four-line head (crumbs and buttons, the whole title, one-line chips with the info popover, the stepper with its facts), the hero with the critter and Talk, your move, links under the head to its Filed, Groom and Patch note texts, which stand in the banter at their time (no Groom or Patch note box), feed with its authors; one that is gone. Its comment form at every ask: plan, triage, groom, mockup, mockup only, mockup with the designer’s chat open (answers inert), cap, wontfix, land with the reload switch absent, off and on; a plain comment in work; Follow up once done; a waiting issue with a stored decision: its reason and age as the hero’s act line, cut to one line with the full reason on hover; in two columns at wide',
        covers: ['Name', 'Who', 'Event', 'CommentView', 'Bullets', 'CommentBox', 'IssueColumnHead', 'IssueNow'],
      },
      {
        name: 'IssueLine',
        note: 'a closed issue on the Board: #id, title, author · kind · state age, comments, Delete menu; the facts under the title at 430px',
        covers: ['Author'],
      },
      {
        name: 'AskLines',
        note: 'the hero’s your-move rows: a question, a stuck issue, 4 then +N more',
        covers: ['AskLine', 'StuckLine', 'StuckMark'],
      },
      {
        name: 'Stepper',
        note: 'an issue’s stages: done, at, asks you, judged by the deputy (its hat), failed, stuck, skipped; compact inline',
        covers: ['StageMark', 'DeputyMark', 'DeputyDue'],
      },
      {
        name: 'IssueActions',
        note: 'the buttons and the run control in one wrapping row, the rest in its menu, in the issue head; why the issue does not move',
        covers: ['WaitLine', 'StepNote', 'StepMenu'],
      },
      {
        name: 'ControlsTable',
        note: 'the controls table of the issues feature’s Access tab: who may do what to an issue, and what it does',
      },
      { name: 'IssueDiff', note: 'the issue’s change, folded until opened' },
      {
        name: 'IssueBus',
        note: 'the issue’s deliveries and subscriptions: open rows with record links, settled ones behind Show more',
      },
      { name: 'IssueForm', note: 'a new issue: kind, text, files', covers: ['FormShell'] },
      {
        name: 'Board',
        note: 'the steward’s Board page, no kind filter: Your move, In work, Queued, Closed folded to 5 rows with Show all and the head’s search; the tickers (intake off, all done, the steward’s lines, closed totals); the cards of an #id and a stage',
        covers: ['KindMenu', 'KindFilter', 'MenuLabel', 'IssuePeek', 'StepPeek'],
      },
    ],
  },
  {
    id: 'foreman',
    title: 'Tasks',
    items: [
      {
        name: 'Tasks Your move',
        note: 'the tasks hero’s questions: one TaskMove block per waiting task, headed by the task: a design to approve, the planner’s question, a part’s ask, a release waiting for prod; none: no block',
      },
      {
        name: 'DesignBox',
        note: 'a pending design with Approve design and Request changes: pending, the Request changes box open, locked by the research chat',
      },
      {
        name: 'RolloutAsk',
        note: 'which checks a served deploy runs: now and 30m picked, Run counts them and is inert with none, Skip; long ref; boxed on a part card',
      },
    ],
  },
  {
    id: 'reviews',
    title: 'Reviews',
    items: [
      {
        name: 'ReviewDesk',
        note: 'the Reviews page in Bridge under its hero, on the shared desk: the views open, closed and log, the picked review with its question, findings, steps, diff and feed; a pick ready to post, one with nothing picked and Post off, a Chat that is off with its reason, empty groups',
      },
      { name: 'Rules', note: 'the inspector’s rules, a broken one in fail, and the form to add one' },
      { name: 'RuleLine', note: 'a rule: who it takes, its level, how many it matched' },
      { name: 'Rule form', note: 'authors, repos and a level for a review rule', covers: ['AddRule'] },
      {
        name: 'ReviewLine',
        note: 'a closed review on the inspector Board’s Closed group: !IID, title, repo, state word and age; auto for a rule’s close, new for an unseen one',
      },
      {
        name: 'Findings',
        note: 'findings by severity; at your pick with checkboxes, drafts, Drop and Post',
      },
      {
        name: 'ReviewDiff',
        note: 'the MR’s change at the reviewed commit: folded until opened on the review’s page, at once in the desk’s diff tab; cut at the size limit, and one that cannot be read with its reason',
        covers: ['DiffSection'],
      },
      {
        name: 'ReviewPage',
        note: 'a review’s page: the shared head (crumbs, ref, run toggle, Open MR and ⋯; the whole title; chips; the stage track with totals; the links line), the hero without a title line in the panel, pick, findings, activity, then the Banter with the MR description, Summary, Posted and Verdict blocks; the skeleton while it loads; its chat: none, open, Close armed, Chat inert while a step runs; the pick with What to look at again, Review again and Post nothing, and with Post nothing alone; a waiting review with a stored decision: its reason and age as the hero’s act line, cut to one line with the full reason on hover',
        covers: ['ItemHead', 'PickBox', 'ItemHero', 'DecidedLine', 'TextBlock', 'ReviewColumnHead', 'ReviewNow'],
      },
    ],
  },
  {
    id: 'scene',
    title: 'Scene',
    items: [
      {
        name: 'PlannerHero',
        note: 'the task’s hero: the open parts as mini rows with the mini board beside them (counts, hover statistics), in place of the task’s stepper, which TaskTrack draws above it at research, design, parts, release and done; the planner asking; the research chat open; off and away',
        covers: ['TaskTrack', 'PartMiniLanes'],
      },
      {
        name: 'TaskPage',
        note: 'the task in the panel: each tab, a part’s route, the skeleton while it loads, the error line',
      },
      {
        name: 'TaskWide',
        note: 'the picked Changes or Files view of the task in a Bridge tab too narrow for Bridge; Files is also the files column',
      },
      {
        name: 'TaskMove',
        note: 'what waits for the user on a task: the planner’s question, proposed files, messages, a pending design, the parts’ asks, a Release, rollout checks and a prod deploy; chained, without the ones its chains show; named, headed by the task; none: no box',
        covers: ['MoveBox', 'LoadedTaskMove'],
      },
      {
        name: 'TaskTitle · Skeleton',
        note: 'the key and summary of a page title; the shimmer while loading',
      },
      {
        name: 'Task activity',
        note: 'the task’s Activity: Write to planner, the planner’s call, the notes and the journal; loading and empty',
        covers: ['Activity'],
      },
      {
        name: 'TaskChains',
        note: 'one chain per part with its worktree, MR, release and rollouts and their actions; no part chains; a done part; a part’s own Chain; none',
        covers: ['WorkerCritter', 'TreeLine'],
      },
      {
        name: 'Files · FileBody',
        note: 'the card’s files and the one open: the card, markdown, plain text, the spinner while it loads',
      },
      {
        name: 'DiffCard',
        note: 'the wide diff: no worktrees, failed, loading, pushed with its scope switch',
      },
    ],
  },
  {
    id: 'parts',
    title: 'Parts',
    items: [
      {
        name: 'PartsSection',
        note: 'the parts Board page body: a row per part: working, asks you, failed, waits for another, merged; none filed yet',
      },
      {
        name: 'PartCard',
        note: 'a part’s page: the four-line item head (crumbs and actions, title, chips, route stepper, links to Spec, Plan, Draft and MR), the hero (agent, act line, crew), ask, test, diff and the banter holding Spec, Plan versions, Draft and MR as text blocks; one that is gone. In Bridge the same blocks as a column under its head, without the hero and the diff. Its ask: Rework and Drop under What to change, the Ship form with findings, held while the pending design amends it, Resume with no ask; a waiting part with a stored decision: its reason and age as the hero’s act line, cut to one line with the full reason on hover',
        covers: ['PartColumn', 'ItemTalk', 'PartAskBlock'],
      },
      {
        name: 'PartAsks',
        note: 'the parts’ asks in a task’s questions, each the same body as on the part page: the whole question, Ship with a reviewer, Post the replies, Resume, the other options under What to change, the held hint',
        covers: ['PartAsk', 'PartTaps', 'ShipPicks'],
      },
    ],
  },
  {
    id: 'lists',
    title: 'Lists',
    items: [
      {
        name: 'Desk',
        note: 'the Tasks page in Bridge under its hero: the views jira, local, research and log, their amber counts, Jira grouped by epic, the picked record with its question, parts, diff and feed, its actions in a menu, the launcher; empty groups, an armed Enter, a failed command, the footer’s no action here, the find field',
        covers: [
          'DeskFrame',
          'DeskTabs',
          'DeskButton',
          'DeskKeyButton',
          'DeskPane',
          'DeskRow',
          'Ahead',
          'DeskMeter',
          'DeskFooter',
          'DeskMenu',
          'DeskCard',
          'DeskDialog',
          'DeskFeedPane',
          'FadeBox',
        ],
      },
      {
        name: 'TaskLists · TaskListsWide',
        note: 'the Tasks lists in the panel and wide: research, one Jira block of in progress and the Jira groups, not linked; the filter; each wide card in grid and full mode',
        covers: ['FilterInput', 'JiraCard', 'InProgressCard', 'ResearchCard', 'GroupCard', 'LooseCard'],
      },
      {
        name: 'ChatsSection · ChatsWide',
        note: 'the chats: running, busy, parked, a command failing; none: no section; the card in grid and full mode',
        covers: ['ChatWRow', 'ChatsCard'],
      },
      { name: 'TaskCard', note: 'a task in a list with its MRs, releases and deploys folded or open' },
      {
        name: 'NewBox',
        note: 'a new chat: the prompt and Chat with its modes',
        covers: ['FormShell'],
      },
    ],
  },
  {
    id: 'widgets',
    title: 'Widgets',
    items: [
      {
        name: 'GarageWidget',
        note: 'wide Patrol’s Garage: the root causes, each with its copy button, Garage is empty without one; expanded it stands alone with the collapse icon',
        covers: ['CopyText'],
      },
      {
        name: 'ActivityWidget',
        note: 'wide Patrol’s Activity: the head `N in work · K stuck` and the Deliveries, Subscriptions, Events, Instructions and Critters link lines, no tabs; the polls never settle here',
      },
      {
        name: 'EngineWidget',
        note: 'wide Patrol’s Engine: compact has the count, the status block and the picks; expanded has the Cards/Scheme toggle, the search and every feature',
      },
      {
        name: 'RuntimeWidget',
        note: 'wide Patrol’s Runtime: the uptime, the Server tiles beside the pools, the Page tiles of all tabs and this tab’s commits/min, and See all; expanded it has the whole reading and the collapse icon; the reads never settle here',
      },
      {
        name: 'PowerWidget',
        note: 'the wide widget of what patrol powers itself: docker and the kind cluster with their auto, CPU, disk, foreign containers, devkubes and namespaces',
      },
      {
        name: 'NoticeAlerts',
        note: 'the Notices N block of notice alerts, each in full, Dismiss only with an id; empty without one',
      },
      {
        name: 'PatrolBlockPage',
        note: 'one Patrol block expanded over the whole area with the collapse icon and no page head; Runtime adds its last 24 hours and captures',
      },
      {
        name: 'PatrolDesk',
        note: 'the Patrol page in Bridge under its hero, on the shared desk: the views home (Garage, Pages, Notices), engine or runtime by `e` and activity, the picked row with its actions and feed; engine is the features, those not ready first, with the picked one’s first column, or the scheme by `g`; runtime is eight rows, each with its own part; each of Pages picked: every pin as a widget, the Instructions list, the Critters list; a row of activity picked: its whole list with the filters; no problem, Pages at the bottom, a long Garage',
      },
    ],
  },
  {
    id: 'bodies',
    title: 'Bodies',
    items: [
      {
        name: 'PatrolRow',
        note: 'a Patrol row: lead, title, right slot and lines under it; a failure as a Reason',
        covers: ['Reason'],
      },
      {
        name: 'RuntimeReply',
        note: 'Runtime under Engine and on the wide Runtime page: loading, a refused read, a reading with writer holds (listed, none, folded) and with and without busy jobs, long names, saturated pools, the goroutine list folded and open, the Server part over the Page part with the stream and the worst build’s sections or no build, then this tab’s commits/min, section rows (Issues, Tasks, Reviews, Patrol, Shell), top components and storage line from made-up numbers (zero, usual, large); the section under Engine is the mini view, the Server and Page tiles and the pools with the uptime in its header and an expand link to the full Runtime; below the reading the last 24 hours as sparklines with a mark for each reload',
        covers: ['RuntimeSection', 'DayBlock'],
      },
      {
        name: 'Captures',
        note: 'the captures under Runtime: no captures, one without a diff, several with a DB-wait group and long stacks, a read error; the newest is open and a click opens another',
      },
      {
        name: 'ActivityView',
        note: 'Activity on the counts it is given: the head `N in work · K stuck` and three link lines, no tabs: Deliveries with stuck, open and in work, Subscriptions with failed and open, Events as a bare link',
      },
      {
        name: 'EventsPage',
        note: 'the Events page: the journal Timeline under the family tabs, the Agent menu and the Item or task field; the panel bar drops that field; a fixed journal draws without polling',
      },
      {
        name: 'Hold',
        note: 'the line under Update while a land with reload holds new work: the issue it names as a link, or a land with none',
      },
      {
        name: 'DeliveryList',
        note: 'the deliveries: from → to, kind and state, the body, every transition time, the cause as a link, one button by state and ⋯ with Delete, in a right-aligned end column with kind · state above them; `more` is the Show more M under a server window; No open deliveries.',
      },
      {
        name: 'DeliveriesBody',
        note: 'a polled answer: its error, nothing while loading, else the list; DeliveriesPage reads the server window under a Skeleton, its counts as chips in the page head and its filters; states: past the window with Show more M, the Skeleton and the poll error',
        covers: ['DeliveriesPage', 'FilterMenu'],
      },
      {
        name: 'SubscriptionList',
        note: 'the subscriptions: owner, filter in mono, fired and failures, the closing reason, Cancel on an open row and Retry on a failed one, `more` the Show more M under a server window; SubscriptionsPage reads that window under a Skeleton, its counts as chips in the page head; states: past the window, the Skeleton and the poll error',
        covers: ['SubscriptionsPage'],
      },
      {
        name: 'CheckLine',
        note: 'a check: state and age, period, last attempt and features, Run now; its output in every state, muted while up; a chevron opening its History',
      },
      {
        name: 'CheckRuns',
        note: 'a check’s History of attempts, newest first: age, a dot and the state word in its tone on a state change, the rest muted, the output; ten at first, then Show more N; no attempts yet; a read error',
      },
      {
        name: 'FeaturesBody',
        note: 'the features as a tree by needs; a held one open with its checks, jobs and power',
      },
      {
        name: 'FeaturePicks',
        note: 'Engine’s search and at most 4 feature tiles with `See all +N` to the expanded Engine',
      },
      {
        name: 'PowerPanel',
        note: 'a feature’s power: docker with CPU, disk and foreign containers, the cluster with its devkubes',
      },
      {
        name: 'JobLine',
        note: 'a job’s line: owner, feature, a strip of the last 20 runs (bar height the time, tone the exit) with its N/M ok total and a Peek of each run, state, last run, refresh, Output, History; a failing one’s reason; kit states: all ok, mixed, all failed, no runs',
        covers: ['JobStrip'],
      },
      {
        name: 'JobRuns',
        note: 'a job’s finished runs under a History fold: one line per run with state, took, age and a record link whose Peek shows its key fields; Show more N; no runs yet; a read error',
      },
      {
        name: 'JobRefresh',
        note: 'a job’s refresh on another page: at rest, while it runs, nothing for a job the board lacks',
      },
      {
        name: 'Disk',
        note: 'the disk classes against their budgets, past budget first; no samples yet',
      },
      {
        name: 'Load',
        note: 'the machine page: a line chart per CPU cluster, memory, swap, temperature and power over the last hour with the gap of a missed sample, then the processes now and of the worst minute, item and step linked, the first 10 then Show more N; one line without samples',
      },
      {
        name: 'Spark',
        note: 'the sparkline of a numeric series: a line scaled 0..max, a gap for a missing point, no points no line',
      },
      {
        name: 'Tables',
        note: 'every schema table: name, owner link or unowned, rows · size, the first 10 then Show more N; a table folds open to its newest rows as RecordLinks; the list is read on mount, which never settles in the kit',
      },
      {
        name: 'Cleanup',
        note: 'the reclaim classes with count and size, Clean per class and Clean all finished, each asking first; none counted yet',
      },
      { name: 'ConfigModeToggle', note: 'all values or only those set in the file' },
      {
        name: 'ConfigBody',
        note: 'the config: file, profiles, sections; the set view; ConfigLoad’s loading and error; ConfigPage',
        covers: ['ConfigLoad', 'ConfigPage'],
      },
    ],
  },
  {
    id: 'areas',
    title: 'Areas',
    items: [
      { name: 'AreaCritter', note: 'an agent’s critter, idle or busy, at the sizes the pages use' },
      { name: 'SecurityCount', note: 'failing in fail or done, then the checks that are yours' },
      { name: 'SecurityChecks', note: 'the security checks, failing first; no run yet' },
      {
        name: 'UsagePanel',
        note: 'each account’s windows against its threshold, the work a rejected limit holds',
      },
      {
        name: 'HuntPanel',
        note: 'the mechanic’s bug hunt: the running or failed one or the next, the packages checked and not checked',
      },
      {
        name: 'PatrolSection',
        note: 'Patrol’s pages: the repos, one repo, the config, the instructions',
      },
    ],
  },
  {
    id: 'repos',
    title: 'Repos',
    items: [
      { name: 'ReposList', note: 'the repos with search, sync and kind filters, 8 then Show more' },
      {
        name: 'RepoCard',
        note: 'one repo: checkout, facts, worktrees, MRs, instructions; No such repo.',
      },
    ],
  },
  {
    id: 'instructions-blocks',
    title: 'Instructions blocks',
    items: [
      { name: 'MultiSelect', note: 'picked values as chips, the rest filtered by what is typed' },
      {
        name: 'AgentSelect',
        note: 'an agent picker with its critter, nick and id, narrowed by typing id, nick, role or feature',
        covers: ['AgentLabel'],
      },
      {
        name: 'AgentList',
        note: 'the search input and the agents with their critter, nick and id, the chosen one checked; in the Events Agent menu',
      },
    ],
  },
  {
    id: 'pins',
    title: 'Pins',
    items: [
      {
        name: 'PinWidget',
        note: 'a pinned widget on the grid of square cells, 6 columns: every kind at its sizes, the rest in a Peek, the account widget of a claude/NAME profile and the claude summary, a feature’s own pins with a count, a check, a fail mark and a button at rest and inert with its reason; edit mode adds the selection, the size picker, the grip, arrow keys and the trash at rest and armed',
        covers: ['every size', 'overflow popover', 'account', 'size picker', 'drag', 'trash'],
      },
      {
        name: 'PinsBlock',
        note: 'Patrol’s Pins block at 430px: a grid of 6 square columns, top or bottom, folding on the PINS head click or static, edit mode with Place, Fold, Done, selection, drag and arrows, the empty block',
        covers: ['top', 'bottom', 'folded', 'static', 'edit mode', 'empty block', 'PinBoundary'],
      },
      {
        name: 'PinsWidget',
        note: 'the expanded Pins block: a grid of 6 columns, every pin, the collapse icon; edit mode with the selection, size picker, drag and arrows',
      },
      {
        name: 'PinPeek',
        note: 'what a Peek on a widget with less room than its content opens: the rest whole and the kind word, an own pin’s feature first instead, no +N and no link',
      },
      {
        name: 'SizePicker',
        note: 'the widget’s sizes that fit the grid, the current one marked; inert One size when fewer than two fit',
      },
      {
        name: 'PinEditBar',
        note: 'the selected widget’s bar in edit mode: size picker and trash, at rest and armed (two clicks remove)',
      },
      {
        name: 'PinCatalog',
        note: 'the Pins section of a feature page and a member page: its widgets in one grid like the Pins block; a click opens the selected widget’s name, size select and Pin icon (disabled when already pinned), no trash',
      },
      { name: 'PinsSkeleton', note: 'the loading block at a fixed height' },
    ],
  },
  {
    id: 'team-blocks',
    title: 'Team blocks',
    items: [
      {
        name: 'Critters',
        note: 'the list, the gallery, a member, or No such member',
        covers: ['Team'],
      },
      {
        name: 'Columns',
        note: 'a path through nested lists: the first list and what its row opens, passed columns as spines, a content last, dimmed what a spine closes; with `widens`, `o` spreads the last one over the rest and folds it back; a content’s `foot` stands under what scrolls, and with `marks` its record rows have an Enter and actions of their own',
        covers: ['Spine'],
      },
      { name: 'FeatureCrew', note: 'every member of a feature with its actions, then what runs now' },
      { name: 'MemberPage', note: 'a member’s page from the roster and the board; No such member' },
      { name: 'Face', note: 'a member’s critter: asleep, at work, a stack with ×N past one run' },
    ],
  },
]

export const ROW_ITEMS: Named[] = [
  { name: 'TaskLine', note: 'a task: state, key, planner, repos' },
  { name: 'MRLine', note: 'an MR: state, approvals, reviewers, threads' },
  {
    name: 'MergeTagBody',
    note: 'the Merge & tag window: next patch prefilled, minor as the second choice',
  },
  {
    name: 'Merge & tag with a changed version',
    note: 'the window with a typed version and a newer suggestion',
  },
  { name: 'Stage waits for the head pipeline', note: 'an MR row, Stage inert while CI runs' },
  {
    name: 'A part resolves a rebase',
    note: 'an MR row without Rebase: the part’s step, or the part asking',
  },
  { name: 'ReleaseLine', note: 'a release: tag, pipeline, stage, prod' },
  { name: 'DevkubeLine', note: 'a devkube namespace: holder, age, queue; stale reads idle' },
  { name: 'DevkubeWideRow', note: 'wide devkube: namespace shrinks, holder and queue stay' },
  {
    name: 'UnitLine',
    note: 'the power row of a feature: state (awake, asleep, waking, stopping), needs, idle stop; icon idle, working or failed',
  },
  { name: 'AutoToggle', note: 'auto: lit while on, unlit while off, inert with no unit or reading' },
  { name: 'DevkubeStatusLine', note: 'a task’s place in a devkube, under its repo row' },
  {
    name: 'ConfigGroup',
    note: 'a config section: set keys marked, defaults muted; routes and file above',
  },
  {
    name: 'ProposalMark',
    note: 'a proposed file under its path in Changes: waiting, open, applied',
    covers: ['ProposalActions', 'ProposalSummary', 'ProposalCounts', 'TargetTag'],
  },
]

const hero = (name: string, note: string, covers?: string[]): Named => ({ name, note, covers })

export const HERO_ITEMS: Named[] = [
  hero('Off', 'the agent is off: an unlit lamp, Lights out.; its switch lights it, Still nobody.'),
  hero('Away', "no run for 15 minutes: the role's garage, board or mug answers a click; the state reads away"),
  hero('Idle', 'on hand with nothing to do: All clear'),
  hero('Working', 'On it, the canvas light shimmers in work and the dot after the name pulses'),
  hero('Waiting', 'its turn ended, waiting on another'),
  hero('Asks you', 'Waits only for you, the canvas light pulses in you'),
  hero('Finishing', 'intake paused: the pause mark on its shoulder, On a break'),
  hero('Stopping', 'sessions are saving'),
  hero('Not responding', 'state unavailable, the canvas light interferes in fail'),
  hero(
    'Patrol',
    'the live robot by state and tone, its head by state, the page’s hero idle and busy, Watching, Away and Disconnected',
    ['PatrolHero'],
  ),
  hero(
    'Live heroes',
    'planner, chat, review, rollout, scout, kitten, user, the area critters, the chameleon, supervisor, pipeline and shell by tone',
  ),
  hero('Light', 'the canvas light in work, you, fail, done and idle'),
  hero(
    'Cast',
    'every kind at a glance, the picked kind in every body and head pose, moods and every kind’s head in its square box',
    ['CastBlock'],
  ),
  hero('Home zone', 'state marks on the shoulder, guests and an expert along the bottom'),
  hero('Fixed scene', 'two rows of two: none to four spots'),
  hero('Patrol grid', 'one big, two medium, three and four small, 2+1, 1+2, a lone one at its own size'),
  hero('Mini strip', 'icons only, from the left: two chips, eight, and +N'),
  hero('Patrol acts', 'query, planner, steward, idle, paused'),
  hero('Steward acts', 'wrap, sage, review, design, code, duty, idle'),
  hero('View acts', 'task, review, tasks and reviews heroes'),
  hero('Reactions', 'a played event flashes the spot it concerns'),
  hero(
    'Events',
    'a run ends: a particle from its spot to the critter, green or red; a your-move row: the critter turns and points; sockets of the slot holders fill and free on a spring; the steward’s groom and land items drop into the outside spot; reduced motion: end state only',
  ),
  hero(
    'Spot kinds',
    'every registry kind of the Patrol, leader and item sets at each size it takes, its max down to its min, then its mini chip; a shrunk size and the chip open the card of the full size; the devkube kind lists the held namespaces with their holders and the tasks waiting; the power kind lists docker and kind in motion, a line each linking to its feature page',
    ['Heroes', 'DevkubeSpot', 'PowerSpot', 'DeliveriesSpot', 'MREventsSpot'],
  ),
  hero('Long title line', 'a long nick, work dot, state, slots, two icon buttons and ⋯ at 430'),
  hero('Long state', 'a long state cut to one line with its tip, the title and two icon buttons kept at 430'),
  hero('Long act line', 'an act line of many #IDs and a wait on you'),
  hero('Long spots', 'spots and says with long text, cut where they must'),
  hero('Helper tiles', 'crew as critter heads, by the fixture: nobody, long names, a failing and an asking helper'),
]

export type Shape = 'box' | 'dot' | 'bar' | 'ring' | 'stripes'

export type Keyframe = {
  name: string
  note: string
  shape: Shape
  timing: string // the `animation` value after the name
  origin?: string
}

const bot = (name: string, note: string, timing: string): Keyframe => ({
  name: 'bot-' + name,
  note,
  shape: 'box',
  timing,
})

const lead = (name: string, note: string, timing: string): Keyframe => ({
  ...bot(name, note, timing),
  name: 'lead-' + name,
})

// Every `@keyframes` of index.css; the test fails for one missing here.
export const KEYFRAMES: Keyframe[] = [
  { name: 'pulse', note: 'a running row’s one pulse', shape: 'dot', timing: '1.8s infinite' },
  { name: 'shimmer', note: 'a skeleton while loading', shape: 'bar', timing: '1.4s infinite' },
  { name: 'armed-run', note: 'the stripes of an armed control', shape: 'stripes', timing: '.8s linear infinite' },
  { name: 'board-idle', note: 'the mini board’s idle border blink', shape: 'ring', timing: '10s steps(1) infinite' },
  { name: 'deputy-rock', note: 'the deputy’s hat while it judges', shape: 'box', timing: '1.8s ease-in-out infinite' },
  { name: 'deputy-due', note: 'the time left before the deputy takes a question', shape: 'ring', timing: '60s linear' },
  { name: 'pop', note: 'tips and menus entrance', shape: 'box', timing: '.12s ease-out' },
  { name: 'enter', note: 'a page entering', shape: 'box', timing: '.18s ease-out' },
  { name: 'expand', note: 'an expanded block opening', shape: 'box', timing: '.18s cubic-bezier(.2,.8,.2,1)' },
  { name: 'lit', note: 'the flash of a desk’s pane that takes the keys', shape: 'box', timing: '.3s ease-out' },
  { name: 'lit-in', note: 'the flash of a page block that takes the focus', shape: 'box', timing: '.3s ease-out' },
  { name: 'nudge', note: 'a row or block at an edge giving way to the key', shape: 'box', timing: '.15s ease-out' },
  { name: 'brighten', note: 'the flash and the nudge with reduced motion', shape: 'box', timing: '.3s ease-out' },
  {
    name: 'cursor',
    note: 'a blinking terminal cursor',
    shape: 'bar',
    timing: '1s steps(1) infinite',
  },
  {
    name: 'widen-glint',
    note: 'the narrow screen’s meter glint',
    shape: 'bar',
    timing: '1.8s linear infinite',
  },
  {
    name: 'ring-out',
    note: 'a ring leaving a waiting mark',
    shape: 'ring',
    timing: '1.4s ease-out infinite',
  },
  {
    name: 'hand-wiggle',
    note: 'a wiggling hand',
    shape: 'box',
    timing: '.6s ease-in-out infinite alternate',
  },
  {
    name: 'flag-wave',
    note: 'a waving flag',
    shape: 'box',
    timing: '.8s ease-in-out infinite alternate',
    origin: '10% 100%',
  },
  {
    name: 'tap',
    note: 'critter busy: paws on the keys',
    shape: 'box',
    timing: '.3s steps(2) infinite',
  },
  {
    name: 'wag',
    note: 'critter tail',
    shape: 'box',
    timing: '.45s ease-in-out infinite alternate',
    origin: '0% 100%',
  },
  { name: 'blink', note: 'critter eyes', shape: 'box', timing: '3.2s infinite' },
  { name: 'glow', note: 'critter busy: screen', shape: 'box', timing: '1.1s steps(3) infinite' },
  {
    name: 'face-glow',
    note: 'critter busy: face in the screen light',
    shape: 'box',
    timing: '1.1s steps(3) infinite',
  },
  { name: 'bob', note: 'critter busy: body', shape: 'box', timing: '.6s steps(2) infinite' },
  {
    name: 'breathe',
    note: 'critter idle: breathing',
    shape: 'box',
    timing: '3s ease-in-out infinite',
  },
  {
    name: 'tilt',
    note: 'critter asks and winding: body',
    shape: 'box',
    timing: '.9s ease-in-out infinite alternate',
  },
  bot('bit', 'patrol robot work: a bit rises off the panel', '1.8s ease-out infinite'),
  bot('light', 'patrol robot work: the panel lights run', '1.2s steps(1) infinite'),
  bot('pulse', 'patrol robot: antenna, dots and lights pulse', '.9s steps(2) infinite'),
  bot('charge', 'patrol robot done: the first light on the pad', '2.4s steps(1) infinite'),
  bot('charge-2', 'patrol robot done: the second light fills', '2.4s steps(1) infinite'),
  bot('charge-3', 'patrol robot done: the third light fills', '2.4s steps(1) infinite'),
  bot('off', 'patrol robot stopping: the lights go out', '2.4s steps(1) infinite'),
  bot('spark', 'patrol robot fail: sparks off the antenna', '.9s steps(1) infinite'),
  bot('breathe', 'live patrol robot: breathing', '3.4s ease-in-out infinite'),
  bot('hop', 'live patrol robot: a click hops it', '.5s ease-out'),
  bot('flash', 'live patrol robot: the antenna flashes on a click', '.5s ease-out'),
  bot('burst', 'live patrol robot work: the bits burst on a click', '.5s ease-out'),
  bot('shake', 'live patrol robot stale: it shakes its head on a click', '.5s ease-in-out'),
  bot('wave', 'live patrol robot asks you: the raised arm waves on a click', '.5s ease-in-out'),
  bot('wake', 'a dark patrol robot glimmers on a click', '.6s ease-in-out'),
  bot('jitter', 'live patrol robot fail: it jitters on a click', '.5s steps(6)'),
  bot('blink-once', 'patrol robot head: the eyes blink on hover', '.3s ease-in-out'),
  bot('hover-wave', 'patrol robot: the arm waves on hover', '.8s ease-in-out'),
  lead('chip', "area work: the broom's dust flies off", '.9s ease-out infinite'),
  lead('clod', 'steward work: clods of dirt arc out of the hole', '.9s linear infinite'),
  lead(
    'plunge',
    'steward work: the big drill and the paws on it shake down into the ground',
    '.18s ease-in-out infinite alternate',
  ),
  lead('bit', 'steward work: the auger turns', '.3s linear infinite'),
  lead('smoke', 'steward fail: smoke rises off the toppled drill', '1.8s ease-out infinite'),
  lead('swing', 'area work: the broom and the brush swing', '.6s ease-in-out infinite alternate'),
  lead('steer', 'foreman work: the helm turns with the paws on it', '2.4s ease-in-out infinite alternate'),
  lead('waves', 'foreman work: the bow waves roll outwards', '.9s linear infinite'),
  lead('splash', 'foreman work: the splashes fly up', '.9s ease-out infinite'),
  lead('yank', 'foreman click at work: one sharp turn of the helm', '.5s ease-in-out'),
  lead('scan', 'inspector work: the scan line sweeps', '1.6s ease-in-out infinite alternate'),
  lead('look', 'inspector work: the pupils wander', '2.4s ease-in-out infinite'),
  lead(
    'unfold',
    'area and architect work: the map, the sheets and the blueprint unfold',
    '1.6s ease-in-out infinite alternate',
  ),
  lead('sweep', 'area work: the binoculars and the loupe sweep', '1.8s ease-in-out infinite alternate'),
  lead('slide', 'area work: the abacus beads slide', '1.2s ease-in-out infinite alternate'),
  lead('glint', 'area work: glints and paint dabs flash', '1.2s ease-in-out infinite'),
  lead('flicker', 'area work: the torch flickers', '.4s ease-in-out infinite alternate'),
  lead('sparkle', 'a leader done: the sparkle turns', '1.6s ease-in-out infinite'),
  lead('drop', 'a leader fail: the sweat drop falls', '1.4s ease-in infinite'),
  lead('point', 'a leader you: the cue under it bobs', '.5s ease-in-out infinite alternate'),
  lead('spin', 'foreman fail: the wheel spins under the paws', '.6s linear infinite'),
  lead('key', 'writer work: the keys and the chat dots blink', '.5s ease-in-out infinite'),
  lead('lens', 'reviewer work: the magnifier sweeps with the paws on it', '1.8s ease-in-out infinite alternate'),
  lead('signal', 'rollout work: the signal arcs fade out', '1s ease-out infinite'),
  lead(
    'sway',
    'scout and editor work: the lantern and the pencil sway in the paws',
    '1.6s ease-in-out infinite alternate',
  ),
  lead('glow', 'scout work: the lantern light pulses', '1.6s ease-in-out infinite alternate'),
  lead('stamp', 'user work: the stamp beats with the paw on its knob', '.9s ease-in infinite'),
  lead('pull', 'lead work: the strip runs out and back between the paws', '1.4s ease-in-out infinite alternate'),
  lead('sniff', 'review work: the lens dips and rises', '1.1s ease-in-out infinite'),
  lead('wiggle', 'review work: the deerstalker flaps wiggle', '.5s ease-in-out infinite alternate'),
  lead('swoop', 'tester work: the net swoops', '1.6s ease-in-out infinite alternate'),
  lead('scurry', 'tester work: the beetle scurries in the net', '.45s ease-in-out infinite alternate'),
  lead(
    'write',
    'sage, editor and kitten work: the ink, the pencil trail and the thread write out',
    '1.2s ease-in-out infinite alternate',
  ),
  lead('hat-sway', 'sage work: the wizard hat tip sways', '2s ease-in-out infinite alternate'),
  lead('zoom', 'reviewer work: the lens swells and shrinks', '1.8s ease-in-out infinite alternate'),
  lead(
    'gleam',
    'sage done, coder work and planner work: the spectacles, the cups and the badge gleam',
    '1.6s ease-in-out infinite',
  ),
  lead('raise', 'scout click at work: the lantern lifts', '.5s ease-out'),
  lead('flare', 'scout click at work: the light flares', '.5s ease-out'),
  lead('zoom-in', 'reviewer click at work: the lens zooms in', '.5s ease-out'),
  lead('dip', 'review click at work: the lens drops', '.5s ease-in-out'),
  lead('snap', 'lead and architect click at work: the strip and the blueprint snap out to full length', '.4s ease-out'),
  lead('swat', 'tester click at work: the net swats down', '.5s ease-in'),
  lead('thump', 'user click at work: the stamp thumps twice', '.6s ease-in-out'),
  lead('roll-out', 'sage click at work: the scroll rolls out in full', '.6s ease-out'),
  lead('flourish', 'click on a cheering critter: the prop and hat flourish', '.6s ease-out'),
  lead('shiver', 'click on a slumped critter: the prop and hat shiver', '.5s ease-in-out'),
  lead('nudge', 'click on a sleeping critter: the prop and hat nudge', '.5s ease-out'),
  lead('imprint', 'user work: the imprint shows after the beat', '.9s steps(1) infinite'),
  lead('steam', 'user work: the coffee steam rises', '1.6s ease-in-out infinite'),
  lead('roll', 'kitten work: the yarn rolls', '1.4s ease-in-out infinite alternate'),
  lead('scroll', 'coder work: the code lines scroll up the screen', '1s steps(4) infinite'),
  lead('note', 'worker work: the music notes rise off the headphones', '1.6s ease-out infinite'),
  lead('tick', 'planner work: the checklist ticks appear one by one', '2.4s infinite'),
  lead('cross', 'mouse work: the pointer crosses the screen and clicks', '1.6s ease-in-out infinite'),
  lead(
    'bounce',
    'writer work: the headphones, the visor and the blueprint bounce',
    '.5s ease-in-out infinite alternate',
  ),
  lead('pop', 'chat work: the speech bubble pops', '1.2s ease-in-out infinite alternate'),
  lead('flip', 'editor click at work: the pencil flips', '.5s ease-in-out'),
  lead('slam', 'coder click at work: both paws slam the keys', '.4s ease-out'),
  lead('flash', 'coder click at work: the screen flashes', '.4s ease-out'),
  lead('tip', 'planner click at work: the captain cap tips', '.5s ease-out'),
  lead('jolt', 'worker click at work: the headphone cups jolt', '.5s ease-out'),
  lead('squawk', 'chat click at work: the bubble swells', '.5s ease-out'),
  lead('dblclick', 'mouse click at work: the pointer double-clicks', '.5s ease-out'),
  lead('hop', 'kitten click at work: the yarn hops', '.5s ease-out'),
  lead('bonk', 'steward click: the drill bonks its hat', '.5s ease-in-out'),
  lead('hat-jump', 'steward click: the hat jumps', '.5s ease-out .15s'),
  lead('toss', 'foreman click: the cap is tossed', '.6s cubic-bezier(.3, .7, .4, 1)'),
  lead('hue', 'inspector click: the colour cycles', '.6s linear'),
  lead('flick', 'inspector click: the tongue flicks', '.5s ease-out'),
  lead('splat', 'designer click at work: the dabs splat', '.5s ease-out'),
  lead('bash', 'badger click at work: the shield bashes', '.5s ease-in'),
  lead('swish', 'squirrel click at work: the broom swishes wide', '.6s ease-in-out'),
  lead('twist', 'monkey click at work: the key twists', '.5s ease-in-out'),
  lead('rattle', 'lemur click at work: the beads rattle across', '.5s ease-in-out'),
  lead('stampok', 'pipeline click at work: every check stamps at once', '.5s ease-out'),
  lead('burst', 'rollout click at work: the signal arcs burst', '.5s ease-out'),
  lead('check', 'pipeline work: the checks appear one by one', '2.4s infinite'),
  lead('march', 'tortoise work: the route marches along the map', '.8s linear infinite'),
  lead('scanbar', 'patrol work: the scan bar runs across its screens', '.9s ease-in-out infinite alternate'),
  lead('print', 'shell click at work: the caret prints a line', '.5s ease-out'),
  lead('seal', 'deputy verdict: the seal lands on the parchment', '.6s ease-in'),
  lead('ember', 'deputy rework: the parchment burns', '.7s ease-in-out infinite alternate'),
  lead('aura', 'deputy at level 3: the medallion glows', '1.8s ease-in-out infinite alternate'),
  {
    name: 'mark-pop',
    note: 'a nav mark blinks within its own size on a success or a failure',
    shape: 'dot',
    timing: '.9s ease-out',
  },
  {
    name: 'sway',
    note: 'critter busy: beard',
    shape: 'box',
    timing: '2.2s ease-in-out infinite alternate',
  },
  {
    name: 'hop',
    note: 'critter asks: the bang',
    shape: 'box',
    timing: '.55s ease-in-out infinite alternate',
  },
  {
    name: 'chip-pulse',
    note: 'a lit chip of the features scheme glows',
    shape: 'box',
    timing: '1s ease-in-out infinite',
  },
  { name: 'zzz', note: 'critter idle: sleeping', shape: 'box', timing: '2.8s ease-in infinite' },
  {
    name: 'critter-wave',
    note: 'a clickable awake critter waves on hover; a sleeping one half-opens one eye, with no motion',
    shape: 'box',
    timing: '.8s ease-in-out',
  },
  { name: 'critter-perk', note: 'an awake critter perks up on hover', shape: 'box', timing: '.8s ease-out' },
  {
    name: 'mechanic-phase',
    note: 'the mechanic scene: a prop shows for a quarter of the cycle',
    shape: 'box',
    timing: '8s linear infinite',
  },
  {
    name: 'mechanic-head',
    note: 'the mechanic scene: the head bobs and tilts',
    shape: 'box',
    timing: '8s ease-in-out infinite',
  },
  {
    name: 'packet-x',
    note: 'the scene’s packet flies along X',
    shape: 'dot',
    timing: '1.2s ease-in infinite backwards',
  },
  {
    name: 'packet-y',
    note: 'the scene’s packet flies along Y and fades in and out',
    shape: 'dot',
    timing: '1.2s ease-out infinite backwards',
  },
  { name: 'away-steam', note: 'an away mug’s steam', shape: 'bar', timing: '2.4s ease-out infinite' },
  { name: 'away-pin', note: 'a sticker pinned to the board', shape: 'box', timing: '.25s ease-out' },
  {
    name: 'away-fall',
    note: 'the board’s stickers falling off',
    shape: 'box',
    timing: '.8s ease-in forwards',
  },
  {
    name: 'hero-glow-breathe',
    note: 'the hero’s light while working',
    shape: 'dot',
    timing: '3.2s ease-in-out infinite',
  },
  {
    name: 'hero-glow-pulse',
    note: 'the hero’s light while it asks you',
    shape: 'dot',
    timing: '1.6s ease-in-out infinite',
  },
  {
    name: 'hero-glow-flicker',
    note: 'the hero’s light while not responding',
    shape: 'dot',
    timing: '5s linear infinite',
  },
]

export const FIXTURES = ['default', 'long', 'failing', 'waiting', 'empty', 'loading'] as const
export type Fixture = (typeof FIXTURES)[number]

// `wide` is one column; the others draw the 430px column alone or after a wide one.
export const MODES = ['wide', 'sidebar', 'wide+sidebar'] as const
export type Mode = (typeof MODES)[number]

const THEME_VALUES: ThemeFilter[] = ['dark', 'light']
const MOTION_VALUES: MotionFilter[] = ['on', 'off']

type KitState = { item?: string; mode: Mode; fixture: Fixture; theme: ThemeFilter; motion: MotionFilter }

export const SECTIONS = [
  ['foundations', 'Foundations'],
  ['components', 'Components'],
] as const
type SectionId = (typeof SECTIONS)[number][0]

type Filter = 'motion' | 'fixture'

export type GroupInfo = {
  id: GroupId
  section: SectionId
  slug: string
  title: string
  icon: LucideIcon
  names: () => Named[]
  filters: Filter[]
  // Drawn only in the sidebar: a wide tab has none of it.
  sidebar?: boolean
  // The tree's heading the group nests under.
  parent?: string
}

const sectionItems =
  (...ids: string[]) =>
  () =>
    CONTROL_SECTIONS.filter(s => ids.includes(s.id)).flatMap(s => s.items)
const heroItems =
  (...names: string[]) =>
  () =>
    names.flatMap(n => HERO_ITEMS.filter(i => i.name === n))

// The Hero pages: each a group of hero items, nested under Hero in the tree.
export const HERO_PAGES: [string, string, string[]][] = [
  [
    'states',
    'States',
    [
      'Off',
      'Away',
      'Idle',
      'Working',
      'Waiting',
      'Asks you',
      'Finishing',
      'Stopping',
      'Not responding',
      'Patrol',
      'Live heroes',
      'Light',
    ],
  ],
  ['critter', 'Critter', ['Cast', 'Home zone']],
  ['layout', 'Layout', ['Fixed scene', 'Patrol grid', 'Mini strip']],
  ['spots', 'Spots', ['Spot kinds']],
  ['acts', 'Acts', ['Patrol acts', 'Steward acts', 'View acts', 'Reactions', 'Events']],
  ['long', 'Long text', ['Long title line', 'Long state', 'Long act line', 'Long spots']],
]
export const CREW_NAMES = ['Helper tiles']

type SplitPage = { id: string; title: string; names: () => Named[] }

const sectionPage = (parent: string, id: string): SplitPage => ({
  id: parent + '-' + id,
  title: CONTROL_SECTIONS.find(s => s.id === id)?.title ?? id,
  names: sectionItems(id),
})

// The long groups, each split into pages nested under its heading; the old one-page slug names `slug`.
export const SPLIT_PAGES: {
  slug: string
  title: string
  icon: LucideIcon
  filters: Filter[]
  pages: SplitPage[]
}[] = [
  {
    slug: 'controls',
    title: 'Controls',
    icon: RectangleEllipsis,
    filters: ['motion', 'fixture'],
    pages: [sectionPage('controls', 'actions'), sectionPage('controls', 'hints')],
  },
  {
    slug: 'blocks',
    title: 'Blocks',
    icon: LayoutPanelTop,
    filters: ['motion', 'fixture'],
    pages: [sectionPage('blocks', 'containers'), sectionPage('blocks', 'documents')],
  },
  {
    slug: 'patrol',
    title: 'Patrol blocks',
    icon: Bot,
    filters: ['motion', 'fixture'],
    pages: ['widgets', 'bodies', 'areas', 'repos', 'instructions-blocks', 'pins'].map(id => sectionPage('patrol', id)),
  },
  {
    slug: 'leaders',
    title: 'Leader blocks',
    icon: Columns3,
    filters: ['motion', 'fixture'],
    pages: ['shared', 'issues', 'foreman', 'reviews'].map(id => sectionPage('leaders', id)),
  },
  {
    slug: 'task',
    title: 'Task blocks',
    icon: ClipboardList,
    filters: ['motion', 'fixture'],
    pages: ['scene', 'parts', 'lists'].map(id => sectionPage('task', id)),
  },
]

const group = (
  section: SectionId,
  slug: string,
  title: string,
  icon: LucideIcon,
  names: () => Named[],
  filters: Filter[] = [],
): GroupInfo => ({ id: slug, section, slug, title, icon, names, filters })

const splitGroups = (slug: string): GroupInfo[] =>
  SPLIT_PAGES.filter(s => s.slug === slug).flatMap(s =>
    s.pages.map(p => ({ ...group('components', p.id, p.title, s.icon, p.names, s.filters), parent: s.title })),
  )

export const GROUPS: GroupInfo[] = [
  group('foundations', 'colours', 'Colours', Palette, () => [...SURFACES, ...TONES]),
  group('foundations', 'type', 'Type', Type, () => TYPES),
  group('foundations', 'motion', 'Motion', Activity, () => KEYFRAMES, ['motion']),
  ...splitGroups('controls'),
  group('components', 'marks', 'Marks', CircleDot, sectionItems('marks'), ['motion', 'fixture']),
  group('components', 'rows', 'Rows', Rows3, () => ROW_ITEMS, ['motion', 'fixture']),
  ...splitGroups('blocks'),
  ...splitGroups('leaders'),
  ...splitGroups('task'),
  ...HERO_PAGES.map(([slug, title, names]) => ({
    ...group('components', 'hero-' + slug, title, Clapperboard, heroItems(...names), ['motion']),
    parent: 'Hero',
    sidebar: true,
  })),

  group('components', 'crew', 'Crew', Users, heroItems(...CREW_NAMES), ['motion', 'fixture']),
  ...splitGroups('patrol'),
  group('components', 'team', 'Team blocks', Contact, sectionItems('team-blocks'), ['motion', 'fixture']),
]

export const KIT_ITEMS = GROUPS.reduce((n, g) => n + g.names().length, 0)

// The page of a split group holding `item`, else its first.
function splitAt(slug?: string, item?: string): GroupInfo | undefined {
  const s = SPLIT_PAGES.find(p => p.slug === slug)
  const page = s?.pages.find(p => item && p.names().some(n => n.name === item)) ?? s?.pages[0]
  return GROUPS.find(g => g.id === page?.id)
}

// The group a kit route names: `[section, slug]`, a section alone (its first group) or an old one-part group id; a split group's old name gives the page with `item`.
function groupAt(section?: string, slug?: string, item?: string): GroupInfo | undefined {
  if (slug === undefined && section && !(section in LEGACY)) return GROUPS.find(g => g.section === section)
  const old = slug === undefined && section ? LEGACY[section] : undefined
  const moved = slug === 'scene' || slug === 'hero' ? 'hero-states' : slug
  const split = splitAt(old ?? (section === 'components' ? moved : undefined), item)
  if (split) return split
  const id = old ?? moved
  return GROUPS.find(g => g.id === id && (old !== undefined || g.section === section))
}

export const groupOf = (section?: string, slug?: string, item?: string): GroupInfo =>
  groupAt(section, slug, item) ?? GROUPS[0]

export const groupRoute = (g: GroupInfo) => pageRoute(KIT_PAGE, g.section, g.slug)

export const itemNames = (id: GroupId): string[] => (GROUPS.find(g => g.id === id)?.names() ?? []).map(i => i.name)

const slug = (s: string) =>
  s
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-|-$/g, '')

export const itemId = (group: GroupId, name: string) => `kit-${group}-${slug(name)}`

const oneOf = <T extends string>(list: readonly T[], v: string | null, fallback: T): T =>
  list.find(x => x === v) ?? fallback

// The kit's view from the URL's query; a missing or unknown value falls back. A hand-written `+` in a mode decodes as a space.
export function kitState(q: URLSearchParams, group: GroupId): KitState {
  const item = q.get('item') ?? ''
  return {
    item: itemNames(group).includes(item) ? item : undefined,
    mode: oneOf(MODES, q.get('mode')?.replace(' ', '+') ?? null, 'wide'),
    fixture: oneOf(FIXTURES, q.get('fixture'), 'default'),
    theme: oneOf(THEME_VALUES, q.get('theme'), 'dark'),
    motion: oneOf(MOTION_VALUES, q.get('motion'), 'on'),
  }
}
