Owner: designer; loads for the designer's steps and, through .claude/rules/ui.md, when a file under ui/ is read.

# Patrol page design rules

The rules every page shares and no code, lint or test shows. A new rule becomes a lint or test first, else a line in its
page's `docs/ui/pages/` file; it lands here, under an id no rule here or in `docs/ui/ux.md` has, only when every page
shares it.

Read with this file the `docs/ui/pages/` file of what the change touches: a hero, scene, stepper or crew `hero.md`; the
header, Lookout or Bridge `shell.md`; the cmux sidebar `cmux.md`; an issue, part, review or task page
`item.md`; a shared component (PageHead, Section, Row, TabStrip, Cmd, palette and more) `components.md`.

## Concept

- `panel-first`: The page's width alone picks its layout: Lookout, for the phone and the Dock's column, works first, and
  Bridge, on the Mac, draws the same hero and blocks, never repeats one. Check Lookout at 390 wide, on a paired phone
  and in the Dock's column, and Bridge at 1280×800 and 1488×994; a layout the change does not alter is not checked.
- `bridge-blocks`: Bridge draws Lookout's blocks flat, with no cards (`PageBody`), in two columns.
  An issue or review page puts its blocks left and its Banter right, a diff outside the two columns at full width. The hero
  band holds the item's head beside a larger scene, with no empty stretch. A
  block unfolds by its head and opens alone by its open link; ⇧J/⇧K step between block heads, Enter folds.
  The Patrol, Tasks, Issues and Reviews main pages draw the shared desk (`DeskShell`) there instead: views on the left, the picked record
  on the right, no block of Lookout's below the hero.
- `input-by-layout`: Lookout, in the Dock's column and on the phone, is worked with a mouse or a finger: every action has
  a visible control, the more-menu included, and keys only add to it. Bridge is worked from the keyboard: every page
  action has a key, shown on screen without holding another and listed under `?`, a frequent action takes the fewest
  presses, and the mouse still works.

- `o-widens`: In Bridge `o` only widens the picked record in place and folds it back, which Esc does too; Enter opens.
  `o` is named only `widen` or `fold back`, and no other action takes it. `o` opening a block alone is Lookout's.

## Hero

The hero band, its scene, live critters, stepper and crew: `docs/ui/pages/hero.md`.

## Pages

Each page's own rules live in its file under `docs/ui/pages/`.

- `no-hidden-data`: The page hides no data: a list row shows the essentials, every record opens a full view on its own
  route, and every reference between records is a `RecordLink`. Each kind of item has one owning page; other pages show
  it as a status line that links there.
- `free-width-first`: No solution lengthens the page or leaves half the screen empty: free width is used before new
  height, and a row never expands into a tall, mostly empty block.
- `short-detail-peek`: A short detail (eight fields at most) opens in a `Peek` after 300ms on hover and at once on
  focus, never moving the layout; the issues Board's `IssuePeek` is the model, a long payload clamped and linking the
  record page. No fact lives only in a Peek: its trigger links the page that holds it.
- `wide-list-detail`: In Bridge a list draws the picked record in a right column (`ListDetail`), never a fold under the
  row; in Lookout the same pick opens the record route. A drawer and a pinned detail are this pattern too. A desk always
  has both columns and a picked record.
- `arrows-select`: In Bridge the four arrows only select: the nearest thing on that side of the screen, one in line
  first, never a level in or out. With nothing that way the selected one stays and nudges; inside a block ↑↓ first take
  the nearest control above or below, however far aside. Space opens actions or details and presses nothing, a checkbox too; Enter goes in or presses; Esc goes one level up, ⇧Esc to the root in one press, held by
  unsent text as leaving by Esc is. A record entered from its list has
  its main action selected, so a second Enter runs it, an outward one after its confirm. An open menu, a text field and
  a file preview keep keys of their own.
  Exactly one block or element is selected. On a desk the list's levels are root (the column's frame), column block (the
  tabs, Health, a group), row, one per Enter and Esc; only a page's digit goes straight to a row. A desk opens with its
  picked row selected and focused.
- `key-signs`: In Bridge the selected element shows its keys (`KeyCue`), over none of its content and adding no height.
  Enter that opens beside, as its hint's `beside` says, draws a sign on the right alone; Enter that acts or leaves the
  page draws the whole frame. A bar under it, clear of the frame, is Space, drawn only where it has actions of its own;
  a menu opened by Space grows from the bar and folds back into it. An arrow on the pane's edge is `o`. `x` shows beside
  the Auto / Stop pair and picks ■ first. A refused key paints `--fail`: an arrow the edge on its side, Enter the whole
  element, Space its bottom; any other key shakes it. Signs draw in on coming into a block; under reduced motion nothing
  moves and a refusal still paints. Their motion is the exception to `short-motion`: up to 320ms, the spring of
  Enter with a bounce. A peek, which only tells, has a neutral frame and a tail; a menu an accent frame.
- `nested-columns`: In Bridge a path of nested lists goes right through columns (`Columns`): Enter opens the row in
  the next one, Esc goes one back. Only nested content goes deeper; a link to another record leaves for its page and adds
  no column. The list and what its picked row opens stand whole, a passed column shrinks to a 2rem spine with its title,
  which returns through several at once, and the last column gets the most room: a third whole one stands beside them
  only where the last keeps 50rem, or the less it asks for, as a plan's items do. On an agent's tab the file or plan list shares the content's room, so the columns left
  of it fold as on every other tab. A diff stands alone at full width with only spines beside it. The address holds the
  depth. A content is entered at its main action, else at its top, and Esc from the next column returns to the control
  that opened it. The move slides in under 200ms, not at all under reduced motion. One overlay at a time stands over the
  columns. The paths from Patrol to an agent's content, from a feature to a job's run, from a task to a part's diff and
  from an issue or a review to its diff or a step's run are drawn so. On those of a task, an issue and a review `o` widens
  the last column over the others and folds it back in place, keeping the address; Esc first drops an armed press, then folds back, then goes one column
  back.
- `no-separate-page`: In Bridge every address opens its desk or columns. The exceptions live in
  `ui/src/app/bridge-routes.test.ts`: that list only shrinks, and the UI kit, its own tab, stays.
- `summary-overflow`: A group of more than four summary chips shows one line and `+N`, the rest in a popover. Slices of
  one record are tabs, each label with its count; what the user decides on stays outside the tabs. A numeric series in a
  row is a sparkline with a text total and a `Peek` of the values; a table of numbers lives only on the record page.
- `cut-title-full`: A cut title's full text is also in its Peek or record page, not only in `title`. A row has one
  density.

## Layout

- `container-queries`: CSS adapts to width only through container variants against the shell's `@container`; a change
  of structure (a record column, a view that only Lookout or Bridge draws) follows `usePanel()`.
- `prose-width`: Prose caps at `max-w-[60rem]`, the whole feed row with its slot included. Card stacks `gap-4`/`gap-5`;
  a stack of folded `Section` cards keeps the view's card gap.
- `panel-flush`: In Lookout every view's section stack runs flush to the page edge and no view adds its own side
  padding; a sub-page with a back-link heading keeps one 12px inset, a hero band's PageHead alone keeping it on a flush
  page. In Bridge every list on a sub-page is a `Section` card; bare rows are for Lookout only.
- `opaque-overlay`: An overlay is opaque, never shifts the page and keeps one 8px inset from the page edges in Lookout.
  An overlay control on a scrolling box sits outside its scroll area.
- `scroll-fade`: A scrolling overlay or strip fades only the edges that hide content, while they hide it, flush with the
  scroll box, with no scrollbar track and its scroll-padding the fade's size. A chip or filter strip in Lookout wraps,
  never scrolls sideways; the `TabStrip` is the one exception. The page scroller reserves its scrollbar gutter.
- `block-keeps-place`: A block keeps its place whatever the state; an empty list changes only its own section. A row
  shows one pulse at most.
- `badge-and-clamp`: A corner count badge grows toward its own icon. A visually hidden label in the page scroller needs
  a positioned ancestor inside it. A `line-clamp-*` sits on the innermost text.
- `fold-limits`: An `Earlier N` fold appears only when N is 2 or more. Lists past 10 rows take `Show more`
  (`pages/components.md`).
- `anchor-landing`: Anchors: a row is its anchor's target, centred and flashed; a section anchor scrolls to its header.
  A redirect target is a visible selected tab or nav item; a redirect or Back replacing a removed page lands on the
  replacing section, unfolded and flashed. A deep link with an anchor behaves like the in-page hash change; a redirect
  keeps the fragment. A nav row whose note waits for the user opens its page at the waiting row. Landing on an anchor
  drops it from the URL once the row shows, so Back, Forward and a reload show the same view without a second flash.
- `nav-note`: A nav row's note never repeats its title noun. Only the active nav item shows its label; view toggles show
  at every width or at none.
- `post-lands-in-list`: A form that adds to a list on another page goes to that list after a post and flashes the new
  row. A post shows no success toast: the new item in its list, or the closed form and the row's new text, is the
  feedback.
- `filter-in-step`: A view filter keeps section and bulk-action counts in step with the rows it shows; a destructive
  bulk action acts only on the rows shown. One section name means one item set on a page.
- `state-persistence`: Two kinds of state. A layout choice the user makes on purpose (a tab, a filter, a query, a mode)
  keeps across visits. Every Section starts collapsed in Lookout and Bridge alike, the user's toggle kept in page
  memory only; an issue record's text and `Done when` are no Sections and are always open, a long text behind
  `Show all`. A reading expansion
  (`Show more N`, `Show all`, an unfolded text, an expanded row) resets when the page is left; an anchor behind one opens
  it. History Back and Forward restore each entry's scroll and layout choices; a fresh navigation starts at the top.
  A desk keeps its view, its grouping and its record tab across visits, and all desks share one folded hero. Its picked
  row and its filter keep in page memory, across page switches too, and reset on reload; Esc from a sub-page opens the
  desk as it was left. On return to a desk the page scrolls only when the picked row is below the screen or under the
  footer, just enough to show it. Its rows do not fade again: only a row that arrives on a drawn desk fades.
  Columns keep the picked row and the scroll of each for the last 50 history entries, over a reload too, and the desk
  they were opened from opens on the row that leads into them.
  A form or reply field with unsent text holds keyboard navigation with a refusal that asks to send or cancel it first,
  and an open New issue or New chat form reopens after a reload.
- `no-conversation-page`: No conversation pages: a crew member opens its card, which links the session's tab and the
  page it sits on (its task, issue, review or area). Elsewhere a session with a tab opens it; one without opens its page
  and is inert when it has none. A subagent or shell critter leads where its parent does. A clickable critter waves on
  hover, a sleeping one half-opens one eye instead, with no background or ring; keyboard focus keeps the ring.
- `no-repeated-list`: A list the hero already shows is not repeated below it.

## Separators

- `one-separator`: One line between a header and its list (`border-t` on the body); rows
  `border-t border-line first:border-t-0`. Never two lines meeting.
- `nested-indent`: Nested children `ml-4 pl-3 border-l border-line`; a status line under a row starts at the row's title
  indent.
- `wrapper-separator`: A wrapper grouping a row with nested children carries the row separator, not the inner row.
  Change rows use the shared Row with a dot slot.
- `panel-group-line`: In Lookout, a nav-row group ends with its own `border-b`, as the hero does. A section between
  two lined blocks owns the line between them; the block below drops its `border-t`.
- `member-head`: Beside every message row (comment, step, event, Your move, Deliveries, the agent page) a member is its
  head at `HEAD_SIZE`; patrol's head there draws its awake pose (`messageMood`), the broken pose staying in the hero.
  One actor renders the same in events and comments.

## Type

- `text-sizes`: A font size is always a token of `ui/src/index.css`. Body `text-body`; row title
  `text-title font-medium line-clamp-2`; meta `text-meta text-mute`, items joined ` · `, state first in its tone (an idle
  state word renders mute); timestamps `text-time text-faint`, in meta lines too, where the ` · ` stays mute. On a paired
  phone body follows iOS Dynamic Type (`-apple-system-body`, at least 16px by default) and every other size scales with
  it. The scene, its spots and the stage stepper are the exception: a paired phone draws them at the Mac's text and
  spacing sizes. On the Mac every token is scaled by the size chosen in Settings; a width estimated from text takes the
  same scale.
- `phone-targets`: On a paired phone every button and icon action has a hit area of at least 44×44px, neighbours never
  overlapping, and titles wrap instead of cutting, except the screenshot viewer's file name, one line of its own cut with
  an ellipsis. A small button lying over content (`absolute`
  `size-4`/`size-6`) keeps its size and widens only the hit area. A title button stretched over its tile
  (`data-stretched`) keeps its text height: the tile is the hit area. The scene, its spots and the stage stepper are the
  exception: their controls keep the Mac's sizes. Its rules hang on `html[data-phone]` (the `phone:` variant).
- `head-meta`: PageHead meta is the chips line under the title in the same style. A compact row's end text follows the
  meta rules; a one-line compact row centres its items and truncates its title; an end mark that would wrap it is an
  icon with a `title`.
- `meta-wraps`: A row's meta is one wrapping line, never a single item (a hero meta may be), joining only the parts
  present. Meta lines wrap, never clamp; only short items (refs, keys, ages) never break inside; an event line is one
  inline run.
- `uppercase-labels`: Small uppercase labels, panel section titles included, are
  `text-label uppercase tracking-wide text-mute`.
- `mono-ids`: Keys, ids, repos and refs `font-mono`; an id in a meta is accent when it links, mute when not. The same
  item renders the same in every list; a release reads `!N repo · tag`, and event prose holding a ref does not name the
  repo again.
- `no-clamped-blocks`: Markdown holding a block (code, table) is never line-clamped; an inline code chip wraps with
  box-decoration-clone; `.md` adds no outer margin.
- `hero-words`: Hero subtitles carry no counts; they say what is next. A you act line reads `waits for you · <what>`,
  from the text the rows use; Your move rows and a `<what>` naming the user drop that lead, and a sub-page's meta state
  follows the same rule; that text is count-free when the owning page counts the item in a section header. A hero's act
  line, state word and meta never repeat one another. A demo's state follows its act's tone.
- `question-mark`: The "?" mark shows only on Answer rows and on the mascot while an ask waits; Apply uses the `waits`
  mood without it.
- `age-mark`: An age is `<Age>` (`ui/marks.tsx`), past or running alike; no `ago`, bare dates or clock times in a row.
  An interval ("every 7d") is a plain meta item. A closed item's state carries its close age (`<state> <age>`), which no
  other block repeats; a trailing age is the opened age.
- `count-once`: A count or status appears once per page: section headers carry counts, page headers a state; a nav badge
  counts only what waits for the user; a fold label inside a section carries its count. A zero count is mute; a count in
  a control label is `tabular-nums`.

## Tones

- `tone-meanings`: `work` running · `you` waits for the user · `fail` failed or destructive · `done` succeeded ·
  `claude` Claude's own · `idle` parked, paused, closed or open · `accent` links, keys, selection. A tone means the same
  on every view; `you` marks only what the user must act on, never a system state or a marker.
- `severity-tones`: Review severity tones: blocker `fail`, should `claude`, question `accent`, nit `idle`.
- `dim-is-idle`: Dimming (`opacity`, `text-mute`) means `idle` only and an inert control's text; a busy control keeps
  full opacity and its resting text colour, only its spinner showing it is busy. A settled list item keeps full opacity.
  One exception: columns a click or Enter would close dim while the pointer or the focus is on what closes them.
- `inert-cmd`: An inert solid `Cmd` drops its fill and reads as outline `text-mute`, an inert outline one drops its tint
  and reads as `text-mute` with `border-line`; its reason, state first, is the tip and a screen-reader span.

## Controls

- `control-on-block`: A control sits on the block it changes; nothing overlays a hero's scene actors.
- `form-keys`: In Bridge the forms that start or file something (New chat, New issue, a `ChatLaunch` popover) take their
  keys from `FormKeys` alone: ↑↓ and Tab walk the rows, ←→ choose in one, Enter sends from the text, a choice or the
  send button and presses any other control, ⇧⏎ breaks the line, ⌘⏎ sends from anywhere, Esc closes. Controls of one
  kind side by side are one row (Cancel and Start, entered at Start; the kind buttons and the list of other kinds). The
  line under the form names the keys, one with no use in it left out. The choices stand in the form, never in a popover
  of it.
- `more-menu`: A `⋯` beside buttons shows only when it holds an action beyond them, and lists every button first with
  the same icon and label; one action list builds both. A hero's `⋯` always shows; a row on a read-only step or run has
  none. The Ellipsis glyph is only for the more-menu.
- `kit-and-fixture`: A new shared control, tone or animation joins the UI kit in the change that first uses it; a page
  block's states are drawn by the fixture page, whose `?state=` values `ui/src/fixtures/fixture.ts` lists.
- `solid-actions`: Actions are `Cmd`, one solid primary per row at most. A resting control is never solid `you`; solid
  `you` means armed.
- `same-actions`: A row shows the same actions and labels at every width; Lookout only moves secondary actions into
  the more-menu, a `you` one keeping a toned cue in its row.
- `fixed-width-control`: A control whose word changes with state and a filter trigger keep a fixed width; a multi-check
  trigger summarises its choice ("All", "N") and shows no count when the section header has one. Filter triggers read
  "Label: Value", one capitalisation across a row.
- `no-state-word`: A state the dot and controls already show gets no word; controls that swap with state keep one slot,
  and every action a slot can swap out stays in the row's menu. A pause the user did not set shows its reason as the
  state word; a manual pause shows only the dot, as Unpause says it.
- `row-end-order`: Expanding a row never moves its row-end controls, which keep one order: actions · CI · open link ·
  expand chevron · more-menu, the more-menu slot staying when empty; links it adds go before the open link.
- `command-icons`: A command uses one icon on the page and in the cmux sidebar: Start ⏻, Stop ■, Unpause ▶, Reload ↻.
- `busy-and-inert`: A busy control drops hover feedback and shows cursor-progress; an inert one drops hover and press
  feedback.
- `plain-tips`: Tips: hover text is a plain `title` the page's tip layer shows, never the native tooltip. A tip opens
  below its target's visible box, flips above at the viewport edge, hides while the target's menu is open, and shows
  only text the target does not show in full, never where a click goes; markdown is stripped and a cut excerpt ends at a
  word boundary. A one-line list row's tip opens beside the row, when there is room, so it covers no other row. A tip
  adding body to a title separates them with a blank line, and every surface showing one item gives it the same tip. A truncating title or act line carries its full text in `title`, and a row's tip starts with it. The
  picked desk row, whose record is open beside it, has no tip; its record head carries the full name. An
  icon-only button has a `title` and `aria-label`; a state dot that is a row's only cue carries its state in `title`.
  Tips, menus and the palette share one overlay surface; tips and menus share the pop entrance.
- `move-order`: The same your-move items keep one order on every surface; a menu listing them aligns its icon with the
  first line.
- `copy-and-errors`: Copy turns its icon into a `done` Check for 1.5 s, label Copied; a failed copy shows an error
  toast. A failed command's toast names its target, links an issue, task or MR, and cuts the error to one line, the rest
  a click away.
- `hunks-only`: A diff inside a row shows hunks only; in Lookout a diff is a list of its files, except in a Bridge tab narrower than 1280px, which shows it whole. An item's state is derived once and is the same on every view.
- `pending-and-empty`: An attachment not yet delivered shows no control that needs the server and carries an inline
  `Loader2`. Empty states use `<Empty>`; loading uses `Skeleton` or an inline `Loader2`.

## Motion and themes

- `short-motion`: Transitions under 200ms, position only for a layout move, without bounce; a state change never shifts
  the layout around it; motion beyond hover honours `prefers-reduced-motion`, which turns each event into a crossfade in
  place.
- `leave-in-slot`: An item leaving a list fades in its own slot, and no other item moves into that slot until it is
  gone; one that comes back takes a new slot. Animated chips that stay keep their slots; a re-sort swaps only the leaving
  chip with the entering one, which enters with a 0.15s tween, no spring. An emptied slot may close after a quiet delay
  with a slide, never under the pointer or focus.
- `event-once`: An event plays once, under 1s, and never blocks input: a feed event pulses its issue's stage mark, a
  stage change walks the doer, a land slides the lane chip into main, an ask raises a bubble, the user's answer walks in,
  intake held drops the sign.
- `through-director`: Every journal event goes through the director (`live/director.ts`), one queue per lane, never
  dropped or reordered, and reaches the scene only through `live/reactions.ts`; the board stays the truth once the hold
  ends.
- `fixture-subject`: A fixture state shows its subject on the real view: no other running command or act preempts it.
- `dark-and-light`: Dark theme first, light must hold too; at 390px nothing overflows, and a row wraps its actions under
  its text.
- `critter-contrast`: Critters reach 3:1 against the darkest surface they sit on (`--hover`) in the base themes; a coat
  that falls short gets a darker or lighter fill for that theme, and coats of one species differ by lightness in both
  themes.
- `text-contrast`: `--mute` text reaches 4.5:1 on the panel in every theme. Chip text reaches 4.5:1 in light: the tone
  mixed with `--fg` (80%, idle 60%) on a 10% tint.
