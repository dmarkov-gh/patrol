Owner: designer; loads when a step works on a page it names.

# Issues

- Issues (`#/issues`): hero, then pull requests, the deputy and Banter; a nav note
  reads `<total> · <exception>`. The hero's title buttons are "+" (New issue, Lookout only) and the intake
  toggle; in Bridge the ⋯ New issue item, the desk's `n new issue` button and `n` open the same dialog. Worktree
  chat is a ⋯ item that opens the popover of a hidden ChatLaunch anchor with a Branch field (`generated` when empty)
  and the None and cmux browsers, which opens the coder's chat on a new worktree at HEAD; while the coder's chat is
  open the item is greyed, its reason as title.
  Bridge: the hero, then the desk; the Bridge tab opens here, not on Board.
  With the intake off the hero lists as work only issues that go on without Start; the user's asks stay.
- The plan mark, `plan SLUG · N` in the accent, stands on every row of an issue that is an item of its author's plan,
  closed ones included, and first among the chips of its page; it links the plan on the agent's page, in Bridge by `g`
  too. It stays on one line, a long slug cut before the number. Any other issue has none.
- A working issue with no step for 15 minutes over a problem or work outside the tick wears `stalled` on its row and
  record, its wait line saying why; not while it waits for a land, or an ask to the user
  lists the issue in `waits`.
- A Land ask lists its open findings with Fix, Accept and `Fix all` (`f`; Enter on a finding turns its pick): a fix
  pick turns Land off and Rework sends the picks. Of a page change it also lists each `Done when` line checked on the
  page: what to do and see, the coder's and the designer's result and a link to its state on the live page, or, with
  live pages off, on the preview, under the command that starts it; the mockup ask lists the same lines without results.
- `Open live page` (`ui/src/ui/live-page.tsx`) stands among the issue's buttons, an icon alone in Bridge, once in its
  your-move block, on its row in Your move and on each ask of its steps there, where `p` presses it in Bridge. While
  the page is up it is a link in a new tab; while it is down or failed a press starts the page and opens nothing, the
  button turning into the link; its tip says why the page is down. It is absent on a phone, in the read-only view and
  for an issue without a live page.
- The New issue form picks its kind with two toned buttons, friction (picked at first) and bug, the other kinds in one
  compact native select; in Bridge ←→ choose in both (`form-keys` in `docs/ui/design.md`).
- Pull requests (open ones of patrol's GitHub repository; no block when none): before Banter a Section counting them
  and `N failed`, in Bridge a group of the desk; a row links `#N title` to GitHub and shows its state and
  author and at most one control at the right: while no issue holds it, Take, or none when the user has no push right on
  origin, its state then the GitHub check; else Answer when its issue waits for the decision, or Open, both links to the
  issue, its state then the issue's.
- The deputy (`deputy.tsx`), in Lookout a folded block whose head draws its critter, its level in words, what it judges
  and the day's tokens, those on summaries named, no count of waiting asks; in Bridge the desk's view `deputy`, its tab
  with no count.
  - A summary is a sealed report (`deputy-summary.tsx`): the double gilt frame and paper, its own wax seal with a sloth's
    face, the serif for the opening and the section heads alone. Its sections: waiting for you, went wrong, landed,
    decided for you, work stood; a line links each issue it names, and one the model did not word says `in patrol’s
    words`. An unread one stands under the block's head, folded too, with `Read`; a read one keeps the look.
  - Its parts, in order: the level, with `Rules N →` at the right of its row, a link to Instructions filtered to
    `issues.deputy`, N the rules in force and left out at 0; Levels, folded, what each level answers and what is always
    the user's; the earlier summaries, folded, each opening in place;
    Recheck, folded, none before the first issue counts, its head saying how many issues guard rechecked, how many were
    wrong or widened rights, how many wait for it and since when or got no answer, else `N of 10 counted`, a row with the
    deputy's answer, guard's word and why, linking the issue and, under the age, the filed one; the
    decisions, one list newest first behind `Show more`, a row with what was decided, on what grounds, who judged, the
    tokens and how its ask ended. A record with no ask (a retry, a stall) is in it too, past days included. A reason
    longer than two lines folds under a chevron. An entry of an issue links to it.
  - A gap under the open block keeps it apart from the blocks below, whose section heads look alike; folded, one line
    ends it.
  - A summary is written when the user returns after a break, once a level is chosen; the block has no button for one,
    the desk asks by `s`.
  - The level is off, I, II or III where it is chosen or listed (the head words keep digits), each with what it
    approves and its tokens a day, or that they are not measured; while none is chosen none is on and the head reads
    `not set`. A higher level
    takes a second press, a lower one and off a single one.
  - A question it judges shows its hat on every page: in the critter's place on the hero line, on the stage track and
    in the Your move row (`<nick> judges`); a question waiting for a run has `<nick> <reason>` in that row.
  - While the user is here a new question counts down 60 seconds before the deputy takes it: `<nick> in 42s` in the Your
    move row, with a draining ring in the issue's head and on the question. `I’ll answer` on the question, or `i` in
    the desk and in the issue's columns, keeps it for the user while it counts down, waits or is judged; then it reads
    `yours to answer` and no page shows the deputy on it.
  - A verdict the board marks hidden reads `hidden until you answer`; one with no pick reads its result, as `unsure`.
- The desk (`IssueDesk`), Bridge's Issues main page, is the desk of `tasks.md` with rows, a record and acts of its own; the
  Banter is its column at `issues/banter` (`leaders.md`), opened by `b` or `:`.
  - Left, three views, each tab with its row count, amber when it counts rows that wait for the user: `issues` (Your move:
    the issue asks, the steward asked a stuck one in its comments, a step of it asks or its files wait; In work; Queued; Landed, each row saying who checks it and when; Pull requests), `log` (the steward's
    runs: `Next · starts by itself` and `Done`), `deputy`. While `issues` is selected, the line under the tabs holds its modes `open` and `closed`
    (with its count), switched by `e` or a click and kept, and `n new issue` at its end; the list follows the mode, the
    tab counts the open ones, and a link or `#N` to a closed issue opens `closed`.
    A pull request that lands as an issue is counted with the issue. `n`
    opens New issue on `issues` and has no action on `log` and `deputy`.
  - A `log` row is its type (`reply`, `check`, `deep pass`, `chat`, `job failed`), what it does, its outcome
    (`running`, `acted`, `no action`, `closed`, `failed`; a check that ran `last 4m`; a deep pass `when due`) and its
    time. `Next` holds what runs or will start, a job that ran before included. The record names the type, the leader and
    the schedule or the link to the run, says in a sentence what it is and that nothing there waits for the user, then
    the report. Deep pass is offered whatever an earlier pass did, off with its reason while one is queued or runs.
  - `deputy` lists the unread Summary, Level with no row count, a `·` between each row's level and what it approves,
    Rules, one row with no group count showing the rules in force, Recheck with the same head and rows as in Lookout, Decisions, whose head holds the day's tokens,
    and the earlier Summaries. Its tab carries the level on as `I`, `II` or `III`, none when off or with none chosen, and
    entering it picks that level's row, with none chosen the first row. `s` asks for a summary, `e` on the unread one marks it
    read; the tab carries an accent `1` until then, from any view. The record of a summary is the sealed report in two columns where it is wide, each line a
    row whose Enter goes to its issue.
    The right side draws the critter in the row's outfit, one sentence and the facts of the ask. Enter there turns the
    picked level on, on Rules opens Instructions filtered to `issues.deputy`, else goes to the row's issue.
  - Right, the picked issue: its track with its facts and buttons, the note box of an act that takes one; then on `now`,
    top down, your move (the question with its files), what happens (the live step, the wait in the list row's words
    with `#N` linked, or for a landed or closed one the patch note and the checks left), the text without its title,
    a long one behind `Show all`, `Done when` from the groom, each line with how it is checked (a test, the page or the
    code), Approvals, always open, and Groom, folded. While a step runs, the live block shows 2 calls and the text folds to about 5 lines. The tabs are `now`, `activity` and `diff`,
    its Banter with the comment box on `activity`, in place of `now`. A pull request shows its state and its one
    control.
  - Enter goes into the record; the next one answers the issue's question, else goes to a step's, else applies its files; with none of them it opens the
    comment box for a stuck issue asked in its comments, else runs Retry, Start or Resume, else opens the run of the step
    at work, else the issue's columns. A step's question already answered is not offered.
    From `activity` and `diff` it first goes back to the `now` tab of a waiting
    row, on both desks, and the footer says so. What patrol waits for by itself (another issue, a reload) is lifted only from
    the actions.
  - The question, a step's question, a file and the stopped issue's Resume are rows of the record (`shell.md`). `x` stops
    the issue, else its running step.
  - The reload switch stays in the card: Land in the question menu goes as the switch stands, its second press naming
    which. Land, a pull request's Accept and Close as wontfix take the second press on the desk alone.
  - In the note box of an act Enter sends only after the question menu's pause or a typed text, and a held one never.
    While the question menu is open the footer names its picked item or the second-press text, on both desks.
  - An answer the typed text or files cannot go with is off, its reason in the menu and under the buttons; a question
    the designer's chat holds offers no `⏎` and says so in the same places. A button of the record that is off (Sketch,
    Start) has its reason as a line under the buttons, unless the `now` tab already names it.
- An issue in Bridge is columns under the Issues hero (`IssueColumns`, `nested-columns` in `docs/ui/design.md`), which
  `Open details` on the desk opens: the issue, then what its picked row opens, then a step's run. An issue the
  board does not list, a closed one too, is fetched by its address. `o` on the desk widens the record over the list and
  folds it back, as Esc does.
  - The issue column, 28rem: a head with the id, state and buttons, the whole title, the stage track, the chips and the
    facts; then the rows `now` (how many things wait for the user), `activity`, `diff`, `bus` and `approvals` when it has
    them, its texts (Filed, Groom, Patch note) and its steps, each with its runs and time.
  - `now` holds, in the desk record's order, the questions, files and notices, what happens, the text, `Done when` and
    the folded Groom, then the related issues; `activity` the comment box and Banter. A step with one run opens its
    report at once; from two runs it lists them, newest first, each opening its report. The diff stands alone.
  - `#/issues/issue/ID` ends in `/now`, `/activity`, `/diff`, `/bus`, `/approvals`, `/text/KIND` or `/step/STEP/RUN`. An
    address with an anchor of the page opens the column that holds it.
  - While a step's session is at work, `now` (the desk's tab and the Lookout page too) draws its step, running time and
    last calls (2 on `now` in Bridge), newest first. Its `Open run` takes Enter when nothing waits, on the desk as
    well; the run stands after `now` (`#/issues/issue/ID/now/run/RUN`) and Esc returns to the `now` it was opened from.
  - `v` opens the activity, `d` the diff, where `,` and `.` go to the previous and next file, `g` the plan; `x` twice
    stops the issue, `o` widens the last column and folds it back. Space opens the issue's actions; the note box of an
    act stands in the head of the column that has the keys.
  - On the card of a proposed `config.yml`, in the diff and in Files for you, `l` turns the switch `rows`/`file`, its cap
    beside it: of the card with the focus, else of the first one. The desk's record has the same key.
  - `esc` goes one column back, from the first one to the issue's row in the desk's list.
- Issue page, in Lookout and on a paired phone: one your-move block under the hero holding the ask, the files to apply and the answer box; the take folds by
  height like any long text. Wide: the your-move and alert blocks span the full width above two columns, Banter on the
  right; Changes spans the full width under both. A proposed `config.yml` shows the settings it changes in place of its
  lines, there and among the files to apply (`your-move.md`). The question of a pull request lists its agent, script and CI files, its build and dependency files, its policy
  files and its binary files each under their own heading, and the other files as a count.
