Owner: designer; loads when a step works on a page it names.

# Hero, scene and crew

The hero of the leader pages (`#/issues`, `#/tasks`, `#/reviews`), Patrol (`#/patrol`), a task (`#/task/KEY`), a
review, an issue, a part (their routes in `item.md`) and a member (`#/patrol/critters/NAME`). The scene's spots come from the spot registry
(`ui/src/scene/spot-kinds.ts`, laid out by `ui/src/scene/scene.tsx`), the band by `ui/src/scene/hero.tsx`.

- A hero is the one `Hero` component, a full-bleed band in both layouts: scene, title with state word, act line, issue
  or repo rows, buttons, crew. In Bridge the band is `px-6 py-4` and holds the header bar (`HeroBand`) and the page's head
  (`HeroHead`): the bar and under it the scene, its critter 1.3 times larger (`BigScene`), sit left, and the
  head, title, act line, page slot and crew right. Both columns start at the band's top: the page head or title line is
  level with the header bar whatever stands under it, and everything under it grows downwards. The scene under the bar is 200px high in every state, the halo under
  the critter inside it. On the main pages the hero and the crew are page blocks (`shell.md`); a leader hero's waiting rows are Lookout only. The crew (`CrewSlot`) draws every critter head, wrapping. A leader hero's mini Board shows only
  in Lookout, Bridge drawing the Board block.
- On the four desks in Bridge `z` folds the hero to one 48px row and unfolds it, one choice for all of them, kept across
  reloads; Lookout, a paired phone and every other page keep the whole hero. Wherever `z` folds it, a `z` pill with a
  chevron on the band's bottom line, centred, folds and unfolds it by mouse; the hero's Space bar stands under it. In a
  window below 800px high the hero of a desk is always folded, with no pill, `z` does nothing and `?` leaves it out: the
  kept choice returns in a taller window. A desk's hero
  too tall for the window scrolls inside its own box (`HeroBox`) under the header bar, the edges that hide content
  faded; a focused block comes into view whole with its frame. The row holds the header bar, the critter at 28px (away or off its empty scene or lamp), the name, the work dot and state word with the act line in its tip, the
  `N in work` chip, the spots as chips, a divider, the crew as heads, and `⋯` with every button; an
  open form stands under it. The state word and a ref are never cut; the row is 48px whatever comes and goes.
- The `N in work` chip is the size of a spot chip, in `fail` when an item is stuck, reads `fail` or failed its current
  step. It links the leader's Board; its `Peek` lists every item with its ref, title and stepper, ten rows high, then
  scrolling.
- The folded row's two groups, spots and crew, each show at most 2 items below a 1488px window, 4 below 1728px and 6
  from it, then a `+N` that counts the hidden ones. The spots' least is one chip, from 1728px two. Where the row
  is short it gives way in this order: the chips past that least, the heads down to two, the second head, then each
  group down to its icon `+N`, the crew first. The `N in work` chip never gives way.
- A row chip is the spot's icon and a count or a short state, mute, a failure or refusal in `fail`; its name and the
  whole spot are in its `Peek`. Chips stand in the order of the spot kinds (`SPOT_KINDS`), so one keeps its place while
  its spot is on screen. The spots' `+N` turns `fail` when a hidden spot failed; a group with no item in sight puts its
  own icon in its `+N`.
- A `+N` opens the group's panel over the desk, right under the row, on Enter or a click: the spots at full size, or the
  crew's heads with their cards. `Open spots` and `Open crew` lead the actions Space opens on the frame. The
  panel's head holds the group's name, its count and the fold button with its key `z`; its body scrolls without a bar,
  the edges that hide content faded. The desk does not move; under reduced motion the panel only fades. The footer's `⏎`
  names the button Enter presses, `open` for a link or an agent, and says `Press ⏎ again` once the button is armed.
- The fold's height turns in 180ms while the content fades in; reduced motion keeps the fade alone, and nothing replays on
  unfold.
- An item page (review, issue, part) draws the item hero of the agent at work: the running step's agent, else a working
  item's newest step's agent, else the kind's idle default (review: the reviewer, issue: the steward, part: the planner
  of its task). A part waiting on people (team review, the merge) draws the idle default and says its wait in tone
  `idle`, never `On it`. An item hero goes away after 15 idle minutes like any critter. A leader page draws its leader.
- Only the page slot (stepper, meta, crew, extra buttons) grows, animated; the rest keeps its size, the act line's
  included whether it has text or not. Spots shrink and truncate, never clip.
- The title line holds the name (cut to one line, whole in its tip), the work dot, the state word, the second state (a
  mute note; a leader's slots show there as sockets, one per slot up to 4, filled only by the items the server counts
  as holding a slot, dropping in on a spring and leaving at once, `N/M slots` for more; the steward's groom and land
  fill none), at most 3 icon-only buttons the page picks, each with its text in the tip and `aria-label`, and `⋯`, a
  button past the third in `⋯` only. The work dot is the nav tab's `NowDot`: on Patrol and the leader pages it takes
  the tab's state and flash; on task, review and member it reads the hero's tone (pulsing in `work`) and flashes green
  or red when a step of the task's parts or of the review, or a run of the agent, ends. Away or off, it is still.
- The act line takes its act's tone (`you` for a wait on the user, `fail` for a failure), else `text-mute`; it is an
  18 high row, empty when it has no text, absent only on a compact hero. When the state word names the user (`asks
  you`) the line drops the "waits for you" lead. It is never blank on a member: `working` the act (`#ID · step ·
  age`), `idle` the last run, `away` when it is back, `off` how to turn it on; a quiet leader reads `intake on · …` or
  `intake off · …`.
- A state word is a state, never a verb: `idle`, `working`, `waiting`, `asks you`, `apply`, `finishing`, `resting`,
  `stopping`, `off`, `away`, `not responding`; a turn the planner ended with nothing open reads `waiting`. The act line
  says what runs now and what it waits for, with `#ID`s.
- A leader reads `working` or `finishing` only while something runs: an agent step, patrol's checks, make,
  ship or post, a planner's turn or the leader's run, for the steward a landing too. With the intake off and nothing
  running or asked it reads `resting` and the act line says what the items wait for.
- Intake is one toggle icon beside the title: held, no issue starts, work in hand goes on, the state reads `finishing`
  while something runs and a pause icon stands beside the critter. A steward start is inert, with its reason, while intake is held or the
  steward clears; every start is inert while patrol stops; a network start (Start, Start planner, Start all, Review
  now) is inert with the reason `patrol offline` while patrol is offline.
- A hold the leader settles has no hero row: it shows in the act line (`<leader> decides #ID`) and on the Board with a
  stuck mark; `waits for you` never names it. A held issue the user must answer is one hero row in Lookout,
  `<leader> asks you` in the you tone with `Answer`; its full reason shows only on the issue page. A held issue with an open question (an
  ask, or the leader's unanswered comment) reads `asks you` with the `asks` pose; the leader's unanswered comment moves
  only the hero and the issue page, not the Your move count or filter, since such a comment can be a report.
- The critter stands centred, unlabelled, on a soft canvas halo in the hero's tone: `work` shimmers, `you` pulses,
  `fail` interferes, `done` and `idle` stay still, `idle` faintest; it draws only while on screen and the page visible,
  one frame under reduced motion. An agent off or away leaves an empty scene with no light, which answers a click.
- The scene shows every live process of its page, each a spot of its set's kinds; a scene may override a kind's label,
  icon or size (the steward's Patrol spot is the `talk` kind labelled Patrol). The UI kit's Spot kinds draws every kind.
  The steward's own subagents and shells, and a task's planner experts, stand in the home zone as guests.
- With no spot but the Mac's, the steward says its state (`All clear`, `On a break`, `On it`, `Waits only for you`, `Not
  responding`); off, `Lights out.`, then `Still nobody.` once its lamp is lit; away, its empty scene's say; Patrol says
  `Watching` or `Disconnected`.
- A spot shows current work only, a result a few seconds at most, the Mac spot aside; it is frameless (`raised` tint,
  rounded). A say is one block of two lines at most, cut with its whole text in the tip.
- The Mac spot is a standing state on every hero, the away one too, never at off: a low battery in `fail`, Low Power
  Mode, who else holds the Mac awake (the first by name, `+N` for the others, all in the tip), in that order, with no
  spot when there is nothing to say. Its first line is its head and its chip. It links to the Mac block of the os page.
  Alone, it stands under the say, which stays; beside work it has only cells the work leaves free, else a mini chip.
  With a low battery it always has room for all its lines and leads the folded row: work spots move once as it comes and
  shrink to one row, below their usual least, and only those that still do not fit go to the strip. Once the battery
  line is gone, a spot below its least takes it back as cells are free.
- On the spot grid a spot keeps its cells while on screen, and its size unless a new heavier spot finds no free cells:
  then lighter ones shrink to their least where they stand. A new one takes free cells, else the cells that shrinking
  frees, else goes to the mini strip; a leaving one fades in its cells, which are free only once it is gone. A mini chip
  keeps its slot while on screen, a leaving one leaves its slot empty and a new one takes the first free slot. After 5 s with no change to the strip, and with no pointer or focus in it, the chips slide
  together to close the gap. The grid's four rows and the strip keep their height.
- A spot loses nothing by shrinking: a spot below its full size and every mini chip open a `Peek` holding the spot at
  full size; the `+N` chip's card lists the hidden spots at full size. A spot at full size has no card, a chip no
  native title.
- The Talk spot is one session's exchange with patrol: the command in mono (`› patrol issue list`) and the head `asks`
  while the envelope flies; then the answer replaces it (`‹ 14 open · 2 working · 1 asking`, head `answered`), held 6 s
  after it first shows even when a newer call arrives. A refused call shows `✕` and the hook's reason in the fail tone
  (`denied`). A message to the session shows its sender and text (`says`). The patrol scene's Talk spot names the
  session and draws its critter, rollout checks included; a pair leaves the scenes after 3 min.
- The steward's `Outside slots` spot holds a chip per issue at work outside the slots (triage, groom, land), dropping
  in on a spring and fading out when the work ends; chips that do not fit scroll inside the spot.
- A leader's hero draws what just happened (reduced motion: the end state only): a run of the leader that ends flies a
  dot from its run spot to the critter, `done` green or `fail` red, and the critter takes that pose for 1.4 s; a new
  spot gets a dot from the critter. A step of an item that ends flies a dot from the item's slot socket to the critter
  and lights the background in its tone, no pose change; a stopped step or closed run draws nothing. In Lookout a new your-move
  row turns the critter to `you` with the ⇊ cue for 1.6 s. What the first board holds draws nothing.
- The steward's scene, the away one too, holds the deputy's spot while it judges or a summary is unread, never at off:
  a spot two columns wide, laid out as any other, with the deputy's nick in its head, its critter and a chip per issue it
  judges. A chip opens the issue; the head and the critter open the deputy (`issues.md`). The head adds `judging`, else
  `new summary`, on a wide spot only. The level is in the tip.
- An issue page's scene holds the deputy's spot only while it judges that issue, with no issue chip for it; folded, its
  row draws that spot as a spot chip, `judging`.
- The folded row draws the deputy after the `N in work` chip, before the spots and not as a spot chip: its critter at
  28px and `lv 2`, its words in the tip; it is never cut, the spots and crew share what it and the chip leave. An unread
  summary puts an accent `1` on the corner of the critter in the spot and in the folded row, also while it judges.
- A verdict or rework not yet seen puts the deputy in the steward's mascot place for 6 s, once, when the Issues hero is
  next visible within 10 min of it; its tip and a click are as the spot's, also over an away steward; a feature off
  keeps its lamp. Judging alone does not, and what the very first load holds plays nothing. Title, state word, slots and
  actions stay the steward's. Each arrives in 180ms, at once under reduced motion; reload, fold and unfold repeat no
  played one.
- The deputy is a heretic hunter owl: a tall buckled hat, a red eye implant and a scar. Head and outfit grow with the
  level: at 1 a red hat band, a lit implant and a black cloak with a red lining; at 2 sealed scrolls on the brim, a
  cable, a seal and a tome; at 3 a red feather, gold trim and a glowing medallion. At off, as with no level
  chosen, the implant is dim and it sleeps. It reads a parchment while it judges, seals it on an answer
  and burns it on a rework.
- A critter with nothing busy and no run for 15 minutes is away, a `resting` leader excepted: its role's empty scene
  stands in the home zone, the state word reads `away` in `idle`, and the stage says the scene's say. The mechanic's
  garage rolls its door up on a click (`Tinkering in the garage`); the inspector's board pins a sticker per click and
  drops them all on the twenty-first (`Pinning notes`); every other role leaves a steaming mug that warms on a click
  (`Gone for coffee`).
- A feature not live or not ready lights no critter: a lamp hangs in the home zone with a wall switch, its tip the
  holder; the stage says `Lights out.`, and the switch lights the lamp in its own warm light, `Still nobody.`.
- Patrol's robot is alive in its hero: its pupils follow the pointer over the band (the head tilting a little, both
  returning to centre when it leaves), it blinks every 3–6 s, breathes, and hops on a click with its antenna flashing.
  Its pose follows the tone with a 300ms transition: `work` types bits off its panel, `fail` is broken (a blue screen,
  sparks; `rest` is the calm portrait), `done` is pleased on its charging pad, `you` turns an arm up, `idle` sleeps.
- The steward's, foreman's and inspector's critters are live the same way, each with its props: the beaver drills the
  ground with a two-handed drill, the pelican steers a big wheel with both paws between bow waves and splashes (a click
  yanks the wheel once), the chameleon scans; `done` shows happy eyes and a sparkle, `fail` a sweat drop and its fail face, `idle` sleeps, `you` turns toward the page slot with a ⇊ cue. The planner's, chat's, review's,
  rollout's, scout's, kitten's, coder's, user's, editor's, architect's and scribe's critters and the area roles' (designer,
  renovator, mechanic, guard, keeper, curator, treasurer, supervisor) are live in their heroes too. Away, off or reduced motion stills them; a critter outside its hero (crew, rows, banter) is not live.
- The scout, reviewer, review, lead, tester, user and sage hold their prop in both paws, which move with it. At work
  each acts: the scout swings its lantern and flares the light, the reviewer sweeps its lens, the review sniffs with
  its lens and wiggles its flaps, the lead runs the tape out and back with the reel turning, the tester swoops its net
  at a beetle, the user beats the stamp over steaming coffee, the sage rolls the scroll out and writes. A click at
  work gives each its own sharp move and the work goes on; in `done`, `fail` and `idle` a click flourishes, shivers or
  nudges the prop and hat. Faces differ by critter in `work`, `done` and `idle`; the review's flaps and the sage's
  wizard hat lift on `done`, droop on `fail` and sink asleep.
- The editor, kitten, coder, architect, planner, worker, chat and mouse hold their prop in their own paws too: the
  laptop's paws sit on its base, the editor's and the architect's right paw holds a pencil or a blueprint roll, the
  kitten's two paws hold a ball of yarn. At work each acts: the editor scribbles with the pencil, the kitten rolls the
  yarn and unwinds the thread, the coder hammers the keys under scrolling code with the headphones bouncing, the
  architect unrolls the sheet, the planner ticks a checklist under a gleaming badge, the worker sends music notes off
  bobbing cups, the chat pops a bubble under a bobbing visor, the mouse moves a pointer over the screen and clicks. A
  click at work gives each its own sharp move within half a second and the work goes on (the pencil flips, the sheet
  snaps open, the keys slam with a screen flash, the cap tips, the cups jolt, the bubble swells, the pointer
  double-clicks, the yarn hops); in `done`, `fail` and `idle` a click flourishes, shivers or nudges the prop and hat.
  Caps and headphones lift on `done`, slide on `fail` and sink asleep, the lid closes and the cup lights dim. Faces
  differ by critter in `work`, `done` and `idle`. At reduced motion the pose stands still.
- The area critters (designer, badger, squirrel, magpie, monkey, lemur, tortoise, duty), the chameleon, supervisor,
  pipeline, rollout, patrol and shell hold their prop in their own paws, which move with it; nothing hangs beside the
  body. At work each acts: the designer brushes dabs off its palette, the badger pulses its shield and flickers the
  torch, the squirrel sweeps dust, the magpie rocks its box and sweeps the loupe, the monkey turns the key under a
  flickering lamp, the lemur slides the beads, the tortoise walks its route along the map, the chameleon sweeps its
  loupe under the scan line, the supervisor sweeps the binoculars with glints, the pipeline ticks its checks one by one,
  the rollout sways its whip antenna under a blinking beacon and fading arcs, patrol types under a running scan bar and
  the shell blinks its caret. A click at work gives each its own sharp move within 0.6 seconds and the work goes on
  (splat, bash, swish, hop, twist, rattle, snap, zoom, lift, stamp, burst, a printed prompt line). Faces and hats
  differ by state: the beret's pom, the helmet's lamp and the rollout's beacon bob or blink at work, the hats lift on
  `done`, tilt on `fail` and sink asleep with the lamp and beacon dimmed. At reduced motion the pose stands still.
- A head carries the state by its antenna and reacts to hover. A sleeping critter does not wave on hover: it peeks with
  one eye.
- A critter reads by its role (its hat) and its kind (its animal). Its pose is a body id (`sit`, `work`, `cheer`,
  `slump`, `point`, `sleep`) and a head id (`look`, `shut`, `happy`, `worried`, `fail`, `asks`), one vocabulary for
  every critter. Only a writer (editor, architect, planner, scribe, chat, worker, a part's coder) holds the laptop, in
  its own paws; every other critter holds its job's prop in both paws at the laptop's size. The issue and part coder is a capuchin in headphones
  with a laptop, its coat by model; the mechanic is a brown monkey in a hard hat. A subagent acting for a session takes
  that session's species without its hat. The user is a roster critter: it enters a scene when patrol sees the user
  act (answer, Apply, approve, comment).
- Work tied to an issue lives on its stepper row: each doer under its stage; an expert (sage, designer, lead,
  architect) called on a stage stands under it with a mute dot. The stepper draws patrol's registry stages less those
  the issue's shape skips; the designer stands under its running step's stage, mockup or design (no dot). Roles,
  critters and stages come from the registry; the page keeps no copy.
- A page shows an item's stage once; with a stage in the hero, its rows carry none. The Steward hero carries a lane per
  issue in work or in groom, at most four, then a `+N in work` link to the Board: `#ID`, then equal stage cells, each
  its doers (at most 3, 2 below 480px, then `+N`) with their working tool over a track of mark and label. A doer walks
  to its new stage; an ended step flashes its stage done or fail; a step back draws a return arrow; a repeated stage
  carries `×N`; a stage links to its last step on the issue page.
- Stage cells share column tracks across a hero's rows; a stage a row skips is struck through in `text-faint`. A cell's
  critters may overhang its connector but never widen the row, and a stepper row never overflows the hero at 430.
  Outside the hero a stepper is one inline row at the meta size.
- A stage whose last round failed shows a fail-tone `X` until it runs again; its tip gives round, result, tokens and
  minutes, then what its step said, cut at 140 characters. Below 480px only the current stage keeps its label. A
  waiting issue's state names what it waits for (`waits for #12`). A stage with busy doers shows a dot, not a check;
  both layouts take the current stage from the task's latest running step.
- A critter run (stepper row, state word) and every crew share one order: issue first, then the parent link; shells
  last within each owner group. A pipeline's nested agents stay flat beside it. Runs at 18px or smaller sit `gap-0.5`
  without overlap and never grow their line box; a shell's robot coat stays apart from Patrol's.
- Crew shows on every hero, scoped, with the empty text `Nobody is working here.`: Steward its issue steps with their
  subagents and shells, Reviews all review steps, Tasks the planner and steps of every task, a task its planner and
  steps, a review item its own steps, Patrol every running top-level session, headless rollout checks included.
- One view: every member's critter head, wrapping, with no Crew label; a folded hero's row draws heads, then `+N`. The
  card names the feature as a fact; an agent or shell has its session's, a chat no feature started has none.
  A tip reads `#ID · role · feature · what it does` and never says where a click goes; a tip listing members
  (`+N`) shows each on one line, cut at a word boundary. A click or a tap on a crew member opens its card in every layout: the facts
  (role, a session's state, a chat's profile, feature, model, running, tokens, context, a shell's command when its name
  is not it) and the actions Terminal, Open page and Stop, each drawn only when it has one, Stop
  on a second press, one the phone may not send inert with its reason. An armed action names its second press: Enter
  in Bridge, a click in Lookout, a tap on a phone. In Bridge the keyboard's focus alone shows the facts; when the
  focused agent ends, its card closes and the focus goes to the crew's frame, or the hero's with nobody left. A hero partner opens its own tab, else its page.
- A card's role is the role its critter plays (`pipeline`, `sage`, `explore`, `agent`, `shell`), never the agent type;
  the "what" drops a leading role word. The model reads `model · effort`, `med` for medium.
