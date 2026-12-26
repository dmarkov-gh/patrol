---
name: task-start
description: Start or resume a task — load the Jira issue or a `NOTASK-<slug>` task, keep its card, link its epic, research the code and settle the design with the user, and store it as parts for the user's approval on the page, after which patrol runs the parts. Use for `/task-start KEY [description]` or when asked to pick up, start or continue a task or epic by key.
argument-hint: KEY|NOTASK-<slug> [what to do]
---

# Task start

Arguments: `$ARGUMENTS` — a task key, optionally followed by the user's own description of the
work or of the part to do now. It wins over Jira's where they differ.

- `[A-Z][A-Z0-9]+-\d+` → a Jira issue.
- `NOTASK-<slug>`, slug `[a-z0-9-]+` → no Jira: skip every Jira step below. The description is required; ask for it
  if missing and no card exists yet.

The planner researches and designs, headless: the user reads it on the task page and answers its questions in Your move. patrol
files the parts once the user approves the design, runs each through its route (the foreman deciding what the flow
hands it) and ends the planner. A note or an answer on the task page starts the planner again.

While the task's research chat (`/task-chat`) is open the planner does not run. A message from `chat-KEY` in SessionStart is that
chat's result: it may have changed the card or stored a design, so read the card and `scripts/patrol task show KEY`
again before acting.

## Asking the user

Never AskUserQuestion: nobody reads the planner's session. A question goes through `scripts/patrol task ask KEY -f _work/tasks/KEY/ask.json`,
run alone with the Bash timeout at 600000:

```json
{"question": "markdown, the context first", "options": [{"key": "short", "label": "what the button says"}]}
```

- The user sees the question and its options in Your move and on the task page, and may answer in their own words
  instead of an option. The text of a turn is unseen until it ends, so the question holds what the user needs
  to decide: the options, pros, cons and a recommendation of each open choice. At the design gate `Scope` and the parts
  stay out of it: the user reads them in the stored design (`design.md` Gate).
  At most 6 options; a list to confirm (repos, instructions) is one confirm option and the free text for changes.
- The command prints what arrives: each message as `- HH:MM user: text`, the user's answer or any note. Act on it
  before going on.
- `No answer yet: end your turn; the answer starts your next run.` → end the turn with the stage line and nothing
  else. The answer starts the planner again with the same conversation.
- `Stop: end your turn now.` → end the turn at once. `No question is open` → go on.
- Without `-f` the command waits again on the question already open, when a note arrived and the answer is still due.
- A manual step left to the user outside the page (config edit, check, close) is a question with a `done`
  option, saying what to do and what the planner does on `done`; file the step as a Next item, never leave it as reply text. The
  page's own moves (design approval, an adopted MR waiting) stay as they are.

A run ends once no question is open and no work is left: end the turn then, and a later note or answer starts the planner.

## 1. Card

The session's starting directory is the repo root and must contain `_work/`; if it does not, ask where the root is.
Repo paths are relative to `REPOS` (`CLAUDE.md`).

`_work/tasks/KEY/task.md` is the memory across sessions. patrol renders its header — title, Status, Epic, Links, Ship,
the part table, the Merged line and the `## Next` checklist — from its database up to `<!-- /patrol -->`; change it with
`scripts/patrol task set KEY title|status|epic|epic-title|links|ship VALUE`. Below the marker the card is yours: goal,
`## Scope`, `## Done` and free sections, only what the next run needs. Notes go in `_work/tasks/KEY/notes-*.md`; link with
relative paths.

Next items are the checklist of what the planner or the user still owes, kept in patrol, never written into the card:
`scripts/patrol task item add KEY 'text'` files one (`-f FILE` for a longer text), `task item done|drop KEY ID -m WHY`
closes it, `task item list KEY` lists them. A deploy to check is filed with `--rollout ENV,SERVICE[,PART]` and its
signals as the text; patrol closes it when that rollout passes, so the planner never ticks it. `add` takes
`--after-part ID` and `--after-item ID`, each repeatable: `done` is refused while that part is neither merged nor closed
or that Next item is open. An item's language and first word follow `CLAUDE.md` Text for people.

- **Epic** → an epic key (a card under `_work/tasks/epics/`, or a Jira type starting with `Epic`) follows `epic.md`
  beside this file, never `task new`; taking an unassigned epic assigns it to the user.
- **Exists** → `scripts/patrol task resume KEY` adopts the key's branches and MRs missing from the card as parts,
  and prints one `adopted` line each, then the stage, the card, `check` and `mr`. On `adopted` lines or `check`
  reporting `no card`, follow `adopted.md` beside this file. Report the open Next items in two or three lines; a Next
  item `user asked: …` is acted on before anything else. Stage `research` → step 3 on; `design` → the design waits
  for the user's approval: say so and answer their comments, a change being step 5 again. `parts` or later → the user
  wrote to this task: answer them from `task show KEY` and the parts' pages; a change to what a part does is a
  redesign (step 5).
- **Missing** → read the issue through the Jira MCP: its type, description, subtasks and links (a subtask or linked
  issue can be the part the user means). Then `scripts/patrol task new KEY` (NOTASK: `scripts/patrol task new KEY <title>`); it fills the header, links the epic
  and prints the issue line; it also adopts the key's existing branches and MRs as parts and prints one `adopted` line
  each, handled by `adopted.md` beside this file; exit 3 means the issue is not the user's: stop. Write the goal
  and `Scope`: `In` comes from the summary and the description's why and to-do blocks, a description of another
  shape being read for the same facts; write `Done when` yourself as the observable result of those. Then
  `scripts/patrol task set KEY jira-synced` (`jira.md`), and go on with steps 2–5. A `notes-origin.md` beside the
  card is the chat the task came from: read it first and skip the research it already holds.

`task new` and `task start` move an issue in the ready or hold status (`CLAUDE.local.md`) to the in-work status
themselves; any other status, or a warning on stderr, means it stayed: transition it through the Jira MCP, then
`scripts/patrol task set KEY status <that status>`. Fix what `check` reports in `_work/` and say what changed.

## 2. Epic link

A task under an epic follows the epic-context rule of `research.md`; with an epic card
`_work/tasks/epics/EPIC/epic.md`, its `## Tasks` lists this one.

## 3–4. Repositories and research

Follow `research.md` beside this file: repos, instructions, research, `Scope`, options.

## 5. Design

Follow `design.md` beside this file: the spec, the gate, `task design`, redesign.

## Jira

Description shape, read-before-draft and the gates that write: follow `jira.md` beside this file.
Before every `editor` call for a Jira description, read `jira.md` and pass its path as the guide file.

## While working

- A turn ends on `No answer yet` of `task ask`, or when the next move is the user's on the page or patrol's; never on a
  status report while a step of yours is open.
- A session started on call (the prompt says `on call`) answers the messages SessionStart lists from the card and
  `task show KEY`, asks through `task ask` when it needs the user, runs no `task clear`, takes a change to a part
  through `task design`, and ends with the answer as its last message, which the user sees in full. With no design
  stored and the stage still research, it goes on to steps 3–5 after answering.
- The messages SessionStart lists, and the files they name, are the user's material, posted before this run or
  between runs: read them before research and design, on any run.
- End every reply, and start every question, with the stage: `stage → whose move → next step`, 2–3 lines.
  Every word to the user is in your session's language; Jira texts take SessionStart's `Team texts:` language; card
  and journal lines, Next items aside, stay English and are never pasted into the reply.
- Before the first `scripts/patrol db` or `kubectl` call read the site `k8s` skill (`local:k8s`).
- `scripts/patrol flow` is the lifecycle; `scripts/patrol task show KEY` prints the stage, which patrol derives from
  the pending design and the parts. An answer that defers goes into a Next item with what reopens it; no session asks it
  again before that.
- A branch or MR adoption missed goes on with `scripts/patrol part link KEY REPO BRANCH URL`; a wrong row comes off
  with `scripts/patrol worktree forget KEY REPO BRANCH`, with `--worktree` when its worktree is on disk (the branch
  stays). Then `scripts/patrol task sync`: patrol computes the stage and the part states, the planner never sets them.
- Right before any question about an MR or a Jira text, run `scripts/patrol mr KEY` and `scripts/patrol jira get KEY`
  and drop a question the fresh state already answers. Options that name issues give their keys.
- A few reads or one narrow search of repo code you do yourself; a question that spans several repos or needs a wide
  search goes to an Explore agent, every Explore call with `model: "sonnet"`.
  Ask only what the design needs, at most 3 points per call, at thoroughness `medium`. The prompt names the repo and
  directories to search and gives the agent its reading budget: at most 12 tool calls, search before reading, read line
  ranges rather than whole files, then answer in under 500 words and list what stayed open. What stayed open gets one
  follow-up call under the same budget. Do not split it into more, smaller calls: each pays about 17k tokens for its
  own context. Keep your context small: an agent is asked for a conclusion with its evidence and no file dumps; bound
  every command's output.
  Run every research agent in the foreground (`run_in_background` false) and never end a turn while one is pending: the
  headless session exits with the turn and its agents die.
- Keep `task.md` current before every turn end: a stop or a context clear gives no save step, and the next run reads
  only the card.
- The user asks to clear → update the card, then `scripts/patrol task clear KEY`; to stop the planner →
  `scripts/patrol task stop KEY`.
- A user's close of a finished task → follow `close.md` beside this file.
- What the user had to explain, or what kept asking for permission → `scripts/patrol issue add -k
  bug|friction|permission|knowledge 'what happened; what would have prevented it'`.
- A finding outside the task that recurs across repos becomes one `scripts/patrol instruction add -t
  tasks.request -r <a> -r <b> -f FILE` (line 1 the instruction, then the recipe), not part of a part.
- A repo or plugin rule that is wrong, vague or at odds with what reviewers ask, and gets in the way, becomes a
  proposed instruction: check `scripts/patrol instruction list <repo>`, run `scripts/patrol instruction add -t
  tasks.request -r <repo> -f FILE` and go on without waiting. `<repo>` is the repo holding the rule's source (for a
  plugin rule, the marketplace's repo). Line 1 is the rule file and line and the change, in your session's language,
  at most 500 characters; the rest is the evidence and the proposed wording in the rule file's language.
