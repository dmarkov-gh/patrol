Owner: designer; loads when a step works on a page it names.

# Events

- Events (`#/patrol/feature/events/events`, a page of events): the PageHead over the journal Timeline with its filters, the
  tabs All, Talk, Sessions and Patrol, the Agent menu and the field `Item or task`; in a panel the field is hidden.
  A row, anchored `#event-SEQ`, never grows: at wide its line picks the row and the event's record opens on the right
  (`ListDetail`), in a panel it links to the event's record page, and hover or focus opens a `Peek`
  card with the whole line, actor, kind, age, item, step and task as `RecordLink`s, session, the payload pretty-printed in
  a mono block of fixed height and each delivery it caused as a `RecordLink` to `#delivery-ID`. An anchor on a row behind
  `+N more like these`, the cap or a family tab unfolds, scrolls to and flashes it, with no card; one outside the loaded
  page opens the event's record page, `#/patrol/record/event/SEQ`.
- Calls (`#/patrol/feature/events/calls/FILTER`, a page of events): the agents' tool calls, newest first, read from the
  server in portions, `Show more` with no count. FILTER is one segment, a query string of `session`, `agent`, `task`,
  `item`, `kind`, `target`, `status`, `from` and `to`; without it the list holds every call.
  The filters above the list, Agent, Kind, Status and Time menus and the fields `Task or issue` (`/` focuses it), Session
  and Target, write it, and Reset, shown while one is set, clears it. A time preset writes its start, so a link keeps its
  calls.
  A row, anchored `#call-ID`, is one line in Bridge: age, member, kind, target, command, status as an icon and a word,
  run time, `—` for what is not known. In Lookout and beside a picked record it has two lines, the command over member,
  kind, target and age. It picks the call's record on the right (`ListDetail`), in Lookout it opens the record page,
  whose Links lead to the session, the item and the task.
  On a paired phone and in the read-only view the list has no commands: a row names kind and target in their place.
