Owner: designer; loads when a step works on a page it names.

# Issues

- Issues (`#/issues`): hero, then pull requests, the deputy and Banter; a nav note
  reads `<total> · <exception>`. The hero's title buttons are "+" (New issue) and the intake toggle; Worktree
  chat is a ⋯ item that opens the popover of a hidden ChatLaunch anchor with a Branch field (`generated` when empty)
  and the None and cmux browsers, which opens the coder's chat on a new worktree at HEAD; while the coder's chat is
  open the item is greyed, its reason as title.
  Bridge: the hero, then the desk; the Bridge tab opens here, not on Board.
  With the intake off the hero lists as work only issues that go on without Start; the user's asks stay.
- The New issue form picks its kind with two toned buttons, friction (picked at first) and bug, the other kinds in one
  compact native select, reached by Tab from the text, with no shortcut or key hint of its own.
- Pull requests (open ones of patrol's GitHub repository; no block when none): before Banter a Section counting them
  and `N failed`, in Bridge a group of the desk; a row links `#N title` to GitHub and shows its state and
  author and at most one control at the right: while no issue holds it, Take, or none when the user has no push right on
  origin, its state then the GitHub check; else Answer when its issue waits for the decision, or Open, both links to the
  issue, its state then the issue's.
- The deputy (`deputy.tsx`), in Lookout a folded block whose head draws its critter, its level in words, what it judges
  and the day's tokens, no count of waiting asks; in Bridge the desk's view `deputy`, its tab with no count.
  - Its parts, in order: the level; the asks left to the user, a neutral list, each with one sentence why; `Your rules
    for the` deputy, the user's standing decisions, folded to one line with its count, added and deleted; the
    decisions, one list newest first behind `Show more`, a row with what was decided, on what grounds, who judged, the
    tokens and how its ask ended. A record with no ask (a retry, a stall) is in it too, past days included. A reason
    longer than two lines folds under a chevron. An entry of an issue links to it.
  - A gap under the block keeps it apart from Banter, whose section heads look alike.
  - A comment, new issue, stall or `needs you` left to the user leaves the list once it is answered, taken or has a step.
  - The level is off, 1, 2 or 3, each with what it approves and its tokens a day, or that they are not measured; `trial`
    while none is chosen. A higher level takes a second press, a lower one and off a single one. A delete takes a second.
  - A verdict the board marks hidden reads `hidden until you answer`; one with no pick reads its result, as `unsure`.
- The desk (`IssueDesk`), Bridge's Issues main page, is the desk of `tasks.md` with rows, a record and acts of its own; the
  Board and the Banter keep their routes, which `:` links.
  - Left, four views, each tab with its row count, amber when it counts rows that wait for the user: `open` (Your move:
    the issue asks, the steward asked a stuck one in its comments, a step of it asks or its files wait; In work; Queued; Landed, each row saying who checks it and when; Pull requests), `closed`, `runs` (the steward's
    Soon and Results), `deputy`, which `p` opens. A pull request that lands as an issue is counted with the issue. `n`
    opens New issue, in `deputy` the form of a new rule; while the field of the form has the focus the footer names its
    two keys alone.
  - `deputy` lists Left to you, Level, the user's rules and Decisions, whose head holds the day's tokens.
    The right side draws the critter in the row's outfit, one sentence and the facts of the ask. Enter there turns the
    picked level on, else goes to the row's issue; `x` twice deletes the user's rule.
  - Right, the picked issue: its track with its facts and buttons, the note box of an act that takes one, the question
    with its files, why it stands still, then Approvals, always open, and Filed and Groom, folded; the tabs `now`,
    `activity` and `diff`, its Banter with the comment box under them. A closed one leads with its result. A pull request shows its state and
    its one control.
  - Enter goes into the record; the next one answers the issue's question, else goes to a step's, else applies its files; with none of them it opens the
    comment box for a stuck issue asked in its comments, else runs Retry, Start or Resume, else opens the page. A step's question already answered is not offered.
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
- Issue: one your-move block under the hero holding the ask, the files to apply and the answer box; the take folds by
  height like any long text. Wide: the your-move and alert blocks span the full width above two columns, Banter on the
  right; Changes spans the full width under both. The question of a pull request lists its agent, script and CI files, its build and dependency files, its policy
  files and its binary files each under their own heading, and the other files as a count.
