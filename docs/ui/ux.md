Owner: designer; loads for the designer's steps and, through .claude/rules/ui.md, when a file under ui/ is read.

# UX rules

General rules every view is checked against beside `docs/ui/design.md`, which wins where a page rule says otherwise. Each
rule gives its id, how it is checked, its severity and an example from patrol's pages. A breach is a finding with
`check` `ux` whose `text` starts with the rule's id. A rule that names a layout check of `.claude/agents/designer.md`
is measured by that check and takes its severity.

## Status and consistency

- `status-visible`: an action shows its effect or busy state on the control or its row within a second; shot right
  after the click. `should`, `blocker` when nothing on the view changes. E.g. a Board row's Start turning into Stop in
  its slot.
- `held-until-gone`: a press shows on the control at once; it and its sibling answers block and show waiting from the
  click until the ask leaves or the result shows; an accepted form never returns to its initial look; a failure frees it
  with the text kept; no second click sends again. Shots right after the click and after the POST returns, before the
  next board update. `should`, `blocker` when a second click sends again or the form looks untouched. E.g. an issue's
  Approve keeping its spinner and the typed comment until the ask is gone.
- `filters-in-place`: filters, legends and view toggles sit at one place on every page: the head row or the line
  above the list they narrow, starting left. `should`. E.g. the Kind menu above the steward's Board sits where
  Instructions keeps its filters.
- `recognition`: the shot alone tells what each control does and what state the view is in; nothing depends on a mode,
  key or page the user must remember. `should`. E.g. a Board row's manual/auto switch reads its state from its knob.
- `familiar`: a control behaves as in common apps: a row title opens its item, a link navigates, a switch toggles at
  once, Esc or a click outside closes the top overlay. `should`. E.g. a Closed row's title opening the issue page.
- `minimal`: every element earns its place: no decoration without meaning, no text saying what a neighbour already
  says. `nit`, `should` when it pushes the view's main thing down. E.g. an empty Section header over a lone list.

## Hierarchy

- `one-focus`: the view's main thing is seen first and sits top-left in reading order; what waits for the user leads.
  `should`. E.g. the issues hero's critter and state word before any count or link.
- `weight-not-size`: rank comes from weight and tone (semibold, `text-mute`, `text-faint`), not new font sizes;
  `eval` the font sizes against docs/ui/design.md Type. `should`. E.g. a 10px meta line where 11.5px mute is the rule.
- `label-last`: a value that speaks for itself (`3h`, `#1032`, `working`) carries no label; a needed label is muted.
  `nit`. E.g. `age: 3h` in a row's meta.
- `one-primary`: a view shows one solid primary action at a time, the rest outline, ghost or in the menu; `eval` the
  count of solid buttons in sight. `should`. E.g. a hero with Start and Approve design both solid.

## Spacing

- `group-gap`: the gap between groups is larger than the gap inside a group; `eval` the gaps by
  `getBoundingClientRect`. `should`. E.g. a filter as far from its list as the list's rows are from each other.
- `scale`: margins, paddings and gaps come from Tailwind's spacing steps, never an arbitrary value; `eval` that each
  computed value is a multiple of 2px. `nit`. E.g. `mt-[7px]` under a PageHead.
- `no-stretch`: a block takes the width its content needs; a short control or form is not stretched across the column.
  `nit`. E.g. a one-word button spanning the 430px column.
- `left-start`: a block starts where its neighbours start, measured by `side-gaps`. Severity as `side-gaps`. E.g. the
  stepper centred in the middle of #1032's Board while the rows above and below start left.

## Targets and choices

- `near-target`: a control sits in the row or grid line of what it acts on, measured by `control-out-of-row`.
  Severity as `control-out-of-row`. E.g. the Kind button hanging in the air on #1032's Board, apart from both the head
  and the list.
- `target-size`: a click target is at least 24×24px; `eval` its box. `should`. E.g. a 12px × on a filter chip.
- `few-choices`: a menu or segmented control offers at most seven choices at first sight; more go into groups, a
  search or `Show all`. `nit`. E.g. a row's ⋯ menu listing a dozen actions flat.

## Density

- `stable`: the layout holds still over time and on a state change, measured by `shift`. Severity as `shift`. E.g. the Board's
  columns jumping when the Kind menu opens.
- `aligned`: a dense view lines up on a grid: one column keeps one x on every row, rows of a group share one height;
  `eval` the x of a column across rows. `should`. E.g. a Board group whose runs start at a different x per row.
- `one-line-title`: a title in a list of one-line rows stays one line and cuts with its tip, measured by `title-wrap`.
  Severity as `title-wrap`. E.g. a Board title wrapping to two lines at 430px.
- `folded`: a list that grows with the data is capped and folded, measured by `list-length`. Severity as
  `list-length`. E.g. the steward's Closed drawn with all 455 rows.
