# patrol

**A set of development features for working with Claude Code sessions, shown and driven through cmux, a local web
page and `scripts/patrol`.**

Each feature owns its jobs, checks, config section, board pages and the files it keeps; the registry in
`app/internal/featurelist` lists them. The page shows what each does and what holds it back, the cmux sidebar shows
what each session is doing, and `scripts/patrol` runs everything from the terminal. Features that need a network, a
cluster or a daemon wait for it through their checks.

## Features

| Group | Features |
|---|---|
| Work items | **tasks**: Jira tasks from card to prod (below) · **issues**: patrol's own issues, from triage to land · **reviews**: other people's MRs checked by your rules · **roadmap**: plans for the app's next steps |
| Sessions and agents | **sessions**: Claude sessions, their context and upkeep · **team**: the agents, their steps, area runs and logs · **claude**: the Claude service and the accounts of its profiles · **prompts**: the agents' prompts and skills · **plugins**: plugin versions of the profiles |
| Code hosting and delivery | **gitlab**: MRs, pipelines and release rows · **rollouts**: deploys and what each env runs · **repositories**: the repos under the repos dir · **jira**: the Jira tasks patrol reads · **deps**: the dependencies patrol and the repos run on |
| Local environment | **cmux**: workspaces, tab layout and events · **docker** and **kind**: the daemon and the cluster that checks and devkube tests run in · **os**, **net**, **work-net**: the machine's unlocked state and the connections features wait for · **machine**: CPU, power, memory and the processes that load them |
| Guard | **security**: what sessions may run and write |
| App | **app**: the loop, build, restart and config · **page**: the web page · **pins**: what you pin on it · **events**: the journal · **bus**: deliveries and subscriptions between members · **store**: the database, backups and disk budgets · **usage**: tokens and active minutes of the launches · **errors**: failures of patrol and the commands it runs |

Other work: `/research` and `/incident` dig through code, clusters, metrics and Jira and keep a report
(`_work/tasks/research/SLUG/report.md`) that `/task-new` turns into a task. A local feature of your own joins the registry
from `local/features/`.

## Tasks: a Jira task from card to prod

```
Jira issue ─▶ planner ─▶ design ─▶ you approve ─▶ parts ─▶ route ─▶ ship (your tap) ─▶ MR ─▶ stage ─▶ prod
                                                            ▲                              │
                                                            └── review threads, failed CI ─┘
```

1. **Start.** `/task-start KEY` or the page's start button loads the issue into a card (`_work/tasks/KEY/task.md`) and
   runs the headless planner, which researches the task and designs its parts.
2. **Approve.** You approve the design on the page; that files the parts.
3. **Work.** The runner drives each part through its route: plan, code, checks, review, test, draft, ship, ci, team
   review, rollout. The foreman decides what a step leaves open.
4. **Ship.** Ship, deploys, merges and tags are your taps on the page.
5. **Watch.** patrol links MRs into parts, records merges, follows rebases, saves failed CI logs and retries
   infrastructure failures; review threads and real failures go to the foreman.

## Reviews, issues and the guard

- **Reviews**: each MR you review is a review item that the inspector takes by your review rules
  (`scripts/patrol review rule`); comments reach an MR only through the post step.
- **Issues**: the steward runs patrol's own issues (triage, groom, plan, code, checks, review, land), filed by any
  session or by the agents with the area role (`scripts/patrol area list`).
- **Access policy**: the sandbox bounds what a session reaches, `patrol hook bash` judges what each call means, and
  `scripts/patrol audit` lists the last refusals (20 by default).
  Code in an issue worktree runs on the host with your rights, with no sandbox and before review: in the checks step and
  its reruns of failed tests, in `testoverlap`, `localtest`, `checks profile` and `checks vitest` (the reviewer runs the
  last one too), and in the page preview of the mockup and design steps. This risk is accepted: these runs have no
  isolation of their own. The preview's dev server runs on patrol's build caches, which that code can write.
  What lowers it limits the sessions that write, not the code once it runs: the sandbox keeps patrol's own code in the
  root read-only to patrol-launched sessions, only the coder among step sessions writes issue worktrees, and
  `patrol hook bash` and the write hook judge the calls. There an issue coder may only propose `.claude/` (the worker
  brief aside), `CLAUDE.md` and `local/`; `Makefile`, `scripts/`, tests and the vite config stay writable.
  Watch it with `scripts/patrol security` (patrol's security setup, run daily by the guard's `security` job) and
  `scripts/patrol audit`.
  Sidebar JS loaded into cmux can send cmux commands, terminal input included, outside any sandbox (read from code and
  cmux's runtime, not probed), so `scripts/patrol sidebar shot` evaluates a worktree's sidebar only in an engine inside
  patrol and gives cmux patrol's own replay code and checked data.

## How you see it happen

```
CLI · hooks · agents · cmux · the loop ──▶ SQLite (state + one `event` journal, filled by triggers)
                                                 │ new event, any process, ~200 ms
                                                 ▼
                                   page stream: board patches + events
                                     ├─▶ the page: timelines, heroes acting each event out
                                     └─▶ cmux sidebar: what each row does now
```

Every state change journals itself, so each task, session, issue and review has its whole history, and the page
plays quick bursts one by one, each held long enough to read.

## Requirements

- macOS, cmux, Claude Code
- Go 1.27 (`app/go.mod`), Node 26 with npm (as CI), zsh, git, jq, commit signing; the first `scripts/start` runs
  `npm ci` in `ui/` and `go build`, so it needs the network for the Go and npm registries
- optional: `golangci-lint` on PATH, for `patrol worktree fmt` and the cleanup of its cache; `make check` runs the one
  `tools/go.mod` pins
- `glab` signed in to your GitLab; GitLab is the only code hosting for the work repos
- a Jira MCP for Jira writes; patrol reads Jira itself
- optional: kubectl and kind for rollout checks and devkube, Docker for repos whose checks
  run in it, the cmux `browser` MCP for the sessions' browser tabs, `claude-statusline` on PATH to draw the sessions'
  status line (without it `scripts/statusline` prints `ctx · 5h · 7d`)

The tasks feature works on your Jira tasks of one project; `jira.statuses` names its workflow.

## Setup

1. Run `scripts/start` from the repo root in a cmux terminal. It refuses a dirty checkout or a missing tool, seeds
   `config.yml`, which git ignores, as `config.example.yml` commented out, makes `local/`, the unpublished site files,
   from the templates in `local.example/`, and `_work/` and `.run/`, builds HEAD into `bin/patrol`, which takes a while
   the first time, migrates the database and runs patrol. Having just seeded `config.yml`, it stops before the build.
   Only `scripts/start` and a reload build `bin/patrol`; `scripts/patrol COMMAND` runs it and never builds.
   On a small Mac `scripts/start` says so, and once patrol runs its agents propose lighter settings in Your move.
2. In `config.yml` uncomment and set at least:
   - `app.paths.repos` — the dir holding your repos
   - `jira` — `site`, `project`, `email_cmd` and `token_cmd` (argv lists that print the account email and an
     API token), `cloud_id` for a scoped token, which works only through `api.atlassian.com`, and the `statuses`
   - `gitlab.host`, `gitlab.developers` and `gitlab.reviewers`; `gitlab.token_command` defaults to glab's token for the host
   - `rollouts.kube.clusters` — each kube context with its env, the namespaces patrol watches and its Prometheus host
   - `work-net.checks`, empty by default — add a `tcp` check named `work-net` on your git host, as in the commented
     example row; the gitlab, rollouts, tasks and reviews features stay down while it fails, and without it they do not
     wait for the network

   `claude.profiles` `patrol` and `work` are routes: what changes this repo, and what touches the work repos;
   `claude.folders` may route a folder to any profile name. With one Claude account leave both `config_dir` empty.

   The comments in `config.example.yml` name the rest. Each root key is a feature: its own keys, the knobs it tunes
   (defaults in `app/internal/patrol/tuning.yml`) and `jobs` and `checks` blocks for its job timings and checks. After each edit run `scripts/start` again, or `scripts/patrol config check` once `bin/patrol` is built.
3. `local/CLAUDE.md` names the repos dir, the Jira MCP and the project; `local/repositories.yaml` describes each repo
   (kind, tags, dependencies, limits) and `local/repos.md` the conventions they share; `local/claude/` holds
   `settings.json`, `mcp.json`, `plugin/` and the part steps' settings. Patrol links them into the
   root at start: `CLAUDE.local.md`, `.claude/settings.local.json` and `.mcp.json`.
4. Wire the Jira MCP: put the server in `local/claude/mcp.json`, its name in `enabledMcpjsonServers` of
   `local/claude/settings.json`, and in `sessions.planner.mcp` and `sessions.chat.mcp` of `config.yml`.
5. `scripts/patrol sidebar install`, then the power button on the sidebar's patrol row starts `scripts/start`.
   The page is at `page.addr`, `127.0.0.1:7307/patrol` by default; previews take the next ports.
6. Turn the leaders' intake on with the page's switch or `scripts/patrol intake`; it is off until then, so no issue,
   task or review is taken.
7. `checks` runs your checks (VPN, docker socket) before the actions they name; `scripts/patrol checks` runs them all.

## Upgrading

Stop patrol, `git pull`, then `scripts/start`. It migrates the database after copying it to
`.run/backup/patrol-premigrate-DAY.db`; only the newest such copy is kept. Never run an older tag on a database a newer
one migrated: patrol only warns.

## Layout

| Path | What |
|---|---|
| `app/` | the `patrol` binary (`cmd/patrol`, its kong command tree in `internal/cli`); `scripts/start` builds it, `scripts/patrol COMMAND` runs it, `scripts/patrol` lists the commands |
| `ui/` | the page, built into `app/internal/web/dist` |
| `cmux/patrol.js` | the cmux sidebar |
| `.claude/` | skills, agents and settings of the sessions; `worker/` is what a part's steps get: the `settings.json` template and `brief.md` |
| `_work/` | what features keep, in a git repo of their own: a folder per feature (`tasks/` cards and research reports, `team/` agent notes) and `shared/` for what several write |
| `.run/` | the database, backups, logs, locks and pid |
| `config.yml` | your site's config, from `config.example.yml`, never published |
| `local/` | your site's files, never published |

`CLAUDE.md` is the brief for the agents.

## License

[MIT](LICENSE)
