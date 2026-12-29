Owner: designer; loads when a step works on a page it names.

# Tasks and task

- Tasks in Lookout: hero with New chat, after its Crew one questions block (`TaskMove`, headed by its task) per task that
  waits on the user, each answered in place; then one Jira block holding In progress and every Jira group, then Research
  reports and Not linked to a task; then the Banter, which holds the MR events at their time, and chats. No deploys or
  MR events section or card. Bridge draws the desk under the hero instead, with groups of its own. The card pages keep
  Lookout's section names (Jira, In progress, the Jira group names, Not linked to a task). A task waiting on the
  planner's question reads "asks you" at both widths; in Lookout a tap on these words opens the same question as a sheet
  from the bottom (`AskSheet`), the rest of the row the task. In the sheet the question scrolls between the head with
  Close and the options with the field, which scroll only when they do not fit themselves; for the first half second
  after it shows, an option and Send send nothing. The New chat placeholder is "A prompt or /command — /task-new <problem>
  files a task, /research <question> digs in"; in Lookout its one `ChatLaunch` button picks the mode (Chat, /task-new, /research,
  /incident) in its popover; in Bridge the mode row, Browser, Model, Effort and Start stand in the form. Under the New chat title one quiet line reads "For work questions and tools. To change
  patrol: New issue"; New issue swaps the New issue form in, and closing it brings the chat form back with its text and
  files; File issue there opens the steward's Board with the new row flashed. The hero's title buttons are "+" (New chat, Lookout only) and the intake toggle; in Bridge the ⋯ New
  chat item, the desk's `n New chat` button and `n` open the same dialog, over the task columns too; Esc in its New issue returns to New chat. Repos chat is a ⋯ item that
  opens the popover of a hidden ChatLaunch anchor, with a Repos pick (the board's repos but
  patrol, none picked at open, Start inert «Pick a repo first» until one is), a Branch field (`generated` when empty)
  and the None and cmux browsers, which opens the coder's chat on a new worktree of each picked repo; while the
  coder's chat is open the item is greyed, its reason as title. The kit's ChatLaunch section shows the pick with none picked,
  two picked and a long repo name, and the inert button.
- The desk (`TaskDesk`), Bridge's Tasks main page; the Banter, the MR events in it, is its column at `tasks/banter`
  (`leaders.md`), opened by `b` or `:`. The list addresses open the desk on their view and the list's first row: `tasks/chats` and `tasks/loose` on
  `local`, `tasks/research` on `research`, `tasks/progress` on `jira`'s In work, `tasks/group/NAME` on `jira`'s first
  row in that status; with no such row, the view's first row.
  - Left, four views, each tab with its row count, amber when it counts rows that wait for the user: `jira` (Your move,
    In work, Not started, Queue), `local` (the same groups for tasks without a Jira key, then Chats and Not linked to a
    task), `research` (reports), `log` (`Next · running and planned` and `Done`: deploys and the foreman's runs, rows and
    records as in `issues.md`; a deploy row is `deploy`, its service, env and ref, and its state). While `jira` is
    selected, its modes `tasks` and `epics` stand under the tabs, switched by `e` or a click; `e` works only there.
    Views that do not fit sit behind `+N`. New chat stands beside the tabs as `+ n`. `epics` groups jira by epic: each led epic with its share done and its tasks as in work, ready, blocked or done, those that wait for the
    user first, then Epics not taken.
  - Right, the picked record: a task's stages, its question, an epic's tasks, its parts, Next and chains, with the tabs
    `now`, `activity` and `diff`, `activity` its feed of banter and events, newest first. Any other record is its row as
    the other pages draw it; a chat's feed, a head line while closed, opens by `v` in place of its row. The desk draws no
    live terminal output.
  - A picked row stays picked while it is listed. After an answer the next Your move row is picked; a row that leaves by
    itself hands the pick to the row in its place.
  - `a`, pressed twice, starts the ready tasks of the picked epic: unblocked, the user's or nobody's, and only those
    patrol offers to start. Space opens the row's actions, `:` those with the desk's own commands; an action patrol has
    no command for is not drawn. `n` opens New chat with the modes Chat, /research, /incident, /task-new and Repos chat.
  - A task's MR, release and deploy actions are on its chains at the right
    and in `:`; those tied to no task are rows of `local`, and every deploy is a row of `log`.
  - A disabled action says why: in the row's actions under its label, under the epic record's button and under the
    Lookout row. Enter on it repeats the reason in the footer, which offers no `⏎` for it.
  - Enter goes into the record with its main action selected, and the next Enter runs it, the one the footer names. An
    MR's is its merge, never Stage or Rebase; without one the first row is selected. On the desk an act that leaves patrol (Ship, Post, Approve design, a deploy) then arms on the
    first press and runs on the second (`outward` under `OutwardConfirm`); a held Enter never confirms. Enter presses
    only the button of the ask the footer offers: while that button is Rework, inert or busy it goes to that ask's own
    field, never to another part's button.
  - On a planner's or a part's question in the record Enter opens the question menu beside the row: the whole question, which PageUp
    and PageDown scroll, its options on `a`, `b`, `c`…, and an answer in the user's own words on `w`, which goes to the
    card's field. The menu starts on the first option that is not off. An option answers as the card's button does, with the draft and files typed there; Drop and a
    part's Ship with its blockers take a second press, in the card and in Your move too. Enter answers, Space does not, only half a second after
    the menu shows, or after an arrow, so a double Enter sends nothing. A question with the
    MR's Ship, Post, a switch or a pick stays in the card.
  - The row's actions and `:` start with the main action and end with Stop. A letter that is a desk key keeps its meaning
    in the actions (`t` Terminal, `a` the ready tasks), and `o` is Widen or Fold back; no other action takes one of them.
    The question menu's letters are its own.
  - `o` widens the desk's record over the list and folds it back, as Esc does.
  - A row's title keeps at least 12 letters: the epic's key folds to its ◆ in a narrow list, then the state is cut. The
    full texts are in their titles.
  - The desk fills the window's rest under the hero at any height (`hero.md`) and the page does not scroll, only the
    list and the record do.
  - In the record ↑↓ and `j`/`k` scroll a long body before moving past it. Its rows (`shell.md`) are the
    question of the planner and of each part, a proposal, a message, the design and the release, a part, a Next item, an
    MR, a release and a deploy. Enter on a row answers its question, applies the proposal, opens the part or runs the
    MR's merge, never Stage or Rebase; an act that leaves patrol takes a second press there too.
  - On a focused Next item, on the desk and on the task page in Bridge, `g` is Done and `h` Drop, drawn on its buttons; a
    rollout item takes a second press, which a held key never gives. After it the focus goes to the next open one. In
    Lookout the buttons alone close a Next item.
  - Next items still open on a done task keep the Next block open: under the list stand an inert Release with their
    count and a hint to move put-off work out before its tick. A task or epic closed in Jira has the count and the hint,
    no Release. Both stand in Your move as `tick Next item`; there is no button that closes them all. After the last one
    closes the block stays open and, on the task page, keeps the focus.
  - Space on a part lists its step actions, each opening its comment field under the parts. Space on the list also has
    the task's Start or Stop and Auto, its epic and Open parts.
  - `x` stops the planner, else the task or the deploy.
  - The list, the record and the activity are page blocks (`shell.md`). Esc goes from the record to the list, closes an
    open tab or filter, then frames the list and stops.
  - A message in the footer leaves only the keys that move or act on the row.
  - The footer stays at the window's bottom: the focused block, the main keys as buttons (`shell.md`), and what the last
    action did. Keys that do not fit wrap to a second line, their labels whole. A message keeps it on one line, cut,
    with the full text in its title: the message gives way first, then `esc`, Enter's label last; `?` lists every key.
- Epics in Lookout and on the card pages, first in the Jira block: the taken epics (an epic card, a live planner or an
  open question), one folded line each with its done/total progress and `release` or the design state when it waits on
  the user; key and title link the task page, the chevron opens its tasks (status, key, assignee as you, a name or
  nobody, `blocked by` keys, Done folded under its count), read only, with no buttons. The epic's own line carries
  Release and Purge when allowed; with every task done it reads `tick Next item` while an open Next item holds it and
  `release held` while something else does; a finished epic has its questions block like a done task. An epic's
  design is approved on its task page, and on the desk in the picked epic's question.
- Under them, or in their place, one folded line `Epics not taken N`: the user's epics not done in Jira and not taken,
  each with its title, key linking Jira, Jira status and `Take into work`. Its first click shows under the row what the
  planner does; the second starts it, and the epic moves to the taken ones. The Jira count holds these epics too.
- `Queue`, last in the Jira block (after the status groups), one folded line with its
  count: the user's open tasks from the Jira cache, epics and closed tasks left out, the highest priority first and the
  older first within one, those without a priority last. A row has a priority dot, the title on one line (the full text in
  its title) and one meta line: priority, key (the task page with a card, else Jira ↗), status, `in` its epic's key,
  age by creation, `upd` age of the last update. It shows the user's tasks only, not the whole project.
- A task in an epic names it (key and title) on its row and in its page head, under the title of a one-line row: a taken
  epic's key opens its page, another's its Jira issue with ↗. A taken epic's page shows its tasks as in the fold, always
  open, with the progress, above the tabs in Lookout and under `now` in Bridge.
- A research or incident report's row has Continue (the conversation that wrote the result) and Fresh (a new chat on
  it) buttons; a rollout's row has the same two chats as `Continue chat` and `New chat` in its `⋯`. The new chat shows
  on every report and on a rollout with a finished check; continuing only while the conversation can be resumed, and on
  a rollout once it is done or stopped.
- With the tasks feature not live, every command button on the tasks, task and part pages is inert with the reason;
  links and copying work.
- Stop ends work on a task, running steps finish, and needs no planner; a stopped task keeps its row marked Stopped and
  its Continue (`task-resume`) returns the task to auto without starting the planner, a waiting note starting it. The
  Board's Start (`item-start`) pins the task as started instead. Start runs the planner once, before its first run, at
  any stage; later runs come from posts.
- Task: hero with the planner, its experts and crew; the hero's critter, title and tip are the planner's (`Planner`, the `planner` roster member),
  never the foreman's; the Chains block, above the tabs, holds one chain per part: a head (the worker critter, the part
  linking to its page, its step or state), then its worktree line (`repo · branch suffix`, diff counts, devkube lines,
  a `Diff` button, ⋯), MR (a spinner while its pipeline runs), release and rollouts with their actions (a rollout's
  verdict is a summary clamped to three lines; its `Report` icon, shown once a check is finished, opens one document of
  the finished checks); what no part claims stands in chains marked `no part`. Chains is
  always open with no toggle, done parts showing all their lines. A part card's Banter is its comments
  and events newest first, with no box; an open ask's answer box is the same `Composer` with the ask's options as its buttons; tabs Activity (talk, events),
  Files. The card's Scope shows only in task.md under Files. In the panel a `changes` or `diff` link lands on Chains,
  scrolled to and flashed, its worktree line marked; a Bridge tab narrower than 1280px opens the Changes tab in place,
  and there a proposed file's route scrolls its diff into view.
  A part's page holds its own always open `Chain` block under the ask, with no head line: the page head holds the name and step;
  its worktree line's `Diff` button opens the part's diff in Bridge from Lookout, and a paired phone has no such
  button.
  Between the ask and the Chain an always open `Unanswered threads` block, with their count, shows while nobody sorts
  the open MR's threads: one line says why, and `Handle threads` opens an optional comment in the block and starts the
  sorting. The button shows when the team review is off, CI runs, the user's Stop or the foreman's off intake holds the
  round, or patrol missed the event; a running step, an open question or a waiting part has the line alone. No block
  while a round is handled, nor for 5 minutes after a post.
  An unseen MR event in Activity shows a `new` tag and a tinted row until Seen clears it; an event only
  pending for the foreman carries none.
  The hero's `Research chat` (`ChatOpen`: a `ChatLaunch` with the browser choice, None at first) opens
  the task's research chat; with the planner running it is inert with the reason `Stop the planner first`. While the chat is open the
  state reads `in chat`, the scene holds a Research chat spot, Focus and Close (armed in `fail` on the first click)
  replace the entry, and the Activity composer, the planner's options and Send, and Approve design are inert with the reason
  `The research chat holds this task`; a row's Start gives way to Focus and its menu names Research chat. The chat's
  result shows in Activity as a Research chat row.
  A worker's file request shows in the Dock's Your move as a size cue that opens it in Files.
- A task in Bridge is columns under the Tasks hero (`TaskColumns`, `nested-columns` in `docs/ui/design.md`): the task,
  then what its picked row opens, then a part's diff.
  - The task column, 28rem: a head with the key, status, cost, Open in Jira, the whole summary, the epic, the stage track
    and the planner's state with its buttons; then the rows `now` (how many things wait for the user), `activity`,
    `files`, `changes` for each worktree no part claims, and the parts, each with what it asks or its step. Done parts
    fold behind `Show done N`; an opened one stays listed.
  - `now` holds the questions, Next, Chains and an epic's Tasks; `activity` the composer and feed; `files`
    Proposed and Card beside the picked file.
  - A part has its head, ask, `Unanswered threads`, Chain, texts and Banter, without the hero and the diff. It is entered
    at the action its ask waits for, else at `Diff`.
  - `d` opens the part's diff from its row and its column. There `,` and `.` go to the previous and next file.
  - `v` opens `activity` and `w` `now` from any column, shown on their rows.
  - `x` in any column stops the task, or force stops a stopping one, on the second press; `esc` drops the wait.
  - `o` widens the last column over the others and folds it back; `esc` folds it back first.
  - Space opens the picked part's step actions, then the task's: the planner's, `Research chat` and its epic.
  - An old address keeps its anchor and opens the column that holds it: `parts` the task, `changes` and `diff` the
    diff of the part that claims the worktree.
