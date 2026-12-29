Owner: designer; loads when a step works on a page it names.

# Pins and widgets

- Patrol's Pins block holds the pages the user pinned. In Lookout Place `Top` (the default) puts it under the hero and above Garage, `Bottom`
  after the last row of Patrol; on Bridge's desk Garage is always first, and Pages follow it (`Top`) or stand last (`Bottom`). `Static` always shows every pin; `Folds` makes the PINS head fold and unfold the whole block on click, like Activity, the head fixed while editing. The block is a grid of
  square cells, 6 columns in the panel and in the expanded block: the cell is a sixth of the grid width, at most 64px (reached at 430px), so Bridge draws it as a 430px phone does;
  a widget is 1–4 columns by 1–2 rows (`cols x rows`, as a scene's Size; the largest 4x2). A 1x1 widget draws its icon (a member
  its face) with no title, the name in its Peek and the link's `aria-label`; only an own pin's count or mark has its name under
  it, one muted line cut with an ellipsis. A member 2x2 stacks its face above the name, which
  shows whole. The header buttons take their own room: the title ends with an ellipsis before them. On one or two columns the header holds only the `⋯` menu, refresh and the actions inside it; three columns draw one button, four two. The card is flat `rounded-xl`.
  Sizes by kind: a widget offers a size only where it draws more than at the next smaller one, counting facts, action buttons and a
  member's whole critter. Member and feature draw from 1x1, 2x1, 2x2; list page and record from 2x1, 4x1; accounts from 2x1, 4x1,
  4x2. The `app` feature, with a name and a state word only, is 1x1 and 2x1; a page or record without actions is 2x1 only, 4x1 only
  with actions. A pin stored at a size its widget no longer offers draws at the largest offered one. The `user` member is 1x1
  and 1x2. A member is its head with the nick, then `working · KEY` and `role · section`, the whole critter at
  2x2. A feature is its icon, name, state word in its tone, then its what and a dot per check and job. A list page is its icon,
  title and chips line; a record is its mono ref, title and state (the `RecordLink` look). The account widget has two
  faces. On a sub-feature `claude/NAME` it is that profile alone, named `NAME` on its face: its `live`/`not live` and
  `ready`/`not ready` words, each green when up and red when not, `resets T` when rejected, a meter
  per limit, the threshold and held steps, and a sub line naming the reset's window and the account it is logged into now
  (`5h resets 02:39:59 · account 3f2a9c1e`); the icon and the widget are red when not live, else take the account
  state's tone. Its Peek starts with `feature claude/NAME` (the summary's with `feature claude`), has no `Account pin`
  line and ends with the usage's age (`seen 2m ago`), shown only there. A limit
  window reads `5h`, `7d`, `Fable 7d`, `Opus 7d`, `Sonnet 7d` in that order (an unknown name as it comes, the raw name in
  its title), in the pin, the usage panel and a feature page's Holds. The pin never draws `Fable 7d` on its face: at
  every size it is only in the Peek, a bar with its percent. At 2x1 it is two large whole rings, `5h` and
  `7d` (the other windows in the Peek), in one group with an even gap, its percent inside in its tone and its label beside
  it, in the first row with the `⋯` menu, centred over the caption when there is none; under them a small caption, the gauge icon and the profile name,
  with only the worst red word right after it when something is down (`not live`, else `not ready`): the word is cut
  first, the name with an ellipsis only where it still does not fit. At 4x1 it is one line: the live and ready words, a percent per window. At 4x2 it is the
  words' line and the bars, the bars' label column wide enough for `Sonnet 7d` whole. On `claude` it is the summary, named `claude`:
  per profile its live (`limit-NAME`: `live`, `not live`) and its ready (`usage-NAME`: `ready`, `not ready`), each in its
  tone, then the `claude` check with the version it reports; the icon and the widget take the worst tone.
  At 2x1 it is a dot in the profile's worst tone with its initial, for each profile, and the version; at 4x1 the profile's name
  and a pair of dots, live then ready, for each; at 4x2 a row per profile (`work not live · ready`), then the caption
  `claude 2.1.4`. Whatever does not fit sits in the Peek, whole.
  The empty block reads `Nothing pinned yet. Pin a widget from a feature or member page.`
- A widget with less room than its content draws what fits; the rest is a `Peek` on the widget itself (hover after 300ms, focus),
  with the rest whole (a description wraps, never cut) and what the pin is (`Feature pin`; an account pin names its feature instead). There is no `+N` and no `Pinned from`
  line: a click on the widget opens the pinned page. Its link has no `title` tip beside the card; a widget without a card keeps
  it. The Peek is drawn in a portal, so no panel, Section or scroll box clips it on
  the bottom row or the right column; it opens below the widget and flips above when there is no room, and closes on Esc, resize,
  scroll and when the widget moves. A widget whose content fits has no Peek, and neither has one in edit mode. No fact lives only in the Peek (see
  design.md Pages): every fact is also on the pinned page.
- Every pin, built in or of a local feature, is composed in Go from `patrol/sdk`: a `PinBody` of a head, its parts with the
  most important first, buttons and a tone. A feature ships no CSS and no UI code. The page draws the parts that fit a size
  under the head, one at two or more columns by one row, two and four at two rows; the Peek holds the rest. The parts:
  - `PinLine` and `PinText`: a line of words, each in its tone; a `Clock` or `Age` epoch is written as a time or an age.
  - `PinCount`, `PinDone` and `PinFail`: a number, a check or a fail mark with text after it. At 1x1 it stands in the
    icon's place over the pin's name, its text in the Peek and the link's `aria-label`.
  - `PinDots`, `PinMeter`, `PinRings`: dots with or without text, a bar with its percent, rings; rings at 2x1 turn the head into a
    caption under them.
  - `PinCritter` stands in the icon's place and `PinRecordLink` in the title's.
  - `On` keeps a part to some sizes, `InPeek` off the face, `Muted` in the faintest colour.
- A feature declares its own pins in `Module.Pins`: a widget name, its sizes, the `Jobs` and `Commands` that become buttons
  without arguments, and the `Build` of the body. `Build` reads memory or the database and never waits; an error draws the
  fail mark with its first line and a problem in Garage. When what it reads changed, the feature calls `sdk.PushPins` and every
  open page redraws. `app/sdk/example_pin_test.go` is a whole feature with two pins and a button.
- A command with a required field goes on a button of the body, a `PinButton`: a page command of the feature, its `Args` by the command's declared fields, a label and an
  optional confirm. It draws where buttons fit and is always in `⋯`. A button that may not run is inert: the feature is
  off, `allow` lacks a capability the command needs, the command refuses the arguments, or a phone may not run it. The reason
  is its tip and stands in `⋯` and the Peek; where the button draws, it takes the place of the pin's first line, which moves to
  the Peek.
- In a Pins section the default `feature` pin comes first, the own ones after it in their order; a feature without own pins offers the
  default alone. An own pin's Peek starts with `feature NAME` and has no kind line. An own pin whose feature is off, left out or
  no longer declares it is broken: no block draws it, Garage lists it.
- A feature page and a member page list their widgets in a Pins section: each at the page's own size and order, with its name
  under it, then a strip of `size ▾` and a Pin icon button (tip `Pin to Patrol`), no trash and no unpin. A widget already on Patrol has
  the icon disabled with the tip `Already in Patrol`. A click pins that widget at the size picked; a feature may have several pins, one per widget.
  The size and order of the Patrol pin are the Patrol block's own.
- Patrol in Lookout always draws the Pins block, with the Instructions and Critters rows and no Pins nav row. The grid is never cut by rows. A `Maximize` icon after the pencil opens the block alone at
  `#/patrol/pins` (6 square columns, every pin), in Lookout and on the phone. While the pins load, the block is a
  skeleton of one fixed height, so the page below does not jump.
- In Bridge Patrol's desk draws every pin (`DeskPins`) right of its Pins row: square cells of at most 80px that fill the
  width, four at least. Each widget has a `⋯`, one without actions too: Open its page, the widget's actions, its next
  size, Move up and down, Unpin with a confirm, then Place and Fold. The arrows go to the nearest widget, the focused
  one ringed, its Peek open; Enter opens its page, Space opens the same items. The `⋯` shows only under the mouse,
  keyboard focus or its open menu, always where nothing hovers, and keeps room only beside a widget's buttons. After a
  move the widget keeps the focus, after Unpin the one in its place takes it. There is no drag and no pencil there.
  Esc on the first level of a page opened from a pin returns to that pin, Pins widened again if it was; deeper it goes
  one column back.
  In Bridge `#/patrol/pins` is that desk with Pins widened: the list is a 2rem strip, the same widgets take the rest,
  and the focus is on the last focused widget, else the first. `o` widens and folds back, Esc, Back and a click on the
  strip fold; the focused widget stays focused. Picking another row or view, a new find text or no pins left folds too.
- A widget is pinned from the Pins section of a feature or member page, never from the page menu `⋯`, which has no pin
  item. A pin is taken off in Patrol's Pins block, by a widget's `⋯` or in edit mode, and on Patrol's desk. Only features, members and their widgets and pages are pinned:
  a record (delivery, subscription, event, issue, task, review) is temporary and `pin` refuses its route; a record pin
  made earlier stays on the board and unpins with its widget's Unpin.
- Edit mode opens with the pencil in the block's head and ends with `Done` or Esc. The widgets stay on the grid at 430px;
  a click selects one (ringed). Under the head sit `Place: Top | Bottom` and `Fold: Folds | Static`; under the grid, the
  selected widget's bar: its size picker (the sizes of its kind, the current one marked; inert `One size` on a widget
  with one) and the trash. A widget moves by its grip (drag; the page still scrolls). In Bridge an arrow selects the
  nearest widget and with ⇧ moves the selected one to its place, as the bar says. No ▲▼ and no `S|L`. The trash is a confirm: the first click arms it in `fail`, the
  second removes the pin.
- A pin whose page cannot load is one line in Garage, `Pin · LABEL: can't load`, with `Unpin`; the block itself keeps the pin.
- The `machine` temperature pin, titled `CPU`, offers 1x1 (the degrees of the hottest CPU sensor), 2x1 (`67°C`)
  and 4x2 (also a bar `of 95°C`, the sensors' average on its own line, none when only the average is read and the degrees
  are it, the fans' rpm, none without fans, and the system power). It is `work` from 10° under `machine_temp_stop` and
  `fail` above it. With no sample younger than 3 minutes it says `no reading`, its icon idle, with no temperature.
- A feature pin is also a sidebar entry, added on the feature page's Sidebar tab: the body's tone, the head's title (else
  the pin's name) and, at the right, the first count, mark or line that is not `InPeek`, a line cut to 20 characters.
  `PinBody.Sidebar` sets its own `Text` in the title's place and `Sub` as a second line; a count or mark stays, a line is
  dropped. A pin with no count, mark, line or `Sidebar` words is not offered.
- An added entry is a pin on page `sidebar`, in no Pins block. A broken one, or one with nothing to show now, leaves the
  sidebar and stays on the Sidebar tab with its reason, where its switch removes it.
