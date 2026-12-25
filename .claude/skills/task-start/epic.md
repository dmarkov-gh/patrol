# Epic

An epic the user leads has a card `_work/tasks/epics/EPIC/epic.md` and no `task.md`, parts or worktrees; its children
stay tasks. patrol rewrites the card's `## Tasks` from Jira on each refresh, keeping the notes.

E1. **Take.** Missing card → write it from `templates/epic.md` (`<site>` is `jira.site`). An epic without an assignee
→ assign it to the user through the Jira MCP; another person's stays as is. Then `scripts/patrol epic sync EPIC`: `## Tasks` lists every child with
its assignee, status and open blockers, released ones on the `Released:` line.

E2. **Split**, when the card's Tasks miss work the epic's goal needs. Research as `research.md` does, the epic's goal
and decisions written into the card. Write `_work/tasks/EPIC/design.json`:

```json
{"tasks": [{"name": "lowercase-dash", "summary": "Jira summary", "description": "Jira description", "after": ["other-name", "KEY-1"]}]}
```

List only the missing tasks; `after` names a task of the design or an existing child key. Summary and description are
team texts through the `editor`. Store it with `scripts/patrol task design EPIC -f _work/tasks/EPIC/design.json`, which
the user approves on the page, and end the turn.

E3. **Create**, on patrol's message that the design is approved: each task through the Jira MCP under the epic, without
an assignee, then one `Link Jira issues` call per `after` edge, type `Blocks` (the `after` task blocks the new one). Keep the existing
children. Then `scripts/patrol epic sync EPIC` and `scripts/patrol work commit _work/tasks/epics/EPIC/epic.md`.

E4. **Lead.** Pick among the open children with an empty `Blocked by` that are the user's or unassigned, first in the
table first, and ask with `task ask` which to start. An unassigned pick is assigned to the user through the Jira MCP
after the answer; the user then takes it with `/task-start KEY` in a chat. Others' children are only read. Decisions go into the
card's `## Decisions`.

E5. **Release.** With no open child and no open Next item patrol itself asks the user to release an epic assigned to or
reported by them; do not ask and do not move its status. patrol purges a released epic of theirs with no open child.
Another person's epic gets no offer: its owner closes it in Jira, then patrol purges it whatever its open children.
