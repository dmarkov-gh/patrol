Owner: designer; loads when a step works on a page it names.

# Shell, header, Lookout and Bridge

The app shell around every page: the header, its two layouts, Lookout and Bridge, and the main pages in Bridge
(`#/patrol`, `#/issues`, `#/tasks`, `#/reviews`).

- Header: one left group, Patrol `Bot`, a plain separator dot, the issues page `HardHat`, tasks `Ship`, reviews
  `ScanEye` (each reads its leader's `<nick>`), nav icons `size-5`, then empty free space, the merged control, in Lookout
  the ⌘K button and, off a paired phone the switch: ⤢ to Bridge in Lookout, ⤡ back to Lookout in the Bridge tab, its
  `⌥z` cap before the icon and its key `⌥z`. Bridge has the same
  header without ⌘K, `h-12` and capped at `max-w-page` (108rem); its footer holds `⌘K commands`. On a page with a hero it has no band of its own and stands in the hero:
  over the scene, reaching into the column gap, the active label whole, or at the left of a folded hero's row; a skeleton
  band in the hero's two columns (`HeroStandIn`) holds it at the same place while the hero loads. In a hero the merged
  control and ⤡ follow the nav with no free space between, so they stay in place when the hero folds. Any other page keeps the band above it. In Bridge it
  draws its keys as keycaps: `1`-`4` on the tabs, `m` Your move, `u` Updates, `⌥z` on ⤡.
  Only the active nav item shows its label; the active label and the underline move together. A paired phone's bar is
  56px with 12px sides and 44px buttons and shows no label: the underline marks the tab.
- Keys: j/k move across list rows, Enter opens the focused one, on the four desks ⇧J/⇧K
  pick the first row of the next or previous group of the list, elsewhere they move across block heads, where Enter folds or
  unfolds the block and in Lookout `o` opens it alone, Esc closes or clears what is open, else goes back in Lookout and one level up in Bridge, 1-4 open the main pages
  in header order, `?` lists the keys, `/` focuses the tasks filter, on a page that walks blocks its search, ⌘K opens the palette. All but Esc and ⌘K are
  silent in a text field and under an overlay. Every key goes by its physical place, so every keyboard layout presses
  the same ones. In Bridge `m` opens Your move and `u` Updates, at 0 too, on the tab's first row, never Update, else
  on the tab; in that menu ↑↓ walk the rows, ←→ and `m`/`u` switch tabs. Esc hands
  back the focus and the page's scroll. A held `1`-`4`, `m`, `u`, `c` or key of a menu item acts once, held arrows
  and j/k repeat. A row takes j/k through `data-list-row`, a block head ⇧J/⇧K through
  `data-block-head` and Lookout's `o` through its `data-block-open` link.
  On the four main pages in Bridge the keyboard walks page blocks (`data-page-block`): hero, crew, list, record, activity, in this order, an absent one skipped. Esc
  goes one level up, from inside a block to its frame, from anywhere else to the list's frame, and stops there, never
  leaving the page, while patrol is down too. The arrows select by place on the screen (`arrows-select` in
  `docs/ui/design.md`): on a framed block they move the frame, Enter
  goes inside and Space opens its actions: the hero's buttons, its `⋯` and Switch to Lookout, or a folded crew's `Open crew`. `c`
  frames the crew, where Enter goes to its agents and the arrows pick one; the footer of a framed block and of a page without a desk offers it only
  while somebody is in the crew. A press of the mouse frames nothing. A menu or dialog over the page
  keeps the frame and hands the focus back to it. The footer names the block with the
  focus and its keys, wrapped to a second line where they do not fit.
  A removed or hidden control with the focus, one the mouse pressed included, passes it to the nearest row, setting,
  record, column, dialog or block still drawn (`focus-hold.ts`), without a scroll or a flash. A block takes it framed;
  after a press of the mouse or a finger nothing is framed or outlined.
  Inside the hero an arrow goes to the nearest button, spot, mini chip or link, ↑↓ over a closed menu's
  button too and, with nothing in line or near it, to the nearest one wholly above or below. A spot's card opens on
  focus, and Esc closes it and frames the block. Enter presses a button, Space opens the hero's actions, and a removed
  spot passes the focus to a neighbour or the hero's frame.
  On a desk Enter on the list's frame frames a block of the column, first the tabs; on a framed one ↑↓, j/k and ⇧J/⇧K
  step the tabs, Health and each group, stopping at the ends, ←→ only nudge, and Space does nothing save on Health,
  which it opens. Enter goes to a group's picked or first row, opens Health, and on the tabs focuses the shown view,
  where the arrows go along the tabs block and Enter opens one. Esc goes row, its block, the list's frame; on a pinned
  Patrol sub-page the next one goes back to the pin. j/k on the list's frame do nothing. The footer names `tabs` and
  `health` in lowercase and a group as its head draws it; a row whose ref is a type word is named by its title.
  In Bridge the active block shows by its accent border: a framed block, else on a desk the record that has the keys, at
  35% while another frame, the hero or the crew has them. The group around the picked row is not drawn as selected.
  Every other block keeps a quiet border. The active block flashes once, 300ms, as the page opens and when the keys pass
  to another block or group. The flash of an opened page, desk side or column starts once no skeleton is left in the
  desk, columns or page, at most 3s later, and a move of the user before then drops it. Every key without ⌘, ⌃ or ⌥ gets
  an answer (`key-echo.ts`):
  - At an edge the focused row, control or block moves 4px toward the key and back within 150ms, thick on that side; its
    neighbours stay.
  - A key that does nothing shows for 1.5s in the footer with `no action here` and `? keys`, over the block's name and
    keys, so the footer keeps its height. `Press x again` of a key that waits for its second press stays at the right.
    With no armed control drawn for it, what the key acts on is marked (`data-waits`): its button with the armed look,
    else the record and its row, or the row, with a dashed outline in the same tone.
  - An action that cannot run says why in the same place, until the next key, press or message.
  - A held key gets one answer. A key in a text field or under an open menu or dialog, and a board update, get none.
  - With reduced motion only the brightness changes.
  A folded hero's `+N` opens a panel of its spots or its crew over the desk (`hero.md`), from the group's frame Space
  and Enter too, its first action. In it an arrow goes to the nearest block. A removed one passes the focus to a
  neighbour; Enter opens the one with the focus, Space the actions of an agent. `z`, Esc and a click outside close it,
  and the two keys give the focus back to where it was opened. While it is open the footer names it and its keys, and
  the desk's keys are silent.
  Every other page in Bridge walks its blocks the same way and always draws that footer. Its blocks are the hero or
  the page head, each `Section` and each `data-sub-block` box; a box around other blocks counts only for controls of its
  own. The first block is framed as the page opens, not with an anchor in the URL nor when a control already has the focus.
  With no block framed an arrow frames the first one, ↑ and ← the last; an arrow scrolls a framed block taller than the page
  before the frame moves on. Inside a block an arrow goes to the nearest control, over a closed menu's button too, which
  Enter opens; with nothing in line or near it ↑↓ take the nearest control wholly above or below in the same block.
  On a tab strip ←→ go along the tabs and Enter opens one. In Bridge Space presses no button, link,
  checkbox or menu item: on a focused one it opens the actions (a crew agent's
  Space opens the agent), in an open menu or dialog it does nothing. Enter turns a checkbox.
  Enter on a folded Section unfolds it, on any other block goes to its open row, else its first row, else its first
  control that is no text field. j/k walk the rows. `/` focuses the page's search (`data-page-search`, a closed one
  opens), and ↓ leaves it for the first row found after it, on Events after applying the typed reference; with no such
  row ↓ goes to the next control, ↑ to the previous one. ↑↓ leave another text field from the edge of its text, ↑ at
  the start, ↓ at the end. On tabs the footer names `←→ tabs` and `⏎ open`, on a block with nothing to enter it has no `⏎ inside`, on a page with a search it
  names `/ search`.
  Space opens at most 9 actions of the block and of
  the page's title under digits, `:` all actions of the page with a search. An action that leaves patrol asks for a
  second press by key, on its button and in the menu, and runs on one mouse click of its button; a disabled one says why.
  A held Enter or Space presses nothing, nor does a menu item whose button changed since the menu opened. Esc in a field
  frames its block; from a frame it opens the section's desk with the view, row and scroll it was left at. A repeated Esc
  and one that ends IME composition are ignored; the drafts of a part's Post form, of an instruction and its changed
  repo note, and a finding's unsaved comment stay for the return. The footer offers Esc alone in a text field, `⏎ toggle` on a checkbox, and on a button Space as the
  actions. A form open in a desk's record is a level for Esc: unchanged, one press closes it and the footer names `esc row`
  or `esc back`; changed, the first moves the focus to its Close or Cancel (`esc close`) and the next (`esc delete
  changes`) or Enter there closes it and drops the draft, while ↑ (`↑ text`) goes back to the text. A held or composing
  press does nothing, and an open list closes first. `?` lists every action with the keys that reach it: Space and its
  digit, its block's name and Space, or `:`. In Bridge the `?` list is wide and laid out in columns. A button is an action by `data-page-act`, a toggle, menu or field by its
  role. One in a `data-act-row` or list item also takes the row's name: the path the row carries as `data-act-name`, else the words of the part so marked.
  The Patrol, Tasks, Issues and Reviews desks in Bridge take their keys first (`useDeskKeys`): ↑↓ and j/k pick a row, Enter goes into its record
  with the main action selected, on its button or its row, else on the record itself, and the next Enter runs it,
  Space opens the actions, Esc drops a waiting second press or armed button, on a sub-page too, else goes one level up, `[` `]` turn the view, `=` `n` `t` `v` `z` `/` `:`, on Tasks, Issues and
  Reviews `o` widens the record and folds it back, on Tasks `e` and `a`
  too, on Reviews `r` in place of `n`, on Patrol `x` `a` `s` `o`, `⇧↑` `⇧↓`, `n` with Instructions picked and `g` with Critters or Settings, act on the desk, once while held; `?` lists them under Desk. They are silent in a text field, under an overlay and with ⌘, ⌃ or ⌥.
  - On Tasks, Issues and Reviews `p` opens the record's pictures in place, from the focused row's first one; Enter there
    or the head's `Answers` button, drawn while the picture's question has choices, opens them and sends nothing, Esc returns. The menus list one `Pictures` item, no
    row per picture.
  - A desk opens with the focus on the picked row, so its key signs show at once; a mouse click leaves no focus on a
    header tab or the footer's ⌘K hint.
  - The open desk's own digit, from any block or view, picks the first view's first row and focuses it, keeping the
    find text; an empty list gets its frame.
  - `Show more N` of a group is a stop of the arrows: Enter adds the next rows and picks the first of them, and the
    list stays unfolded while the page is open. The heads of the next and previous groups with rows show `⇧J` and
    `⇧K`; Patrol's `o widen` shows only on the picked row's group.
  - In the `/` filter field ↑↓ move the picked row, and Enter only closes the field.
  - In a record the arrows go to its nearest row (`data-record-row`), j/k to the next one: a question, a proposal, a finding, a part, an MR, a Next
    item, an instruction, a pinned widget. The row with the focus, or whose menu is open, has an accent fill and a bar at its left, a widget an accent ring. With no row
    beside it → goes to its first control, ← from there back to the row; a control in no row is a stop of its own. Only Esc leaves for the list. Enter and Space act on that row, and the footer
    names what Enter does there; Space only opens its actions, titled by the row.
  - On the Reviews `diff` tab `,` and `.`, from the list or the record, put the previous or next file at the top and
    focus its head, stopping at the ends; the head stays at the top with its number of total (`3/26`).
  - The arrows skip the record's tabs. ↑ from the content reaches the record's head buttons, Stop included, ←→ walk
    along them and ↓ goes back, a task's head Stop taking a second Enter; j/k and the entry from the list pass them,
    the main one aside. On Tasks, Issues and Reviews `w`, `v` and
    `d` open `now`, `activity` and `diff`, a second `v` or `d` goes back to `now`; a record shows one of them, `now` by
    default. `x` stops what runs on its second press, and the head's other actions are in Space on the list.
  - The view row never wraps. Views that do not fit go behind `+N`, which `=` or a click opens as a list with their
    counts, `+N` and each item in the tone of a hidden count; the active view is always drawn, and `[` `]` walk the
    hidden ones too. The selected view's modes stand as words on a line under the tabs, and `e` picks the next one. A page's
    own `e` goes first (an unread summary on `deputy`); else on a view without modes `e` has no action.
  - Beside `⌘K commands`, a desk's footer holds only `⏎` (`open` on the list, the action in the record), `↑↓` on the list, `←↑↓→` in the record, `space`, on Tasks, Issues and Reviews `o` `widen` or `fold back`, `p` `pictures` while the record draws some, `?` `keys` (opens the list of all keys), `esc`, the active
    find words and a key waiting for its second press; beside the open find field it keeps `↑↓`.
  - A key with a visible tab or button shows as a highlighted cap on it: the record's tabs at any width (smaller under
    28rem), `[ ]` after the view tabs, `=` on `+N`, the mode key after the modes,
    `x` on Stop (on Tasks a running rollout's too), Dismiss and Unpin, `a` on Ask, `f` on the Findings head. The Find
    (`/`) button stands beside the view tabs, the fold (`z`) button on the hero's bottom line; in a window below 800px
    high there is no fold button and `z` has no action. The list on `?` alone names the others.
  - A form over the page or in a launch popover (`form-keys` in `docs/ui/design.md`) opens with the focus on its text,
    else on its send button, and the desk stays silent under it. ↑↓ leave a text field from the edge of its text and stop
    at the first and last row, Tab goes round. Enter names what it does on the focused control: send, `toggle`, `remove`
    or `press`. A held or composing press sends and closes nothing; a send that cannot run says why in the line until the
    next key. Esc gives the focus back to what opened the form.
  Holding ⌥ on a Mac, never on a paired phone, puts a keycap on the first 4 tabs, block heads, `NavRow` link rows
  (`data-key-row`) and the buttons of the hero and `PageHead` (`data-key-acts`), none on a tab that shows its own. ⌥ with a digit opens that page; with a
  letter it focuses the target and folds or unfolds the block, follows the row or presses the button; ⌥⇧ with a block's
  letter follows its open link, unfolding a block without one. A held key acts once. The keys follow navigation and
  scroll, and are silent in a text field and under an overlay.
- ⇧Esc in Bridge goes to the root in one press: from a desk, columns or a page without a desk it opens the section's
  desk (a pinned sub-page Patrol's) with the list column's frame selected, closing Health, Banter, a widened record and
  unchanged forms, clearing the find text and showing `now`; the view and the picked row stay. It ends a walk and works
  from a text field. A menu or dialog takes it as Esc, a hero's panel does not. The footer shows `⇧esc top` below the
  root.
- While a field with unsent text is shown (`data-unsent`), page digits (under a dialog too), Enter on a link to another
  page, palette destinations, the walk's `y`, ⇧Y and Esc, Esc to the desk or a pin, ⇧Esc (under a dialog too), and `g`
  to the plan stay on the page and say `Unsent text: send or cancel it first`. Mouse clicks leave as usual.
- The walk goes through everything Your move counts, in its order, past the last item round to the first. In Bridge `y`
  opens the next item with its question open, Shift+Y the previous one, and Esc goes back to the page, row and scroll
  where the first `y` was pressed, with the question's menu open too, an armed item of it included; another menu or a
  dialog closes first, and a desk key waiting for its second press is dropped first. A page the user opens himself
  ends the walk, and the next `y` goes on after its last item. An item that leaves Your move
  within a minute of the user's press opens the next one by itself; with unsent words in the focused field or a menu
  or dialog open the page stays. An item left unanswered keeps its place. During a walk a desk hands no pick over by
  itself. `y` works with a question's menu open and is no letter of its items; it is silent in a text field and under
  any other overlay.
- The right end of the footer in Bridge always shows the count, `✋ 44`, in a walk the place, `✋ 2 of 44`,
  with `⇧Y` and `y`; a click on it is `y`.
- Lookout and a paired phone show the walk as a row on the page of an item that waits: at the bottom edge under the
  page, on a paired phone above its chats row and header, at one height on every stop and covering none of the page.
  Before a walk it holds the count and Next, in a walk the place, back to start, previous and Next, each button 44px
  high. A step scrolls the page to the open question, a tall one from its top.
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
- The shell's width alone picks the layout: below 390 the robot screen replaces the interface, its target 390; from 390
  to 1279 Lookout fills the width; from 1280 Bridge. The robot screen reads at any width below its
  threshold: its meter and text stretch and wrap. A paired phone is Lookout at every width, sideways too, and gets no
  robot screen and no ⤢; its header is the bottom bar over the home indicator, the active underline on its top
  edge, icons and controls on one line; the page clears the status bar, the merged control's menu opens upward and toasts show at the top. Over its page
  stands the passkey block while it has none; the Face ID window's line and Forget this device stand on the remote
  feature page. A button whose action the phone may not send is inert, its reason as the title: the Mac's for phone access, else the
  passkey; one that only opens or closes a part of the page stays active.
- Right above the bottom header a paired phone has one `● N chats · Remote Control` row that opens and closes the list
  of running chats with Remote Control: title, state, Claude profile, name (`pick <name>` until its claude.ai/code id is
  known) and `Открыть в Claude`. The list scrolls only when it does not fit above the bar; no block without a chat.
- On a paired phone a one-finger pull down from the top of the page, with nothing under the finger scrolled, no
  text field and no widget of Pins in edit mode, reloads it; while patrol is lost or the phone offline it only reopens the stream. A badge at the top says
  `Pull to reload`, past the threshold `Release to reload`, or the same with `reconnect`. A page older than patrol is
  covered by the robot screen `patrol was updated` with Update, and patrol not answering by `No connection to patrol`
  with Retry, a few seconds after the link is lost, also after the app is shown again; both take the pull. The Mac keeps
  the `older than patrol` line and its down screen in the page. A cold
  start without patrol shows the service worker's `No connection to patrol` with a Retry link and no pull.
- The page column is capped at `max-w-page` (108rem) in Bridge, only its margins growing past it, and fills the width in
  Lookout; a view adds no width of its own. `?bridge` sets no layout: it marks only the tab the switch opens.
- Bridge shows navigation and Your move in its header, `⌘K commands` in its footer, and on every page the hero Lookout draws, its band holding
  the page's head; it lays Lookout's blocks out flat (`bridge-blocks` in `docs/ui/design.md`), never repeating one.
- The switch to Bridge closes the Dock and opens the route in the Bridge tab of patrol's workspace beside `app`; back
  to Lookout the Dock opens on that route and the Bridge tab closes, the next switch opening it again. Only the route
  passes. A session's terminal opened from Bridge shows in its own workspace at full width; Bridge stays in patrol's
  workspace with its route and selection, and the sidebar does not switch to Lookout.
- A New form opens in the panel hero, under its title line and before the stepper.
- A main page in Bridge draws its desk under the hero (`docs/ui/pages/patrol.md`, `tasks.md`, `issues.md`,
  `reviews.md`), filling the window there. Its list column is 34rem up to a 1488px page, then grows to 42rem before the
  record takes the rest.
- While a page in Bridge loads, before the stream opens too, a desk-shaped skeleton fills it, under the hero stand-in on a
  page with a hero.
- Critters and an agent, a feature and its jobs in Bridge are columns under Patrol's hero, a task and its parts under the
  Tasks hero, an issue under the Issues hero, a review under the Reviews hero, in the desk's place (`Columns`,
  `docs/ui/pages/critters.md`, `patrol.md`, `tasks.md`, `issues.md`, `reviews.md`): the hero stays drawn between the desk and any depth, and the header stands in it, with no
  crumbs. They take their keys first, show the active column and answer every key, as a desk does. The footer names the column and what `⏎` and `esc` do in it, and
  leaves out a key that does nothing there; on a focused spine it names what `⏎` returns to. `?` lists them under
  Columns. ⌘K opens nothing over an open menu. The shown row stays selected while it is listed, however the list
  re-sorts. `esc` first drops a waiting second press or an armed button, then folds back a column `o` widened. The address holds the depth; in
  Lookout an address of a column opens the record's page, at the block that column shows.
- A block of a main page that has a page of its own opens it from one `OpenLink` icon at the right end of its head;
  Banter keeps the member page's ↗ and takes no second icon.
- Patrol's Garage, Engine, Runtime and Pins have no page of their own: a `Maximize` icon in the head, in Lookout even
  while the block is folded, draws the same block in full mode alone over the whole area, flat in Lookout, with no
  `PageHead` or crumbs below it, and a `Minimize` icon in its head goes back to Patrol. In Bridge Engine and Runtime
  have no page of their own: `#/patrol/engine` and `#/patrol/runtime` open the desk's half. Garage, Pins, Instructions,
  a feature's record, a Runtime part and a record of Tasks, Issues or Reviews widen in place instead: the desk's list shrinks to a 2rem strip and the record
  takes the rest, under 200ms and with no motion under reduced motion; `o` and Esc fold it, Back too on the three with
  an address, and the next Esc goes to the list.
- One component draws a card in two modes: `compact` among a page's blocks and `full` on its page (span 12, every item, no fold,
  no icon or foot link). A card's own page opens with `PageHead` and fetches the card's own board keys (`FullCard`,
  `/patrol/api/card/NAME`), showing a `Skeleton` until the first answer, fetching again when a key it holds moves on
  the live board and keeping the last answer when a reload fails. A page that reads its own source (MR events,
  deliveries) shows the `Skeleton` itself.
- Bridge shows offline and stale as a page status bar above the page, over a hero that holds the header, on a 10% tint of its tone: the state word leads
  at `font-medium` in its tone, and the reason follows in body text.
