Owner: designer; loads for the designer's steps and, through .claude/rules/ui.md, when a file under ui/ is read.

# Patrol page design rules

The rules every page shares and no code, lint or test shows. A new rule becomes a lint or test first, else a line in its
page's `docs/ui/pages/` file; it lands here, under an id no rule here or in `docs/ui/ux.md` has, only when every page
shares it.

Read with this file the `docs/ui/pages/` file of what the change touches: a hero, scene, stepper or crew `hero.md`; the
header, sidebar column or a wide tab `shell.md`; the cmux sidebar `cmux.md`; an issue, part, review or task page
`item.md`; a shared component (PageHead, Section, Row, TabStrip, Cmd, palette and more) `components.md`.

## Concept

- `panel-first`: The 430px sidebar is the main mode: every feature works at 430px first and the wide tab adds to it,
  never repeats it. Check a change at 430 and at a wider window, never at 1440.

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
- `wide-list-detail`: In a `?wide` tab a list draws the picked record in a right column (`ListDetail`), never a fold
  under the row; in the panel the same pick opens the record route. Paired mode, a drawer and a pinned detail are this
  pattern too.
- `summary-overflow`: A group of more than four summary chips shows one line and `+N`, the rest in a popover. Slices of
  one record are tabs, each label with its count; what the user decides on stays outside the tabs. A numeric series in a
  row is a sparkline with a text total and a `Peek` of the values; a table of numbers lives only on the record page.
- `cut-title-full`: A cut title's full text is also in its Peek or record page, not only in `title`. A row has one
  density.

## Layout

- `container-queries`: A component adapts to width only through container queries against the shell's `@container`;
  `usePanel()` is for behaviour, never width.
- `prose-width`: Prose caps at `max-w-[60rem]`, the whole feed row with its slot included. Card stacks `gap-4`/`gap-5`;
  a stack of folded `Section` cards keeps the view's card gap.
- `panel-flush`: At 430 every view's section stack runs flush to the panel edge and no view adds its own side padding; a
  sub-page with a back-link heading keeps one 12px inset, a hero band's PageHead alone keeping it on a flush page. At
  wide every list on a sub-page is a `Section` card; bare rows are for the panel only.
- `opaque-overlay`: An overlay is opaque, never shifts the page and keeps one 8px inset from the panel edges at 430. An
  overlay control on a scrolling box sits outside its scroll area.
- `scroll-fade`: A scrolling overlay or strip fades only the edges that hide content, while they hide it, flush with the
  scroll box, with no scrollbar track and its scroll-padding the fade's size. A chip or filter strip at 430 wraps, never
  scrolls sideways; the `TabStrip` is the one exception. The page scroller reserves its scrollbar gutter.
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
  keeps across visits. Every Section starts collapsed in the panel and expanded in a wide tab, the user's toggle kept in
  page memory only. A reading expansion
  (`Show more N`, `Show all`, an unfolded text, an expanded row) resets when the page is left; an anchor behind one opens
  it. History Back and Forward restore each entry's scroll and layout choices; a fresh navigation starts at the top.
- `no-conversation-page`: No conversation pages: a session with a tab opens it; one without opens the page it sits on
  (its task, issue, review or area) and is inert when it has none; a subagent or shell critter does what its parent
  does. A clickable critter waves on hover, a sleeping one half-opens one eye instead, with no background or ring;
  keyboard focus keeps the ring.
- `no-repeated-list`: A list the hero already shows is not repeated below it.

## Separators

- `one-separator`: One line between a header and its list (`border-t` on the body); rows
  `border-t border-line first:border-t-0`. Never two lines meeting.
- `nested-indent`: Nested children `ml-4 pl-3 border-l border-line`; a status line under a row starts at the row's title
  indent.
- `wrapper-separator`: A wrapper grouping a row with nested children carries the row separator, not the inner row.
  Change rows use the shared Row with a dot slot.
- `panel-group-line`: In the panel, a nav-row group ends with its own `border-b`, as the hero does. A section between
  two lined blocks owns the line between them; the block below drops its `border-t`.
- `member-head`: Beside every message row (comment, step, event, Your move, Deliveries, the agent page) a member is its
  head at `HEAD_SIZE`; patrol's head there draws its awake pose (`messageMood`), the broken pose staying in the hero.
  One actor renders the same in events and comments.

## Type

- `text-sizes`: Body 13px; row title `13px font-medium line-clamp-2`; meta `11.5px text-mute`, items joined ` · `, state
  first in its tone (an idle state word renders mute); timestamps `11px text-faint`, in meta lines too, where the ` · `
  stays mute.
- `head-meta`: PageHead meta is the chips line under the title in the same style. A compact row's end text follows the
  meta rules; a one-line compact row centres its items and truncates its title; an end mark that would wrap it is an
  icon with a `title`.
- `meta-wraps`: A row's meta is one wrapping line, never a single item (a hero meta may be), joining only the parts
  present. Meta lines wrap, never clamp; only short items (refs, keys, ages) never break inside; an event line is one
  inline run.
- `uppercase-labels`: Small uppercase labels, panel section titles included, are
  `11px uppercase tracking-wide text-mute`.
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
- `inert-cmd`: An inert solid `Cmd` drops its fill and reads as outline `text-mute`, an inert outline one drops its tint
  and reads as `text-mute` with `border-line`; its reason, state first, is the tip and a screen-reader span.

## Controls

- `control-on-block`: A control sits on the block it changes; nothing overlays a hero's scene actors.
- `more-menu`: A `⋯` beside buttons shows only when it holds an action beyond them, and lists every button first with
  the same icon and label; one action list builds both. A hero's `⋯` always shows; a row on a read-only step or run has
  none. The Ellipsis glyph is only for the more-menu.
- `kit-and-fixture`: A new shared control, tone or animation joins the UI kit in the change that first uses it; a page
  block's states are drawn by the fixture page, whose `?state=` values `ui/src/fixtures/fixture.ts` lists.
- `solid-actions`: Actions are `Cmd`, one solid primary per row at most. A resting control is never solid `you`; solid
  `you` means armed.
- `same-actions`: A row shows the same actions and labels at every width; the panel only moves secondary actions into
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
  word boundary. A tip adding body to a title separates them with a blank line, and every surface showing one item gives
  it the same tip. A truncating title or act line carries its full text in `title`, and a row's tip starts with it. An
  icon-only button has a `title` and `aria-label`; a state dot that is a row's only cue carries its state in `title`.
  Tips, menus and the palette share one overlay surface; tips and menus share the pop entrance.
- `move-order`: The same your-move items keep one order on every surface; a menu listing them aligns its icon with the
  first line.
- `copy-and-errors`: Copy turns its icon into a `done` Check for 1.5 s, label Copied; a failed copy shows an error
  toast. A failed command's toast names its target, links an issue, task or MR, and cuts the error to one line, the rest
  a click away.
- `hunks-only`: A diff inside a row shows hunks only; in the panel a diff is a list of its files. An item's state is derived once and is the same on every view.
- `pending-and-empty`: An attachment not yet delivered shows no control that needs the server and carries an inline
  `Loader2`. Empty states use `<Empty>`; loading uses `Skeleton` or an inline `Loader2`.

## Motion and themes

- `short-motion`: Transitions under 200ms, position only for a layout move, without bounce; a state change never shifts
  the layout around it; motion beyond hover honours `prefers-reduced-motion`, which turns each event into a crossfade in
  place.
- `leave-in-slot`: An item leaving a list fades in its own slot, and no other item moves into that slot until it is
  gone; one that comes back takes a new slot. Animated chips that stay keep their slots; a re-sort swaps only the leaving
  chip with the entering one, which enters with a 0.15s tween, no spring.
- `event-once`: An event plays once, under 1s, and never blocks input: a feed event pulses its issue's stage mark, a
  stage change walks the doer, a land slides the lane chip into main, an ask raises a bubble, the user's answer walks in,
  intake held drops the sign.
- `through-director`: Every journal event goes through the director (`live/director.ts`), one queue per lane, never
  dropped or reordered, and reaches the scene only through `live/reactions.ts`; the board stays the truth once the hold
  ends.
- `fixture-subject`: A fixture state shows its subject on the real view: no other running command or act preempts it.
- `dark-and-light`: Dark theme first, light must hold too; at 430px nothing overflows, and a row wraps its actions under
  its text.
- `critter-contrast`: Critters reach 3:1 against the darkest surface they sit on (`--hover`) in the base themes; a coat
  that falls short gets a darker or lighter fill for that theme, and coats of one species differ by lightness in both
  themes.
- `text-contrast`: `--mute` text reaches 4.5:1 on the panel in every theme. Chip text reaches 4.5:1 in light: the tone
  mixed with `--fg` (80%, idle 60%) on a 10% tint.
