---
name: research
description: Answer a question about the system — how something works, why it behaves so, what a change would touch — over the code, stage state, metrics and Jira, kept as `_work/tasks/research/<slug>/report.md` for reuse. Use for `/research <question>`, or when asked to investigate, dig into, or find out something that is not yet a task.
argument-hint: <question in your own words>
---

# Research

`$ARGUMENTS` is the question; in a chat without a task (`echo $PATROL_SESSION` prints `chat-` and a date, as
`chat-1105-1430`) the conversation so far is part of it. You read and report; you change no repo, Jira or cluster state.

1. **Slug and report.** Pick `<slug>` (`[a-z0-9-]+`, the topic in two or three words). `_work/tasks/research/<slug>/report.md`
   existing → read it first and extend it, else create it from the form below with the question filled in.
2. **Research**, after `scripts/patrol repos-sync` of the repos it reads: yourself when a few reads or queries answer
   the question, else through parallel agents, one per independent track below, each asked for a
   conclusion with its evidence (`path:line`, a query, a metric) and no file dumps: the code (Explore; what each repo is, its tags,
   dependencies and limits: `scripts/patrol repos list`, `repos get REPO`), stage state (`k8s` skill), history (`git -C R log -S`), and Jira (a Jira MCP search for related
   issues, open or not). Skip what the chat already established. A second pass only for the questions the first one opened.
   Every Explore call passes `model: "sonnet"` and follows the breadth and reading budget of the Explore bullet in
   `.claude/skills/task-start/SKILL.md` While working.
3. **Report.** Rewrite the report in English, holding only what the answer rests on, as:
   ```
   # <question>
   <date> · <status: answered | partial | open>
   ## Answer
   <the conclusion in 3–8 lines, decisions first>
   ## Evidence
   - <fact> — <path:line | query | metric | issue>
   ## Open questions
   - <what is still unknown and how to find out>
   ## Next
   - <a task to file, a repo instruction, nothing>
   ```
   Long material (a query's output, a trace) goes to `notes-<topic>.md` (`[a-z0-9-]+`) beside the report, linked by relative path.
   A report's `## Next` stays in the report; once a task follows, its items reach the task through
   `scripts/patrol task item add KEY 'text'`, never a card edit.
4. **Hand over.** Print the answer in the user's language and the report's path. A task follows → `/task-new` names
   the report; it reads it instead of researching again. Every chat that wrote the report, a task's research chat
   included, runs `scripts/patrol chat research <slug>` last: it links the report to this conversation; a chat without a
   task is also named `research: <slug>` and stays open for parking.
