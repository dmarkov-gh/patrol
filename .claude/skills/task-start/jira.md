The summary is one imperative line led by its main action: Add, Integrate, Fix, Update. The description, in the team
language, holds these blocks in order: why (the problem only), an optional code block with the alert, error or API
sample that shows it, to do (only what the summary and why leave open, such as a fix beyond the ask), beyond the task
(done work only: side work), affects (one repo web link per bullet). Their headings are the four names, in this order,
on SessionStart's `Jira description blocks` line, each with its colon. Why and affects always; never one block retold in
another, how to do it, investigation, history, dependencies, out-of-scope lists, or criteria such as tests pass or works
as before. IT terms stay in English; an issue someone else filed keeps what they asked and what we could not do. Written
by the `editor` agent (`CLAUDE.md` Text for people) from English facts, called with this file as the guide file and
given the four names, as it does not see that line; the facts are the problem, what is needed beyond the summary and
what was done beyond the task, never the whole `Scope`; nothing in Jira that the card lacks. `hook jira` refuses an
`update_issue` or `create_issue` whose description breaks this form: fix the text, never go around it.
The user's no to a rewrite → `jira-synced` all the same; until then `task show` and `check` print `Scope changed since
Jira sync`.
Read the current description (`scripts/patrol jira get KEY`) before every draft. One the user edited since
`jira-synced` is theirs: carry their changes, dropped scope included, into `Scope`, run `jira-synced`, and offer no
rewrite.
Every write goes through the Jira MCP after the user's yes in the gate it belongs to:

- the design gate, and any later redesign: update the issue's description, then `jira-synced`.
- After the parts merged, a result that departs from the description → the same, offered to the user.
- On hold, on the user's decision: the issue to the status `CLAUDE.local.md` names for it, then `scripts/patrol task
  set KEY status <that status>`, one comment with only the reason; stopping the planner is the user's call.
- statuses: in-work by patrol, the done status (`CLAUDE.local.md`) by `scripts/patrol task release KEY` on the user's
  close.
- Issue links (`Blocks` and others) are set with `Link Jira issues` and removed with `Unlink Jira issues`
  (`CLAUDE.local.md` names them), unlink only after the user's yes; never by hand or through `update_issue`.
- On an existing issue the assignee is set only with `Assign Jira issue`, never through `update_issue`, and only after
  the user's yes. A new issue the user takes into work gets it at creation, by the site's new-issue recipe.
- `Append to Jira issue description` adds to the description's end; the text still takes the block form (`hook jira`).
- `Attach file to Jira issue` only when the user asks.
- Comments and attachments are read with `List Jira comments` and `Download Jira attachment` (`CLAUDE.local.md`).
- A follow-up issue is created without `assignee` and left in its first status, unless the user said otherwise or the
  draft shown at the gate states assignee and status; this wins over the site's new-issue recipe.

Never: progress, plans, review findings, MR links, a closing summary (the current description is it), a comment
where a description edit does.
