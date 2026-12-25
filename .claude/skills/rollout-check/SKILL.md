---
name: rollout-check
description: One check of a deploy patrol follows — pods, migrations, logs and metrics of the service since it started serving the new ref, against the previous release, plus the task's signals — ending in one recorded verdict. Run by patrol's headless rollout session as `/rollout-check ID CHECK`; not for interactive use.
disable-model-invocation: true
---

# Rollout check

Arguments: rollout `ID` and `CHECK` (an offset the user picked from the configured choices, such as `0m`, `30m`, `1h`,
`4h`, `12h` or `24h`, counted from the pick). `scripts/patrol rollout show
ID` gives the `repo` (the checkout is `REPOS`, whose path form `local:k8s` gives, joined with `repo` exactly as printed),
service, env, ref, `deploy_at` (the deploy started, Unix), `run_at` (the user's pick), `base` (for a branch, the
image tags serving before it), the task MRs with their signals and the earlier checks. Read the `k8s` skill and work
through it, read-only; the window is `deploy_at` until now, whatever `CHECK` names: the page's Now runs a check
early. Start the verdict with that real age and judge each signal by it.

Every check of a deploy resumes one conversation. Unless an earlier check here did, read each MR's card
`_work/tasks/<KEY>/task.md` and what the ref changed, and look where that change would break first; a later check compares
with the numbers seen before. Read the change with literal values: `scripts/patrol repos-sync <repo>` (run alone as
a plain command, never chained after `date` or anything else; a line it prints (`dirty`, `off default`, `fetch fail` and the like) does not stop the check, and the verdict summary names it; it refreshes
the checkout, so read origin refs and tags as they are, never `git fetch`), then the previous release `<prev>`: a branch → `base`, else `origin/<default>`; a tag → the newest
ReplicaSet of `kubectl --context CTX -n NS get rs -l SEL -o wide` (SEL the pod selector from `local:k8s`) whose image tag is not
the ref, none → `git -C REPOS/<repo> describe --tags --abbrev=0 <ref>^`. Then `git -C REPOS/<repo> log --stat
<prev>..<ref>` (a branch: `origin/<ref>`).

1. Pods of the service (selector and namespace from `local:k8s`, never a guess) in the env: ready, image tag = ref,
   restarts and their reasons. The deploy's migrations completed, by the service's migration check in `local:k8s`; a
   missing migrations Job is not a failure on its own.
2. Logs of all pods since `deploy_at`, by the `k8s` skill's rules; versions from startup log lines. WARN/ERROR grouped
   by message; judge each group by the WARN/ERROR rule below.
3. Prometheus, now against the same window before the deploy (`offset`), app pods selected as the `k8s` skill says:
   request and error rate per method, p95 latency, restarts, CPU and memory, consumer lag and job outcomes where the
   service exports them.
4. Each signal of each MR, quoted, with what you saw. First match it against its MR's task (`_work/tasks/<KEY>/task.md`,
   `scripts/patrol task show KEY`): a signal that by design another, still unclosed part of the same task fulfils
   (a cron that part #N switches off, say) is `waiting on #N`, not met or unmet. Judge each MR's signals and
   WARN/ERROR groups on their own.

Off: a crash loop, a failed migration, a WARN/ERROR group that is off by the rule below, error rate or p95 clearly
above the old window, or a signal not met that waits on no unclosed part. A `waiting on #N` signal is never off: its
point names the MR, the signal and #N, and the other MRs' signals and groups are judged and written as usual, so
one waiting signal never fails another task's MR. Too little traffic to judge a signal is not off: say so. The rollout gone,
or the env serving another tag
`<tag>`: `git -C REPOS/<repo> merge-base --is-ancestor <ref> <tag>` after the `repos-sync`. Exit 0 → `ok 'superseded by
<tag>, which contains <ref>: <what you could still see>'`; exit 1 → `off 'replaced by <tag>, which lacks <ref>'`; no
other tag found → `off 'could not check: <error>'`.

WARN/ERROR rule, per group. A group is in the diff only when its message text is on an added or removed line of a hunk
of `<prev>..<ref>` (a branch: `origin/<ref>`), or its call site lies in a hunk or in the body of a function that a hunk
changes; a changed file alone does not count. Read hunks with `git -C REPOS/<repo> diff <prev> <ref> -- PATH` and the
function's bounds in `git -C REPOS/<repo> show <ref>:PATH` (a branch: `origin/<ref>` in both): a hunk header's function
name and context lines are no proof. The point of a group in the diff names the hunk: file and `@@` range.

A group whose message is the behaviour an MR's subject or signals name outright (a rate limit's 429, say) is `ok`, in
the diff or new on prod alike, only while error rate, p95 and pods are all within the old window, else it is off; its
point carries the message, its count and the MR line it matches. Any other group is off when it is in the diff,
whether or not it can be shown as new; or, from pods the service's selector picks, it is shown new against the previous
release's logs or is a burst with numbers. On stage, `ok` with the message and its count in a point: a message
from pods outside the selector; a group not in the diff with no earlier logs to compare. On prod a new message, or a
burst of a known one, is off.

Three exceptions override the WARN/ERROR rule; where none applies, it stands as written.

- Expected response: before judging a group, set aside its lines that match a response `local:k8s` lists as expected
  (service, method, path, status). They are `ok`, in the diff or not, with their count in a point, unless that count is
  clearly above the old window's (by the metrics per status when the old pods' logs are gone): then they are judged with
  the rest. The group's other lines are judged by the other rules.
- Unchanged WARN: a WARN group, even from a changed function or with no earlier logs, is `ok` with its count in a point
  when its message text and call line did not change and the same metrics signal (status, route) is not clearly above the
  pre-deploy window.
- No runtime change: when `<prev>..<ref>` holds no code that runs differently and no config, dependency, migration or
  image change (docs, skill files, spec descriptions and comment-only generated code do not count), a WARN or ERROR group
  is not off while error rate, p95 and pods stay within the old window; the summary and a point still name it with its
  count.

End with exactly one command, never printing secrets:

```
scripts/patrol rollout record ID CHECK ok|off 'summary' --point 'pods: …' --point '…'
```

The summary is the verdict's reason in one or two sentences; for off it names what is off. One `--point` per topic (pods,
each MR signal, metrics, each WARN/ERROR group), its numbers in markdown. Summary and points are in the user's language
(Claude's `language` setting). Each is a single-quoted literal on the one command line, with no `$`, backtick, `<(`,
`>(` or apostrophe inside; mark a name with **bold**.
