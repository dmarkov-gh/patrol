---
name: k8s
description: This site's half of the k8s skill — which context serves which env, namespaces, Prometheus hosts, ports, quirks and the stage DB. Read it before the public `k8s` skill's commands.
---

# k8s, this site

| Context | Env | Namespaces | Access |
|---|---|---|---|
| `<context>` | stage | `<namespace>` | |

## Prometheus

The Prometheus host per context, and the pod selector label of a service.

## Metrics

The services' metrics port.

## Logs and data

The log format's level field and the DB gateway, if any.
