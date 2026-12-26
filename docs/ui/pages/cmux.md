Owner: designer; loads when a step works on a page it names.

# cmux sidebar

The JS sidebar patrol draws in cmux (`cmux/patrol.js`), one row per page.

- Every row but patrol's, Chats and Workspaces is published: a feature gives its rows through `Module.Sidebar`, and one
  renderer draws them while patrol lives.
- A plain row has a dot in its tone (one of seven) and its text; its second line is `Sub`, then `Status` in the row's
  tone; at the right stand its marks (a number, a check or an ✕ with a number), then its words, a word and a status cut to
  20 characters; `Level` indents it. `Shape` draws three others: `leader`, `task` and `part`.
- A tap on such a row and each item of its menu do one thing: open a route, copy a text, open an http(s) URL or send
  `page ROUTE`, `show ROUTE`, `refresh`, a command of the row's own feature or one whose `SentBy` names the feature, as
  `intake` does the leaders' features. patrol drops a row or an item with another command, a control character or a
  command that may not run now; while a reload is queued or runs, no menu offers a command. An item has the icon of its
  action, or pause, play or terminal.
- The row is lit while the open page is its route or one of its `Lit` routes, or a page under one, the longest route
  winning; an `OnPage` row shows only then. A part is never lit: its page lights its task.
- `Workspace` binds a row to a cmux workspace: in mode `bell` the row shows the workspace's bell, in mode `row` it is the
  workspace's own `↳` row, which a tap selects and which goes with the workspace. Its `Stop` is the target whose stop the
  row marks, an hourglass, or ⊗ once overdue.
- A leader's row has its signs after the text, each with its count: held, asks, work, paused (intake off), queued. Its
  second line is only numbers: `#id` of its first stuck item, else of the first three that wait for the user. Its menu
  starts or stops the intake. At the right of Reviews stand `N new` and `N auto`.
- A feature's rows form a block, a feature without rows has none. A block that starts with a leader has no head and
  stands above Chats, its rows indented under the leader; any other stands under its feature's name. A leader whose
  intake is off or whose feature is not live stands alone; a not-live one's shows no asks, held or item numbers. A
  feature the user hid has no block, its leader row included; hidden tasks leave their chats' workspaces under Workspaces.
- A review is a plain row: the title cut to 40 characters, `!IID REPO` and the status, the menu Copy ID.
- The entries the user added from feature pages form one `Features` block after Chats and before the feature blocks, in
  the order added; with none there is no head. An entry is one or two lines: the dot, the title, at the right a count, a
  mark or a word, then an optional second line (`docs/ui/pages/pins.md`). A tap opens the feature's page. Hiding a
  feature's block leaves its entries.
- A page row, patrol's included, opens its page and switches no workspace; only the rows under patrol, a chat's and the
  Workspaces rows select one. In Bridge a page row opens its page in the Bridge tab and leaves the Dock closed, and the
  row of the page the Bridge tab shows stays lit. A row that opens a terminal selects its workspace and switches
  neither the sidebar to Lookout nor the Bridge tab's page.
- The patrol row has one button, always visible while patrol lives, whose icon says where a click leads. Neither page
  shown: `sidebar.right` tinted opens the Dock. Lookout: `macwindow` switches to Bridge on the page on screen. Bridge on
  screen (patrol's workspace selected, its tab focused): `sidebar.right` switches to Lookout on that page. Bridge off
  screen: `macwindow` brings its tab to the front as it was. The menu's switch says and does the same (`Switch to
  Bridge`, `Switch to Lookout`, `Show Bridge`), and goes to Bridge when neither page is shown; while the Dock is open
  it also has `Hide the Dock`.
- Under patrol, also while it is off, sit `↳` rows: `app`, the workspace patrol runs in, and `browser` while a `patrol browser` workspace exists; × on hover
  closes `browser`.
  Workspaces lists every workspace without a row of its own in cmux's order: a drag reorders, a double tap renames in
  place, × on hover closes, + names a new one.
- The sidebar is drawn for its fixed width, `SidebarWidth` in `app/internal/cmux/shot.go`: every row fits it, a long
  line truncating at the tail. It draws no hover tips (cmux ignores `help` in a JS sidebar).
- A task shows only when patrol marks it visible or its page is open. Its row is its key and, on the right, `asks you` only while the user has to act and no part row under it shows
  that (a yellow step), and `ready for prod` while a release of the task waits for the prod deploy and no open part
  holds its MR; a led epic with tasks adds `done/total` of them and `next N`, the number of its first task that is not
  done and has no blocker (no `next` when there is none), both secondary; the words stack; stage, `stopped` and `in chat` show only on the task page; there is no dot. The key is primary
  while the task moves, secondary when idle or stopped, the you tone when it asks. The row's menu is Copy KEY and, while
  Jira has a site, Open in Jira, nothing else: stop, continue, force stop, restart and the research chat live on the
  task page.
- A collapsed task lists its parts of class `you` or `stalled`, its parts in `team-review` and those that read `awaits
  merge`, the open task all of them; a part reads `↳ name  step`, the step in its class colour (a stalled part's step
  red, `awaits merge` green), no dot. A `team-review` part whose MR patrol watches reads the first that holds instead:
  `MR draft` (you tone), `ci failed` (red: the pipeline failed or was canceled), `ci` (work tone: the pipeline has not
  finished), `N open threads` (team colour), `approval reset` (team colour: the MR lost its approval and has none), `no reviewer` (you tone: no reviewer and no approval in a repo that needs
  one), `awaits review` (team colour); without a watched MR it reads `team-review` in the team colour. A part of class
  `you` or `stalled` keeps that class's colour; one of class `you` reads `team-review`, never `awaits review`. An `awaits merge` part whose MR
  pipeline has not finished reads `ci` (work tone), or `ci failed` (red) after a failed or canceled one, before any
  merge reasons; else, when its MR cannot merge, it reads the reasons it has (`no approval · N open threads`, `approval
  reset` for `no approval` after a lost one) instead,
  in the team colour; a part whose MR
  waits for the prod deploy is of class `you` and reads `ready for prod` as its step in the you tone. The open part is
  semibold.
- The terminal on screen has the grey fill, the open page has the border; both may fall on one row, and with no page
  open only the fill shows. For patrol's workspace the fill is on the `app` row, never on the patrol row. An open tab or part is semibold and primary, never lit.
