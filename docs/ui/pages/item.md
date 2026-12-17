Owner: designer; loads when a step works on a page it names.

# Item page

The detail page of an issue (`#/issues/issue/ID`), a part (`#/task/KEY/part/ID`), a review (`#/reviews/ID`) and a task
(`#/task/KEY`).

- One order: the head (`ItemHead`, the task's `PageHead`), at 430px the hero band, the your-move block (`MoveBlock`:
  the `you` ring, the author line `<nick> · Asks you · age` with the member's head, the body indented past it), the
  kind's blocks (a part's Chain and Test, an issue's Approvals), Changes (the one `DiffView`), then Banter last with its
  one `Composer`. At wide Changes lists the files as a tree, on an issue across the page width above the two columns, on a part in the left one; in the panel it lists only the files, and a tap opens the diff in the wide tab. A phase shows only in the stepper, never again in a meta line or an event row. What differs:
  - Task: the stage track sits above the hero (the stage is the task's); Next and Chains precede the tabs, and the
    Activity tab is its Banter, holding the one composer to the planner; in the unpaired panel a rollout's checks
    question and the prod deploy stay in its chain, at wide and on `#/tasks` they are only in the your-move block, the
    wide part page keeping them in its chain. Paired, the panel task and part pages draw no ask.
  - Task, part and `#/tasks`: a part's ask is one body on all three (`PartAsk`): the whole question, Ship, Post or
    Resume, the other options under the comment box, the held hint. The Ship form edits the MR title and description.
  - Task and part, wide tab: no hero, the part's route stepper in its place.
  - Closed issue: no hero; its head's muted totals trigger is the cost line.
  - Issue: the Stuck box sits between the hero and the your-move block, saying whether the hold needs the user.
  - Part: Banter has no box of its own; the ask's `Composer` is the part's one box, to the foreman.
  - Review: Banter's box stays beside the open pick's box, which writes to the inspector.
- At 430px the page is one column. At wide the head, with the route stepper and the links, stands above two columns:
  the your-move block and the kind's blocks on the left, the Banter on the right; no hero. An issue and a part put the
  your-move blocks full width above the columns; a part's left column holds Changes and is wider than its Banter.
- Paired (wide mode on), the panel issue page holds only the head, the hero and the hold state.
- The hero in the panel has no title line: the critter (the running step's agent, else the kind's idle default), the
  act line, Talk and the crew; the head holds the title, the buttons, ⋯ and the stepper. A closed issue has no hero.
- Every item and task head shows the same totals (tokens, minutes, rounds, asks with their wait, expert calls), drawn
  by one shared function.
- `ItemHead` has four lines: 1 the crumbs and the mono ref with the buttons at the right, the run toggle and Stop among
  them and ⋯ last (at 430px the crumbs truncate first, the buttons keep their size); 2 the whole title, never clamped;
  3 the chips on one `nowrap` line: the state and the move chips the user acts on (hold, stuck) always stay, the others
  stay while they fit, no comment count; 4 the row `StageTrack` with its facts (hold, lane, round, main moves, time,
  live tokens) as one muted line under it. That line ends in one info trigger, the muted totals text, or an info icon
  without totals; its popover lists the chips that did not fit, then the totals (Tokens, Active time, Rounds, Asks,
  experts), never a step's facts.
- Under line 4 one line of links jumps to the latest text of each kind, opening it when folded and flashing it; a text
  the item lacks has no link: an issue `Filed · Groom vN · Patch note`, a part `Spec · Plan vN · Draft · MR !N`, a
  review `MR description · Summary · Posted · Verdict`.
- Issue head: chips kind, size, author, task, age. Review head: line 1 the crumbs `Reviews › !N` and the mono MR ref,
  then the run toggle, Chat, Open MR, the other hero buttons and ⋯; line 3 the author, repo and pipeline chips with the
  level and draft tags kept; line 4 the fetch-review-post-verdict track. Its hero holds no run control or title. Part
  head: line 1 the crumbs `Tasks › KEY` and the mono part name, then Retry, Stop and Open MR (icon-only) and ⋯ with Skip
  STEP, Reset and Close; line 3 the state chip, then part, size, repo, branch and age; line 4 the part's route stepper
  with the frozen note.
- The task page's PageHead is stacked: the mono key and Open in Jira on line 1, the whole summary on line 2, the status
  and totals as `bg-hover` chips on line 3. The wide task page draws no head.
- Approvals is a Section of one-line rows, a closed issue's too: the diamond in the leading slot, the bind, the nick or
  You, `covers STEP` linking the step once asked, and the state at the right.
- The Banter is one feed, newest first under its comment box, never sticky, windowed like the leader's; every item has
  one leading slot of `HEAD_SIZE` holding the member's head. The filed message is always its last item, above `Show
  more M`, its author rendering as that actor does everywhere, a split part's rewrite as the steward's.
- A kind's texts are `TextBlock` rows of the Banter at their time, never boxes: an issue's Filed, Groom vN and Patch
  note, a part's Spec, Plan vN, Draft and MR. The latest Groom or Plan is open, older ones fold to their head line, and
  each version past v1 lists what changed against the one before it.
- An open ask is not a feed item: it is the your-move block under the hero, holding the ask, the files to apply with
  their Apply (spaced under the text as a feed comment's, 4px), and the AskReply field under Done and Refuse, which
  sends `area-ask ID reply` to the steward; the Banter box stays for the user's own messages. A leading slot centres on
  the first text line.
- In the feed an asked/replied event takes the full comment layout; only one-line events (took, stage) stay an inline
  run beside a dot. A relation the feed states with a link (split from, merged here) gets no second status line; the
  meta never says `from <source>`.
- A closed issue, a wontfix included, takes comments until it is released; a comment files a follow-up issue. Split and
  merged issues point to their target. A landed issue's result is a patch note card with a `ScrollText` icon, above the
  take; both fold by height like any long text.
- A comment's screenshots and files join the issue's routed viewer set (`…/view/N`); Escape does what Close does.
