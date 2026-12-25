---
name: devkube
description: Bring a service up from a task worktree in the local kind cluster, wait for it, exercise the change and read its logs and metrics, then tear it down. Use for `/devkube KEY|W`, after a part's branch passed review, when asked to try a change on devkube, or as a part's test step.
---

# devkube

If the `local:devkube` skill is listed, invoke it first: it is this site's half — the cluster, how `SVC` and `NS`
come from the repo, the service's ports, more recipes.

The planner runs it for a task; a part's test step runs it as the `tester` agent on its own worktree, as `## In a part's test
step` says. Every command below runs plain (`CLAUDE.md`); make, curl and `kind load` go through
`scripts/patrol devkube`. `W` is the worktree, the absolute path of a part's worktree; `SVC` and `NS` are the service
and its devkube namespace. KIND is the first `kind-*` context of `rollouts.kube.clusters`, the cluster `devkube kind-load` uses.

One task at a time uses a namespace: `devkube up` and `deploy` take its lease, and another task's call queues.

## Up

1. `scripts/patrol worktree add KEY REPO BRANCH` re-copies the ignored files the main checkout changed since the
   worktree was made; given only W, REPO and BRANCH come from its path `<repo>/.claude/worktrees/<branch>`,
   KEY from the card.
2. `kind get clusters` lists KIND without its `kind-` prefix, else the user creates the cluster (`local:devkube`).
3. `kubectl --context KIND get ns NS`: absent → go on. Present → `scripts/patrol devkube status`:
   - another task holds NS → do not ask: run step 4 at once, which queues this task or takes a stale lease;
   - this task holds it, or no task does (an orphan) → ask the user first with `scripts/patrol task ask KEY -f
     FILE`, since recreate deletes the namespace with its database volumes.
4. `scripts/patrol devkube up W` (timeout 600000) takes the lease on NS, then: down, chart refresh, and
   dependencies with `helm --wait`. It prints `took devkube NS from KEY: REASON` when it takes over a stale lease, and
   exits 1 with `waiting for KEY's devkube in NS (position N), held for AGE` when another task holds NS: go to
   Waiting. `get pods -n NS` shows them all `Running`.
5. `scripts/patrol devkube deploy W`: builds the branch, `kind load`s it and enables the service (`--set` adds to the
   repo's default args); follow with `scripts/patrol devkube wait W SVC`, which waits for the running deploy to end,
   then for the rollout. A long make runs with `run_in_background`; its output file is read only after a failure.
6. `git -C W status --short` stays empty; anything new there is the test's, not the branch's.

## Waiting

On the `waiting for` exit, tell the user which task holds NS, stop the test steps and end the turn. patrol
messages `devkube NS is free` when the holder runs `devkube down` or its lease goes stale (task done or purged, the planner
ended, older than a day); SessionStart lists the message if this planner was stopped. Then run Up again from step 3.

## Check

- Forward the service's API and metrics ports (`local:devkube`) with `scripts/patrol devkube forward W SVC PORT…`,
  one call per Kubernetes service, as its own call with `run_in_background`: ports on the same service share a call,
  ports on different services (API and metrics apart) take one call each. It prints `localhost:L -> svc/SVC:R` for each
  port; `devkube http` and `devkube grpc` take those localhost ports. End them with the harness's background-task
  stop, not `kill`.
- Send the requests the change is about, one per call: `scripts/patrol devkube http L /PATH [-X M] [-H 'K: V']…
  [-d BODY|@FILE]` prints the status line, the response headers, an empty line, then the body. `-d @FILE` sends the
  content of FILE, a `.json` in a task's worktree that git does not ignore; a test step uses only its own worktree, with
  a new file made with Write after the last `up` or `deploy`. `--parallel N --requests M`
  sends M copies of the request, N at a time, and prints only the count per status (and connection errors), for rate
  and concurrency limit checks. `--sign` sets the `kind.devkube.sign` header to the HMAC-SHA256 hex of the body bytes; the
  secret and the signature print as `<redacted>`. gRPC: `scripts/patrol devkube grpc PORT pkg.Service/Method
  [-H 'K: V']… [-d '{…}']`, which reads the schema by reflection; its `-d` value starting `@` is refused. An
  authenticated call takes the dev credentials `local:devkube` names.
- A database check: `scripts/patrol devkube sql W DEPLOY 'SELECT …'` as its own plain call; `--write` only for changes.
  To wait for a row, add `--wait 5m` instead of polling by hand.
- `scripts/patrol devkube logs W SVC --since 5m --tail 200`; metrics: `scripts/patrol devkube http L /metrics` on the
  printed metrics port, its output read from the tool result.
- Report per signal what was sent and what came back, plus any WARN/ERROR the change did not explain.

## Down

`scripts/patrol devkube down W` once the checks are done when the planner brought it up on its own;
ask whether to keep it only when the user asked for it. It releases the lease and tells the next waiting task; a task
that does not hold NS is refused.

## In a part's test step

patrol's runner holds the part's lease on NS and, when the step ends however it ends, takes devkube down, frees the
lease and puts back the files the step edited. So: no queue handling, Waiting or Down, and no question to the user; an
existing namespace that is not the part's is patrol's to hold for the user. `devkube up` and `deploy` use that lease and
refuse a worktree that differs from where the step started. The step has no Skill tool: it reads this skill and the site
half (`local:devkube`) with Read at the paths its prompt names; the services and ports to forward are in the site half,
including a service whose HTTP front is a separate proxy service. Run only `devkube` verbs, never kubectl, helm or
docker, and the browser only in a host part or a part with `ui`, both below:

- `devkube wait W [SVC]` first waits for the running `up` or `deploy` of `W` to end, then is the rollout status of `SVC`, else of every deployment.
- `devkube logs W SVC [--job] [--since 5m] [--tail 200]` reads the logs; `--job` reads job `SVC`, such as a failed
  migrations job.
- `devkube forward W SVC PORT…` forwards the Kubernetes service's ports to free localhost ports of 18080-18099 and prints
  `localhost:L -> svc/SVC:R` for each; run it with `run_in_background` and read the ports from its output, then
  `devkube http` and `devkube grpc` take those ports. It restarts the port-forward on the same ports after an exit.
- `devkube sql W DEPLOY 'SELECT …' [-d DB] [-U USER]` runs one SELECT in a read-only transaction on the postgres
  deployment; a write, a comment, a second statement and a backslash command are refused. Without `-d` and `-U` the
  database and user are the deployment's name without `-postgres` (`api-postgres` → `api`, else `postgres`).
  `--file FILE` takes the SELECT from a script under `W`, for one with quotes or several lines; `$` stays refused.
- `devkube sql W DEPLOY 'SELECT …' --wait DURATION` repeats the SELECT every 2s until it returns a row, up to 9m, and
  prints it; when none came it prints the last output and exits 1. It is not allowed with `--write`. The condition goes
  in WHERE or HAVING, since a bare `count(*)` always returns a row. Set the Bash call's timeout above the wait.
- `devkube exec W SVC CMD…` runs CMD in a pod of deployment `SVC` of the lease's namespace, without a shell or
  `-c`, and exits with CMD's code; CMD's own `--flag=value` words reach the pod, as in
  `devkube exec W api docker-php-entrypoint bin/console cache:clear --env=dev`. Only a `kind-*` lease runs it.
  `devkube exec --file FILE W SVC CMD…` feeds FILE, a script under `W`, to CMD's stdin, which is empty without it, as in
  `devkube exec --file FILE W api docker-php-entrypoint php`. In a PHP service whose app env the image entrypoint
  renders, prefix the command with `docker-php-entrypoint`: a bare `exec` lacks that env (`missing key requested`).
- `devkube redis W DEPLOY CMD…` runs `redis-cli CMD` on that deployment, such as `EXISTS key`, `GET key`,
  `SET key val NX EX 60` or `DEL key` for a lock-key check; flushall, flushdb, config, shutdown and other destructive or
  blocking commands are refused. Only a `kind-*` lease runs it.
- `devkube query NAME [ARG…]` reads stage data a request needs, by a fixed query of config `kind.devkube.queries`: the
  prompt lists the names with their args, each value a lower-case word. It takes no worktree, SQL or service; a refusal
  that names missing or invalid fields is answered by running the matching query, not by guessing names.
- `devkube sql W DEPLOY 'SQL' --write [-d DB] [-U USER]` runs any SQL, several statements included, committed in one
  transaction, only in the caller's own `kind-*` lease. `--file FILE` takes the text from a `.sql` script under `W`,
  for one with `$` or several lines; the step writes it new, and patrol removes it with the step's other edits. psql
  backslash commands do not work; VACUUM, CREATE INDEX CONCURRENTLY and CREATE DATABASE do not run in a transaction
  and Postgres refuses them. Data and state a check needs are prepared this way, never by editing seeds.

A host part is a part whose repo is a UI repo in config `kind.devkube.hosts`: its UI runs on the devkube of the entry's host
repo. patrol picks the host worktree (the design's `host` part while its worktree exists, else a fresh one off the host
repo's default branch), leases the host's namespace, runs the UI's docker side, and on the step's end removes the watch
container, takes the devkube down and removes a host worktree it made. The step runs:

- `devkube ui-up W` before `up`, with `run_in_background` and its output file read after (a fresh worktree installs its
  node modules and builds for minutes): it builds the UI's stub image, loads it into the cluster, starts the watch build
  and waits for its first output, printing the build log; a failed build exits non-zero with that log.
- `devkube up W` and `deploy W` as above; patrol runs them in the host worktree with `--tools` and the UI's chart values.
- `devkube forward W SVC PORT` for the UI service the prompt names, then the browser on that localhost port only: sign
  in, open each page of the checks, read what it shows and save `page.screenshot` files under the steps dir the prompt
  names. The watch build rebuilds on a save; reload the page after one.

A part whose design sets `ui` runs the same steps with `W` its own worktree, which hosts the devkube. patrol makes the
UI worktree from the UI repo's default branch and removes it with the watch container on the step's end.

Answer per check what was sent and what came back, or what the page showed; say the migration ran on devkube data,
not stage's.

### A token for the auth gateway

A check on a service behind the auth gateway (`devkube up W --tools`) needs the gateway's JWT; the service answers 401
without it. Forward the gateway with `devkube forward W SVC PORT` (`SVC` the gateway's Kubernetes service), then send
each request to the service through it with `devkube http L /PATH --tools-auth`: patrol logs in, reuses the session for
`kind.devkube.tools_auth.ttl` and prints the tokens as `<redacted>`. A repo instruction switched off after its work merged
forbids nothing here.

## In a research chat

The chat holds the lease as `KEY (research chat)`: a test step and other chats queue behind it, and the page shows the
chat as the holder. Its edits are its own; patrol reverts nothing. For a host part (a UI part whose repo is in
`kind.devkube.hosts`) run, with `W` the UI part's worktree:

1. `devkube ui-up W` with `run_in_background`, its output file read after: it takes the host's namespace, makes the host
   worktree when the design's `host` part has none, builds the stub image and starts the watch build.
2. `devkube up W` and `deploy W` as in a test step; `up` on the host repo's own worktree is refused before `ui-up`.
3. `devkube forward`, `http`, `grpc`, `sql` and the browser as in a test step.

`devkube down W` stops the watch container, takes the host down, removes a host worktree patrol made and frees the lease.
Closing the chat does the same; so does a lease the stale rules end.
