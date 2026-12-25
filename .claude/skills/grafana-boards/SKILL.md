---
name: grafana-boards
description: House style for Grafana boards — layout, legends, units, titles, descriptions and how to check a board. Use when creating, reworking or reviewing a service dashboard or a panel for a new metric.
---

# Grafana boards

If the `local:grafana-boards` skill is listed, invoke it first: where the boards live, the reference board, the
Grafana host, the datasource and the site's board conventions.

## Style

- Choose the panel type, query, legend and its columns from what the panel has to show — not from a template.
- Legend is a table: on the right when the query can return several series (clickable to isolate one), at the
  bottom when it returns one; a right legend needs a panel at least half wide. Judge by the query, not the data:
  `sum by (x)`, `topk`, an unaggregated selector or two targets are several; `sum(...)`, `histogram_quantile` over
  `by (le)` alone and `vector(0)` are one. Aggregate a single-instance selector with `max()` so it reads as one.
  Make the panel tall enough for the legend rows the data has.
- Legend shows label values: one `sum by (<label>) (...)` with `{{<label>}}`, not one query per value with a
  typed legend. Typed legends only for computed series (p50/p95, a ratio) or panels mixing metrics.
- The title says what the panel shows; `description` is short and only adds details the title cannot.
- Every panel has a unit; error and rare-event panels show 0 (`noValue: "0"`), never "No data".
- A counter that is 0 nearly always is a stat tile of `increase(...[$__range])`, not a chart slot at a row's top.
- Events a few times per hour: stacked bars of `increase(...[$__interval])` (`interval: "15m"`, `decimals: 0`)
  and ratios as a stat over `$__range`; rates of them draw needles.
- Every panel sits under a row, every row `collapsed: true` (collapsed rows run no queries) with its panels in
  `row.panels`; the grid has no holes.
- Alert rules that link panels by id break when panels are renumbered: repoint them.
- A service board shows only the metrics that service alone exports; shared runtime metrics (HTTP server and
  client, DB pools) stay on the runtime board, linked from it.
- Bars start at 0 (`axisSoftMin: 0`); a series that dwarfs the rest (a limit beside usage of 0.5% of it) is dropped,
  the share goes to a stat.
- A provisioned alert rule links both a dashboard and a panel (`__dashboardUid__` and `__panelId__`) or neither:
  Grafana rejects one without the other and the whole alert provisioning reload fails, the old rules staying silently.

## Check

- `count(last_over_time((<expr>)[6h:5m]))` through `/api/datasources/proxy/uid/<datasource>/api/v1/query`, a
  `fetch()` inside `mcp__browser__eval` on the signed-in Grafana tab, finds empty or broken queries without
  screenshots; signed out, ask the user to sign in.
- Preview a JSON without saving (the JSON model's "Save changes" writes to Grafana):
  open `?editview=json-model`, then in page JS set `ev = __grafanaSceneContext.state.editview`,
  `ev.setState({jsonText})`, `await ev.onSaveSuccess({version: 1})` and `exitEditMode({skipConfirm: true})` on the
  scene — it rebuilds the board in memory only. Pass the file as gzip+base64 and inflate with `DecompressionStream`.
- Panels render only while the tab is visible: wait ~10 s after expanding a row before a screenshot.
- Look at every row yourself before handing a board over: expand it and screenshot the viewport (a full-page
  shot of a long board is unreadable).
