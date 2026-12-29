Owner: designer; loads when a step works on a page it names.

# Reviews and review

- With the reviews feature not live, every command button on the reviews pages is inert with the reason; links and
  copying work.
- The desk (`ReviewDesk`), Bridge's Reviews main page, is the desk of `tasks.md` with rows, a record and acts of its own;
  the Banter is its column at `reviews/banter` (`leaders.md`), opened by `b` or `:`; `reviews/board` and `reviews/auto` open the `open` view.
  `r` opens the Rules in a dialog.
  - Left, three views, each tab with its row count, amber when it counts rows that wait for the user: `open` (Your move,
    In work, Waiting for author, Queued), `closed`, `log` (the inspector's runs, as on Issues).
  - Right, the picked review: its track with its facts and buttons, the note box of an act that takes one, the question,
    then New replies, Findings, the outcome, Earlier replies and Steps; the tabs `now`, `activity` and `diff`, its
    Activity with the comment box on `activity`, in place of `now`. An act that is off has its reason as a line under the buttons.
  - Enter goes into the record; the next one opens the question menu: `Pick findings · N` on `f`, which opens the
    review's findings column, then Post, Post nothing, Approve, Review again. It stands on Pick findings, on Post once a
    finding is picked; an item the user moved to stays. With no finding picked, and while they load, Post is off with its
    reason. A pick or a text changed under the open menu sends nothing. With no open question Enter runs Start, Resume,
    Retry, Go to chat or Review now, the first the review has, else opens the review's columns.
  - `f` goes to the findings and steps through the severities' `Pick every` boxes, Enter turns one, ↑ leads back
    to the question; where nothing can be picked `f` goes to the first finding.
  - The question and each finding are rows of the record (`shell.md`). Enter on a finding picks it for Post or drops the
    pick; Space opens Pick, Edit the comment, Drop or Reopen and Open the line, and changes no pick.
  - `x` stops the review, else its running step, else closes its chat.
  - Post, Approve, Request changes and Retry post take the second press on the desk and in the review's columns, in the
    card, the question menu and the row's actions. It names the MR, Post's the comment count and Approve's the open blockers, as text beside the
    button, under the field of Retry post's note or in place of the `⋯` row's label until the second press.
  - An ask at level `comment` or `approve` shows its question and its own answers, Post and Post nothing, on the desk, in
    the review's columns and on its page; the findings then carry no checkboxes.
  - The bar with Post stands under the scrolled findings and covers none of them.
- A review in Bridge is columns under the Reviews hero (`ReviewColumns`, `nested-columns` in `docs/ui/design.md`), which
  `Open details` in the row's actions opens on the desk: the review, then what its picked row opens, then a step's
  run. A review the board does not list, a closed one too, is fetched by its address. `o` on the desk widens the record
  over the list and folds it back, as Esc does.
  - The review column, 28rem: a head with the MR ref, state and buttons, the reason of each act that is off as a line
    under them, the whole title, the stage track of an open one and the facts; then the rows `now`, `findings` with its open blockers and count, `activity`, `diff` and `events`, its
    texts (MR description, Summary, Posted, Verdict) and its steps, each with its runs and time.
  - `now` holds the agent at work or what the review waits for, the question, the new replies, the outcome and the
    earlier replies. Its main action is `Pick findings · N`, never Approve. `findings` has the rows and the Post bar of the
    desk; `activity` the comment box and Banter. A step with one run opens its report at once; from two runs it lists
    them. The diff stands alone.
  - `#/reviews/ID` ends in `/now`, `/findings`, `/activity`, `/diff`, `/events`, `/text/KIND` or `/step/STEP/RUN`. An
    address with an anchor of the page opens the column that holds it, `#finding-N` on that finding.
  - `f` opens the findings and steps through their `Pick every` boxes, `v` opens the activity, `d` the diff, where `,`
    and `.` go to the previous and next file; `x` twice stops what the desk's `x` stops, `o` widens the last column and
    folds it back. Space opens the finding's and the review's actions; the note box of an act stands in the head of the
    column that has the keys.
  - `esc` goes one column back, from the first one to the review's row in the desk's list.
- Diff: the MR's change at the reviewed commit, on the desk its `diff` tab, in the columns one of its own, on a review's
  page a fold after Findings. It says when it is cut at the size limit, and why when it cannot be read.
- A review's page (`ReviewPage`) is of Lookout and a paired phone.
- Reviews: no fold on To review. Work a rule did without the user (an auto-approved or auto-commented review) carries
  an `auto` Tag in the `claude` tone. The inspector's Board ends with a Closed group, the reviews past their verdict
  newest first, closed by hand and by a rule together, one line each: mono `!IID`, a muted truncated title, then
  `repo · state age`, with an `auto` Tag on a rule's close and a `new` Tag on an unseen one, both in `claude`. Its head
  reads `N`, or `N · K new` with the unseen part in `claude`. In Lookout and on a phone `#/reviews/auto` opens the
  Board. The count is its own:
  the header's reviews badge stays `Your pick` in the `you` tone, and the sidebar's inspector row draws `N new`, then
  `N auto` in `claude`. Opening the Board page clears the reviews unseen then, opening a review's page or columns, or
  picking it on the desk, clears that review;
  one closed while the Board is open stays unseen. A review page's hero draws the step at work,
  else the reviewer, never the inspector; while an `answer` step runs it keeps the review's state word and tone, its
  scene says `On it` and its act line reads `answering your comment`. It shows the verdict, what the change does, findings to pick and post,
  Approve and Reject. The hero's Chat (a `ChatLaunch`) opens the review chat with the reviewer in the review's worktree:
  inert with `A review step is running · chat once it ends` while a step runs, absent on a settled review. While the
  chat is open Go to chat and Close chat (armed in `fail` on the first click) replace it and the hero's state button
  beside Refresh, and the review's steps wait until it closes. Each step in Steps shows in its `Meta` line a `step N` `RecordLink` to the record route whose `Peek` shows the step's key fields and link counts. Banter comes after Steps and Activity, last: the shared `Composer` writing to the reviewer once a review step started and to the
  inspector before that, the item's comments and events newest first. The box is hidden only on a settled review and
  stays beside an open pick, whose own answer box is the same `Composer` with Review again and Post nothing as its
  buttons. The pick's box shows the ask's question, the review's summary with its line breaks, above the `Composer`;
  the hint `Pick the findings to post below, then Post them.`, without `below` in the columns, shows only when the
  question is empty.
  A review done or waiting for its author has Review again as its state button and a `⋯` row, Approve then in `⋯`
  alone; it opens the step note with an optional comment. Replies no review has read stand first, under that note, in
  `New replies` with a labelled Review again in its head; the read ones stand in `Earlier replies` after the findings. Both run
  newest first, and the newest reply of the two shows its age.
  Levels: `review` stores the findings for the user's pick; `comment` posts the standing blockers, shoulds and questions;
  `approve` does the same and approves only a head with none of them, nits never standing in its way. A post always
  ends waiting for the author, a blocker or should also requesting changes, a picked should at level `review` included;
  a question alone posts without a request; the verdict reads `need-work` with any of the three, `approve` otherwise.
  Never a post and an approve on one head: when the user's own approval stands on the head, the post holds and Your move
  shows an ask on the review, `Post the findings beside your approval` or `Post nothing; your approval stands`. An
  approval that dropped on a rebase of the same patches is approved again by patrol when it was an `auto` one; a hand
  one shows in Your move as an inspector ask on the review, whose ✓ approves again.
