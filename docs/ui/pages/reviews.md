Owner: designer; loads when a step works on a page it names.

# Reviews and review

- With the reviews feature not live, every command button on the reviews pages is inert with the reason; links and
  copying work.
- The desk (`ReviewDesk`), Bridge's Reviews main page, is the desk of `tasks.md` with rows, a record and acts of its own;
  the Board and the Banter keep their routes, which `:` links. `r` opens the Rules in a dialog.
  - Left, three views, each tab with its row count, amber when it counts rows that wait for the user: `open` (Your move,
    In work, Waiting for author, Queued), `closed`, `runs` (the inspector's Soon and Results).
  - Right, the picked review: its track with its facts and buttons, the note box of an act that takes one, the question,
    then New replies, Findings, the outcome, Earlier replies and Steps; the tabs `now`, `activity` and `diff`, its
    Activity with the comment box under them. An act that is off has its reason as a line under the buttons.
  - Enter goes into the record; the next one opens the question menu: Post, Post nothing, Approve, Review again. With no finding picked Post is off with its
    reason. While the findings load the menu stands on Post, off with its reason; once they arrive it turns Post on, or
    moves to the next answer when nothing is picked; an answer the user moved to stays. A pick or a text changed under
    the open menu sends nothing. With no open question Enter runs Start, Resume,
    Retry, Go to chat, Review now or Review again, the first the review has, else opens the page.
  - `f` goes to the findings and steps through the severities' `Pick every` boxes, Enter turns one, ↑ leads back
    to the question; where nothing can be picked `f` goes to the first finding.
  - The question and each finding are rows of the record (`shell.md`). Enter on a finding picks it for Post or drops the
    pick; Space opens Pick, Edit the comment, Drop or Reopen and Open the line, and changes no pick.
  - `x` stops the review, else its running step, else closes its chat.
  - Post, Approve, Request changes and Retry post take the second press on the desk alone, in the card, the question menu
    and the row's actions. It names the MR, Post's the comment count and Approve's the open blockers, as text beside the
    button, under the field of Retry post's note or in place of the `⋯` row's label until the second press.
  - An ask at level `comment` or `approve` shows its question and its own answers, Post and Post nothing, on the desk and
    on the review's page; the findings then carry no checkboxes.
  - The bar with Post stands under the scrolled findings and covers none of them.
- Diff: the MR's change at the reviewed commit, on the desk its `diff` tab, on a review's page a fold after Findings in Lookout, under both columns at full width in Bridge. It
  says when it is cut at the size limit, and why when it cannot be read.
- Reviews: no fold on To review. Work a rule did without the user (an auto-approved or auto-commented review) carries
  an `auto` Tag in the `claude` tone. The inspector's Board ends with a Closed group, the reviews past their verdict
  newest first, closed by hand and by a rule together, one line each: mono `!IID`, a muted truncated title, then
  `repo · state age`, with an `auto` Tag on a rule's close and a `new` Tag on an unseen one, both in `claude`. Its head
  reads `N`, or `N · K new` with the unseen part in `claude`. `#/reviews/auto` opens the Board. The count is its own:
  the header's reviews badge stays `Your pick` in the `you` tone, and the sidebar's inspector row draws `N new`, then
  `N auto` in `claude`. Opening the Board clears the reviews unseen then, opening a review's page clears that review;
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
  the hint `Pick the findings to post below, then Post them.` shows only when the question is empty.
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
