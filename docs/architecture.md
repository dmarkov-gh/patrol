Owner: renovator; loads where a brief names it: every issue step and the area runs of keeper, scribe and renovator.

# Architecture

The detail of `CLAUDE.md`'s Map, by the same paths.

- `.run/patrol.db`: sessions, task stages and journal (`patrol task show|log KEY`), card facts and parts, a task's Next
  items, MR snapshots and events, reviews.
- `_work/`: ignored by this repo; its `.gitignore` admits only the card files and the agent files listed here.
  `_work/<feature>/` holds `tasks`, `team`, `issues`, `cmux` or `bus`, `_work/shared/<name>/` `items` or `make`.
- `_work/tasks/<KEY>/task.md`: patrol renders the header up to `<!-- /patrol -->` from `patrol.db` (`patrol task
  set`), the prose below is the planner's; the header's `## Next` checklist is the task's Next items in `patrol.db`;
  `notes-*.md` and the planner's `design.json` beside it. A part's steps keep their files under `_work/shared/items/ID/`.
- `_work/team/<name>/`: committed by patrol after each run: `notes.md`, which every run of the agent reads in its brief,
  and `files/`, the files sent with messages, not committed. Any agent with the area role keeps its plans there as
  `plans/<slug>.md`; other sessions read them; their items are filed as issues that go to work after their groom. patrol
  takes a plan item's state from its issue in `patrol.db`, lists the agent's own items and the other agents' open ones in
  each brief, shows every plan on the page and writes no plan file. It starts the owner's run when an item lands, is dropped, is merged or fails a
  check (`app/internal/areaplan`). A message run files only items of the agent's own plans, but for the leaders and the
  mechanic.
- Instructions: shown and edited on the page; each reaches the readers of its target, which a feature declares in
  `Module.Targets`. The planner names the open requests of its repos in the design's parts. The foreman's deep pass reads
  the free requests by repo, and the guides untaken past `tasks.guide_after`, and offers tasks from them (`request_offer`;
  Not now keeps a guide and restarts its period); Start opens a chat with `/task-new`, and that
  chat's `chat done KEY` marks the requests taken. An open offer and a running chat hold a request by their state alone,
  so a chat that ends with no task frees it.
- `config.yml`: its root keys the feature names; the page's Settings show every value in effect.
  An edit of a key whose field is tagged `live:"true"` (the limits) acts within a minute, any other at the next reload.
  Settings edit every number, duration and bool of the features' own keys but `security` and `remote` (`config-set`),
  written into the file; a live one is in effect at once, any other after a reload.
  The file holds how patrol is set up; `patrol.db` holds what is switched on now, by the user on the page or by patrol
  (`intake`, `awake_mode`, `deputy_level`, `power`, `feature_off`). No value lives in both. `review_rule` is the
  exception: a setting kept in the database, as its editor is the page.
  A feature declares a switch kept in the database or a file in `Module.Switches`, and settings kept as records on a page
  in `Module.Links`; the config answer carries both beside the keys, with a switch's value
  only where the board has none (`Switch.Value`).
  `claude.profiles` maps a profile name to its Claude config dir; what changes this repo runs on the profile named
  `patrol`, what touches the work repos (the planner, chats, part and review steps, rollouts, the foreman and inspector)
  on the one named `work`, and a name `claude.profiles` lacks runs on Claude's default config dir. A steward issue's
  proposed config stays a values card for the user after the land when the build of its worktree accepts the file as it
  is now (`proposal.card`): Apply carries its change onto the file, and the issue's after:land and after:reload checks
  wait for it. Otherwise the land writes the file once both the landed build and the running `bin/patrol` accept it.
  One only the running build refuses stays open until the next reload or start, which writes it under the main lock once
  its new build accepts it; a card so only after the user's Apply (`proposal.agreed_at`).
- origin holds one signed commit per release tag, each on the last (`patrol-release`, `app/internal/selfrelease`), with a
  GitHub Release once its check is green; local main is never pushed or rewritten. The commit and the GitHub Release hold
  one text, the description of the Release window, which editor writes on the user's tap (`patrol-release-text`).
- `bin/patrol`: only start (`scripts/start`) and a reload build and replace it, from HEAD in the build tree
  `_work/issues/build`; `scripts/patrol` runs it and never builds.
- `local/`: `claude/` (linked as `.claude/settings.local.json` and `.mcp.json`; `claude/plugin/` is the `local` plugin,
  whose `local:<skill>` holds a skill's site half), `bin/`, `CLAUDE.md` (linked as `CLAUDE.local.md`),
  `repositories.yaml` and `repos.md`. `local init` seeds it from `local.example/`.
- `.claude/worker/`: the `settings.json` template is rendered at each step.
- `.claude/agents/`: `reviewer.md` reviews every change (issue, part) against its plan and the prose rules, and
  another person's MR against its description and the repo's rules, its prose only against the repo's own comment
  rules; `editor.md` writes every text for people from its facts and drafts a part's texts, `sage.md` gives a second
  opinion on one hard question. patrol's runner drives an issue through `steward.md` (triage), `lead.md` (groom),
  `architect.md` (plan), `coder.md`, `reviewer.md`, `designer.md` (mockup, design check) and its own checks; a part
  through the steps `scripts/patrol flow` prints, patrol running the repo's listed checks and `tester.md` the test step,
  when the design sets `test`; a review item through review, refute, edit and post, the reviewer also answering a user
  comment with an `answer` that an `answer-edit` passes through the editor.
- A pull request of patrol's GitHub repository, taken on the page, is an issue with `Shape.Pull` and a row in `item_pull`,
  on the route review, accept, code by patrol, checks, land (`app/internal/flow/pull.go`). Taking one needs push right on
  origin. Before the user's accept its code is only fetched under `refs/patrol/` and read as a diff; the accept holds for
  one head, and the land is one commit authored by its author.
- Each role keeps one conversation per issue or part: a later code, review, plan, groom, mockup or design round (a part:
  code, review, plan and test) resumes its role's previous round under the prompt-cache TTL and `sessions.context_save`
  (`ChainConversation`, `app/internal/engine/conversation.go`); a fresh launch gets each role's last typed handoff in its
  brief (`briefHandoffs`, `app/internal/tracker/brief.go`). An MR review's later review round resumes its previous one
  under the same rules, across attempts. A code round is followed by quick checks of the changed files
  (`Output.Quick`). A quick round has one place of its own, outside `checks.parallel`, and its commands take the least
  cores. With `checks.commands` all of patrol's check commands share that many places, a quick round's first, and each
  takes the same cores. `checks.memory` reaches check commands and step sessions as `PATROL_MEMORY_GIB`, which
  `scripts/lint`, vitest and `ui/check.mjs` keep to softly. An issue's Land question follows clean review, design and gate replay with the quick round passed; the full
  checks run after the answer, queued. A Land answered on this Mac stands through a rebase, a conflict and a fix of
  failed checks while the scope stored with its ask (`flow.LandScope`) covers the change; one from the phone or the
  deputy holds on its tree only. A land whose build shows another value in effect for an existing
  config key than a build of its base main, or could not compare them, is the user's (`flow.ReasonDefaults`). A repo-wide test calls `repotest.Contract(t)` to run in the quick round; a UI test
  file under `ui/src` with a `// patrol:quick` line runs in the quick round of a `ui/` or `docs/ui/` change. patrol
  starts docker before the checks run a package whose tests call `repotest.Docker(t)`. Under `make app-test`,
  `scripts/appkeys` keys each dir of `app/` by content, and go test's cache holds a package whose `TestMain` runs
  `repotest.Run` by those keys, in any worktree.
- An issue's design step starts after a sweep of main's page and the change's (`patrol preview diff`), which shoots the
  views that differ and the `page` lines as pairs into `_work/issues/sweeps/i<N>/pairs`, kept as the sweep is. The
  step's end copies them, and the mockup of a `new view` line, into the issue's shots, kept as those are.
- `app/internal/engine` holds the tick and a handler per item kind and imports no flow; `app/internal/partflow`,
  `app/internal/reviewflow` and the issue flow in `app/internal/issueflow` plug into it, and `issueflow.Build` alone wires
  them. `engine`, `partflow` and `reviewflow` import neither `issueflow`, nor `gate`, `area` and `preview`, nor each other. `app/internal/flowtest` is the test harness over `engine`
  alone: the tests of `partflow` and `reviewflow` build on it, never on `issueflow` or each other
  (`TestFlowPackagesStandApart`). `app/internal/issueflow/checks` runs the check commands of an issue, a land batch and
  main over `engine`, imports no flow, and `issueflow` wires it through its `Host`. `app/internal/issueflow/land` holds
  the land ticket, the lands of an issue and a batch and their records over `engine`, reaches the checks through its own
  interface, and it and `issueflow/checks` import neither each other nor a flow.
- Chokepoints, one each: git runs through `proc.GitCmd` (`app/internal/proc/git.go`); a worktree is added, listed and
  removed only in `app/internal/checkout`; a Claude launch's argv is built in `app/internal/claude` and its use recorded
  in `app/internal/launch`; a write transaction is `store.Tx` (`app/internal/store/query.go`); a forge HTTP call goes
  through `app/internal/gitlab/client.go`; worktree code that patrol installs, bundles, serves or runs as a build goes
  through `app/internal/confine`, a macOS sandbox: it reads neither `.run/` (but the preview epoch file and the public
  LAN certificate), `local/`, credentials nor what the Claude settings deny a Read of, writes only its `node_modules`,
  `dist` and own temp dir (`npm ci`: the npm cache too), connects only to the loopback ports it needs (`npm ci`: port 443
  of any host instead), listens on the ports it serves alone, which the sandbox cannot hold to loopback, and does not
  start when the sandbox cannot be applied.
- An issue whose groom changes `ui/src` has a live page (`app/internal/preview/livepage.go`) from its first mockup or
  code step until its land or close: vite on `[::1]`, which carries none of the page's credential, proxying to a fixture
  binary on `127.0.0.1`, both on ports of the issue's own. Its detached supervisor outlives a reload and rebuilds and
  swaps the binary when the worktree's Go changes. `app/internal/issueflow/livepages.go` keeps `issues.live_pages` of
  them up, the longest standing one stopping first, and stops one while the worktree's `node_modules` change. Its lock
  and log are `.run/steward/live-lane-iN.lock` and `.run/steward/live-iN.log`. The design step checks the built page.
- The page has three entries: the desktop's loopback listener and the `remote` feature's two for phones, the tailnet
  entry, which `tailscale serve` forwards to, on until the user turns it off or patrol finds Tailscale stopped, and the LAN entry, patrol's own TLS port on
  the home network, off until the user turns it on; turning `remote` off switches both off. The desktop page
  trades its URL's one-time key at `/patrol/api/open` for a credential it keeps in its origin's storage and sends in a
  header, never in a cookie, which every port of the host would get; only its HTML, theme and assets need none
  (`app/internal/web/cookie.go`). A paired device's token, in a cookie of the phone's https host, is the credential on
  both entries for phones. Each route (`app/internal/web/routes.go`) and page command says whether it
  serves the desktop, the phones or both. A paired phone on either entry reads the full page and stream without the
  desktop's page token and posts every route and command but phone access (`MacOnly`); an action needs its passkey.
  Its stream is gzipped when its browser accepts it; no other stream is.
- The page's read-only view (`app/internal/web/view.go`) is its own loopback listener with its own one-time key and
  credential, traded and kept as the desktop page's: it refuses every POST and shows no page token. patrol hands its URL
  over `view.sock` in the state dir only to a running area agent's chat with the cmux browser
  (`app/internal/patrol/pageview.go`).
- `patrol db` sends its query over `db.sock` in the state dir to the running patrol, which alone reads the credentials
  of `db.targets` and opens the tunnel, and keeps both in memory per target and session for `keep` from the credential
  read (`app/internal/db/keep.go`); the page's Close, the feature's switch and patrol's end close them sooner. Each query
  connects anew and is a `db_query` row, without its results. `patrol jira` shares the socket server
  (`app/internal/sock/serve.go`).
- A feature is `app/features/<name>/`, importing only `patrol/sdk` (`app/sdk/imports_test.go`): its row, commands,
  grants, jobs and page sections, over the sdk's services (`app/sdk/<service>/`); a local one registers with
  `sdk.RegisterLocal`. A module's `Pins` are composed from the sdk's parts (`docs/ui/pages/pins.md`).
  Adding a built-in: `.claude/skills/feature/SKILL.md`. A built-in one absent from `feature_known` starts off until the
  user's `feature on`, unless it is core or a feature in place needs it, and then the land that adds it is the user's to
  approve; a renamed one lists its old names in its row's `Was` (`app/internal/features/known.go`).
  A local feature's source is `local/features/NAME` or the dir its `path` key in `config.yml` names, absolute or `~/`,
  which then needs a `sandbox.filesystem.denyWrite` entry and an `Edit(~/DIR/**)` or `Edit(//ABS/**)` deny in
  `local/claude/settings.json`.
  `scripts/patrol feature check NAME` vets, tests and lints it. A feature declares its cmux sidebar block through
  `Module.Sidebar`, the one row API of built-in and local features (`docs/ui/pages/cmux.md`); the user's per-feature
  switch hides the block. An entry of the sidebar's Features block is a `pin` row on page `sidebar`, published through
  `Module.SidebarEntries`, which the switch leaves alone. Pins and sidebar rows share one command check,
  `Registry.CommandWhy`: a feature's own commands, its parent's, and those whose `SentBy` names the feature.
- The area role (the agents with an `area` block in `app/internal/agents/agents.yml`, intervals overridden by config's
  `team.agents`): an agent for one part of patrol, with its scope and topics. The jobs are its features': a feature row's
  `Scripts` (`scripts/jobs/<feature>/<name>`, job id `<feature>/<name>`) and its `Deep` period (job `<feature>/deep`, one
  feature per agent) go to the area of the row's `Expert`, so swapping the Expert moves them. A feature row has an
  `Expert` if and only if it has `Scripts` or `Deep`. patrol runs each script on its
  own period and timeout (exit 0: fine; else stdout holds the facts), kept in `job_run` (`scripts/patrol job runs AGENT`). Its brief's first line names the features it is expert of. patrol runs the agent
  headless and read-only but for its own `_work/team/<name>/` and the doc files its seat names in `Writes` (exact
  `docs/*.md`, never one a session always loads; the gate refuses other paths, the sandbox locks them; patrol commits
  only those files after the run, blocks the commit and files a security issue when the diff holds a secret or a
  site name, and shows the diff in the agent's banter) (`area:AGENT:N`): on call when a job fails with new
  output (the agent's standing `job.failed` subscription), a deep pass by interval, an answer to `scripts/patrol area
  say`; it files the issues and jobs the run returns, files its instructions as proposals the user approves, files a
  setting it recommends in `settings` as a `config.yml` proposal the user applies or rejects (any `config.yml` proposal
  shows the settings it changes, read by the build that knows them; an applied one keeps those it wrote; a switch its
  feature marks `Advised`, the three intakes and the power of docker and kind, takes a recommendation too, which only the
  user's own command applies), and asks the user in Your move for an action only they can take or a decision only they can make (`asks`,
  `scripts/patrol area asks`): the user answers done, refused or with text, a decision with an option, refused or text,
  and the agent gets the answer as a message. It tells itself what to remember in `notes.md`, and patrol tells it when
  an issue it filed settles.
- The mechanic's bug hunt: the job `bug-hunt` queues it one message a week, taken last in its queue and in a run of
  its own; `hunt` holds each hunt, `hunt_file` the files each hunt reads, counted as checked only when its run ended
  `clean`, `findings` or `answer`.
- The area role's code stands in `app/internal/area` (rows, runs, outputs) and its clusters: `areaboard` (the board),
  `areaout` (outcomes), `areachat` (chats), `areamsg` (message settling), `areabrief` (the prompts, the leaders'
  share included) and `arearun` (the run lifecycle, deep passes and waits, over small collaborator interfaces). Each
  imports `area` and a small `Host` interface that `app/internal/patrol/*host.go` implements; only `areamsg` imports
  another, `areaout`.
- The leaders `steward` (issues), `foreman` (task parts, `foreman.md`) and `inspector` (reviews, `inspector.md`) also
  answer typed actions patrol carries out. Their intake is the user's switch on the page or `patrol intake`, off until
  turned on. An off intake also holds the next step of their auto items in work; the user's Start, Stop or Auto on an
  item (`item-start|item-stop|item-auto`) outlasts the switch, and a step already running ends.
- The deputy (job `deputy`, rules in `app/internal/deputy`) reads the issues' open asks. An ask a rule gives to approvers
  gets one headless run of each per ask, change and card version (`ask:AGENT:N`, `app/internal/patrol/deputy_run.go`): it
  has the read tools alone, reads no worktree, agent folder, card or transcript, loads no instruction file under `_work/`,
  takes no message and gets every agent's text as marked data. Its typed verdict is a row of `deputy_verdict`; patrol
  checks the rules again and answers only at the chosen level, when every approver passed the same option; with no
  level chosen it is off. The page, the records and the events show a verdict only after the ask is answered, matched
  with it. While the last page beat is under 10 minutes old, no run starts and no rule answers until the ask is 60 s
  old. The user's take of an ask (`deputy-mine`, a page command alone) is a told item kept over a reload: the deputy
  neither judges nor answers that ask, and the verdict of an open run is not applied. At a chosen level the asks the last
  pass left to the deputy, and those no pass has listed yet, hold the phone push, at most 30 minutes from the ask.
  The steward judges grooms and step questions. The deputy's own run, on its agent file, judges mockups, capped rounds,
  stuck steps and every land no rule answers. A changed path on the short list
  (`tracker.ListedPath`, `app/internal/tracker/listed.go`) leaves the land to the user with no run. Level II takes lands
  with no path that grants rights (`tracker.UserPath`), level III those with one off the short list, disputed designs,
  mockups, capped rounds and stuck steps. The deputy sends a land back at most once an issue. A verdict that is unsure,
  or does not deny that the change alters who decides, leaves the ask to the user. Of a diff over 200 KB the run gets
  the files that grant rights whole and the rest as a list with their sizes; still too long, the ask is the user's.
  Only the user, from the page, sets its level: no CLI
  verb exists, and the write is refused without a page command. The user's rules for it are the instructions of the
  target `issues.deputy`, live ones alone: patrol puts their texts in the prompt of every approver's run and the deputy's
  own, marked as binding, and an answer by rule alone reads none. Over the target's size limit the ask stays the user's.
  Its summary (`app/internal/patrol/deputy_summary.go`) tells what happened since the last one the user read: at any chosen level when a page beat ends a break of 3 hours, and on the page's `summarize` also with none chosen,
  only with news and at most 4 runs a local day; a stop inside an off intake of the steward is no news. Code collects
  the facts from the read pool; one headless `editor` run without tools words them, and a fact it left out, or worded
  with an issue the fact does not hold, stays in patrol's words.
  After every 10 landed or closed issues whose Land ask it answered on a verdict, patrol sends guard one message to
  recheck them (`app/internal/patrol/deputy_recheck.go`, table `deputy_recheck`); a finding becomes an issue.
- `item answer`, `area answer`, `proposal apply` and an `instruction add` of the user's into `issues.deputy` run only in
  the user's own terminal, which `app/internal/cli/userterm.go` tells by no session name, no `PATROL_LAUNCHER`, no
  `CLAUDECODE` and a tty on stdin. The gate refuses the first three to a Claude session of this repo with no name too
  (`app/internal/gate/ownterm.go`). A process of the same user that clears the environment and opens a pty passes.
