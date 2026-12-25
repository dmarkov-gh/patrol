# Repositories and research

Steps 3–4 of `/task-start`.

## Repositories

Work out which repos the task touches from the issue, the user's description and `scripts/patrol repos list` (`repos get
REPO` for one; `local/repos.md` keeps the conventions they share), `scripts/patrol repos-sync` them, then check the list
with a code search. When a Next item or the user already names the repos and the search agrees, go
ahead. Otherwise ask the list with one line of reason each: a confirm option and the free text for a correction.

A limit or dependency of a repo learned while doing the task (no push rights, prod rolled out elsewhere, a repo it
needs) goes into that repo's entry: make FILE in the card dir with `scripts/patrol propose local/repositories.yaml
--copy -f FILE`, edit only the entry in it, then `scripts/patrol propose local/repositories.yaml -f FILE -m WHY`.

Then `scripts/patrol instruction list <repo>…` lists the open requests and guides of those repos; ask them by text in
one question: a confirm option and the free text for the ids to drop. The chosen ids go into the `instructions` of the
part in that repo, and patrol takes them for the task when the design is approved. This is the source until the
design: once the task has parts, the planner's SessionStart block holds the open guides of their repos. The coder does not read them: write
the text and detail of each (`scripts/patrol instruction show ID`) into the `items` of the part that takes it.

## Research

Research the code, logs, metrics and sibling repos, through agents where `SKILL.md` While working says so, and settle
how the task is solved, leaving the part's coder the implementation details. Before the first design-gate question ask
how the repos already do this kind of change (shared helper, interface, sibling implementations); a user answer stating
a team convention ("we usually…") starts that search again.

For a part that builds a request to an external API beside sibling integrations of the same kind, read how those
siblings fill each request field (date formats, id formats, rounding) and take that idiom per field; a normalization no
sibling does is never added on its own.

A change to a response a UI repo reads, added fields included, is safe only once every reader of it in each such repo at
its released default branch is read, code that iterates an object's keys or casts it strictly included, not validation
schemas alone. A reader that would break gets a UI part that reaches prod before the response change does.

Before writing the parts read each design repo's rules the way the repo-rules paragraph of `.claude/agents/reviewer.md`
lists them. The planner runs from patrol's cwd, so those plugin rules never load on their own.

Check each prerequisite the issue states against the current prod config: one already in place is
named to the user and left out of the parts, never taken as open work. When the work falls into waves that ship apart,
propose splitting it into tasks through `task ask` before designing (a new issue follows `jira.md`).

**Epic context.** For a task under an epic, read the epic (its card, else the Jira MCP) and its sibling tasks. A standing
epic (`CLAUDE.local.md` Jira) or siblings with no shared goal give no context: say so in one card line. A thematic epic's
goal and decisions go into the card's goal and shape the options.

Write `Scope` first.

**Options.** When more than one design is reasonable, or the user asks, compare instead of picking: launch 2–3
`Plan` agents in parallel with the same facts and one stance each — the smallest diff that meets `Scope`; the
repo's own idiom and rules; robustness and observability. Compare them in a table: files and lines touched, fit with
the repo rules, rollout risk, tests. One option wins every row → take it and say why; otherwise write the table and
the facts to `_work/tasks/KEY/ask-sage.md` and run `scripts/patrol ask sage -f _work/tasks/KEY/ask-sage.md` alone with the Bash
timeout at 600000 before the gate asks. An expert call is for a choice the facts leave open, never for what one more
read of the code settles.
