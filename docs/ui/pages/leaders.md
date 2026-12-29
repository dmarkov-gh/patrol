Owner: designer; loads when a step works on a page it names.

# Leader pages

- A leader page (`#/issues`, `#/tasks`, `#/reviews`) has one shape: hero (critter, work dot and state word, slots, intake toggle, a lane per
  item in work, in Lookout the mini board beside the lanes and your-move rows), its own sections, in Bridge the Board
  block with an open icon to the Board page, then Banter in the right column beside the Board and sections: the shared multi-line `Composer` on top writing to the leader, the newest window of messages and runs
  below it with `Show more M` at the bottom; a message shows its `Q<id>`, and a `Q<id>` in a
  run's report or answer links to that message (scroll and flash; a `Q<id>` older than every message in the window,
  with pages left, links too and loads pages down to it first, a message in no page opening its delivery record; any other
  stays text);
  the section's Banter address `#/<page>/banter`:
  - In Bridge it opens the desk with Banter as a column in the record's place: the composer on top, one line with Send
    beside it, the feed scrolling below; the tasks one holds the MR events too. `b` or its button beside Find opens it,
    the list keeping the keys; Enter enters at the composer, `⌘⏎` sends, Tab goes to the feed, where `↑↓` walk its
    turns; Esc goes back to the picked row, the next Esc closes the column. Another row, view or record tab, the page's
    digit, a walk step, a page's own record key and Health close it too, as does a row action, which then runs on the
    record. After `Show more` the focus is on the first turn it brought.
  - A link to a message, run or sent delivery opens the column, scrolled to it and flashed.
  - In Lookout and on the phone it is the Banter page: a PageHead with a crumb to the section over the composer and feed,
    the MR events in the tasks one.
- The health panel lists the board's figures of the last 7 days, each beside its usual level or `no usual yet`, `worse`
  in `fail` and `better` in `done` by the figure's own direction, then the standing findings with their age and every
  `#N` a link; `Nothing stuck` with none, and one too-little-data line when no figure has a value. The steward's come
  first by landed issue, With UI and No UI side by side, under Faster, Cheaper, Cleaner and Easier, then All issues. The
  hero holds none of it.
  - `bugs brought`, under All issues, reads `N of M`: the bugs brought by the M issues landed in the week, counted by
    the cause's land; a week lists only the causes, each with its count. A `0 of M` week says `No bug brought`; one
    whose counted bugs are no longer listed keeps its number and says so. It is never marked better.
  - A figure opens in place of the panel, in sight from the start of Health: its weeks from the first stored day, newest
    first and open, each unfolding to the items behind it as links, five and `Show N more`. Esc or `‹ Health` returns to
    that figure.
  - Expected gains follow the findings while an issue has one: a count per outcome, then a row per issue with its
    figure, `was → target · got` and `worse` in `fail`, `not met`, `met` in `done`, `too little data` or the time left.
    A deleted issue's row stays with no link, its title in full. An open figure has its own rows under the weeks. Ten
    rows at first, in Lookout's panel three, then `Show more M` adds ten; the counts cover every row.
  - In Bridge a row over the desk's list, on every view but `log` and `deputy`, reads `h Health`, `N standing` and the
    first figure worse than usual with `N better`, else the first better one, else `last 7 days`, a figure named with its
    group, `with UI` or `no UI`. It is a stop above the first row (↑, `k`, ⇧K); picked, the figures and every standing
    finding, all lines open, show in the record's place, the list keeping the keys. Enter, Space, `h` or a click enter
    that panel, the arrows or Tab and Enter taking a figure or a `#N`, Esc going back one level; a focused Next item
    keeps `h` for Drop.
  - In Lookout and on the phone it follows the leader's sections, before Banter, a block folded at first, its head
    reading `Health` and the summary of the Bridge row; open, it shows three findings and `Show N more`. A long summary
    wraps on the phone and is cut at its end elsewhere, whole in its tip.
- A leader's Board (`#/issues/board`, `#/tasks/board`, `#/reviews/board`) is the items in work as an expanded
  stepper in the groups Your move, In work and Queued, in that order, then Landed on the steward's, and Closed last on the steward's and the inspector's; it has no bulk
  action, an item's actions stay on its card. This is the rule of all three Boards (issues, tasks, reviews) and of
  the review page. The Board page is Lookout's and the phone's: in Bridge its address, `#/reviews/auto` too, opens
  the leader's desk, bare on the first tab, with a row anchor on that row (waiting for it to reach the board), with a
  group anchor on the group's first row. Each row in work is two lines. Line 1: the ref in mono (`#ID`, a task key, an MR ref), one column as
  wide as the longest ref of its group so the titles start at one x, the title cut with its full text in the tip, then
  at the right what the row has no room for: the steward's author head; a task's `tileLine` while it asks you or failed;
  a review's author and repo. Line 2: the run toggle, the `StageTrack`, then one muted wait word (`after #12`, `waits for
  a slot`, `stopped`, a task's parts step when its open parts are not listed under line 2, a review's finding counts at the pick, `needs work` or `waits for <author>`
  with the draft, pipeline and `auto` facts), never cut: where it does not fit beside the track it wraps under it. A
  task's open parts sit under line 2; the Board never scrolls sideways at 430px or at wide. A task whose release waits
  for the prod deploy is in Your move, and its line 1 ends with its `tileLine` `ready for prod`.
- `StageTrack` is the stages as marks (done ✓, current dot, ✕ failed, ⊘ skipped, `?` on the current step only while a
  question is open; a `you` step without one keeps the dot) on lines of one fixed width that shrink to nothing on a long route,
  so every row ends at one x. It has two densities: `mini` in a hero lane (no word) and `row` (only the
  current stage named, with what it does now: `ask`, `stuck`, `wait`, the running step, `parts 1/3`, and `×N` for round
  N), the one of a Board and of every item page (issue, part, review, task). The doers stand over the current dot, three at most. A hover or
  keyboard focus on a ref (a row's link) or a stage (it takes the focus) opens its `Peek` card (the whole title, state, author, age, why it waits, the groom's cause,
  cost; a stage's last run, why it is skipped or that it has not run), after 300ms on hover, at once on focus, closed by
  Esc; every card has one look and is drawn in a portal on the page, so a panel or the wide grid never clips it, below
  the trigger and above it near the bottom, inside the viewport.
- An issue's approval is a diamond on a `StageTrack` line: after groom past the plan stage, before a step ahead of its
  stage (before the first mark, on a short stub), else ahead of the next stage the track has, else on the last line;
  several on one line keep the flow's order. It is hollow while not asked, `you` open on the user, blue open on an
  agent, green approved, grey reworked, outdated or answered, red wontfix. It takes no click; its tip is the bind, the
  approver (a nick or You) and the state. The track keeps its width; in `mini` a track with diamonds has 1px line gaps and
  smaller diamonds.
- The run control is a toggle: one 24px icon, ■ while the item runs and ▶ while it is held (never the power icon). A click
  opens over the track, without moving it, Stop or Start and Auto (∞, tinted while the intake decides); a pick sends
  `item-stop`, `item-start` or `item-auto` and closes it, as do Esc and a click outside. A task's run governs its
  planner and parts, which have no Start or Stop. The intake moves only auto items; the user's Start or Stop holds
  through it. On the review page it sits beside Open MR and opens from its right edge. A Bridge desk record and column
  head show the Auto / Stop pair open instead, `x` beside it: it picks ■, then stops on the second press. A task's ■
  there asks a second press, a click's included.
- A group of the Board folds to its first 5 rows (Queued, Landed, Closed, Not started, and the Reviews' Queued of new
  reviews) with a `Show all N` / `Fewer` footer. Its head reads `TITLE · N` with a ⌕ after the count that opens a
  search over ref and title in the head, shown only while the group is longer than 5; Esc clears and closes it. The
  query persists across Back. Under the head of Queued and Closed the steward's ticker says one line
  at a time and rolls to the next every 30 seconds: `Intake off`, `All done`, the slots, `pick_why`, the next in queue
  order; for Closed the count of the last 3 hours, the last cost and title (the reviews' Closed: the count of the last
  24 hours and its share closed by a rule, the minutes on the last and its title). A group's note is its one line.
- A Board keeps one group and row order at both widths; only a group longer than its fold folds. A queued item is a
  line of ref and title with no stage track, the title cut with its full text in the `Peek` of its ref. The
  inspector's new reviews sit in Queued, not In work.
- The steward's Board has no kind filter. Closed lists the closed issues in one line each: mono `#ID`
  with its card, a muted truncated title, the author head, the state and age, and a ⋯ menu with Delete. A Landed or
  Closed row with a changed note shows it under the title, with `needs reload` while pending. Landed lists the
  landed issues in the same line with no Delete, folding at 5: after the state `<agent> checks in <time>` (`now` once
  due) in place of the age, the age staying with no due, or `asks you` in `you` for a check handed to the user; those
  first, then newest. Under 480px the facts of a landed row, of a plan's issue row and, on a paired phone, of every Closed row drop to a second line. On the
  Issues desk the row's state is the checking agent's name, with the time to due in place of the age (the age stays with
  no due), or `asks you` for a check handed to the user. A queued row is
  `#ID` and title on one line, the wait reason under it in muted small type, truncated; it draws no author, kind or
  size, those are in its Peek.
- A leader hero's stage lanes share one shape on all three pages: the ref and a `mini` `StageTrack` on one line, at
  most 4 lanes (the Steward hero adds a `+N in work` link to the Board under them past four; it and a folded hero's
  work chip go to the In work group, in Bridge its first desk row). Right of them (below them under 480px, wrapping) stands the mini board, one link to the leader's Board
  page: a rounded `w-30` tile, its height by its rows, headed `BOARD` with a row per Board group (muted label, mono
  count in the group's tone) and `Nothing on the Board` with no item. While a hero dot flies its border takes the dot's
  color (green, red over the others, blue). A change of its counts colors the border and a faint ring once, under 1s,
  none on load: yellow when Your move grows, green when Closed grows, blue when In work grows, else `--fg`. With neither,
  the border blinks `--fg` once every 10s, never under reduced motion. Hovering or focusing it opens a small card left of the tile,
  its top level with the tile's top (under 480px above the tile) and as wide as its content, with each group's count and note, none about slots. With no lanes the
  tile stands alone. The task page shows the task's stepper right under its head, as the issue page does, then the hero,
  whose stepper slot holds the open parts as `mini` lanes and the same tile; it opens `task/KEY/parts`, where the part
  lanes keep the stage grid.
- A leader's next run is a spot of the Next kind in its hero's grid, never over the tiles. In the grid it is two
  columns at most: the head is the run's name and the body starts with `<when>` on its own line, never truncated; in a
  one-row cell the head is `<when>` alone. `<when>` is the clock (`0:23`), `starting 0:00`, `running 1:13` or `done`.
  Its hover card draws it at 4×4: the head reads `Triage • Next run <when>`, then `kind · name` and `does` in muted
  lines. A running run shows a spinner beside the first body line. The spot is `role=status` named `Next run`. It weighs
  above Run and You, so it takes free cells first and displaces no spot on screen. It covers the leader's jobs (the
  steward's `board`, `groups`, `health`), its deep pass and, for the steward, its triage. It appears 30 s before the
  planned start by the page's own clock, says `starting` for 15 s past the planned time while the run is not on the
  board yet, stays with the critter in its busy pose while the run goes, and goes at its end; a run that ends under 5 s
  after its start holds the spot until then. A triage that starts ahead of the clock
  (a full `batch`, a `triage_now` level), an intake off for triage, and a deep pass held back by a busy agent, waiting
  messages, a usage hold, a full `area_parallel` or the user's request show no countdown, only the run. No schedule
  shows on hover of the name.
- In Lookout the issues hero shows at most 4 your-move rows, then one `+N more` link to Your move on the Board page; its tip
  lists the hidden ones.
- A leader's nav badge counts only the your-move rows its Lookout hero shows; each item it stands for has one visible row or
  stands in `+N more`. On `#/tasks` those rows are the `TaskMove` blocks, the badge
  counting their asks.
- The tasks Banter holds the MR events among its messages and runs at their time, within the loaded window.
- An item route stepper (part, review) draws the stages its leader's lanes and Board use.
- Every step of a record or item stepper opens a `StepCard` on hover and focus; hero mini lanes have none.
- A running step's doer shows on every view of its item: leader lane, task parts lane, item stepper.
- A Design row with Approve shows only while a design is pending; its target page shows Approve design.
- A task's Your move is one block (`TaskMove`), the same on the task page and on `#/tasks`: the planner's question,
  proposed files, messages, a pending design, the parts' asks, then a waiting Release, the rollout checks and the
  prod deploy, which the task page's panel leaves to its hero and chains. Your move and the badge also cover a finished
  epic's Release, which its task page shows in the block at every width.
