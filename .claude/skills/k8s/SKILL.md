---
name: k8s
description: Look into the stage, prod and local kind Kubernetes clusters — pods, rollouts, events, logs, Prometheus metrics and pprof of a service. Use when the user asks how a service is doing on stage/prod, whether a rollout went through, to check an MR review environment, or for a service's heap/series/metrics/profile.
---

# k8s

If the `local:k8s` skill is listed, invoke it first: it is this site's half — which context serves which env,
namespaces, Prometheus hosts, the metrics port, log fields, quirks, the stage DB.

Read-only: a mutating verb or `exec` only when the user asks — stage RBAC would not stop it. The policy refuses secrets, `--raw`, `config view`, prod writes and verbs without a literal `--context`.

`kubectl` runs as one plain command starting with `kubectl`, never unsandboxed: no pipe, loop, shell function or
`$(…)`, no `>`. Claude Code saves long output to a file the result names; `grep` that file in a second plain Bash
command. Always pass `--context` and `-n` as literals, never `$ctx`; never switch the current context.
Bound every `logs` with `--since` or `--tail`; show under ~50 lines of it.

`rollouts.kube.clusters` in `config.yml` lists the contexts patrol knows, those of the prod env read-only. Below, `CTX` is a context, `NS` a namespace, `SEL` the service's pod selector
(`local:k8s`), `LPORT` any free local port and `SCRATCH` the session's scratchpad directory.

## Service health

```sh
kubectl --context CTX -n NS get deploy,pods -l SEL -o wide
kubectl --context CTX -n NS describe pod -l SEL        # image, probes, limits, Events
kubectl --context CTX -n NS rollout history deploy/SVC
kubectl --context CTX -n NS logs deploy/SVC --since=1h     # one pod
kubectl --context CTX -n NS logs -l SEL --since=1h --tail=-1 --max-log-requests=10   # all pods
```

Pick non-INFO lines with the level pattern of the service's log format (`local:k8s`).

## Prometheus

Query a context's Prometheus (`local:k8s`) over its HTTP API (`/api/v1/query`, `query_range`, `series`,
`label/app/values`) for history and cross-pod queries. Select a service's app pods by its container label
(`local:k8s`), never a pod-name prefix: it also matches companion pods such as its database.

Query with `curl -sG URL/api/v1/query --data-urlencode 'query=PROMQL'`, the whole `query=` argument in single quotes
(`query_range` adds `-d start=… -d end=… -d step=…` as literals). Never put an encoded query in the URL: the gate
refuses the `%`/`$` expansion and PromQL fails to parse.

## Metrics

A service serves Prometheus `/metrics` on its metrics port (`PORT`, `local:k8s`); the API pod proxy
(`get --raw …/proxy/metrics`) times out on it.

```sh
kubectl --context CTX -n NS get pods -l SEL -o name     # read a pod name from the output
kubectl --context CTX -n NS port-forward pod/POD LPORT:PORT   # background; wait for "Forwarding"
curl -s localhost:LPORT/metrics -o SCRATCH/metrics.txt      # then stop the forward
```

Then `grep -E` `SCRATCH/metrics.txt` for `^(go_memstats_heap_inuse_bytes|process_resident_memory_bytes|go_goroutines) `;
series per metric: `grep -v '^#' SCRATCH/metrics.txt | sed -E 's/[{ ].*//' | sort | uniq -c | sort -rn | head`.

On prod pass the port as a literal, one of `security.gate.metrics_ports`: a `$port` forward is refused.

Series are per pod: scrape each one, and compare two scrapes for leaks.
A Go service may serve `net/http/pprof` on the same port under `/debug/pprof/` (`heap`, `allocs`, `goroutine`,
`profile?seconds=N`, `trace`, …): `PPROF_TMPDIR=SCRATCH go tool pprof -top localhost:LPORT/debug/pprof/heap` (else
it saves to `~/pprof`).

**Report**: every signal the ask named gets its number or is named missing; each WARN/ERROR is marked known (the
previous release logged it) or new.
