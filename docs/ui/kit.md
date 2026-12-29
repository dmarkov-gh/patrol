Owner: designer; generated from ui/src/features/page/catalog/ by `npm --prefix ui run test -- src/features/page/kit-doc.test.ts -u`, never edited by hand.

# UI kit

## Foundations · Colours

- --bg: page
- --panel: cards, sidebar
- --raised: inputs, code, tiles
- --hover: row hover, chips
- --line: separators
- --fg: body text
- --mute: meta, 4.5:1 on panel
- --faint: timestamps
- work: running
- you: waits for the user
- fail: failed or destructive
- done: succeeded
- claude: Claude's own, review should
- team: department chips
- idle: parked, paused, closed
- accent: links, keys, selection

## Foundations · Type

- body: 13px
- page title: PageHead
- row title: 13px font-medium, two-line clamp
- meta: 11.5px mute, joined by " · "
- timestamp: 11px faint; ages read 5m, 3h, 2d
- section title: every small uppercase label
- mono: keys, ids, repos, refs
- state word: a state, never a verb

## Foundations · Motion

- pulse: a running row’s one pulse
- shimmer: a skeleton while loading
- armed-run: the stripes of an armed control
- board-idle: the mini board’s idle border blink
- deputy-rock: the deputy’s hat while it judges
- deputy-due: the time left before the deputy takes a question
- pop: tips and menus entrance
- enter: a page entering
- expand: an expanded block opening
- lit: the flash of a desk’s pane that takes the keys
- lit-in: the flash of a page block that takes the focus
- nudge: a row or block at an edge giving way to the key
- brighten: the flash with reduced motion
- refused-enter: the element Enter was refused on
- refused-space: the bottom edge a refused Space paints
- refused-key: the shake of another refused key
- cursor: a blinking terminal cursor
- widen-glint: the narrow screen’s meter glint
- ring-out: a ring leaving a waiting mark
- hand-wiggle: a wiggling hand
- flag-wave: a waving flag
- tap: critter busy: paws on the keys
- wag: critter tail
- blink: critter eyes
- glow: critter busy: screen
- face-glow: critter busy: face in the screen light
- bob: critter busy: body
- breathe: critter idle: breathing
- tilt: critter asks and winding: body
- bot-bit: patrol robot work: a bit rises off the panel
- bot-light: patrol robot work: the panel lights run
- bot-pulse: patrol robot: antenna, dots and lights pulse
- bot-charge: patrol robot done: the first light on the pad
- bot-charge-2: patrol robot done: the second light fills
- bot-charge-3: patrol robot done: the third light fills
- bot-off: patrol robot stopping: the lights go out
- bot-spark: patrol robot fail: sparks off the antenna
- bot-breathe: live patrol robot: breathing
- bot-hop: live patrol robot: a click hops it
- bot-flash: live patrol robot: the antenna flashes on a click
- bot-burst: live patrol robot work: the bits burst on a click
- bot-shake: live patrol robot stale: it shakes its head on a click
- bot-wave: live patrol robot asks you: the raised arm waves on a click
- bot-wake: a dark patrol robot glimmers on a click
- bot-jitter: live patrol robot fail: it jitters on a click
- bot-blink-once: patrol robot head: the eyes blink on hover
- bot-hover-wave: patrol robot: the arm waves on hover
- lead-chip: area work: the broom's dust flies off
- lead-clod: steward work: clods of dirt arc out of the hole
- lead-plunge: steward work: the big drill and the paws on it shake down into the ground
- lead-bit: steward work: the auger turns
- lead-smoke: steward fail: smoke rises off the toppled drill
- lead-swing: area work: the broom and the brush swing
- lead-steer: foreman work: the helm turns with the paws on it
- lead-waves: foreman work: the bow waves roll outwards
- lead-splash: foreman work: the splashes fly up
- lead-yank: foreman click at work: one sharp turn of the helm
- lead-scan: inspector work: the scan line sweeps
- lead-look: inspector work: the pupils wander
- lead-unfold: area and architect work: the map, the sheets and the blueprint unfold
- lead-sweep: area work: the binoculars and the loupe sweep
- lead-slide: area work: the abacus beads slide
- lead-glint: area work: glints and paint dabs flash
- lead-flicker: area work: the torch flickers
- lead-sparkle: a leader done: the sparkle turns
- lead-drop: a leader fail: the sweat drop falls
- lead-point: a leader you: the cue under it bobs
- lead-spin: foreman fail: the wheel spins under the paws
- lead-key: writer work: the keys and the chat dots blink
- lead-lens: reviewer work: the magnifier sweeps with the paws on it
- lead-signal: rollout work: the signal arcs fade out
- lead-sway: scout and editor work: the lantern and the pencil sway in the paws
- lead-glow: scout work: the lantern light pulses
- lead-stamp: user work: the stamp beats with the paw on its knob
- lead-pull: lead work: the strip runs out and back between the paws
- lead-sniff: review work: the lens dips and rises
- lead-wiggle: review work: the deerstalker flaps wiggle
- lead-swoop: tester work: the net swoops
- lead-scurry: tester work: the beetle scurries in the net
- lead-write: sage, editor and kitten work: the ink, the pencil trail and the thread write out
- lead-hat-sway: sage work: the wizard hat tip sways
- lead-zoom: reviewer work: the lens swells and shrinks
- lead-gleam: sage done, coder work and planner work: the spectacles, the cups and the badge gleam
- lead-raise: scout click at work: the lantern lifts
- lead-flare: scout click at work: the light flares
- lead-zoom-in: reviewer click at work: the lens zooms in
- lead-dip: review click at work: the lens drops
- lead-snap: lead and architect click at work: the strip and the blueprint snap out to full length
- lead-swat: tester click at work: the net swats down
- lead-thump: user click at work: the stamp thumps twice
- lead-roll-out: sage click at work: the scroll rolls out in full
- lead-flourish: click on a cheering critter: the prop and hat flourish
- lead-shiver: click on a slumped critter: the prop and hat shiver
- lead-nudge: click on a sleeping critter: the prop and hat nudge
- lead-imprint: user work: the imprint shows after the beat
- lead-steam: user work: the coffee steam rises
- lead-roll: kitten work: the yarn rolls
- lead-scroll: coder work: the code lines scroll up the screen
- lead-note: worker work: the music notes rise off the headphones
- lead-tick: planner work: the checklist ticks appear one by one
- lead-cross: mouse work: the pointer crosses the screen and clicks
- lead-bounce: writer work: the headphones, the visor and the blueprint bounce
- lead-pop: chat work: the speech bubble pops
- lead-flip: editor click at work: the pencil flips
- lead-slam: coder click at work: both paws slam the keys
- lead-flash: coder click at work: the screen flashes
- lead-tip: planner click at work: the captain cap tips
- lead-jolt: worker click at work: the headphone cups jolt
- lead-squawk: chat click at work: the bubble swells
- lead-dblclick: mouse click at work: the pointer double-clicks
- lead-hop: kitten click at work: the yarn hops
- lead-bonk: steward click: the drill bonks its hat
- lead-hat-jump: steward click: the hat jumps
- lead-toss: foreman click: the cap is tossed
- lead-hue: inspector click: the colour cycles
- lead-flick: inspector click: the tongue flicks
- lead-splat: designer click at work: the dabs splat
- lead-bash: badger click at work: the shield bashes
- lead-swish: squirrel click at work: the broom swishes wide
- lead-twist: monkey click at work: the key twists
- lead-rattle: lemur click at work: the beads rattle across
- lead-stampok: pipeline click at work: every check stamps at once
- lead-burst: rollout click at work: the signal arcs burst
- lead-check: pipeline work: the checks appear one by one
- lead-march: tortoise work: the route marches along the map
- lead-scanbar: patrol work: the scan bar runs across its screens
- lead-print: shell click at work: the caret prints a line
- lead-seal: deputy verdict: the seal lands on the parchment
- lead-ember: deputy rework: the parchment burns
- lead-aura: deputy at level 3: the medallion glows
- mark-pop: a nav mark blinks within its own size on a success or a failure
- sway: critter busy: beard
- hop: critter asks: the bang
- chip-pulse: a lit chip of the features scheme glows
- zzz: critter idle: sleeping
- critter-wave: a clickable awake critter waves on hover; a sleeping one half-opens one eye, with no motion
- critter-perk: an awake critter perks up on hover
- mechanic-phase: the mechanic scene: a prop shows for a quarter of the cycle
- mechanic-head: the mechanic scene: the head bobs and tilts
- packet-x: the scene’s packet flies along X
- packet-y: the scene’s packet flies along Y and fades in and out
- away-steam: an away mug’s steam
- away-pin: a sticker pinned to the board
- away-fall: the board’s stickers falling off
- hero-glow-breathe: the hero’s light while working
- hero-glow-pulse: the hero’s light while it asks you
- hero-glow-flicker: the hero’s light while not responding

## Components · Actions

- Cmd: sm h-7 · md h-8 · one box in every phase; a failed command’s reason shows as a CommandErrors alert
- Cmd · solid: one solid primary per row at most
- Cmd · tone you: the second press keeps the action’s tone; untoned: you when safe, else fail
- Cmd · frozen step: a held item or part: a Frozen line with the step it waits to start, text only; its task or item has the run control
- Cmd · run control: an issue’s, review’s or task’s run as one icon, ■ while it runs and ▶ while held; a click opens Stop or Start and Auto (∞, the intake decides) over it, Esc and a click outside close it
- Menu: the more-menu; Ellipsis only here; Actions draws the buttons of one action list and a ⋯ that lists them first
- ModeToggle: a view switch, one icon per mode
- TabStrip: a detail page’s one-line tab strip: label, count, tone; fades only on the hiding edge; arrows, Home, End
- Switch: an on/off setting: label, then the track; accent while on
- OpenBtn: an external link as an icon button; its row stays on the page
- OpenLivePage: an issue’s live page: a link in a new tab while it is up, a start while it is down or failed, busy while it starts, its reason in the tip; an icon alone in the Bridge record; none without a live page, on a phone or in the read-only view

## Components · Hints and inputs

- Tip: the page layer for every title
- Composer: a note with files; ⌘↵ sends; locked it shows the reason
- PlannerQuestion: the planner’s question: a Cmd per option, the answer field on its own line, Send and the planner state below; Write… in the menu; every control inert with the reason while the research chat is open; the desk’s question menu (DeskMenu with a body: the whole question over its options by letter) and Lookout’s AskSheet open on a click
- CommandBlock: a command to run: one raised mono block holding the cd and the command in the configured shell, wrapping, with a Copy button that writes exactly that text
- Blocks: a message body as its blocks: text as markdown, refs as links, facts as key/value, commands with Copy, the meta footer on one line, its text cut from the tail, with the files as one +N files chip and a popover; QuestionAnswer is a question’s options and its text field, a reply option and Send inert until text is typed
- AgentAsk: an agent’s ask: CommandBlock, then Done, Refuse and the AskReply field below them everywhere, the menu included; an issue’s ask shows #id and its step above the same block; your open approval takes one field over outline Approve, Rework and Wontfix, the last two inert while it is empty; a decision takes a button per option, the agent’s pick marked with a word, then Refuse and the field, with no Done; an ask about the page shows its URL as a link or its shots as thumbnails above the command
- AskReply: the one-line reply field of an ask: Send and Enter post `area-ask ID reply`, the draft lives in localStorage and clears after a send, clicks and keys stay inside a menu row; a decision’s option buttons stand above it, a long label over several lines, and typed text goes along with the option pressed; near 8000 characters a count shows, and past it the buttons that post the text are inert
- ChatLaunch: the one way to start a chat: a minimal button whose popover has segmented Mode and Browser, two Model and Effort selects (segments in Bridge), a segmented Conversation choice when an old conversation exists (Continue at every open, Fresh opens a new one), a Starts with block (model with its floor and ceiling, a Fresh start line without an old conversation, MCP, skills in full, context files) and a Cancel / Start footer; ChatLaunchPanel is that body on its own, drawn in place of the button with `inline`, as in New chat; Segments is one choice of a few, FormKeys the keys of a form in Bridge with the line under it that names them
- ChatOpen: a task’s research chat: a ChatLaunch with a browser choice, inert while the planner runs; Focus and Close while open
- CostChip: a head’s usage as one chip of tokens and minutes; hover, click or Enter opens a panel of labelled values with a hint each: tokens, active time, rounds, asks with their wait (an open ask’s still grows), expert calls; none without usage
- OutcomeToast: a failed command’s toast body: the command and its target, a link for an issue, task or MR; the error cut to one line, Show all opening it whole in a scrolling box

## Components · Marks

- Dot: a state dot; pulse = running
- Nav marks: count badge top-right, intake dot bottom-right
- TypeIcon: what a row is, tinted by state
- Tag: a chip, in a tone or mute
- Age: now · 5m · 3h · 2d, full date in the tip; Until counts down, RowAge falls back to the server’s text
- CtxMark: context near the limit: a triangle; planner near the clear: an hourglass
- ActLine: a command’s state under its row; done only when kept
- WideMark: a page that opens in Bridge
- Kbd: a key hint
- Ring: a share of a limit; fail past it, muted when only reported

## Components · Rows

- TaskLine: a task: state, key, planner, repos
- MRLine: an MR: state, approvals, reviewers, threads
- MergeTagBody: the Merge & tag window: next patch prefilled, minor as the second choice
- Merge & tag with a changed version: the window with a typed version and a newer suggestion
- Stage waits for the head pipeline: an MR row, Stage inert while CI runs
- A part resolves a rebase: an MR row without Rebase: the part’s step, or the part asking
- ReleaseLine: a release: tag, pipeline, stage, prod
- DevkubeLine: a devkube namespace: holder, age, queue; stale reads idle
- DevkubeWideRow: wide devkube: namespace shrinks, holder and queue stay
- UnitLine: the power row of a feature: state (awake, asleep, waking, stopping), needs, idle stop; icon idle, working or failed
- AutoToggle: auto: lit while on, unlit while off, inert with no unit or reading
- DevkubeStatusLine: a task’s place in a devkube, under its repo row
- ProposalMark: a proposed file under its path in Changes: waiting, open, applied
- SettingProposal: a proposed config.yml as the Settings rows it changes, with the switch to the file’s diff: a recommendation with the agent’s case, a new key beside another difference, only another difference, rows not read yet, a build that cannot read them, one that waits for reload
- FeatureMoveCard: a new feature in Your move: what it does, its first three settings with a link to the rest, Turn on and Keep off; without settings, while they are read and when they cannot be

## Components · Containers

- Section: folded card; fixed on a sub-page
- MoveBlock: a detail page’s your-move block: the you ring, the author line, an indented body; bare inside a frame the page owns
- Banter: a detail page’s last section: the one Composer on top, the newest window of rows first, a loading line, an error line or the empty text; ShowMore is the Show more M under a windowed list
- Widget: a wide card, 15.5rem high; Pane takes its content’s height
- FullCard: a wide card’s open icon and See all link, and its own page: PageHead, a Skeleton before its request answers, the card in full mode
- NextBlock: a task’s Next checklist: open, rollout armed, closing as done or dropped, held by the planner, closed items shown by the head icon; open Next items of a done task under an inert Release with their count, of a task closed in Jira with no Release
- PageHead: a page’s head, two modes: flat, with back, crumbs, title and buttons on line 1 and meta chips on line 2; stacked, with crumbs, lead and buttons on line 1, the whole title on line 2 and meta chips on line 3
- ItemHead: an item page’s four-line head: crumbs and buttons with ⋯ last, the whole title, one nowrap line of chips (the kept ones stay, the rest go into the info popover at the line’s end with the totals), the stepper with its facts
- TextBlock: one of an item’s texts as a banter row at its time: Filed, Groom vN, Spec, Plan vN with its changes since the version before (older ones folded to the head line), Draft, MR, Patch note, a review’s MR description, Summary, Posted and Verdict; TextLinks, the line of links under the head
- Empty: an empty list
- Fold: a long text clipped by height: Show all / Show less
- RecordLink: a reference to a record: its id in mono, the kind muted beside a letter id and said once in a word id (`item 63`); Peek with state and age or a custom `card` (RecordPeek reads a record on open, RecordPeekCard draws its key fields and link counts), above a row target, struck when the record is gone
- Fields: every field of a record, folded: refs as RecordLink, times as ages, JSON folded with Copy, empty ones behind Show empty N
- LabelRow: a muted fixed-width label beside its value, which wraps; the caller gives the padding, text size and border
- RecordLinks: the references a record holds and the rows that reference it, by table and column, Show more N reading the rest
- Timeline: an entity’s history: pages, live events, chatter off; each event one banter line with its deliveries, Chatter an icon toggle
- ListDetail: a record list with its record beside it: the list full width until a row is picked, then a 34rem list column and the record on the right in Bridge; the picked row has a left accent, ↑/↓ move and Esc clears the pick, the pick is the hash anchor, a record gone from the list shows deleted; in a desk both columns scroll inside its record, the keys are the desk’s, Esc closes the record onto its row and the pick is written on the list’s own address; Lookout draws the list only
- RemoteChats: a paired phone’s running chats with Remote Control, each with its link into claude.ai/code; pick and the name until the id is known; a collapsed count row that opens the list

## Components · Documents

- Viewer: an overlay over attachments: step or swipe, zoom an image, Esc closes; shots of one view switch variants, stand side by side and pick a view and width
- DiffView: a branch’s diff at full width: a file tree beside the cards, bare inside a row, a file list in Lookout, DiffPane in Bridge
- FileList: a message’s files: pairs of shots, thumbnails, names, one sending
- UploadThumbs: the files a form will send, each with a remove button
- Md: markdown: headings, lists, links and a code block with Copy
- ScrollFade: a fade over the edge a scroll area has more behind

## Components · Shared

- Next spot: a next-kind spot in the leader hero grid: 30 s before a job, deep pass or triage the timer, name and what it does; starting and the elapsed time while it runs; it goes a moment after the end
- LeaderHero: a leader’s hero in each state word: working, asks you, idle, finishing, stopping, resting; folded to one row on a Bridge desk; the intake toggle on and paused
- StageLanes: a Board row in two lines (ref, title, end; run toggle, StageTrack, one wait word), the track with a diamond on its line for each approval; the hero’s parts as a ref and a wordless track, 4 then +N on the mini board; the part rows on the task page as a stage grid
- RouteStepper · PartLanes: a part’s StageTrack row, and a row per part; the step card of a done, a current and a skipped step
- Leader Board: the hero’s mini board link (counts of the groups, hover statistics); Your move, In work, Queued (Not started, new reviews) and Closed folded to 5 with the search in the head, tickers under it; the held and crowded boards at 430px and wide; the run toggle in its states
- AskRow: a your-move row of a leader’s hero; every row is one truncated line, an optional stage chip sits between the text and the verb; the idle tone marks a row that is not the user’s move
- Run spot: the leader on a run, reading a message, or its queue alone
- You spot: the user’s last act on the leader’s items, for a minute
- Inbox spot: new issues drop in as cards, 4 then +N; patrol waits while it stops
- Talk spot: a call to patrol, its answer or refusal, a message in; older lines when the spot is tall
- CISpot: failed pipelines as chips, else the running ones
- DeploySpot: rollouts and releases in flight; a rollout choosing its checks pulses
- CommandsSpot: patrol’s commands in flight on the leader’s items
- Conversation: the leader’s messages and runs, newest first, with a divider where its context was reset: empty, a failed run, a run going on, long text, a reset by a long name
- LeaderPage: one leader page: hero with the mini board, banter; wide, the Board card above the banter; the Board page

## Components · Issues

- Hero: the steward’s hero on the board: issue rows, your-move rows, inbox; its crew run and the doers over a stage
- IssueDesk: the Issues page in Bridge under its hero, on the shared desk: the views issues (modes open and closed under the tabs), log and deputy, the picked issue with its question, texts, diff and feed; a question the designer’s chat holds, a Start that is off with its reason, a pull request to take, empty groups
- Lanes: a row per issue in work, its doers over their stage, 4 then +N in work
- IssueCard: an issue’s page: the four-line head (crumbs and buttons, the whole title, one-line chips with the info popover, the stepper with its facts), the hero with the critter and Talk, your move, links under the head to its Filed, Groom and Patch note texts, which stand in the banter at their time (no Groom or Patch note box), feed with its authors; one that is gone. Its comment form at every ask: plan, triage, groom, mockup, mockup only, mockup with the designer’s chat open (answers inert), cap, wontfix, land with the reload switch absent, off and on; a plain comment in work; Follow up once done; a waiting issue with a stored decision: its reason and age as the hero’s act line, cut to one line with the full reason on hover; in two columns at wide
- IssueLine: a closed issue on the Board: #id, title, author · kind · state age, comments, Delete menu; the facts under the title at 430px
- AskLines: the hero’s your-move rows: a question, a stuck issue, 4 then +N more
- Stepper: an issue’s stages: done, at, asks you, judged by the deputy (its hat), failed, stuck, skipped; compact inline
- IssueActions: the buttons and the run control in one wrapping row, the rest in its menu, in the issue head; why the issue does not move
- ControlsTable: the controls table of the issues feature’s Access tab: who may do what to an issue, and what it does
- IssueDiff: the issue’s change, folded until opened
- IssueBus: the issue’s deliveries and subscriptions: open rows with record links, settled ones behind Show more
- IssueForm: a new issue: kind, text, files
- Board: the steward’s Board page, no kind filter: Your move, In work, Queued, Closed folded to 5 rows with Show all and the head’s search; the tickers (intake off, all done, the steward’s lines, closed totals); the cards of an #id and a stage

## Components · Tasks

- Tasks Your move: the tasks hero’s questions: one TaskMove block per waiting task, headed by the task: a design to approve, the planner’s question, a part’s ask, a release waiting for prod; none: no block
- DesignBox: a pending design with Approve design and Request changes: pending, the Request changes box open, locked by the research chat
- RolloutAsk: which checks a served deploy runs: now and 30m picked, Run counts them and is inert with none, Skip; long ref; boxed on a part card

## Components · Reviews

- ReviewDesk: the Reviews page in Bridge under its hero, on the shared desk: the views open, closed and log, the picked review with its question, findings, steps, diff and feed; a pick ready to post, one with nothing picked and Post off, a Chat that is off with its reason, empty groups
- Rules: the inspector’s rules, a broken one in fail, and the form to add one
- RuleLine: a rule: who it takes, its level, how many it matched
- Rule form: authors, repos and a level for a review rule
- ReviewLine: a closed review on the inspector Board’s Closed group: !IID, title, repo, state word and age; auto for a rule’s close, new for an unseen one
- Findings: findings by severity; at your pick with checkboxes, drafts, Drop and Post
- ReviewDiff: the MR’s change at the reviewed commit: folded until opened on the review’s page, at once in the desk’s diff tab; cut at the size limit, and one that cannot be read with its reason
- ReviewPage: a review’s page: the shared head (crumbs, ref, run toggle, Open MR and ⋯; the whole title; chips; the stage track with totals; the links line), the hero without a title line in Lookout, pick, findings, activity, then the Banter with the MR description, Summary, Posted and Verdict blocks; the skeleton while it loads; its chat: none, open, Close armed, Chat inert while a step runs; the pick with What to look at again, Review again and Post nothing, and with Post nothing alone; a waiting review with a stored decision: its reason and age as the hero’s act line, cut to one line with the full reason on hover

## Components · Scene

- PlannerHero: the task’s hero: the open parts as mini rows with the mini board beside them (counts, hover statistics), in place of the task’s stepper, which TaskTrack draws above it at research, design, parts, release and done; the planner asking; the research chat open; off and away
- TaskPage: the task in Lookout: each tab, a part’s route, the skeleton while it loads, the error line
- TaskWide: the picked Changes or Files view of the task in a Bridge tab too narrow for Bridge; Files is also the files column
- TaskMove: what waits for the user on a task: the planner’s question, proposed files, messages, a pending design, the parts’ asks, a Release, rollout checks and a prod deploy; chained, without the ones its chains show; named, headed by the task; none: no box
- TaskTitle · Skeleton: the key and summary of a page title; the shimmer while loading
- Task activity: the task’s Activity: Write to planner, the planner’s call, the notes and the journal; loading and empty
- TaskChains: one chain per part with its worktree, MR, release and rollouts and their actions; no part chains; a done part; a part’s own Chain; a part closed on the Board, without its rollout taps; none
- Files · FileBody: the card’s files and the one open: the card, markdown, plain text, the spinner while it loads
- DiffCard: the wide diff: no worktrees, failed, loading, pushed with its scope switch

## Components · Parts

- PartsSection: the parts Board page body: a row per part: working, asks you, failed, waits for another, merged; none filed yet
- PartCard: a part’s page: the four-line item head (crumbs and actions, title, chips, route stepper, links to Spec, Plan, Draft and MR), the hero (agent, act line, crew), ask, test, diff and the banter holding Spec, Plan versions, Draft and MR as text blocks; one that is gone. In Bridge the same blocks as a column under its head, without the hero and the diff. Its ask: Rework and Drop under What to change, the Ship form with findings, held while the pending design amends it, Resume with no ask; a waiting part with a stored decision: its reason and age as the hero’s act line, cut to one line with the full reason on hover
- PartAsks: the parts’ asks in a task’s questions, each the same body as on the part page: the whole question, Ship with a reviewer, Post the replies, Resume, the other options under What to change, the held hint

## Components · Lists

- Desk: the Tasks page in Bridge under its hero: the views jira, local, research and log, their amber counts, Jira grouped by epic, the picked record with its question, parts, diff and feed, its actions in a menu, the launcher; empty groups, an armed Enter, a failed command, the footer’s no action here, the find field
- TaskLists · TaskListsWide: the Tasks lists in Lookout and Bridge: research, one Jira block of in progress and the Jira groups, not linked; the filter; each Bridge card in grid and full mode
- ChatsSection · ChatsWide: the chats: running, busy, parked, a command failing; none: no section; the card in grid and full mode
- TaskCard: a task in a list with its MRs, releases and deploys folded or open
- NewBox: a new chat: the prompt and Chat with its modes

## Components · States

- Off: the agent is off: an unlit lamp, Lights out.; its switch lights it, Still nobody.
- Away: no run for 15 minutes: the role's garage, board or mug answers a click; the state reads away
- Idle: on hand with nothing to do: All clear
- Working: On it, the canvas light shimmers in work and the dot after the name pulses
- Waiting: its turn ended, waiting on another
- Asks you: Waits only for you, the canvas light pulses in you
- Finishing: intake paused: the pause mark on its shoulder, On a break
- Stopping: sessions are saving
- Not responding: state unavailable, the canvas light interferes in fail
- Patrol: the live robot by state and tone, its head by state, the page’s hero idle and busy, Watching, Away and Disconnected
- Live heroes: planner, chat, review, rollout, scout, kitten, user, the area critters, the chameleon, supervisor, pipeline and shell by tone
- Light: the canvas light in work, you, fail, done and idle

## Components · Critter

- Cast: every kind at a glance, the picked kind in every body and head pose, moods and every kind’s head in its square box
- Home zone: state marks on the shoulder, guests and an expert along the bottom

## Components · Layout

- Fixed scene: two rows of two: none to four spots
- Patrol grid: one big, two medium, three and four small, 2+1, 1+2, a lone one at its own size
- Mini strip: icons only, from the left: two chips, eight, and +N

## Components · Spots

- Spot kinds: every registry kind of the Patrol, leader and item sets at each size it takes, its max down to its min, then its mini chip; a shrunk size and the chip open the card of the full size; the devkube kind lists the held namespaces with their holders and the tasks waiting; the power kind lists docker and kind in motion, a line each linking to its feature page

## Components · Acts

- Patrol acts: query, planner, steward, idle, paused
- Steward acts: wrap, sage, review, design, code, duty, idle
- View acts: task, review, tasks and reviews heroes
- Reactions: a played event flashes the spot it concerns
- Events: a run ends: a particle from its spot to the critter, green or red; a your-move row: the critter turns and points; sockets of the slot holders fill and free on a spring; the steward’s groom and land items drop into the outside spot; reduced motion: end state only

## Components · Long text

- Long title line: a long nick, work dot, state, slots, two icon buttons and ⋯ at 430
- Long state: a long state cut to one line with its tip, the title and two icon buttons kept at 430
- Long act line: an act line of many #IDs and a wait on you
- Long spots: spots and says with long text, cut where they must

## Components · Crew

- Helper tiles: crew as critter heads, by the fixture: nobody, long names, a failing and an asking helper

## Components · Widgets

- GarageWidget: wide Patrol’s Garage: the root causes, each with its copy button, Garage is empty without one; expanded it stands alone with the collapse icon
- ActivityWidget: wide Patrol’s Activity: the head `N in work · K stuck` and the Deliveries, Subscriptions, Events, Instructions and Critters link lines, no tabs; the polls never settle here
- EngineWidget: wide Patrol’s Engine: compact has the count, the status block and the picks; expanded has the Cards/Scheme toggle, the search and every feature
- RuntimeWidget: wide Patrol’s Runtime: the uptime, the Server tiles beside the pools, the Page tiles of all tabs and this tab’s commits/min, and See all; expanded it has the whole reading and the collapse icon; the reads never settle here
- PowerWidget: the wide widget of what patrol powers itself: docker and the kind cluster with their auto, CPU, disk, foreign containers, devkubes and namespaces
- NoticeAlerts: the Notices N block of notice alerts, each in full, Dismiss only with an id; empty without one
- PatrolBlockPage: one Patrol block expanded over the whole area with the collapse icon and no page head; Runtime adds its last 24 hours and captures
- PatrolDesk: the Patrol page in Bridge under its hero, on the shared desk: the views home (Garage, Pages, Notices), engine or runtime by `e` and activity, the picked row with its actions and feed; engine is the features, those not ready first, with the picked one’s first column, or the scheme by `g`; runtime is eight rows, each with its own part; each of Pages picked: every pin as a widget, the Instructions list, the Critters list; a row of activity picked: its whole list with the filters; no problem, Pages at the bottom, a long Garage

## Components · Bodies

- PatrolRow: a Patrol row: lead, title, right slot and lines under it; a failure as a Reason
- RuntimeReply: Runtime under Engine and on the wide Runtime page: loading, a refused read, a reading with writer holds (listed, none, folded) and with and without busy jobs, long names, saturated pools, the goroutine list folded and open, the Server part over the Page part with the stream and the worst build’s sections or no build, then this tab’s commits/min, section rows (Issues, Tasks, Reviews, Patrol, Shell), top components and storage line from made-up numbers (zero, usual, large); the section under Engine is the mini view, the Server and Page tiles and the pools with the uptime in its header and an expand link to the full Runtime; below the reading the last 24 hours as sparklines with a mark for each reload
- Captures: the captures under Runtime: no captures, one without a diff, several with a DB-wait group and long stacks, a read error; the newest is open and a click opens another
- ActivityView: Activity on the counts it is given: the head `N in work · K stuck` and three link lines, no tabs: Deliveries with stuck, open and in work, Subscriptions with failed and open, Events as a bare link
- EventsPage: the Events page: the journal Timeline under the family tabs, the Agent menu and the Item or task field; Lookout’s bar drops that field; a fixed journal draws without polling
- Hold: the line under Update while a land with reload holds new work: the issue it names as a link, or a land with none
- DeliveryList: the deliveries: from → to, kind and state, the body, every transition time, the cause as a link, one button by state and ⋯ with Delete, in a right-aligned end column with kind · state above them; `more` is the Show more M under a server window; No open deliveries.
- DeliveriesBody: a polled answer: its error, nothing while loading, else the list; DeliveriesPage reads the server window under a Skeleton, its counts as chips in the page head and its filters; states: past the window with Show more M, the Skeleton and the poll error
- SubscriptionList: the subscriptions: owner, filter in mono, fired and failures, the closing reason, Cancel on an open row and Retry on a failed one, `more` the Show more M under a server window; SubscriptionsPage reads that window under a Skeleton, its counts as chips in the page head; states: past the window, the Skeleton and the poll error
- CheckLine: a check: state and age, period, last attempt and features, Run now; its output in every state, muted while up; a chevron opening its History
- CheckRuns: a check’s History of attempts, newest first: age, a dot and the state word in its tone on a state change, the rest muted, the output; ten at first, then Show more N; no attempts yet; a read error
- FeaturesBody: the features as a tree by needs; a held one open with its checks, jobs and power
- FeaturePicks: Engine’s search and at most 4 feature tiles with `See all +N` to the expanded Engine
- PowerPanel: a feature’s power: docker with CPU, disk and foreign containers, the cluster with its devkubes
- JobLine: a job’s line: owner, feature, a strip of the last 20 runs (bar height the time, tone the exit) with its N/M ok total and a Peek of each run, state, last run, refresh, Output, History; a failing one’s reason; kit states: all ok, mixed, all failed, no runs
- JobRuns: a job’s finished runs under a History fold: one line per run with state, took, age and a record link whose Peek shows its key fields; Show more N; no runs yet; a read error
- JobRefresh: a job’s refresh on another page: at rest, while it runs, nothing for a job the board lacks
- Disk: the disk classes against their budgets, past budget first; no samples yet
- Load: the machine page: a line chart per CPU cluster, memory, swap, temperature and power over the last hour with the gap of a missed sample, then the processes now and of the worst minute, item and step linked, the first 10 then Show more N; one line without samples
- Spark: the sparkline of a numeric series: a line scaled 0..max, a gap for a missing point, no points no line
- Tables: every schema table: name, owner link or unowned, rows · size, the first 10 then Show more N; a table folds open to its newest rows as RecordLinks; the list is read on mount, which never settles in the kit
- Cleanup: the reclaim classes with count and size, Clean per class and Clean all finished, each asking first; none counted yet
- ConfigModeToggle: all settings or the set ones only
- SettingRows: the settings of one feature, in Bridge a row of cells and in Lookout a stack: value, default and three signs; switches, choices, one not chosen, a change that asks with its warning, a live key and its field, a yes/no key as a switch, a key of the file, one that waits for reload beside its value in effect, the YAML of what the file sets without a form, an empty value, folded entries, links, profiles, granted capabilities, the theme; loading and error

## Components · Areas

- AreaCritter: an agent’s critter, idle or busy, at the sizes the pages use
- SecurityCount: failing in fail or done, then the checks that are yours
- SecurityChecks: the security checks, failing first; no run yet
- UsagePanel: each account’s windows against its threshold, the work a rejected limit holds
- HuntPanel: the mechanic’s bug hunt: the running or failed one or the next, the packages checked and not checked
- PatrolSection: Patrol’s pages: the repos, one repo, the settings, the instructions

## Components · Repos

- ReposList: the repos with search, sync and kind filters, 8 then Show more
- RepoCard: one repo: checkout, facts, worktrees, MRs, instructions; No such repo.

## Components · Instructions blocks

- MultiSelect: picked values as chips, the rest filtered by what is typed
- AgentSelect: an agent picker with its critter, nick and id, narrowed by typing id, nick, role or feature
- AgentList: the search input and the agents with their critter, nick and id, the chosen one checked; in the Events Agent menu

## Components · Pins

- PinWidget: a pinned widget on the grid of square cells, 6 columns: every kind at its sizes, the rest in a Peek, the account widget of a claude/NAME profile and the claude summary, a feature’s own pins with a count, a check, a fail mark and a button at rest and inert with its reason; edit mode adds the selection, the size picker, the grip, arrow keys and the trash at rest and armed
- PinsBlock: Patrol’s Pins block at 430px: a grid of 6 square columns, top or bottom, folding on the PINS head click or static, edit mode with Place, Fold, Done, selection, drag and arrows, the empty block
- PinsWidget: the expanded Pins block: a grid of 6 columns, every pin, the collapse icon; edit mode with the selection, size picker, drag and arrows
- PinPeek: what a Peek on a widget with less room than its content opens: the rest whole and the kind word, an own pin’s feature first instead, no +N and no link
- SizePicker: the widget’s sizes that fit the grid, the current one marked; inert One size when fewer than two fit
- PinEditBar: the selected widget’s bar in edit mode: size picker and trash, at rest and armed (two clicks remove)
- PinCatalog: the Pins section of a feature page and a member page: its widgets in one grid like the Pins block; a click opens the selected widget’s name, size select and Pin icon (disabled when already pinned), no trash
- PinsSkeleton: the loading block at a fixed height

## Components · Team blocks

- Critters: the list, the gallery, a member, or No such member
- Columns: a path through nested lists: the first list and what its row opens, passed columns as spines, a content last, dimmed what a spine closes; with `widens`, `o` spreads the last one over the rest and folds it back; a content’s `foot` stands under what scrolls, and with `marks` its record rows have an Enter and actions of their own
- FeatureCrew: every member of a feature with its actions, then what runs now
- MemberPage: a member’s page from the roster and the board; No such member
- Face: a member’s critter: asleep, at work, a stack with ×N past one run
