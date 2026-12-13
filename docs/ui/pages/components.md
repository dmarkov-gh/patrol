Owner: designer; loads when a step works on a page it names.

# Shared components

The rules of one shared component, on whatever page draws it; each is in the UI kit (`#/patrol/feature/page/ui-kit`).

- `PageHead` opens every sub-page, in one of two modes. Flat (a page without an identifier): line 1 holds the back
  arrow at 430 (none at wide, a crumb being the way back), the crumbs, the title and the buttons on the right, then one
  `HeadChips` line. Stack (issue, task, part, review): line 1 holds the crumbs, the identifier (`lead`) and the
  buttons, line 2 the whole title, then the chips. Line 1 never holds a status, role, counter, age, tone text or a
  ` · ` chain; those are chips under the title. An item with a list-row icon repeats it (`size-4 text-faint`) before
  the title; other PageHeads take none.
- The crumbs are the route's ancestors, derived by the shell, outermost first, `›` between levels and before the
  title. At 430 a chain of four or more keeps its first and last levels and folds the middle into `…`, whose tip lists
  them, and a long title truncates before the crumbs do; at wide the line shows every level. The head's own `pb-2`
  spaces it from the content and its parent adds no gap, the page wrapping its content in its own gap div; on a flush
  panel page it sits in a `px-3 pt-2` wrapper.
- A sub-page's back arrow at 430 returns to the previous app entry (history Back); with no such entry (fresh load, new
  wide tab) it goes to the last crumb.
- `Section`: header `h-11` in a card on a sub-page, `h-9` in a panel; every list section is one, never an ad-hoc header.
  A sub-page's only `Section` is `fixed` (no fold, chevron or header hover), its title keeping the chevron slot; a
  Section of prose or of items without a leading icon is `flush`. A sub-page's only list `Section` is named for what
  its items are, never "List" nor the PageHead title. A sub-page whose only list is what its title names drops the
  Section header (headerless card at wide, bare rows at 430) and shows two chips, the state (as the overview nav row's
  note) and the count; the `task/KEY/parts` page keeps its folding `Parts` Section.
- Row: full view `px-4 py-2.5` (`gap-x-3`), panel `px-3 py-2` (`gap-x-2`), compact `py-1.5`; every row of a view uses
  the same padding and height. Text after a leading icon starts at `pl-11` (full view) or `pl-9` (panel); indented
  dividers and nested labels align to it. A row that opens an app page makes its title the stretched whole-row target
  (a full-width block, the clamp on its inner text) with the row hover, its focus ring outlining the whole row;
  external-only rows get neither. Lines under the row sit inside that target; a link in them sits above it (`relative
  z-10`). An item list inside a wide `Section` uses the shared Row even when the panel shows bare links, and so do
  summary lists like Your move.
- `ListDetail`: the list full width until a pick, then a 34rem list column from `@5xl` with the record on the right
  (`RecordPane`); the picked row has a left accent and the record head the hint `↑↓ move · Esc clears`. Both columns
  scroll inside. ↑/↓ move the pick, Esc clears it, the pick is the hash anchor (`#delivery-ID`, `#event-SEQ`,
  `#row-TABLE-ID`), and a record the poll removed shows the `deleted` look. A `?wide` tab narrower than 64rem draws no
  column and works as the panel. Deliveries, Events and the store Tables take it; Issues and Reviews take none, as
  their Board, `IssuePeek` and record page cover it.
- `Timeline`: an entity's history, newest first: the journal's pages, then each event as the director plays it,
  entering with a 0.15s fade while the rows below glide; the row of the event playing is tinted for its dwell. Every
  feed (Events, a task's Activity, a review's Timeline) draws a row as one `EventBanter` line with the deliveries it
  caused under it, and Chatter (every-turn kinds) behind an icon-only toggle. It shows the journal's newest window and
  loads older pages under `Show more`, without a count. A kind the registry (`lib/events.ts`) lacks renders generic.
- Show more: 10 is the one limit before `Show more` for every list that grows without bound or carries its own window
  or fold; a smaller fold keeps it (stepper 4, Board 5). Work lists stay whole: Tasks, a task's parts, Next, MRs and
  repos, a review's findings, instructions, Board's Your move and In work. A windowed list loads the newest N, a new
  entry joining on top; its last row `Show more M` (M not loaded yet) fetches the next page, after which nothing drops
  until the page is left, and an anchor outside the window fetches pages up to it. A list the page holds whole shows
  its first 10 rows (`useShown`) and `Show more M` adds 10 more. Journal lists (Events, a feature's History and Events,
  a Timeline) have no total, so their control reads `Show more`. A task's Activity feed lists the newest 10 rows, its
  card rows counted in them, then `Show more N`. A Board group's fold reads `Show all N` / `Fewer`.
- `TabStrip`: the one-line tab strip of a detail page (a feature, a member), whose head keeps only blocks that do not
  grow (Gates, Cascade, Holds, Power; an empty one not drawn) while every list is a tab. It scrolls sideways with a fade
  only on the hiding edge and a scroll padding of the fade's size; the picked and focused tab stay in view after a
  resize; roving tabindex with arrows, Home and End. Each count sits in a `tabular-nums` slot reserved from the first
  render; a zero shows as a mute `0`; a tab with nothing to count has no slot. Activity reads `<unseen> · <total>`, the
  unseen number in accent and left out at 0, each capped at `99+`. A tab body repeats no head: its only `Section` is
  headerless. Feature tab order: Crew, Checks, Jobs, Pages, History, Events, Settings, then the inline pages (Disk,
  Cleanup, Tables at store); member: Banter, History, Memory, Instructions, Prompt, its registry panels, `UI kit ⤢`. A
  member's other features are an `also in` line of plain links; a Crew member's are bare icons with a `Peek`.
- `Fold`: a long text over ~320px clips to ~240px with a mask fade, and `Show all` / `Show less` below it; `Show less`
  scrolls the block back into view. Documents the user opened (a picked file, Viewer, Team, area docs), an open ask
  and rows with their own clamp stay whole.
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
  tab is a `Cmd` with `onPress`; a ⤢ cue is its `cue`, a sibling of the label, so it stays when the label hides.
- `ChatLaunch`: every chat starts from it, a minimal outline button with a chevron whose popover lists what the chat
  starts with (model and effort with floor and ceiling, MCP, skills in full, context files, the agent's fixed
  browser). Mode and Browser are segmented controls (Browser: None, Chrome, cmux browser), Model and Effort two selects
  in one row within the agent's bound; Browser and Mode appear only where the caller passes them. Browser starts on the
  caller's value (None for New chat and Research chat). New chat keeps its picks until Cancel or a successful Start,
  other launches keep none across opens. A caller may give each mode a one-line hint shown under Mode. Cancel and Start
  end it, Start naming the mode. Inert, it opens nothing and gives the reason as its tip.
- Confirm: a second click; armed it turns solid in its tone (untoned arms `fail`) and keeps its label, a menu row too;
  destructive confirms are `fail`, Apply arms in `you`. An armed confirm over a list shows only the rows it acts on;
  any change to its set or filters disarms it.
- The ⌘K palette: a group shows at most 4 items; its Show all counts and opens only the group's items, keeps focus in
  the input and the highlight on the first new row, and sorts last in its group under any query. The cap holds on the
  short view for My tasks and under a query for Issues. A query matches hidden text (excerpts, keywords) only by word
  prefix, fuzzy only on the visible label, a prefix hit ranking above a loose fuzzy one. A row adds the hidden text
  around the hit as an 11.5px mute second line when no visible word starts with a query word: clamped to two lines,
  the hit word in `text-fg` without punctuation, filled on both sides before cutting, no ellipsis when it fits.
