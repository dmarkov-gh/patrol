Owner: designer; loads when a step works on a page it names.

# Events

- In Bridge both addresses, and those of their records, are Patrol's desk on the row of that list (`pages/patrol.md`), a
  record in the column on the right; the pages below are Lookout's and the phone's.
  - An Events row cuts only the text of its event, at two lines; the refs to the issue and the task and the age stay
    whole and wrap only between each other. A session name wider than the list ends in an ellipsis, whole in the `Peek`
    card.
  - A Calls row has two lines, the command over member, kind, target and age, with the status and the run time at its
    right whole; in the widened list without a record it is one line. A filter is written to the address and outlives a
    reload.
- Events (`#/patrol/feature/events/events`, a page of events): the PageHead over the journal Timeline with its filters, the
  tabs All, Talk, Sessions and Patrol, the Agent menu and the field `Item or task`; in a panel the field is hidden.
  A row, anchored `#event-SEQ`, never grows: it links to the event's record page, on the desk it opens the record
  beside the list, and hover or focus opens a `Peek`
  card with the whole line, actor, kind, age, item, step and task as `RecordLink`s, session, the payload pretty-printed in
  a mono block of fixed height and each delivery it caused as a `RecordLink` to `#delivery-ID`. An anchor on a row behind
  `+N more like these`, the cap or a family tab unfolds, scrolls to and flashes it, with no card; one outside the loaded
  page opens the event's record page, `#/patrol/record/event/SEQ`, on the desk its record alone.
- Calls (`#/patrol/feature/events/calls/FILTER`, a page of events): the agents' tool calls, newest first, read from the
  server in portions, `Show more` with no count. FILTER is one segment, a query string of `session`, `agent`, `task`,
  `item`, `kind`, `target`, `status`, `from` and `to`; without it the list holds every call.
  The filters above the list, Agent, Kind, Status and Time menus and the fields `Task or issue` (`/` focuses it), Session
  and Target, write it, and Reset, shown while one is set, clears it. A time preset writes its start, so a link keeps its
  calls.
  A row, anchored `#call-ID`, has two lines, the command over member, kind, target and age, its status as an icon and a
  word and its run time, `—` for what is not known; the one line of the widened desk holds the same. It opens the call's
  record page, on the desk the record beside the list, whose Links lead to the session, the item and the task. A `patrol db` call with a query is anchored
  `#call-ID-query-N` and picks or opens the `db_query` record in the call's place.
  On a paired phone and in the read-only view the list has no commands: a row names kind and target in their place.
