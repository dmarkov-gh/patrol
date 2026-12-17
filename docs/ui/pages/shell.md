Owner: designer; loads when a step works on a page it names.

# Shell, header and wide tab

The app shell around every page: the header, the 430px sidebar, the `?wide` tab and the main pages at wide (`#/patrol`,
`#/issues`, `#/tasks`, `#/reviews`).

- Header: one left group, Patrol `Bot`, a plain separator dot, the issues page `HardHat`, tasks `Ship`, reviews
  `ScanEye` (each reads its leader's `<nick>`), nav icons `size-5`, then empty free space, the merged control, ⌘K and ⤢.
  Only the active nav item shows its label; the active label and the underline move together. No `g` shortcuts; ⌘K,
  `/` and Esc stay.
- The merged control is a split pill of two halves over one menu with `Your move` and `Updates` tabs, each scrolling
  alone: `✋ N` (amber; hidden at 0) opens Your move; `↑N` and behind-main open Updates, which leads with Update when
  behind. `↑N` is amber behind main, green when updated but unread, grey when read. Updates ends in a pinned Release
  block: commits since the last tag, the last run's push and GitHub check with its link, its GitHub Release link or
  error with Retry GitHub Release, and Release (Retry after a failed push), whose window holds the tag and an editable
  description: the text editor wrote, else those commits' subjects. `Write with editor` beside its label (`Write again`
  once a text exists, `Retry` after a failure) asks for the text; while editor writes it spins, the field is
  read-only and the window's Release waits, a failure's reason shows under the field, and so does the count of newer commits the text lacks. Closing
  the window drops the user's edit and keeps the written text.
- A leader's nav item carries its count badge outside the icon's top-right, on a solid tint ringed in the background
  colour, and its intake dot on the bottom-right: `work` while intake is on, `idle` while paused. Patrol has a small
  status dot on the top-right: blue running, red error (a job down), grey offline, amber stale, none when idle; its tip
  says why.
- A head's `⋯` ends in `<Feature> feature` on section, item and Board pages, linking the feature page; not on the
  feature page, nor where a crumb already leads to it.
- The sidebar is one 430px column, centred with stripes at the sides in a wider window. Below 430 the robot screen
  replaces the interface; the wide page has a minimum width of 768px, below which the same screen shows, its target
  that minimum. The screen reads at any width below its threshold: its meter and text stretch and wrap.
- The page column is the shell's `max-w-[96rem]` in a `?wide` tab and the 430px shell everywhere else; a view adds no
  width of its own. Panel mode is any page without `?wide`, whatever the window's width.
- A `?wide` tab has no header and shows no hero or title line: the Dock beside it holds the views, ⌘K and the hand. Wide
  extends the sidebar, never repeats it, laying every section out in more detail.
- Paired, a row or icon for a block the wide main page shows carries `Maximize`, `Minimize` while the wide tab has the
  block expanded, and a second tap collapses it. Anything that opens a page in the wide tab carries ↗, is highlighted
  while shown, and a second tap changes nothing.
- Paired, on a main page and a task, part or issue page a question, ask or notice is drawn only in the wide tab; the
  panel keeps at most a one-line row that opens it. A review page draws in the panel as without wide mode.
- ⤢ toggles one global wide mode: on opens the panel's route wide in its own `patrol wide` workspace, which a page
  row's tap then brings up; off closes that workspace. Paired (mode on), a main page in the panel shows its overview wide.
  A page picked in either tab (task, issue, review, list, feature page and the rest) opens in both; a block expansion
  opens in the wide tab only and the panel stays. A tap on the current main page's nav item returns the wide tab to that
  overview; the row the wide tab shows is highlighted; every paired row takes its one cue alone, and no paired cue
  shortens a note. A New form opens in the panel hero, under its title line and before the stepper, paired too.
- A main page at wide is an overview with no title line: fixed-height `Widget` cards on a 12-column grid, one-line
  `WRow`s, 5 per card before `+N · All` spreads the card across the row; no hero, no tall lists. A card's span is its least width: the cards of a row grow to its end, so no row leaves a
  hole.
- Every card on a wide main page carries the `Widget` head (`CardHead`), a `Section` card too (`overview`: no fold or
  chevron), and its body keeps the head's `px-3` inset.
- Every such card opens on its own page from one `OpenLink` icon at the right end of its head; a card that has the
  member page's ↗ already, Banter, takes no second icon. A card that holds more than it shows also ends in a `See all N
  →` link (`SeeAll`) to the same page. `+N · All` still spreads the card in place; the icon is the only way to its page.
- Patrol's Garage, Engine, Runtime and Pins have no page of their own: a `Maximize` icon in the head, in the sidebar even
  while the block is folded, draws the same block in full mode alone over the whole area, flat in the panel, with no
  `PageHead` or crumbs below it, and a `Minimize` icon in its head goes back to Patrol. Paired, Pins has no open icon;
  only Garage, Engine and Runtime expand in the wide tab.
- One component draws a card in two modes: `compact` in the grid and `full` on its page (span 12, every item, no fold,
  no icon or foot link). A card's own page opens with `PageHead` and fetches the card's own board keys (`FullCard`,
  `/patrol/api/card/NAME`), showing a `Skeleton` until the first answer, fetching again when a key it holds moves on
  the live board and keeping the last answer when a reload fails. A page that reads its own source (MR events,
  deliveries) shows the `Skeleton` itself.
- A `?wide` tab shows offline and stale as a page status bar on a 10% tint of its tone: the state word leads at
  `font-medium` in its tone, and the reason follows in body text.
