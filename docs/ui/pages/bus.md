Owner: designer; loads when a step works on a page it names.

# Deliveries and Subscriptions

- In Bridge both addresses, and those of their records, are Patrol's desk on the row of that list (`pages/patrol.md`):
  the filters over the list with no head or chips, a row's text cut at two lines with no Show all, a record in the
  column on the right with short rows beside it. `x`, on its second press, is a row's Cancel, its cap on the button of
  the focused row; the button cancels at once. The pages below are Lookout's and the phone's.
- Deliveries (`#/patrol/feature/bus/deliveries`, `…/deliveries/MEMBER` for one member, a page of bus): the PageHead
  holds the crumbs and the title, with the chips `3 stuck`, `1 failed` (both red), `2 retrying`, `12 open` and
  `5 settled in 1d` under it (the first three only while above 0, the last only while Settled is on), then the filters Member, Kind, State and Settled (off by default: on adds the rows that ended in the last day). A row reads
  `from → to` and, in one right-aligned end column beside the title line, `kind · state` over the state button and ⋯ (a queued row not yet due adds `· due in 15h`, a row with a conversation adds `· open`, `· answered` or `· closed`, its tip saying what it means, and a row the usage limit holds adds `waits for limit` on its own line under `kind · state`, the reset time in its tip), so the text runs up to it, the body whole or in a Fold with Show all, every transition as a state and its age,
  the cause as a `RecordLink` (an event to its row on Events, anchored `#event-SEQ`; a subscription or a command to its row, anchored
  `#delivery-ID`, or the item step that sent it, linked to its step record), one button by state (Retry on failed, Cancel on open) and ⋯ (Controls), Delete on a row that is
  not open (it asks twice). A proposal or instruction row has no action. The page also lists item steps and the area
  runs no delivery took, newest first among the deliveries, as read-only rows (Kind `step` or `run`, State `running` or
  the result, anchored `#step-ID` and `#run-ID`): `patrol → session`, the body, a step's log path in mono with Copy,
  started and ended ages, and a mono `step N` or `run N` `RecordLink` to the record route whose `Peek` (hover after 300ms
  or focus) reads the record and shows its key fields and link counts; no Cancel, Retry, Delete or ⋯, only Stop while the
  session runs; no row expands. A delivery row's meta line starts with a mono `D<id>` `RecordLink` to
  `#/patrol/record/delivery/ID`, whose `Peek` (hover after 300ms or focus) reads the delivery and shows its key fields, its
  cause linked to the event record, its blocks clamped to one line and its link counts; `#delivery-ID` scrolls to and
  flashes the row. A `Skeleton` shows until
  the first answer, and a list shows the server's newest 10 rows with `Show more M` for the rest. The row links keep
  their routes; on the desk a click on a row (not on its buttons or links) opens its record beside the list.
- Subscriptions (`#/patrol/feature/bus/subscriptions`, a page of bus): the same head with the chips `2 failed` (red, only while above 0),
  `9 open` and `4 closed in 1d`, the same Skeleton and `Show more M`; a row, anchored `#subscription-ID`, reads the owner, the filter in mono, fired and failures and
  the reason a closed one ended, with Cancel on an open row that is not fixed and Retry on a failed one, with ⋯ (Controls; Cancel on a failed row sits there).
