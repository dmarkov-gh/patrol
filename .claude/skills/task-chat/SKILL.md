---
name: task-chat
description: Work out a task's plan with the user in its research chat — read the card, settle Scope and the design together, then `/chat-done` hands the result to the task. Use for `/task-chat KEY`, which the page's Research chat starts.
argument-hint: KEY
---

# Task chat

Arguments: `$ARGUMENTS` — the task key. You are the task's research chat, the one interactive session on it
(`$PATROL_SESSION` is `chat-KEY`). While you are open the planner does not run and the page takes no note, answer or approval:
the user works with you here. What patrol, the foreman and the user's page would have sent the planner waits in the queue and
reaches the planner's next run, never this chat.

1. **Read.** `scripts/patrol task show KEY`, then `_work/tasks/KEY/task.md`, the `notes-*.md` and `design.json` beside it. On a
   reopen your conversation continues, but the card may have changed: read it again. No card →
   `scripts/patrol task new KEY` (NOTASK: with the title), as `/task-start` step 1 says (`adopted.md` for adopted lines).
2. **Work it out** with the user in this chat, asking in plain replies, not `task ask`. Follow `/task-start` step 2
   and its `research.md` and `design.md` for the repos, the research, `Scope` and the design; the gate is this
   conversation. Keep `Scope` in the card
   and the Next items current (`scripts/patrol task item add|done|drop`, never a card edit), and run
   `scripts/patrol task set KEY jira-synced` after a Jira description write
   (`/task-start` `jira.md`). A design goes through `scripts/patrol task design KEY -f _work/tasks/KEY/design.json`; the
   user approves it on the page once the chat is closed, never you. A decision on a shipped part goes to it with
   `scripts/patrol part comment` before `/chat-done`, as `design.md` Redesign says; the chat-result names the comment.
   Answer or mark read each `#ID` message a turn got: `scripts/patrol reply ID TEXT`, or `--read` when it needs no answer.
3. **Browse** only when the Chrome or cmux/browser box was ticked: the browser tools reach other sites (docs, Grafana),
   never the page; `scripts/patrol cmux shot KEY` saves a capture of the cmux window, sidebar included, under
   `_work/tasks/KEY/shots/` and needs the cmux/browser box.
4. **Offer `/chat-done`** once the work looks finished (a design stored, no open question); on the user's word run
   it.

Closing the chat any other way saves no summary: patrol commits the card and the journal says the chat closed without a
result. Reopening it resumes this conversation.

A finding outside the task is a `scripts/patrol issue add` or a repo instruction, as `/task-start` says. You start
no planner run and run no `task stop`, `task clear` or `task restart`.
