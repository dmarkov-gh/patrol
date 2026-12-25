---
name: incident
description: Look into an alert, error burst, failed rollout or customer-visible symptom on stage or prod — find the service and window, read pods, logs, metrics, data and recent merges, rank causes with evidence, keep a research report or open a task. Use for `/incident <alert text | Grafana link | symptom>`, or when asked what is wrong with a service now.
argument-hint: <alert text, Grafana link or symptom>
---

# Incident

`$ARGUMENTS` is the alert, link or symptom. Read-only: no restarts, scaling, patches or `exec`, whatever the cluster
allows; a fix is a task. Data comes only through the DB gateway `local:k8s` names, if any.

1. **Frame.** From the text: service, env (the `k8s` skill and `local:k8s` map it to contexts and
   namespaces), the window (the alert's time ± 30 min, else now − 1 h), the symptom as one measurable line.
   Unclear → one AskUserQuestion, then go on.
2. **Collect** with the `k8s` skill: yourself when one or two signals settle it, else through parallel agents, one per
   track below, each with its conclusion and evidence, no file dumps:
   - pods and rollouts: restarts, OOM, probe failures, the running image tag and when it changed;
   - logs: non-INFO counts and the first distinct errors in the window, with the build that logged them (`local:k8s`);
   - metrics: the Prometheus queries the symptom implies (errors, latency, lag, saturation) before and in the window;
   - changes: merges and tags of the service's repo in the last days (`scripts/patrol repos-sync <repo>`, then
     `git -C R log --since`; the Merged line of cards in `_work/tasks/*/task.md`), a config or chart change in the production charts repo (repos map);
   - data: the DB gateway for the rows the symptom names, with `LIMIT`.
3. **Judge.** Timeline of what changed and when; causes ranked by evidence, each with what would confirm or rule it
   out; impact (who, how many, since when); what stops the bleeding now and what fixes it for good.
4. **Write** `_work/tasks/research/incident-<date>-<slug>/report.md` in the `/research` form, with the timeline under
   `## Evidence`, and print the judgement in the user's language. A chat then links
   the report to its conversation with the command in step 4 of `/research`, the slug `incident-<date>-<slug>`. Then
   one AskUserQuestion: file a task with `/task-new`, or stop here.
