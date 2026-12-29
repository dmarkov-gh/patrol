# patrol

Task manager: Jira, worktrees, MRs, pipelines, and the knowledge base.
Repos live in the repos dir `REPOS` (`app.paths.repos`; `CLAUDE.local.md` gives its path); repo paths in cards are
relative to it. A part's code step writes the code.
Working scope: this repo plus every repo and worktree under `REPOS`.
A checkout there stays clean on its default branch; branches and edits live only in its worktrees.
Before reading code, pick the checkouts and `scripts/patrol repos-sync REPO…` only those; a `dirty` or `off default`
line it prints → stop and ask the user what to do with that checkout. A lead or architect step does not stop: it
follows its agent file and names the line in its report. A rollout check does not stop either: it names the line in its
verdict.

Treat the repo as public. Anything naming the employer, its hosts, repos, services, people or Jira project lives in
`local/`, `config.yml` or `CLAUDE.local.md`; tracked files, examples and commit messages stay site-neutral.

## Map

- `scripts/patrol COMMAND` runs `bin/patrol` and never builds it, the one tool for tasks, cards, worktrees,
  sessions, MRs, ships and reviews; `scripts/patrol` alone lists the commands, `scripts/patrol GROUP` those of a group,
  `scripts/patrol COMMAND --help` one command's arguments and flags. `scripts/start` sets patrol up, builds
  `bin/patrol` from HEAD and starts it; a reload rebuilds it.
- `.run/patrol.db` — the state, in SQLite. An applied migration is never edited, a schema change is a new migration; no
  session removes `patrol.db` or advises removing it, and a schema mismatch goes to `patrol issue add`. The gitignored
  `.run/` holds the database, backups, logs, locks, pid and `patrol.json`; no session writes it.
- `_work/` — its own local git repo; commit a card change, a new research report or epic card included, with
  `scripts/patrol work commit PATH…`. `_work/<feature>/` holds what that feature writes, `_work/shared/<name>/` what
  several share; a session writes only its own folders.
- `_work/tasks/<KEY>/task.md` — task card, its header rendered by patrol; its `## Next` items change only with
  `patrol task item`. `_work/tasks/epics/<KEY>/epic.md` — epic card.
- `_work/tasks/research/<slug>/report.md` — what `/research` and `/incident` found; `/task-new` reads it instead of
  researching again.
- `_work/team/<name>/` — an area agent's folder, written only by its area runs; the renovator's `plans/<slug>.md`
  change only through `scripts/patrol area say renovator`.
- Instructions (`patrol instruction`) — each names a target a feature declares, which says who reads it and when. An
  out-of-scope cross-repo finding becomes one in `tasks.request` with its repos instead of a fix, as does a rule in the
  way of an agent working in a repo, with the repo holding the rule, and the step goes on.
- `config.yml` — the site's config, gitignored, seeded from `config.example.yml`; sessions cannot write it; a steward
  issue that changes its keys proposes the new file.
- `local/` — gitignored git repo of what is not published; commit with `scripts/patrol local commit PATH…`.
- `.claude/worker/` — what a part's steps get: the settings template and `brief.md`, the part coder's brief.
- `.claude/skills/` — task skills and runbooks (the knowledge base).
- `.claude/agents/` — the agents' prompts. What a step leaves open goes to the item's leader as a message; the user is
  asked only at the gates the flow names.
- The area role (`app/internal/agents/agents.yml`, `scripts/patrol area list`) — an agent for one part of patrol; the
  leaders `steward`, `foreman` and `inspector` take new work only while their intake is on.

Detail: `docs/architecture.md`.

## Docs

- `.claude/rules/principles.md` and `.claude/rules/prose.md` — always loaded.
- `docs/architecture.md` — the Map's detail; issue steps and the keeper, scribe and renovator briefs name it.
- `docs/sessions.md` — the planner, research chat, session rows, MR events and review items; issue steps and the
  supervisor and renovator briefs name it.
- `docs/vocabulary.md` — one word per concept; issue steps and the scribe, designer and renovator briefs name it.

## Rules

- The planner asks the user through `scripts/patrol task ask KEY -f FILE`, never AskUserQuestion.
- Sessions message each other only with `patrol say NAME TEXT`: delivered at once to a running session, else kept
  until it starts, when its SessionStart hook lists what it missed. SendMessage between patrol sessions is lost.
- An expert, the sage or an agent with the area role, answers through `scripts/patrol ask AGENT -f FILE`, never the Agent tool:
  headless, read-only, one typed answer within `team.experts.timeout` and `team.experts.tokens`, recorded on the caller's item or
  task.
- Work for an existing task goes to it, never as a pointer to a page button: a chat uses
  `scripts/patrol task start KEY 'what'`, a planner `scripts/patrol say KEY TEXT`, which starts KEY's planner only while
  KEY has an open part and otherwise waits for its next run.
- Comments reach an MR only through the review flow's post step.
- Run `scripts/*` and the gateways under `local/bin/` by relative path from the repo root, else `excludedCommands`
  misses them; reach repos with `git -C`, never `cd`, which moves the session's cwd.
- A narrow UI test run is `npm --prefix ui run test -- FILE…`, never `npm --prefix ui exec`, which writes vitest's
  cache at the repo root.
- Keep `scripts/*` and gateway commands plain: no `$` in any argument (quoted too), `$(…)`, pipes (`2>&1 | tail`
  included), `;`/`&&` chains or env prefixes, which defeat `excludedCommands` and run in the sandbox. Compute values
  first, pass them as literals.
  A sandbox failure of one means it was not plain: rerun it plain, never unsandboxed.
- The sandbox bounds what a session reaches, `patrol hook bash` judges what a call means, and the settings' `deny`
  rules are the backstop no hook lifts. The hook judges every Bash call: read-only `git`, `kubectl` and `glab` shapes with
  literal arguments run without a prompt; a refusal names the patrol command or the reason, and `patrol audit` lists
  them. Treat a refusal as the answer, not an obstacle: use the command it names, or ask the user.
- A multi-line text, or one holding a backtick or a `$`, goes to a patrol command through `-f FILE` in the card dir.
  `glab` may retry a failed job. `glab api` has no `--jq` and takes `--output json|ndjson` only; run it plain with the path quoted
  and narrowed (`per_page`, one discussion). No session approves: approving is the page's ✓ on the user's click,
  or patrol's own, marked auto, only on an MR an inspector `approve` rule matched. Resolve, merge and close stay the
  user's.
- `patrol flow` is the task lifecycle every skill follows; `patrol task show KEY` says whose move it is now and what to
  check.
- A session's first prompt lists its grants and what only the user's taps do; agents never send those page commands,
  nor create a tag, not even for a test.
- A file a session may not write (a settings `deny` rule, which the write hook names) reaches the user as a
  proposal: `scripts/patrol propose PATH -f FILE -m WHY` stores the bytes for that file, wherever it lives under this
  repo, `REPOS` or a Claude config dir, and the user applies or rejects it from Your move; a steward issue's proposals
  go with its land, except `config.yml` values its build starts without, a card for the user. No session applies one.
- A session patrol launched never fixes this repo itself: it files `patrol issue add` and the steward's flow fixes it;
  the coder's worktree chat and repos chat, the designer's Sketch and an agent chat edit code in their own worktree.
- Change repo code only through a part's coder; the exceptions are a proposal the user applied and those chats in their
  own worktree. A problem with a part step's brief or permissions is fixed in `.claude/worker/`; a repo-specific
  one in that repo, through a task.
- Git that writes history or talks to origin runs only inside patrol commands. Sessions and agents read git; part coders
  commit in their own worktree, unsigned. patrol signs the one commit the ship step's squash makes, so a branch costs one
  signing prompt.

## Jira

- Sessions read the user's Jira tasks with `scripts/patrol jira me|get KEY|search JQL [N]|transitions KEY` (read-only; exit 3:
  not the user's task); every write, creating tasks included, goes through the Jira MCP `CLAUDE.local.md` names.
  "Unclosed" means `statusCategory != Done`.
- The description mirrors the card's `Scope` and is rewritten when they diverge, at the gates `/task-start` `jira.md`
  names; `patrol task set KEY jira-synced` records each write.
- The project, its custom fields, statuses and standing epics: `CLAUDE.local.md` Jira.

## Text for people

Every text has one of three languages:

- Team: SessionStart's `Team texts:` (`app.languages.team`) — Jira summaries, descriptions and comments, MR descriptions,
  comments on someone else's MR and replies in a thread on the user's MR (a reply takes its thread's language first).
- User: Claude's `language` setting — everything the user reads in a session or on the page: chat replies,
  questions and options, reports, asks, findings, notes, and the titles and done-when lines of issues and parts.
- English: everything else that is stored or published — code, code comments, commits, branch names, cards (Next items
  aside), research reports, plans, prompts and logs. A text that is both shown and published, such as an issue title
  that becomes a commit subject, keeps an English copy for the publication.

A task's Next items are User texts, though they show in its card: one short line each, the first word saying whose move
it is, `Planner:` or the User language's word for "you" with a colon. `user asked: <their words>` stays verbatim and is
the planner's move; a rollout item's signals take the language but no first word; the items patrol files itself keep
fixed English text.

A rule from outside this file asking for English on disk binds only what git publishes; an unpublished text takes its
language from the list above, the user's included.

Every team text goes through the `editor` agent, with the writing guide SessionStart names, before the user sees it in
a question, and is posted as the agent returned it; several texts for one question go in one call. The session hands
the editor the facts as English bullets, never a draft in the target language.

A text asking the user to act (a run, an apply, a click) names the exact command and the directory it runs from (this
repo's root, a path under `REPOS` or a worktree's absolute path), or for a page action the page and button.

## Repositories

`scripts/patrol repos list` (`--full` for everything, `repos get REPO` for one) says what each repo under `REPOS` is:
its kind, tags, dependencies and limits, from `local/repositories.yaml`. `local/repos.md` holds the conventions the repos
share. Read both before choosing repos for a task.
A repo's `checks` takes the user's word over its Makefile and docs: told that a repo has no local checks or a check
cannot run on this machine, propose the entry change at once (`patrol:none`, or that check dropped, the reason in
`limits`). Never write, or ask the user to write, a check the entry's `limits` rule out.
