---
name: task-new
description: Turn a problem into a Jira issue, or an epic when it needs several tasks, and start it — research it, draft summary and description, create the issue through the Jira MCP once the user confirms, and open its planner; a chat hands its findings over and closes. Use for `/task-new <problem>`, or when asked to file or start a task from a problem.
argument-hint: <problem in your own words>
---

# Task new

`$ARGUMENTS` is the problem in the user's words; in a chat without a task (`echo $PATROL_SESSION` prints `chat-` and
a date, as `chat-1105-1430`) the conversation so far is part of it. In a task's research chat (`chat-KEY`) the new
task is a follow-up: that chat stays open and runs no `chat done`. In the repos chat (`chat-agent-coder` launched with
`--trees DIR…`) the conversation and the code in its worktrees are part of it; the new task takes each worktree as a
part, and its work starts now. Create nothing in Jira before step 3's answer.

1. **Research**, after `scripts/patrol repos-sync` of the repos it reads, as step 2 of the `research`
   skill says: the code (Explore; what each repo is, its tags, dependencies and limits: `scripts/patrol repos list`, `repos get REPO`), stage state (`k8s` skill), and duplicates among
   unclosed issues (a Jira MCP search, `text ~ "<words>" AND statusCategory != Done`). Skip what the chat already
   established, and what a `_work/tasks/research/<slug>/report.md` the user names holds: read it instead. Collect where
   the problem lives, the evidence, the repos it touches. A likely duplicate → ask whether to start it instead.
   Every Explore call passes `model: "sonnet"` and follows the breadth and reading budget of the Explore bullet in
   `.claude/skills/task-start/SKILL.md` While working.
2. **Draft**, through the `editor` agent (`CLAUDE.md` Text for people), handing it the facts as English bullets, never
   a text drafted in the target language:
   - summary and description in the shape `/task-start` `jira.md` gives, the summary under ~70 chars; the description
     becomes the card's `Scope`;
   - epic: a feature epic the research points to, else the project's default epic (`CLAUDE.local.md` Jira);
   - status to land in: a follow-up from a research chat stays in its first status; else the status just before the
     in-work one in `CLAUDE.local.md`'s walk, or the in-work status when the work starts now.
3. **Confirm** with one AskUserQuestion showing the draft: create, or a free answer with changes.
4. **Create** through the Jira MCP: a `Task` in the project, under the epic, with the fields `CLAUDE.local.md` Jira sets on a new issue
   and its assignee rule; a follow-up gets no `assignee` (`task-start/jira.md`). Then walk the statuses from where a
   new issue lands to the chosen one, one transition per call.
5. **Start**:
   1. Repos chat: `scripts/patrol chat done KEY` first; it commits each worktree, moves it to its part's branch and
      prints `adopted REPO BRANCH` for each, and the chat stays open.
   2. Chat without a task: write what it established — findings, evidence, decisions, open questions — to
      `_work/tasks/KEY/notes-origin.md`, a research report the task came from copied in. The repos chat adds a
      `## Chat worktrees` section, one `REPO BRANCH` line per part step 1 printed.
   3. In-work status: `scripts/patrol task start KEY 'one line of what to do first'`.
   4. Print the issue link.
   5. Chat without a task, the repos chat included: `scripts/patrol chat done KEY` last; the chat closes once this turn
      ends.

**Epic.** When the research shows the problem needs several tasks, file an epic instead: step 2 drafts its summary and
description, step 3 confirms them the same way, and step 4 creates an epic of the type `CLAUDE.local.md` Jira names,
with the fields it sets on a new issue, assigned to the user. Then write `_work/tasks/epics/EPIC/epic.md` from
`task-start/templates/epic.md`, run `scripts/patrol task start EPIC 'split the epic into tasks'`, and steps 5.2, 5.4 and
5.5 as for a task. No child task here: they come from the epic's design.
