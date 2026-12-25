---
name: chat-done
description: End the current chat — a research chat or an agent chat journals its result and goes to no one, with a `Next run:` section for the agent's next run and a `Question:` section only for what the chat left open, a plain chat parks. Use for `/chat-done`, which the user runs when the chat's work is finished.
---

# Chat done

Read `$PATROL_SESSION`:

- `chat-agent-coder` launched with `--trees DIR…` (the repos chat): write no result; run `/task-new` on what the chat
  settled, which hands the worktrees to the new task with `scripts/patrol chat done KEY`. patrol journals that on the
  task and the agent and sends the user nothing.
- `chat-agent-coder` launched with `--worktree DIR`: write the result the agent-chat skill names to
  `_work/team/coder/chat-result.md`, then run `scripts/patrol chat done -f _work/team/coder/chat-result.md`.
- Any other `chat-agent-NAME` (agent chat): write your area's typed answer, as for `agent act`, to
  `_work/team/NAME/chat-result.json`, its `report` the short result (what was settled, what changed in your memory,
  what is open; a sketch's result as the agent-chat skill names it) and its blocks only what no act carried out yet;
  then run
  `scripts/patrol chat done -f _work/team/NAME/chat-result.json`. patrol carries it out as the chat run's close and
  journals the report on the agent and the run's item; it goes to no one, the user took part in the chat. A refused
  answer keeps the chat open and prints why.
- `chat-KEY` (research chat): write a short result (what was settled, what is open, whether a design waits for
  approval) to `_work/tasks/KEY/chat-result.md`, then run `scripts/patrol chat done -f _work/tasks/KEY/chat-result.md`. It journals
  the result in the task's Activity, commits the card and keeps the text for the planner, which patrol starts on its
  next pass, as for a note. Before the result says the Jira description is stale or lacks the Scope, read
  `scripts/patrol jira get KEY` and the `jira-synced` state in `scripts/patrol task show KEY`: say it is stale only
  when the description differs from the card's Scope or `jira-synced` was not recorded after the last Scope edit; else
  say Jira is current or say nothing.
- Any other `chat-…` (a chat without a task): run `scripts/patrol chat done` with no file; it parks the chat.

An agent chat's result, the `report` of a typed answer, may hold a `Next run:` section, the line `Next run:` and the text below it, before any
`Question:`: the work for the agent's very next run. patrol sends that text to the agent as a message at close, which
starts its run at once.

End the result with a `Question:` section, the line `Question:` and the question below it, only for what the chat left
open and only the user can settle: a request not finished, a task asked for before the chat closed, a question of the
user's left unanswered. The recap never goes in it. patrol puts the question in the user's Your move; the answer reaches
the agent as a message: the leader of the item the chat is bound to (a designer's sketch on an issue, a coder's
worktree chat on an issue), else the agent of an agent chat, the planner of a research chat. A chat with none of these
is refused a `Question:`. One question per result, and none when the research chat's task already has one open.

Write the result in your session's language (the `language` setting). The chat closes after this turn: say so and end it.
