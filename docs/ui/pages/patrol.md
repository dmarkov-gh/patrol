Owner: designer; loads when a step works on a page it names.

# Patrol, Engine and feature page

- Settings in Bridge is a row of the desk's Pages: the address `app/settings`, the hero's button and the palette open the
  desk on it, by the word Config too; `app/config` and `#/patrol/config` lead to the same place. It holds every setting
  by feature.
  - On the right the features with the counts of their settings (`1 waits for reload 2 set · 24`), in its head how many
    features there are, how many keys wait for reload and how many features you turned off (`N off`).
  - Enter opens the columns `#/patrol/settings[/FEATURE]`: the features under a search, then the settings of the picked
    one: Switches (what the feature declares, with the feature's own switch; the theme at `page`), Links (Review rules,
    Paired devices), Granted capabilities, `config.yml · N keys`, Profiles by session (at `claude`). `esc` goes back the
    same way.
  - A row is a line of cells: the name over what it does, the value over its default, then three signs: `set` or `by
    default`; `instantly` or `after reload`; `config.yml`, `patrol.db`, the `.run/` file or `browser`, for a key with no
    form `edit config.yml`. No value reads `empty`. A key changed in the file and not yet in effect shows the file's value,
    `in effect: …` before its default and `waits for reload`, and changes again as any other.
  - Every number, duration and yes/no of the features' own keys, but for `security` and `remote`, has a form; a yes/no is
    a switch. What else the file sets shows as YAML with its line numbers, `as in the file` where it stands in the entry
    it is, in place of the rows it holds; past 8 lines it is folded. A secret reads `<redacted>`; a section with one, or
    with an anchor, shows without its comments and with the first line's number alone.
  - A feature with 20 keys or more folds each entry of two keys or more (`jobs.sweep`, a list's item) with its counts.
  - Arrows only move. Enter changes a switch: the next value of a choice, the other state of two; Space lists the
    values, the current one checked. Turn off, a remote entry on and a higher deputy level ask under the row for a second
    Enter, which another row or `esc` drops; an entry shows its warning, that of its own page. A switch that cannot
    change says why.
  - Enter or `e` on a key with a form opens its field in the row, `⏎` there saves, or flips its switch, and `x`, pressed
    twice, takes the key back to its default by removing it from the file. On any other key they say that only the file
    changes it; Enter unfolds a long YAML. A key whose 0 has a meaning takes 0, a duration's written `0s`, and reads
    `0 — <meaning>`.
  - `g`, here and on the desk's row, leaves only what is set, in the features, their counts and the rows, a choice shared
    with Lookout. `/` finds a switch or a key of any feature by its name or description and lists what it found by feature,
    nothing folded. `o` widens the settings over the list.
  - An anchor (`#config-SECTION-KEY`) opens the feature with that key, unfolded and flashed, whatever `g` leaves, and
    stays in the URL so that a reload shows it again; one of a section that is gone finds the only key of that name.
- Settings in Lookout and on a phone is a page of its own (`app/settings`): the search, `All` or `Set only` and the
  features with their counts; a feature opens at `#config-FEATURE-`, its rows stacked, with the crumb back. A paired phone
  has no text size. A picked segment is filled, never solid; an armed switch shows its warning and `Confirm`. A key's
  pencil opens the same field under it, with Save and Back to default; a yes/no has Back to default under its switch.
- Save stays busy until the page shows the new value from the file. A refusal reads the file again: the reason shows with
  the value the file holds now, and a key patrol cannot write comes with the line to write by hand.
- Patrol has no pause: going offline holds the network jobs, by an unreachable site.
- The desk (`PatrolDesk`), Patrol's main page in Bridge under the whole hero, is the shared desk with rows, a record and
  acts of its own.
  - Left, three views: `home` (Garage; Pages, the rows Pins, Instructions, Critters, Settings and Plans, second or
    last by the pins' Place, each row with its total as a bare number, words only for what needs a note (`waiting`,
    `over`, `waits`, `off`), and no icon; Notices; its count is only what needs attention, the notices and the Garage rows not fine, in the most
    senior tone, and no number without any), `engine` and `activity` (Deliveries and Subscriptions with their
    counts, Events and Calls by name alone).
    `engine` is two halves switched on the line under the tabs or by `e`, only while it is selected: engine (the
    features) and runtime (Runtime's parts). The half is kept, each half has its own pick, and the tab's count is
    the features not ready, asleep and turned-off ones apart, in the `fail` tone, none when all are ready.
    Runtime stands in three groups of rows, each with one number: `Server · up N` (Overview, Database, Jobs,
    Goroutines), `Page` (All tabs, This tab) and `History` (Last day, Captures). A History row has no number until it
    was picked and its data read. Runtime is polled only on its rows, the day and the captures read only on their own.
    The features stand in two groups, both in the cards' order: `Not ready` (the counted ones) on top, each row with what
    holds it, else its state word, and how long; then `Features`, where a ready one has no state word and an asleep or
    turned-off one has it. The find text matches a feature by name, what it does, state word, lead and expert.
    `g` (the first group's head, the footer) puts the scheme of the cascade in the list's place, headed `g list`; its
    nodes are the desk's rows, those the find text dims are not, arrows go to the nearest node on their side and `j`/`k`
    keep the list's order, and the choice is the `features:mode` Lookout keeps.
    Loaded with no pins, Pages has no Pins row. It first opens on the first listed row; a return opens on the row picked
    before. The find text finds the Pins row by the label of a pin too, the Settings row by a feature, a setting's
    name or description, or the word config.
  - Right, the picked row: its state and age, its first two actions, a cause's three, as buttons with the rest in `⋯`
    and its body: a cause's why, fix and verdict; a Runtime row's own part alone.
  - A row of `activity` draws its page's whole list on the right (`pages/bus.md`, `pages/events.md`), the page's filters
    and Widen on one line over it, its counts on the left row alone. A list is read in portions, only while its row is
    picked.
    - Enter goes to the first entry, `↑` from it to the filters, `↓` from a filter back to the
      entries; Enter or a click on an entry opens its record as a column on the right, the list narrowed to short rows.
      `esc` closes the record onto its entry, then goes to the left row. A link in a record leads to its page.
    - `o` widens the list over the rows; `o`, `esc`, another pick or new find text folds it. In the entries of Events and
      Calls `/` focuses the list's own field, elsewhere the desk's find. `x`, on its second press, cancels the delivery
      or the subscription with the focus, else that of the open record.
    - The addresses of the four lists, a member or a filter in them included, and those of their records, open the desk
      on that row, a record's with its column; leaving the row gives `#/patrol`.
    - An MR record's address opens the Events row with the record as a column, which takes the focus; `esc` closes it
      onto the list, then goes to the left row.
  - A Runtime row's head has its number and Widen. Overview is goroutines, heap, alloc rate and GC CPU; Database the
    pools, writer holds and queries by caller; Jobs what runs now and the features; Goroutines them by function; All
    tabs the changes and builds, streams and the worst build; This tab its commits, sections, components and storage;
    Last day the sparklines. `o` widens the part over the list with every list whole and no `Show more`; `o`, `esc`,
    another pick or new find text folds it.
  - Captures lists the captures, none open. Enter on the row steps into the list, Enter or a click on a capture opens it
    as a column to the right (reason and time, pools, goroutine groups), and `esc` closes it back onto the same
    capture.
  - A feature's row: in the head its state, role and age with Run check for a failing check; in the body the first
    column of the feature (below), its rows linking to their columns. `x` presses its Turn off (twice) or Turn on, `p`
    its Update. Enter opens the columns, and `esc` out of the first one lands on the row. `o` widens the record over the
    list, the description beside the jobs and rows, under the head's Fold back; `o`, `esc`, another pick or new find
    text folds it, and the address stays.
  - A row of Pages draws its content whole on the right, its counts and one button with its key in the record's head:
    every pin as a widget (`pages/pins.md`) with Widen or Fold back (`o`), the Instructions list with New instruction (`n`),
    widened with Fold back too, the
    Critters list or gallery with the other view (`g`), the features of Settings with `Set only` or `All settings`
    (`g`), the Plans list. On the Critters, the Settings
    and the Plans row Enter opens the columns (`docs/ui/pages/critters.md`, Settings above, Plans below), and `esc` out
    of them lands on the row.
  - `v` opens the feed in the body's place: the item's or task's events of a cause, else its feature's, or a feature's
    own; its first line names whose events they are. A closed feed is its head line alone. A row
    without one has no feed.
  - In the record Enter runs a cause's fix, else its rule, Mark seen, Dismiss or Ask; on a row of Pages it steps into the content, on
    a widget it opens the pin's page. On Instructions it picks the first instruction, the filters above it; Enter there
    edits it and never approves. The edit and New instruction forms, a repo note and a reject reason are levels for Esc
    (`shell.md`), and a typed draft reopens its form after leaving the page. `x` dismisses; `a` opens the mechanic's launch with Start in focus; `s` marks all
    of Garage seen in `home`. With Pins picked `x`, on its second press, unpins the focused widget, `s` takes its
    next size and `⇧↑` `⇧↓` move it, over its menu too; without one `s` and `x` only say to pick a widget. `o` on a row
    of Garage, on Instructions and on Pins widens the record over the list and folds it back, as the group's head and the
    footer name it, and Esc folds before it goes to the list.
  - The widened Garage is one record of every cause and error with the buttons of each, in its head the count, Mark all
    seen and Fold back, and no feed. The focus starts on the picked cause; the row with the focus is the picked one, so `x`,
    `a` and Space act on it and folding back leaves it selected. A row that leaves hands the focus to the next one. With
    no row left it folds. The widened Instructions start on the line that had the focus last, else the first.
  - The addresses `#/patrol/garage`, `#/patrol/pins` and Instructions' own open the desk with that record widened; an
    anchor of a row focuses and flashes it.
  - `t` opens the terminal of a session on the cause's item.
  - `:` holds Mark all seen, the pins' Place and Fold, the hero's actions, and `Open Garage in full` and
    `Open Pins in full`, which widen them.
  - `#/patrol/engine` opens the desk on the engine half, `#/patrol/runtime` on the runtime half's first row.
  - A link to a cause or a block picks its row and flashes it, Engine's and `patrol-problems` the first row of the
    engine half, Runtime's on the runtime half; one to a devkube goes to the `kind` feature's columns, one to the crew
    to the hero.
- Plans (`#/patrol/plans`, `/AGENT/SLUG` one plan) is every agent's open plans, the longest without progress on top, the
  postponed and the closed ones behind fold buttons with the group's icon; a narrow list parts its plans with a band. A
  postponed plan's row and head say what it starts on, or that no start condition is set. A row is the owner's critter, the slug, the goal, closed of total, the item
  the plan stands at with its wait, and the time without progress; only a wait for the user is in the `you` tone, and it
  links the ask itself. Lookout and the phone draw the list, then one plan on its own page.
  - Bridge draws columns: the plans (30rem), the picked plan's items (36rem), the picked item. A plan opens on the item it
    stands at. On an item Enter opens its ask, else its issue, and says so of one not filed yet; its issue is also a link and `Open issue` in Space.
- Patrol: crew in the hero, top level only; `Notices N`, the alerts without another place, each in full, Dismiss only
  with an id, shown while there are any; the Garage of root causes with the fix of each, shown while there are
  any, 6 rows then `Show more N` for all the rest (the expanded Garage draws all), its head the most senior group in its
  tone and `+N` for the other rows not fine (`N fine` with only fine rows), every group in the tip; Engine; Runtime, which Engine does not hold: its own section under Engine, of
  two parts with `up N` in its head, Server (tiles and pools) over Page · all tabs
  (changes/min, last build, the last hour's worst) beside Page · this tab (commits/min; under it when narrow), and its own page with the whole reading left, ending in Page · all tabs with the streams and the worst
  build's sections and Page · this tab with commits/min, the section rows Issues, Tasks, Reviews, Patrol and Shell
  (commits and components per commit over the last hour), the top components of the last commits and a Storage line
  (this tab: unsent presses; this browser: drafts and their size), numbers and component names only, and the last 24
  hours and captures right (one column when narrow); one Activity block: three link lines, `Deliveries · 3 stuck · 12 open · 2 in work`, `Subscriptions · 2 failed · 9 open`
  (a zero count left out) and `Events` (its label only), to the pages of bus and events, with no tabs; the
  block's head reads `M in work`, then `K stuck` in the fail tone while K deliveries are stuck. Activity has no page of
  its own and no open icon; under it stand the lines `Instructions` (total, waiting, over limit), `Critters` (`N roles`) and `Plans` (`N open · N wait for you`). A job shows its label (`Items`,
  `Missed turns`, `Deployed`, `GitLab · Reviews`), the `refresh` argument being its id; a list row carries what it does as meta under the title, short fragments (at
  least two on a job, none wrapping), each kept whole on its line. A tile's and a wide chip's tip reads the head
  `label · every X · age`, a blank line and one fragment per line; the tile adds a blank line and `Refresh LABEL`, and a
  failing job its error line before it. A tip holds no bare date and never says where a click goes.
- The remote feature's Tailnet block, whose head reads on, failed or off:
  - On top its open pairing: «Scan with the phone», the QR (dark on white in both themes) with «Works once · expires
    in …» and Cancel to its right, shown only in the tab whose Pair phone opened it, or «A phone asks to pair» (login ·
    address · expires in …, the code field, Approve, Cancel and the hint to cancel when the phone shows no code; never
    the code itself).
  - With a host set, Entry with Turn on, whose first click shows in the `you` tone that the page opens to the tailnet
    through `tailscale serve`, or Turn off, which asks nothing. Under it the state: off, on or failed with why, off naming a stopped
    Tailscale after the entry turned itself off or a Turn on while it is stopped; while serve's
    verdict is not ok, an entry that runs points to the Serve row in the `fail` tone. It adds the address `https://HOST`.
  - «Open on the phone»: the QR of `https://HOST/patrol`, the address as a link with copy, that it does not pair and
    how to add it to the home screen (in Safari, Share, then Add to Home Screen),
    while the entry runs, a tailnet phone is paired and not expired and no pairing is open. A paired phone opens the
    same page as the Mac's panel, from this block's link and from the LAN block's.
  - «Devices N» with Pair phone on its right while the listener runs and no pairing is open on either block, the tailnet
    phones only (login, then kind, `passkey` on a phone that has one, node, name and last seen as meta, each
    with Forget behind a confirm; one past its life or idle time reads `expired` first in its meta, in either block) or
    «No paired devices.». A phone with notifications on and not expired has Send a test before Forget; its last failed
    send reads under its meta in the `fail` tone until one succeeds.

  Then, with no host, how to set one; Listener, Serve and the serve commands. The
  phone's pair page, top left at the 430px width: «Pair this phone», a line, then the large code under «Type this code
  on your computer» and the wait, or that the link no longer works, with the block it pairs from, Tailnet or LAN. On a
  paired phone only, the feature page has the block «This phone» above Cascade and the tabs: «Paired as login», on the
  LAN «Paired over LAN», the Face ID window's line and Forget this device. On the tailnet entry the notifications stand
  above them: «Notifications are off» with Turn on
  notifications, then «Notifications are on» with Send a test, a refusal under the button in the `fail` tone; a phone
  without Web Push reads that it needs iOS 18.4 and patrol on the home screen, with no button. The pair page a tapped
  notification opens draws nothing and opens `/patrol` once. A push goes to the phone for the rows that have waited a
  minute for an answer, one for all of them, and once a day before the pairing ends; none goes while the user moved on a
  visible page in the last 2 minutes. A push about issue or tasks questions follows the previous one of that type no
  sooner than 30 minutes, about review questions no sooner than 10; other questions count as issue ones; what gathered
  meanwhile and is still open goes in one push. An issue question gets no push and no badge count while the deputy has
  it, at most 30 minutes from the question; once it is the user's, it goes as any other. A push is in English and says where, who and what is asked, several rows grouped under
  their count. A tap lands on the oldest row, or opens Your move when it is gone. While the phone has no passkey, «No
  passkey on this phone» stands under its header with Add passkey, or past 10 minutes from the pairing with the text to
  Forget this device in the This phone block of the remote feature and pair again.
- The remote feature's LAN block, in its own tab after Tailnet and the same whatever the tailnet entry does: with no
  certificate, Make certificate and the Bonjour name it is for. With one, first the LAN entry:
  - On top its open pairing, as in the Tailnet block; a claim shows `LAN`, the phone's browser and address.
  - Entry with Turn on, whose first click shows in the `you` tone that the port opens to everyone on the home network on
    the user's responsibility, or Turn off, which asks nothing. Under it the state: off, on, closed or failed, the last
    two with why; an entry that runs adds its address. The section's head reads that word.
  - «Open on the phone», as in the Tailnet block, with the LAN address, while the entry runs, a LAN phone is paired and not expired and no
    pairing is open.
  - «Devices N» with the LAN phones; Pair phone stands there only while the entry runs and no pairing is open.

  Then Name and Ends (in the `you` tone while it ends soon, with what to do), the
  iPhone's three setup steps and the phone check, two columns at wide, then Remove certificate, whose confirm reminds
  to delete the profile from the phone. An open check shows its QR with the time left, the origin and Stop, only in the
  tab that opened it; below stand its four steps, a failed one with its error. While the entry is on, Check the phone is
  inert and says they share the port. After a rename «This Mac was renamed» comes first; Turn off, the LAN phones, Name,
  Ends and Remove certificate stay, the setup and the check go.
- The remote feature's Desktop block, in its own tab after LAN, whose head counts the admitted desktop browsers: each
  with Forget behind a confirm, or «No paired devices.»; no entry switch and no Pair phone.
- Engine, in the panel and in the compact wide card, is a status block (the problem lines in two columns, `N word` in
  its tone and the linked names mute, joined ` · `; else `All features ready`;
  asleep and turned-off features and their failing jobs are in no line, their state shows on the tiles and in `engine`),
  a search by name and at most 4 feature tiles (`app` and `page`, then the not ready, then the rest), each with its
  state word and a link to its page, then `See all +N` to the expanded Engine.
- Lookout's expanded Engine (`#/patrol/engine`) is the same block with a Cards/Scheme toggle in its head, a search over both
  (the scheme dims the nodes that do not match, `shown/all` shows only under a query) and every feature; it has no
  problem lines, Checks or Jobs, which the feature pages hold. There is no Features page.
- Engine's features are a card per feature, `app` and `page` first, then the off ones, or a scheme of the cascade (one
  row per depth, ordered against crossings, over the links of the transitive reduction of `needs`, the full list on the
  feature page), switched by one persisted `features:mode`. The scheme's links and states:
  - The board under the scheme is a square-cornered silicon wafer: 14px dies, 56px exposure fields, an edge ring, a
    notch at the bottom centre in the colour of the surface below, and a faint sheen.
  - No view draws a need link at rest.
  - Hover and focus on a node draw its whole chain up to the roots and its whole chain down to the last dependant, dim
    the nodes outside both and fill the readout line over the board with its text.
  - The readout line over the board has a constant height, so the board never jumps: the hovered or focused node's
    name, class and role, state word with why, what, lead and expert; at rest the problems summary (how many features
    are not ready and why, else `All features ready`). A node has no `Peek` and no `title`.
  - Rows are apart by one 28px gap whatever the links: its one lane runs through the middle, 14px (one die of
    `.scheme-board`) from the chips above and below, also under the last row. A corridor runs 14px outside the outer
    chips and inside the board; runs of different links may coincide, the lit chain tells them apart.
  - An up link takes the tone of its source: done when ready, fail when not, idle and dotted when asleep. A down link is
    the accent. Every link is 2px, only an asleep up link dotted; down links paint first, red up links on top.
  - A feature's parent is its `parent` field, else the name before the slash of `parent/NAME`. A parent and its whole
    tree stand in one row, below every need of any member, in one group; a nested tree stays inside its parent's. Each
    parent has a frame round its tree (the nested frame inside the outer one); hovering or focusing the parent or any
    sub-feature lights the frame. A tree that does not fit one row has no frame: a faint line with an arrow runs from
    each parent to each sub-feature at rest, around the chips.
  - A need through a role carries the role's name on its line, an added need (`needs_added`) a `6 3` dash, apart from
    the asleep `1 3` dots; both stay in the reduction whatever the longer paths imply. They show when the chain does.
  - Held (live, not ready) and down (not live) differ in shape, not only colour: a pause mark and a cross in the
    bottom-right corner. A node with running work (`now`) has a second, pulsing dot in the top-left corner (under
    `motion-safe`), apart from the state dot. A feature waiting for a hand shows a hand mark inside the chip while it
    is not ready, a ready one none.
  - A feature neither ready nor asleep, a held one included, takes the fail tone.
  - A down `os` reads `locked`, `lid closed` or `not on console`, by the `unlocked` check's output, in its state word
    and live mark.
  - A feature the user turned off, and every feature that needs it, is idle, not failed: the asleep corner mark, a
    solid idle border and the word `turned off`; no `!`, no dashed border. Its feature page leads with `Turned off by
    you` and Turn on, a held one with `you turned off NAME`; a switchable feature has Turn off, whose confirm names the
    features it holds. Engine counts them in none of off, not live or not ready.
    A new feature, and every feature that needs it, looks the same with the word `new`: its page leads with `New · waits
    to be turned on` and Turn on, a held one with `NAME is new and waits to be turned on`. `N off` does not count it.
    The Sidebar tab of a feature with a sidebar block or rows starts with the `Show the NAME block` switch, off or on.
  - A root failure (the holder is one of the feature's own live or ready checks): a solid border and a solid `!` mark in
    the corner dot's place. A cascaded one (any other holder): a dashed border, the corner dot, a dimmed icon and the
    name at full opacity.

  The cards sit in an auto-fill grid with an 11rem minimum, so it
  follows the width of the panel or the wide view. A node draws its icon and name only (in the panel view the icon
  alone when the name is longer than ten characters); the state reads from the corner mark, the border and the tone of
  the icon and name. The class marks sit inside the chip, never as a ring outside the border: `app` and `page` a gold
  icon and a semibold gold name, `core` a white icon and a semibold name, `custom` an italic name. Every scheme chip
  has a thin inner lid frame, accent for `custom`, and its state marks sit inside the chip; a card carries the other
  marks. A lit node keeps its glow and pulse with no ring and no border change. There is no legend. A card holds the
  icon, the
  expert's critter and the lead's, the state word with its age and why, the live, ready and power marks, a dot per
  check and job and up to three team critters then `+N`. A card or node opens `#/patrol/feature/NAME`: the fixed blocks (marks and why, Mac for
  os above Cascade (lock and screen state, what waits for unlock, who keeps the Mac awake, one row a cause opening to its processes, the Awake mode and its For), Parent, Needs and Needed by, Sub-features, Holds, the one
  Pages row of a feature with a single page, a local feature's Status, Power for docker and kind, the only place the power panel is drawn; db has
  above Holds: Targets, a chip per target with its way and `N running`, the last status and age or `no queries`; Kept open,
  each access kept for a session with its session link, the time left and Close, one press (in Bridge `w` on its row); Running,
  each query with its session, task and call links and Stop, confirmed by a second press (in Bridge `s`); Queries, the
  last 5 then `Show more`, with `All in Calls`; a row opens the `db_query` record) and a
  `TabStrip` whose one picked tab holds the lists: Crew (the default), Checks (Live and Ready checks), Jobs, Pages (only
  with more than one page), Pins, Sidebar (the block switch, then the rows the feature offers the Features block, each
  drawn 240 points wide with a switch that adds or removes it at once), History, Targets (only for a feature that declares
  instruction targets: each with its card and a link to Instructions filtered to it), Events, Settings (the feature's rows of the Settings page, counted), then an inline page
  each (Disk, Cleanup and Tables at the store feature, Garage at errors, open and never folded); a feature lacking a list
  lacks its tab. The plugins feature has a first tab Plugins (a row per marketplace plugin with its profiles, clone
  version and the newer one when behind; empty before the first read). Only while a plugin is behind and the feature is
  not turned off, Update shows in its head and a line above the rows says what it runs and leaves alone. Sub-features (features whose `parent` is this one) are a block of
  rows, each with icon, name, live/ready word and holder, a click opening its page; Needed by leaves them out, and a sub-feature's Cascade
  starts with a Parent row. The pick is kept per feature
  (`feature:tab:NAME`) and a stored tab the feature lacks opens its first tab; a `#check-…`, `#job-…`, `#seat-…` or `#page-…` anchor opens its tab,
  scrolls to the row and flashes it. Each list shows its first 10 rows with `Show more M`; History and Events read the journal 10 rows a page with `Show more` and no count. Crew: every member of the feature once (lead, expert, then the roles of its items' route
  steps, its seat agents and the planner of the feature holding parts) with its critter, nick, its duties here beside the
  nick, wrapping under it (`leads its parts`, `codes its issues`, `3 jobs · deep every 7d`, `uses 4 commands`,
  `seat, no commands`), jobs and seat duties in the accent linking the Jobs or Access row, a blue `working · …` line or what in one line, then an actions row: the bordered icon actions (talk, deep pass,
  history, chat and sketch where they apply) and at its right, wrapping, the other features it works in as bare
  size-4 icons (a led one in the accent) with a `Peek` of name and roles; what runs now and the sessions of the last day follow as Now and Recent.
  A feature without members has a Crew tab, of Now and Recent alone, only once a session runs or ran for it; a running
  job alone adds none. A feature has an expert only if it has scripts or a deep pass: without one its card and node
  readout name none and its page says `Errors go to mechanic`, `mechanic` linking its page, local features included. A
  local feature has no crew: its member pages name it nowhere.
  Jobs (failing first, each row with a strip of its last 20 runs, a total `N/M ok` and a `Peek` of each run's time and exit, a bar opening the run's record; not height-capped so an open History is never clipped, each folding `History` with no count: its runs newest first, `Show more N` for the rest, each run one line whose `job_run N` `RecordLink` goes to the record route with a `Peek` of its status, exit, started, ended, took and error). Pages leads with the section page of a feature that has one, then holds one row per routed page it owns (icon, name, a line under it, a chevron; the UI kit row an `↗` that
  opens it apart from the panel); a page opens inside the feature with its own PageHead back to it. An inline page is the body of its own tab.

  The fixed blocks over a `TabStrip` are the feature's page in Lookout. In Bridge a feature is columns under Patrol's
  hero (`nested-columns` in `docs/ui/design.md`), its address holding the depth: `/tab/ID`, `/job/JOB` and
  `/job/JOB/RUN` after `#/patrol/feature/NAME`.
  - The feature (24rem): in its head the state, what it does, the marks, the switch with what it holds and why it is not
    ready; its rows are the jobs, failing first, then `Overview` (the fixed blocks) and every tab but Jobs.
  - A tab: its body as in Lookout; Settings has the rows and keys `⏎`, `e` and `x` of the Settings columns, and while it
    is open Turn off has no key.
  - A job: Refresh, owner, feature, period, the next run, what it does, the strip, why it fails and its output in the head; its rows
    are the finished runs, newest first, then `Show more N`, which reads the next ones on `⏎` and picks the first.
  - A run: state, times, error, output and the links to its `job_run` and agent run. A run that ended with an error and
    the exit 0 reads `error`. An addressed run past the read pages stands below them.
  - `r` refreshes the job, `x` turns the feature off on the second press, or on, `p` updates the plugin marketplaces,
    `o` widens the content column (a run, a tab) and folds it back, `z` folds the hero.
  - A `#job-…` anchor leads to the job, `#check-…`, `#seat-…` and `#page-…` to their tab, any other to `Overview`; one
    the feature lacks to the feature itself.
  - The Repositories feature's first row is `List`, above its jobs, at `/list`; Lookout and the phone keep the list
    and card pages.
  - The list (28rem): the search (`/`), the head chips, Sync (`s`) and Kind (`g`), then every repo as a row; no
    `Show more`. A repo the address names is listed past the filters.
  - The card, at `/list/GROUP/REPO`: name, sync state and Sync (`r`, also in the Space actions) over the page's blocks,
    drawn flat; `/` goes back to the list's search, `o` widens it, Esc goes to the list.
