Owner: designer; loads when a step works on a page it names.

# Tasks and task

- Tasks: hero with New chat, after its Crew one questions block (`TaskMove`, headed by its task) per task that waits
  on the user, each answered in place (at wide between the Filter and the Board; paired, the panel hero has one-line
  ask rows instead and its task and part pages no your-move block); then one Jira block holding In
  progress and every Jira group, folds in the panel and columns of one card at wide, then Research reports and Not
  linked to a task; then the Banter, which holds the MR events at their time, and chats. No deploys or MR events
  section or card. Panel
  and wide share section names (Jira, In progress, the Jira group names, Not linked to a task), and a task waiting on
  the user reads "asks you" at both widths. The New chat placeholder is "A prompt or /command — /task-new <problem>
  files a task, /research <question> digs in"; its one `ChatLaunch` button picks the mode (Chat, /task-new, /research,
  /incident) in its popover. Under the New chat title one quiet line reads "For work questions and tools. To change
  patrol: New issue"; New issue swaps the New issue form in, and closing it brings the chat form back with its text and
  files; File issue there opens the steward's Board with the new row flashed. The hero's title buttons are "+" (New chat) and the intake toggle; Repos chat is a ⋯ item that
  opens the popover of a hidden ChatLaunch anchor, with a Repos pick (the board's repos but
  patrol, none picked at open, Start inert «Pick a repo first» until one is), a Branch field (`generated` when empty)
  and the None and cmux browsers, which opens the coder's chat on a new worktree of each picked repo; while the
  coder's chat is open the item is greyed, its reason as title. The kit's ChatLaunch section shows the pick with none picked,
  two picked and a long repo name, and the inert button.
- Epics, first in the Jira block: the taken epics (an epic card, a live planner or an open question), one folded line
  each with its done/total progress and `release` or the design state when it waits on the user; key and title link the
  task page, the chevron opens its tasks (status, key, assignee as you, a name or nobody, `blocked by` keys, Done folded
  under its count), read only, with no buttons. An epic's design is approved on its task page.
- Under them, or in their place, one folded line `Epics not taken N`: the user's epics not done in Jira and not taken,
  each with its title, key linking Jira, Jira status and `Take into work`. Its first click shows under the row what the
  planner does; the second starts it, and the epic moves to the taken ones. The Jira count holds these epics too.
- `Queue`, last in the Jira block (after the status groups, under the wide Jira card's columns), one folded line with its
  count: the user's open tasks from the Jira cache, epics and closed tasks left out, the highest priority first and the
  older first within one, those without a priority last. A row has a priority dot, the title on one line (the full text in
  its title) and one meta line: priority, key (the task page with a card, else Jira ↗), status, `in` its epic's key,
  age by creation, `upd` age of the last update. It shows the user's tasks only, not the whole project.
- A task in an epic names it (key and title) on its row and in its page head, under the title of a one-line row: a taken
  epic's key opens its page, another's its Jira issue with ↗. A taken epic's page shows its tasks as in the fold, always
  open, with the progress: above the tabs in the panel, a Tasks card over the picked view at wide.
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
  scrolled to and flashed, its worktree line marked.
  A part's page holds its own always open `Chain` block under the ask, with no head line: the page head holds the name and step;
  its worktree line's `Diff` button opens the part's Changes in the wide tab from the panel; in the wide tab each tap
  unfolds, scrolls to and flashes them.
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
  Wide tab: no hero or title line, the totals and gates, then the one view the Dock's tab opened, each block once:
  Activity (composer, feed), Changes (the Chains pane above the full-width Diff card with its file tree, reached from a worktree line's `Diff` button and the
  `changes` and `diff` routes; no Files pane), Files (Proposed and Card beside the picked file). A worker's file request shows in the Dock's Your move as a size cue that opens it in Files.
