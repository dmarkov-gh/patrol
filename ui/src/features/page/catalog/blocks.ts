import type { Section } from './types'

export const BLOCKS: Section[] = [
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
        note: 'a part’s StageTrack row, and a row per part; the step card of a done, a current and a skipped step',
        covers: ['ToolMark', 'StepCard'],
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
        note: 'a review’s page: the shared head (crumbs, ref, run toggle, Open MR and ⋯; the whole title; chips; the stage track with totals; the links line), the hero without a title line in Lookout, pick, findings, activity, then the Banter with the MR description, Summary, Posted and Verdict blocks; the skeleton while it loads; its chat: none, open, Close armed, Chat inert while a step runs; the pick with What to look at again, Review again and Post nothing, and with Post nothing alone; a waiting review with a stored decision: its reason and age as the hero’s act line, cut to one line with the full reason on hover',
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
        note: 'the task in Lookout: each tab, a part’s route, the skeleton while it loads, the error line',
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
        note: 'one chain per part with its worktree, MR, release and rollouts and their actions; no part chains; a done part; a part’s own Chain; a part closed on the Board, without its rollout taps; none',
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
          'KeyCue',
          'DeskMenu',
          'DeskCard',
          'DeskDialog',
          'DeskFeedPane',
          'FadeBox',
        ],
      },
      {
        name: 'TaskLists · TaskListsWide',
        note: 'the Tasks lists in Lookout and Bridge: research, one Jira block of in progress and the Jira groups, not linked; the filter; each Bridge card in grid and full mode',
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
        note: 'the Events page: the journal Timeline under the family tabs, the Agent menu and the Item or task field; Lookout’s bar drops that field; a fixed journal draws without polling',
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
      { name: 'ConfigModeToggle', note: 'all settings or the set ones only' },
      {
        name: 'SettingRows',
        note: 'the settings of one feature, in Bridge a row of cells and in Lookout a stack: value, default and three signs; switches, choices, one not chosen, a change that asks with its warning, a live key and its field, a yes/no key as a switch, a key of the file, one that waits for reload beside its value in effect, the YAML of what the file sets without a form, an empty value, folded entries, links, profiles, granted capabilities, the theme; loading and error',
        covers: ['FeatureSettings', 'SettingsHead'],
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
        note: 'Patrol’s pages: the repos, one repo, the settings, the instructions',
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
