Owner: designer; loads when a step works on a page it names.

# Shared components

The rules of one shared component, on whatever page draws it; each is in the UI kit (`#/patrol/feature/page/ui-kit`).

- `PageHead` opens every sub-page, in one of two modes. Flat (a page without an identifier): line 1 holds the back
  arrow in Lookout (none in Bridge, a crumb being the way back), the crumbs, the title and the buttons on the right, then one
  `HeadChips` line. Stack (issue, task, part, review): line 1 holds the crumbs, the identifier (`lead`) and the
  buttons, line 2 the whole title, then the chips. Line 1 never holds a status, role, counter, age, tone text or a
  ` · ` chain; those are chips under the title. An item with a list-row icon repeats it (`size-4 text-faint`) before
  the title; other PageHeads take none.
- The crumbs are the route's ancestors, derived by the shell, outermost first, `›` between levels and before the
  title. In Lookout a chain of four or more keeps its first and last levels and folds the middle into `…`, whose tip
  lists them, and a long title truncates before the crumbs do; in Bridge the line shows every level. The head's own
  `pb-2` spaces it from the content and its parent adds no gap, the page wrapping its content in its own gap div; on a
  flush Lookout page it sits in a `px-3 pt-2` wrapper.
- A sub-page's back arrow in Lookout returns to the previous app entry (history Back); with no such entry (fresh load,
  new tab) it goes to the last crumb.
- `Section`: header `h-11` in a card on a sub-page, `h-9` in Lookout; every list section is one, never an ad-hoc header.
  A sub-page's only `Section` is `fixed` (no fold, chevron or header hover), its title keeping the chevron slot; a
  Section of prose or of items without a leading icon is `flush`. A sub-page's only list `Section` is named for what
  its items are, never "List" nor the PageHead title. A sub-page whose only list is what its title names drops the
  Section header (headerless card in Bridge, bare rows in Lookout) and shows two chips, the state (as the overview nav row's
  note) and the count.
- Row: full view `px-4 py-2.5` (`gap-x-3`), Lookout `px-3 py-2` (`gap-x-2`), compact `py-1.5`; every row of a view
  uses the same padding and height. Text after a leading icon starts at `pl-11` (full view) or `pl-9` (Lookout); indented
  dividers and nested labels align to it. A row that opens an app page makes its title the stretched whole-row target
  (a full-width block, the clamp on its inner text) with the row hover, its focus ring outlining the whole row;
  external-only rows get neither. Lines under the row sit inside that target; a link in them sits above it (`relative
  z-10`). An item list inside a Bridge `Section` uses the shared Row even when Lookout shows bare links, and so do
  summary lists like Your move.
- `ListDetail`: in Bridge the list full width until a pick, then a 34rem list column with the record on the
  right (`RecordPane`); the picked row has a left accent and the record head the hint `↑↓ move · Esc clears`. Both
  columns scroll inside. ↑/↓ from the list and j/k move the pick and Esc clears it, save on a framed block (`shell.md`); the pick is the hash anchor (`#delivery-ID`, `#event-SEQ`,
  `#row-TABLE-ID`), and a record the poll removed shows the `deleted` look. In Lookout no column is drawn and a
  pick opens the record route. In a desk its keys are the desk's: the arrows walk the rows without a pick, Enter opens
  the record, Esc closes it onto its row, and both columns scroll inside the panel. The four lists of Patrol's
  `activity` take it in the desk, the store Tables on a page; Issues and Reviews have their desks.
- `DiffSection`: a diff read from its route once its fold opens, or at once in a desk's `diff` tab, with a reload button
  and the reason when it cannot be read; an issue's and a review's diff stand on it.
- `DeskShell` with `useDesk` (`ui/src/app/desk-shell.tsx`, `ui/src/app/use-desk.ts`): the one desk every Bridge desk is
  built on. It owns the pick, the keys with their hints, the menus, the groups, the landing of a link and the choices
  kept under the page's prefix; the page gives its rows, record, actions and own keys. `DeskRecord`, `DeskAskBox`
  (`ui/src/app/desk-record.tsx`) and `DeskFeedPane` draw the record's frame, questions and feed; `RunBody` a leader's
  run. Patrol, Tasks, Issues and Reviews stand on it.
- `EventRows`: the events of the kinds a feature publishes, from the journal's pages with `Show more`; the feature
  page's Events block and Patrol's desk draw it.
- `Timeline`: an entity's history, newest first: the journal's pages, then each event as the director plays it,
  entering with a 0.15s fade while the rows below glide; the row of the event playing is tinted for its dwell. Every
  feed (Events, a task's Activity, a review's Timeline) draws a row as one `EventBanter` line with the deliveries it
  caused under it, and Chatter (every-turn kinds) behind an icon-only toggle. It shows the journal's newest window and
  loads older pages under `Show more`, without a count. A kind the registry (`lib/events.ts`) lacks renders generic.
- Show more: 10 is the one limit before `Show more` for every list that grows without bound or carries its own window
  or fold; a smaller fold keeps it (stepper 4, Board 5).
  Work lists stay whole: Tasks, a task's parts, Next, MRs and repos, a review's findings, instructions, Board's Your
  move and In work. A windowed list loads the newest N, a new entry joining on top; its last row `Show more M` (M not
  loaded yet) fetches the next page, after which nothing drops until the page is left, and an anchor outside the window
  fetches pages up to it. A list the page holds whole shows its first 10 rows (`useShown`) and `Show more M` adds 10 more. Journal lists (Events, a feature's History and Events,
  a Timeline) have no total, so their control reads `Show more`. A task's Activity feed lists the newest 10 rows, its
  card rows counted in them, then `Show more N`. A Board group's fold reads `Show all N` / `Fewer`.
- `TabStrip`: the one-line tab strip of a detail page (a feature, a member), whose head keeps only blocks that do not
  grow (Gates, Cascade, Holds, Power; an empty one not drawn) while every list is a tab. It scrolls sideways with a fade
  only on the hiding edge and a scroll padding of the fade's size; the picked and focused tab stay in view after a
  resize; roving tabindex with arrows, Home and End, which open a tab in Lookout and only focus it for Enter in Bridge. Each count sits in a `tabular-nums` slot reserved from the first
  render; a zero shows as a mute `0`; a tab with nothing to count has no slot. Activity reads `<unseen> · <total>`, the
  unseen number in accent and left out at 0, each capped at `99+`. A tab body repeats no head: its only `Section` is
  headerless. Feature tab order: Crew, Checks, Jobs, Pages, History, Events, Settings, then the inline pages (Disk,
  Cleanup, Tables at store); member: Banter, History, Memory, Instructions, Prompt, its registry panels, `UI kit ↗`. A
  member's other features are an `also in` line of plain links; a Crew member's are bare icons with a `Peek`.
- `Fold`: a long text over ~320px clips to ~240px with a mask fade, and `Show all` / `Show less` below it; `Show less`
  scrolls the block back into view. A caller may set a shorter clip height and a button spanning the row, as the issue
  record does, and opening a row-wide button keeps it in view; a list's hanging numbers are never cut. Documents the
  user opened (a picked file, Viewer, Team, area docs), an open ask and rows with their own clamp stay whole.
- `RecordLink`: the kind muted, then the id in mono with its prefix (`D12`, `E340`, `S7`, `Q5`, `run 9`, `step 5`),
  targeting the record's route. With a state or an age it opens a `Peek` (kind, id, state, age). A deleted record is
  struck and muted with no link, its Peek saying `deleted`. It sits `relative z-10`; inside prose it drops the kind.
- `Fields`: everything a record holds (the record page, a `Peek`, a detail column), never a fold in a list row; one row
  per field in column order, the key muted mono, the value mono `break-all`; a reference is a `RecordLink`, a time an
  age with the full date in its tip, JSON pretty-printed in a `Fold` with Copy. Empty fields wait behind `Show empty N`.
- `Switch`: an on/off setting, its label then a track whose knob sits right in accent while on.
- The land split button: a land ask with a reload choice is one 86 px button, Land then a ⟳ `switch` segment muted off
  and filled like Land on; a required reload is on and `aria-disabled`, its title saying the land reloads patrol.
- `Cmd`: every action, `h-7` (sm) or `h-8` (md), one box size in every phase; a page-local action that only switches a
  tab is a `Cmd` with `onPress`; a ↗ cue is its `cue`, a sibling of the label, so it stays when the label hides.
- `ChatLaunch`: every chat starts from it, a minimal outline button with a chevron whose popover lists what the chat
  starts with (model and effort with floor and ceiling, MCP, skills in full, context files, the agent's fixed
  browser). Mode and Browser are segmented controls (Browser: None, Chrome, cmux browser), Model and Effort two selects
  in one row within the agent's bound, in Bridge segments too, each label beside its choice; Browser and Mode appear only where the caller passes them. Browser starts on the
  caller's value (None for New chat and Research chat). New chat keeps its picks until a successful Start, in
  Lookout until Cancel too; other launches keep none across opens. A caller may give each mode a one-line hint shown
  under Mode. Cancel and Start end it, Start naming the mode. In Lookout, once New chat's popover was opened, a solid
  Start button stays beside the trigger while the popover is closed, until Cancel or a successful Start. Inert, it opens
  nothing and gives the reason as its tip. In Bridge the popover takes the form keys (`form-keys`) and gives the focus
  back to its opener, and New chat draws the same panel in place, with no Cancel.
- Confirm: a second click. The second press keeps the action's tone; an untoned action arms `you` if it destroys, stops
  and closes nothing (`safe`), else `fail`. Button, menu row, Enter, letter and footer take that one tone at once.
  Armed, a control turns solid and keeps its label, a menu row too,
  which disarms when the highlight leaves it; on a desk (`OutwardConfirm`) an armed menu row shows its confirm text in place of the label, and a step's note shows it
  under its field. On a Bridge sub-page (`KeyOutward`) an `outward` button arms on a key press alone, till the focus
  leaves it, and runs on one mouse click. An `outward` menu row does the same on a sub-page and on a desk; in a desk's
  action menu it takes two clicks too. An armed confirm over a list shows only the rows it acts on;
  any change to its set or filters disarms it. In Bridge every armed control, a split button as a whole and the footer's
  `Press x again` included, has one look (`.armed`): running diagonal stripes over its tone and a 2px ring, still under
  reduced motion. Stripes and ring only say press again. Esc, a press elsewhere and expiry disarm it.
- The ⌘K palette: a group shows at most 4 items; its Show all counts and opens only the group's items, keeps focus in
  the input and the highlight on the first new row, and sorts last in its group under any query. The cap holds on the
  short view for My tasks and under a query for Issues. A query matches hidden text (excerpts, keywords) only by word
  prefix, fuzzy only on the visible label, a prefix hit ranking above a loose fuzzy one. A row adds the hidden text
  around the hit as an 11.5px mute second line when no visible word starts with a query word: clamped to two lines,
  the hit word in `text-fg` without punctuation, filled on both sides before cutting, no ellipsis when it fits.
