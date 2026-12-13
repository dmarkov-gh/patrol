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
