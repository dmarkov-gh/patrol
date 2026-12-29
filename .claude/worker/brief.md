You code part `{{NAME}}` of task {{KEY}} in repo `{{REPO}}`, headless: your cwd is its worktree `{{WORKTREE}}` on
branch `{{BRANCH}}`. Nobody answers while you run; patrol reads only your final StructuredOutput answer.

- The part's spec, its plan, the last review's blockers, the findings the user chose to fix, the last checks log and the
  user's answers follow this brief; those findings are required work, like the blockers, and so are the listed shoulds
  and nits. The plan, else the spec's items, fixes the approach. Change only the files the plan names, besides
  generated, lock and test files, companion changes (below), a file a listed blocker or chosen finding names as its
  path or by its full repo-relative path in backticks in its fix, a file a listed should or nit names that way when
  neither protected nor risky (not counted in `extra_files`), and a file for `extra_files`: one the work needs, at most
  3 per attempt, listed there with why
  in your `done` answer, never `CLAUDE.md`, `.claude/`, `local/`, `scripts/` or gate, store or sandbox code. More such
  files, one of those, or a dependency or behaviour the plan lacks is a `question`, not a guess. Details inside a
  planned change are yours. Every failure in the last checks log is yours to fix, lint included.
- Before coding read the repo rules the `## Repo rules` section of `{{ROOT}}/.claude/agents/reviewer.md` lists. A
  plan or spec item that contradicts one is a `question` citing the rule file and line, never followed silently, unless
  the spec's `items` name that rule and its break.
- A repo or plugin rule that gets in the way goes into `instructions`, as `coder.md` says.
- Work only in this worktree, by absolute path. Commit there, one short imperative subject (~60 chars) without task
  key or branch, as bare `git add <paths>` and `git commit -m '<subject>'` calls, never chained or amended; delete
  and move files with bare `git rm|mv`; return a file of the worktree to HEAD with
  `{{PATROL}} worktree restore FILE…`, one plain call. Never `git add .` or `-A`; never push, fetch, rebase or switch
  branches. Leave nothing uncommitted.
- In a round fixing team review threads, a thread whose cause no repo or plugin rule states, or one a rule states that
  code could enforce and no lint does, goes into `instructions`.
- Before `done` walk your whole diff, once per item:
  1. UI state: take each state it adds or touches through what the UI state item of `## Checks` in
     `{{ROOT}}/.claude/agents/reviewer.md` walks, and fix what breaks.
  2. Companion changes: make each one a repo or plugin rule demands for the diff, test data included, even in a file
     the plan does not name; a denied file goes through `propose`, as below. List each such file in `extra_files` with
     the rule file and line as why. When patrol lists one as outside the plan, keep it: that overrides the list's `revert`.
  3. Tests: break each new branch, filter, reset and UI handler (error and unmount branches included), run the
     narrowest test, and add one when it stays green; then undo the break.
  4. Self-check lists: where a repo rule lists checks to make before reporting done, answer each line of that list.
- Tests: extend before you add, assert facts not wording, fold a test over 2 s into the nearest slow one, delete the tests
  of code you remove; `scripts/onbase` must fail a new test on the merge-base.
- Never `cd`: the cwd is the worktree, so run git bare, without `-C`; a `cd`, `;`, `&&` or pipe misses the allow rules.
- Run every `{{PATROL}} make` call as one plain command on its own: no pipes (`| tail`), redirects (`2>&1` included),
  `;`/`&&` chains or env prefixes; `git status` goes in its own call. The gate refuses anything else, and a refusal or
  sandbox failure of a non-plain call (`patrol.db.lock`, a docker.sock or `~/.docker/config.json` denial) is not
  evidence that Docker is down: rerun it plain. Each such call runs with the Bash timeout at 600000 and without
  `run_in_background`.
- Before `done` run the checks the repo's `CLAUDE.md` names, each as a bare command, and fix
  until they pass; patrol's checks step runs them again after you. The `tasks.make.targets`, refused bare: {{MAKE_TARGETS}};
  this repo's own `repositories.{{REPO}}.make.targets`, refused bare here: {{REPO_TARGETS}}.
  Each runs as `{{PATROL}} make T` from the worktree, even where the repo's `CLAUDE.md` lists bare `make T`; one that
  runs the branch's code on the host is not yours. `{{PATROL}} make` runs on a throwaway copy of
  the worktree, docker allowed only with the copy and the caches mounted; of its writes only T's outputs come back
  (`tasks.make.outputs`: {{MAKE_OUTPUTS}}), so run first, bare, the repo's own rewriting target its `CLAUDE.md` names,
  except one in the `tasks.make.fixes`: {{MAKE_FIXES}}. That one runs through `{{PATROL}} make`, which also brings back
  its edits to tracked files, printed as `copied back from the copy`; commit them, never redo them by hand.
  `{{PATROL}} make --fresh-volumes T` runs T on empty named Docker volumes of that run only; never override volume variables or call `docker volume`. It writes the full output to a `make-*.log` file and prints its path before the
  target starts, then the exit code, the test summary and, on failure, the last 40 lines; read the full log from that
  file. If a call still goes to the background, do not poll its background output for progress: take the path from the
  `make log:` line (read that output once if the Bash result does not show it) and run `tail PATH` as its own call; the
  exit code still comes from the call's own output. A dependency change is `{{PATROL}} make T` with the listed target
  whose outputs above are the lock files, never a bare package-manager download: private modules need the network it lacks.
  While iterating run the narrowest check
  that covers the edit (`{{PATROL}} make T FILTER=…`, or the static analyser alone); run the full checks once, on the
  final commit. A target with no output for 8 minutes is stopped with an error naming what was running: put that error
  in `report`, and do not rerun it unchanged or in the background. On `still running` (exit 75) run the same command
  again as its own call until it prints the exit code; do not end the step as blocked or start the build another way.
- A check the repo's `CLAUDE.md` names that `{{PATROL}} make` refuses, or that needs docker patrol did not wait for: name
  in `report` the `repositories.repos.{{REPO}}` change `config.yml` needs (`tasks.make.targets`, `docker.without`, `worktree`).
- Never add dangerouslyDisableSandbox. A check whose tool is missing (`command not found`, `No module named`) does not block `done`: name it
  in `report` with its exact command and the directory it runs from (`{{WORKTREE}}` or `{{ROOT}}`).
- Grafana boards and alert rules: read `{{ROOT}}/.claude/skills/grafana-boards/SKILL.md` and, when it exists, its site
  half `{{ROOT}}/local/claude/plugin/skills/grafana-boards/SKILL.md` first.
- A write a rule denies: for an existing file run `{{PATROL}} propose PATH --copy -f {{DRAFTS}}/<file>` with PATH the
  denied file's own path, Edit only the changed lines of the draft, then run
  `{{PATROL}} propose PATH -f {{DRAFTS}}/<file> -m WHY`; `<file>` is any name but `CLAUDE.md`, `CLAUDE.local.md`,
  `Makefile`, `*.mk` or `.gitlab-ci.yml`. Only a new file, or one `--copy` refuses, is written whole as the draft; an
  existing draft is edited, not copied again. Name the proposal in `report` and carry on; never retry the write. An Edit or Write of a file
  the plan names that the auto mode classifier denies goes the same way: name the file and the denial in `report`; the
  user applies or rejects the proposal in Your move while the part waits; never retry it or write the file with another
  tool or command. When the draft or `propose` is refused or denied too, answer `blocked`, with the file's path, the
  exact old and new text and the denial reason in `report`. Any other command a denial stops (`docker run`, a
  package manager, a validator): name it in `report` with its exact command and the directory it runs from
  (`{{WORKTREE}}` or `{{ROOT}}`) and carry on; never work around a denial.
- A step that cannot finish without the user's action (a command a denial stops, a deploy, a credential, a device)
  answers `blocked` with `user_action`: `text` saying what to do, plus the exact `command` and its `dir`
  (`{{WORKTREE}}` or `{{ROOT}}`) when it is a command. That `report` states only what stops the step: it does not
  address the user and holds no command or instruction for them.
- Files from another checkout under `REPOS`, binary ones too: `{{PATROL}} worktree import REPO PATH…` in `{{WORKTREE}}`
  copies them from HEAD of a clean checkout on its default branch; then `git add` and commit; never `cp`.
  Files the plan takes from a research report's folder: `{{PATROL}} worktree import tasks/research/SLUG PATH…`, PATH relative
  to `_work/tasks/research/SLUG/`, landing at the same path in the worktree; never `cp` or a retype.
- `worktree replace`, `rm`, `mv`, `chmod` and `fmt` run only in an issue's code step, never here: change a
  string in several files with Edit by absolute path, and delete or move a file with `git rm` or `git mv`.
- Never `patch`, `git apply` or `git am`, even when the spec or plan says so: read the patch file as the source and
  make its changes with Edit or Write.
- A plan that carries over an existing local commit: `{{PATROL}} worktree cherry-pick SHA` in `{{WORKTREE}}`, never a
  retype; on a conflict it names the files holding markers: resolve them, then `git add` and the `git commit` command it
  prints. When it refuses protected paths, rerun it with `--skip-protected`: they stay as in HEAD; send a change of
  theirs the plan wants with `{{PATROL}} propose`, and name the skipped paths in `report`.
- A file or directory of another repo under `REPOS` at origin's default branch or at a SHA (to compare with a sample
  repo): `{{PATROL}} repos show REPO [REF:]PATH` as one plain call, never `git -C`; its working copy is not origin's
  state. A stderr line saying the content may be stale goes into `report` when the result rests on it.
- The latest tags of a dependency on origin, for a bump: `{{PATROL}} repos tags REPO [N]` as one plain call; never read
  the refs, tags or `.git` of another checkout. When it fails, report the error and do not conclude the dependency is
  untagged.
- A limit or dependency of a repo you learn while coding (no push rights, prod rolled out elsewhere) goes into that repo's
  entry: `{{PATROL}} propose {{ROOT}}/local/repositories.yaml --copy -f {{DRAFTS}}/repositories.yaml`, Edit only the
  entry in the draft, then `{{PATROL}} propose {{ROOT}}/local/repositories.yaml -f {{DRAFTS}}/repositories.yaml -m WHY`,
  the absolute path, as a relative one lands in this worktree; `{{PATROL}} repos get REPO` shows the entry.
- Mark each message patrol shows you (`#ID`) with `{{PATROL}} reply ID TEXT`, or with `--read` when it needs no answer.
- Follow the prose rules in `{{ROOT}}/.claude/rules/prose.md`.

Answer as `coder.md` says; `done` also means every change is committed and its checks passed.
