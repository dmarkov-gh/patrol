# Design

Step 5 of `/task-start`.

The design is `_work/tasks/KEY/design.json`, `{"parts": [spec…]}`, one spec per separately merged branch:

- `name` lowercase and dashes; `repo` its path under `REPOS`; `branch` `KEY`, or `KEY-<name>` with several parts.
- `title` one line; `items` self-contained: what to change and where, new types and signatures, what not to add,
  which tests, any cross-repo fact it needs; `done_when` testable lines; `size` `S`, `M` or `L` (past ~600 changed
  lines: split the part).
- `after` the names of the parts whose merge it waits for; `after_items` the ids of the Next items whose close (done
  or dropped) it waits for; `team_review` false when the team does not review its MR;
  `instructions` the ids from Repositories (`research.md`) or the guides of the SessionStart block; the approval marks
  them taken. Before a design with several parts in one repo, run
  `scripts/patrol repos get REPO`: with `merge_method: ff`, each next part of that repo names the previous one in
  `after`, even with no code dependency, because after each merge the other MRs would need a rebase and a new pipeline;
  with `unknown`, chain them the same way and say at the Gate that the merge method could not be read.
- `test` the list of what patrol checks on devkube once the part passed review: requests to send, log lines,
  database rows and the migration to read. Set it for a part that changes runtime behaviour (a migration, an endpoint,
  a UI schema, signing) in a service `local:devkube` knows; leave it out, or empty, for any other part, which then
  runs no test step.
- `host` for a part whose repo is a UI repo in config `kind.devkube.hosts`: its test runs on the devkube of the entry's host
  repo, whose code comes from the host repo's default branch, or from the worktree of the unmerged part `host` names
  (a part of the design in that repo). A UI part that is `after` its host part needs no `host`: the host is merged
  before the test, so the default branch holds it. The part's `test` lines are the pages to open and what each must
  show.
- `ui` for a part whose repo is the host repo of a UI repo in config `kind.devkube.hosts`: that UI repo, whose released
  default branch the test step opens against the part's worktree. It needs `test` lines and excludes `host`.

With a thematic epic (`research.md`), each part's `items` open with one line: the epic key, its goal and how this part
serves it.

An epic's design is `{"tasks": [{name, summary, description, after}]}` instead, with no repo or branch: `epic.md`
beside this file.

No `items` line contradicts a repo rule read in Research (`research.md`). A break the task needs is an open choice at
the Gate; once the user approves it, that part's `items` name the rule and its break.

The `items` of a part that builds a request to an external API state per request field the sibling idiom found in
Research, naming the sibling it follows, never a normalization of the planner's own.

For a part that changes a response a UI repo reads (`research.md`), a change that only adds fields included, its `items`
name the consumer pages. When that UI repo's entry in `kind.devkube.hosts` has the part's repo as host, the part sets
`ui` and gets one `test` line per consumer page: what the page must show, with no console error. For any other UI repo,
and for each further one when several have the part's repo as host (`ui` takes one), the card gets a `Planner:` Next
item: before the part goes to prod, open those pages of the released UI against the part's branch on stage, with no
console error.

A part with a merge commit, or with an MR and a state other than `new`, counts as shipped: `task design` refuses a new
spec for it with `has shipped`, so the design leaves it out, or leaves it as it is when other parts exist. An adopted
part with an open MR still in `new` takes a spec, on a first design and on a Redesign alike: when the user wants more
code on that MR, name the part as `task show` lists it, on its repo and branch, with the agreed changes as its `items`
and `done_when`. Once approved it goes to plan or code on the MR's branch, and its ship pushes to the same MR. A local
branch that lacks the MR's tip on origin stops the take, and the foreman sorts it out.

Each `REPO BRANCH` line under `notes-origin.md`'s `## Chat worktrees` is a part the repos chat coded: the design keeps
it on that repo and branch, under the name `task show` lists for it, and its `items` build on the branch's commits.

A check is named only when the repo's `CLAUDE.md` names it, never a guessed `make` target. A test goes into `items`
only when it can catch a real regression (logic, mapping, branching, a contract), never one restating data,
constants or config; a change with no logic says "no test" and why. Before writing `items`, hold each test line to the
testing rules of that part's repo, read as `research.md` says: a test they forbid or make worthless (of styles, layout
or a constant where they say so) is left out or reworded to assert behaviour. A break the task needs goes through the
Gate, as above. A new metric gets a panel on its Grafana board (`grafana-boards`), not only an alert. patrol checks
each part's rollout itself.

A part check can run only `patrol make [--fresh-volumes] TARGET` with the `tasks.make.vars` on a copy of the
worktree: no host state such as the user's node_modules, no `docker volume` commands, fresh Docker volumes only
through the flag. Write no check in `items` or `done_when` outside that.

**Gate.** The stored design on the page is the one question about the plan: Approve design starts the work at once,
Request changes sends the user's comment and the planner rewrites the design. `task ask` never carries `Scope` or the
parts. Ask with it only when open choices exist, each with its options, pros, cons and a recommendation and no
restated parts; free text there is a comment, not a rejection. With no open choice, store the design with no ask. After
the answer, store the design.
A `Scope changed since Jira sync` line from `task show` or `check` → read the issue first (`jira.md`); only if Jira
still differs from the new `Scope`, put the new description in the same question.
Dropping or deferring work the Jira summary or description asks for → update `Scope` and ask once
more: the rewritten description, and a new issue for the deferred part when the user wants one.

Then `scripts/patrol task design KEY -f _work/tasks/KEY/design.json`: it checks the parts and stores them as the pending
design; fix what it refuses and run it again. Update the card (the Next items hold only what the planner still owes, never the
wait for the user's approval, which ends the planner without a turn to close it; the parts live in patrol) and `scripts/patrol work commit _work/tasks/KEY/task.md`, then end the turn with one `Scope` line: the stage, whose move it is
(the user's approval on the page) and what follows, without the parts. The approval files the parts and has the planner end at its turn end.

**Redesign.** The design names every part to keep: a shipped one (as above) stays as it is or is left out; any other
takes its new spec and replans; one with no MR and no merge commit that the design leaves out is closed. Store it with
`task design` again; the user approves it the same way.

A change agreed for a shipped part, one already in work or merged (code, the MR description, a reply to a thread) never reaches its coder through the
design. Write each decision as a concrete item with its done-when to a file in the card dir and send it with
`scripts/patrol part comment ID -f FILE`; the coder of the part's next code round reads it in its brief's conversation.
A comment from the research chat, or from the planner on a part with no open ask, also reaches the foreman as a message,
and the foreman sends the part back to plan or code: point the user to no Rework or other button. When `task show` shows
an open ask on the part, the planner's comment stays with the user: send them to Rework on the page.
