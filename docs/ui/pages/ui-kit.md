Owner: designer; loads when a step works on a page it names.

# UI kit

- UI kit (`#/patrol/feature/page/ui-kit`, its own page outside the panel shell, opened from the designer's `UI kit ⤢`): in cmux its own
  tab outside wide mode, which never reports its route to patrol, pairs with the sidebar or follows a focus. The
  `UI kit` title with the open group's path and a Designer link, a sticky control panel, then a tree beside the demo. The
  control panel holds Theme (dark or light, painted on the page while it is open), the Motion switch, Fixture (`empty`
  and `loading` where the group draws them), Mode (wide, sidebar as a 430px column, or wide + sidebar with the wide
  column left of the 430px one, stacked below `WIDE_MIN` + 430px + gap; a sidebar-only group reads `Sidebar only`) and
  the Compare switch; a control the open page cannot use is inert. The tree lists Foundations (Colours, Type, Motion)
  and Components (controls, marks, rows, blocks, the page blocks, Hero with its pages States, Critter, Layout, Spots,
  Acts and Long text, Crew), each with its item count; the open group lists its items, a click picking one. With no
  group the front page shows a card per group under each section. Each item is named by its token or component with
  its note. Its demo answers hover, tips and clicks like the real element, but sends no command, reads no data and
  follows no link out of the kit. Compare draws the sidebar Current and
  Updated side by side, on the kit's route: a sketch draws its old look in Current through `useBefore()`, and the
  issue that lands the sketch drops those branches. Every field is in the URL, so a link restores the view; an old
  `#/team/designer/kit[/GROUP]` or `#/ui-kit/…` link lands on the group's page, and an item's anchor is the second `#`:
  `?mode=sidebar&item=NAME#/patrol/feature/page/ui-kit/SECTION/SLUG#kit-GROUP-ITEM`. It is the reference for existing elements:
  mockups and findings name them by it and link the item in that shape.
