Owner: supervisor; loads where a brief names it: every issue step and the area runs of supervisor and renovator.

# Sessions

The planner is the task's claude session, always headless, for research and design (`/task-start`): work starts it (the
page's start button, a note, an answer to its question) and it runs while it has work, ending its turn when no question
is open and no note waits; one planner run per task at a time, and the next note or answer starts it again. A message
still queued when the planner ends its turn goes into that run, unless a stop or a clear holds it. A message from
the foreman or another task's session starts the planner too while the task has an open part. The user's
approval on the page files the parts and ends the planner, as does `patrol task stop KEY`. On a led epic the planner
stores a design of child tasks instead, never parts; after the approval it creates them and their `Blocks` links through
the Jira MCP. The question and its options
show in Your move, and the run waits up to nine minutes for the answer, else ends and the answer starts the next run.
The user writes to a headless planner only through the task page's notes and Your move. The one interactive session on
a task is its research chat (`/task-chat KEY`, the page's Research chat): a session in its own workspace, row
`chat-KEY`, with its own conversation, which works out the plan with the user and hands the result to the task with
`/chat-done` (`patrol chat done`). One of the planner and the chat runs on a task at a time: the chat opens only while
the planner is off, and while it is open it holds the task — no planner run, note, answer, approval, drop, purge or
release — until it closes, by its own exit, the page's Close or a sweep of a dead row; what waited meanwhile reaches the
planner's next run. A chat started or resumed from a phone runs with Remote Control; one started on the Mac does not.
patrol closes a chat ended or archived in the Claude app once its turn is over.
Part, review and issue steps run headless; the leaders run on call. `patrol` is the binary and its
commands, `patrol run` the loop.

- `patrol run` is the loop; the cmux sidebar `cmux/patrol.js` (`scripts/patrol sidebar install`) starts it with
  `scripts/start`, which builds `bin/patrol` and execs `bin/patrol run`; its
  `stop` has every planner end at its turn end; a start resumes nothing, the next note, answer or the page's start button runs the planner.
- Every claude patrol launches is a row of `patrol.db` named `KEY` (the planner, opus, a headless run without a workspace),
  `rollout:svc:env:ref` (headless `/rollout-check`, see `patrol rollout`), `item:ID:ROLE:N` (one step
  of item ID; a part's step runs in its worktree under `REPOS`), `ask:AGENT:N` (one expert call), `area:AGENT:N`
  (one run of an agent's area role, the steward's included) or `chat-…` (`chat-KEY` the research chat of task KEY,
  `chat-agent-NAME` the chat with agent NAME, held as that agent's open `chat` run, `chat-review-ID` the chat with the
  reviewer on review ID, in its worktree, holding that review's steps and worktree while open); its launch exports
  `PATROL_SESSION`, which the
  `patrol hook` SessionStart, UserPromptSubmit and Stop hooks read (a planner's open question, stored by `task ask`, shows
  its task as asking you). A planner run resumes its conversation while that is below `sessions.context_save` percent of
  its window, else starts a new one from the card; `patrol task stop KEY` has the planner end at its turn end, the card being what
  the next run reads; `patrol task restart|clear|purge` manage the rest.
- An item step's shared CLAUDE.md and rules go in the system prompt (`--append-system-prompt-file`, subagents too);
  its settings' `claudeMdExcludes` keeps Claude Code from loading them again. A review step's checkout files stay
  Claude Code's to load.
- Each conversation patrol launches is a `launch` row; `scripts/patrol stats` sums what they took from their transcripts,
  or from its log for a run that keeps none: tokens, active minutes, model, and the subagents and experts each called.
  The row also holds what the launch asked for (cwd, agent, model, effort, permission mode) and what its SessionStart reported; a mismatch at a start or resume is a
  `patrol.error`, journaled once per field with its expected and actual value, not on each repeated start.
- An agent chat runs its agent's area-run grants plus `agent act` and `chat done`; the coder's worktree and repos chats
  keep their own. One executor in patrol carries out a typed answer, from an area run's output, a mid-chat
  `patrol agent act -f FILE` (over `act.sock` in the state dir) or the chat's close (`chat done`, a hand-in): one check,
  one refusal, one journal, each act added to the chat's open run. A stop of patrol ends an agent chat at its turn end.
  It continues its conversation only while that is below `sessions.context_save` percent of a 200k window, else it
  starts anew from `notes.md`. The running chat of an area agent whose tools hold the cmux browser (designer, renovator)
  opens the page's read-only view at the one-time URL `scripts/patrol page view` prints; every other session is refused
  the view's port, and this chat too the main page's.
- The page's New chat opens a chat without a task, for work questions and tools, on the `work` profile: its park keeps
  it for later, `/task-new` in it turns it into a task and closes it. About patrol it only files issues: its Write/Edit
  in this repo is limited to `_work/` and `local/`. A research chat is no such chat: it is never parked, and a task it files is a follow-up while it stays open.
- A research or incident report, a rollout with a finished check and an agent's last deep run open as a chat from
  their row: Continue goes on in the conversation that wrote the result, Fresh starts a new one with the report's path
  or the result (`Continue chat` and `New chat` in a rollout row's `⋯`). Continue is absent without a kept conversation, once its transcript is gone, and while a rollout has
  checks to run. A chat links its report to itself with `patrol chat research SLUG`.
- patrol acts on MR events itself: it links new MRs into parts, records merges and removes their clean worktrees,
  follows GitLab rebases, saves failed CI logs and retries infrastructure failures, and moves each part's flow and the
  task's stage; what needs judgement goes to the foreman as a message.
- Replies on the MR of the user's part are sorted by the foreman into a `fix`, a question for the user or a drafted
  reply.
  - A reply is every new note of someone else in an unresolved thread, an already sorted one included; someone else's
    general comment newer than the user's last general one, which the user's thread replies and pushes do not close; and
    each open thread of an MR patrol sees for the first time. No Request changes is needed. A comment with a like is an
    ordinary comment; a like alone, a bot's general comment and a system note are no reply.
  - With the part's team review on, sorting starts by itself: at once while the part waits for the team review or the
    merge, an approved MR included; once CI passes while it runs; after the running step or the user's answer otherwise.
    With the team review off, the foreman is told and decides.
  - The foreman sorts even with its intake off. A `fix` goes to code when the intake is on or the user started the task,
    the task is not stopped and a slot is free. Fixes and replies reach the MR only on the user's Post.
  - The Post form has a row for every sorted thread. A question's proposed reply is posted only when the user turns it
    on; a question with a posted reply opens no further ask. A question thread left after a Post with a blank reply box
    opens an ask at once; the box's text goes to the foreman.
  - By hand: while nobody sorts the threads, the part's page shows how many wait and why. Its `Handle threads`, with an
    optional comment, starts sorting with the team review or the intake off too; when the off intake or the user's Stop
    holds the task, it starts the whole task, other parts included. The button is absent while another step runs or the
    part waits for the user's answer.
- Open Next items of a task that is done (stage done with every rollout finished) or closed in Jira are the user's move:
  ticked or dropped on the page. No planner run starts for them; the user can ask the planner in the task's composer.
  patrol closes a rollout item itself: done when its rollout passed, dropped when the user skipped the check; a failed or
  undecided one stays open. Release is the user's button and waits for the last item; a task closed in Jira has no
  Release, patrol purges it after the last item.
- Each MR the user reviews is a review item (`patrol review list`); a rule (`patrol review rule`, the user's) takes
  it at level review (findings for the user's pick), comment (the standing findings posted) or approve. The page's ✓
  and ✗ are the user's verdict. An MR is clear when it is no draft and its head's pipeline has finished and not failed,
  or it has none.
  - The first review starts by itself when all hold: the MR is open and clear, the user is its reviewer, a rule
    matches, the inspector's intake is on and a slot is free.
  - The next one starts by itself at the review's level only after a push that changes the diff, once the MR is clear;
    with the intake off, only when the user started the review by hand. A rebase with the same patches, an author's
    reply and a like start nothing.
  - By hand, whatever the slots and the intake, at level review: Review now on a new review or one waiting on its MR;
    Review again, with an optional comment, on one done or waiting for its author, while the MR is open and the user
    its reviewer.
  - A reply in a discussion the user wrote in, resolved or not, and the author's general comment after the user's first
    note go to the review's page and the inspector once the review waits or is done, and to the next review step. A
    review step reads the newer ones itself when it starts, and those do not go to the inspector. A like without text is
    not read.
