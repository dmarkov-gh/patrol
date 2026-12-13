Owner: supervisor; loads where a brief names it: every issue step and the area runs of supervisor and renovator.

# Sessions

The planner is the task's claude session, always headless, for research and design (`/task-start`): work starts it (the
page's start button, a note, an answer to its question) and it runs while it has work, ending its turn when no question
is open and no note waits; one planner run per task at a time, and the next note or answer starts it again. The user's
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
planner's next run. Part, review and issue steps run headless; the leaders run on call. `patrol` is the binary and its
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
- Each conversation patrol launches is a `launch` row; `scripts/patrol stats` sums what they took from their transcripts:
  tokens, active minutes, model, and the subagents and experts each called. The row also holds what the launch asked for
  (cwd, agent, model, effort, permission mode) and what its SessionStart reported; a mismatch at a start or resume is a
  `patrol.error`, journaled once per field with its expected and actual value, not on each repeated start.
- An agent chat runs its agent's area-run grants plus `agent act` and `chat done`; the coder's worktree and repos chats
  keep their own. One executor in patrol carries out a typed answer, from an area run's output, a mid-chat
  `patrol agent act -f FILE` (over `act.sock` in the state dir) or the chat's close (`chat done`, a hand-in): one check,
  one refusal, one journal, each act added to the chat's open run. A stop of patrol ends an agent chat at its turn end.
- The page's New chat opens a chat without a task, for work questions and tools, on the `work` profile: its park keeps
  it for later, `/task-new` in it turns it into a task and closes it. About patrol it only files issues: its Write/Edit
  in this repo is limited to `_work/` and `local/`. A research chat is no such chat: it is never parked, and a task it files is a follow-up while it stays open.
- patrol acts on MR events itself: it links new MRs into parts, records merges and removes their clean worktrees,
  follows GitLab rebases, saves failed CI logs and retries infrastructure failures, and moves each part's flow and the
  task's stage; what needs judgement goes to the foreman as a message.
- A task done or dropped (stage done with every rollout finished, or its Jira status done) with Next items still open
  sends its planner one message, to check how the task stands and close or drop each item that names finished work;
  patrol closes a rollout item itself when its rollout passes. The planner never releases or purges on it: Release
  is the user's button, shown once every item is closed.
- Each MR the user reviews is a review item (`patrol review list`); a rule (`patrol review rule`, the user's) takes
  it at level review (findings for the user's pick), comment (the standing findings posted) or approve. The page's ✓
  and ✗ are the user's verdict.
