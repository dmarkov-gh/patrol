Owner: designer; loads when a step works on a page it names.

# Critters and member page

- Bridge draws both as columns under Patrol's hero (`CrittersColumns`, `nested-columns` in `docs/ui/design.md`), Lookout
  and the phone as the pages below. Column by column: Critters (26rem as a list, the desk record's width as a gallery,
  which folds to a spine once a member is entered; its search and switch on top), the agent (24rem), then a tab's
  content, or for Memory and Prompt the files (18rem) and the picked file's text.
  - The addresses are `#/patrol/critters`, `/NAME`, `/NAME/TAB`, `/NAME/memory/FILE` and `/NAME/N` for a prompt file by
    its number, `/NAME/plans/SLUG` for a plan; Lookout opens the same tab and file from them. An anchor of a tab puts the tab into the address.
  - The agent's column holds the hero's facts without a scene: the face, the state, every action as a labelled
    button, Stop as its icon, the meta line, what it is and does now, its features and failed commands, then its tabs as rows with their counts and `UI kit ↗`,
    which only Enter opens.
  - Keys: ↑↓ and j/k pick a row, all four arrows a tile of the gallery, a stop of the content or a spine, Enter goes a
    column deeper and Esc one back, `/` finds an agent, `g` turns the gallery, `i` goes to the message field, `t` opens a
    chat, `d` a sketch, `x` on the second press stops the member's one live run or closes its chat, `z` folds the hero, Space opens the actions of the agent, of a file its path to copy, and in a
    content those of the row with the focus. Where the agent's column is a spine, `t` and `d` first go back to it, and Esc
    or Cancel in that launch returns to the depth they left. A memory file that has gone says `No such file`.
  - Plans opens as the columns of `#/patrol/plans` (`patrol.md`), of this agent alone; the agent's column stays whole
    beside the plans and the picked plan's items.
- The Plans tab, after Banter, only for an agent with plans, its count the open ones: a fold per plan with its goal,
  closed of total, the time without progress and what it waits for; the first open one, or the one the address names, is
  open. Inside, the items in order, each with its number, issue, state from the database and wait; the closed ones a plan
  starts with fold to `Earlier N closed`, and the last line links the plan's file in Memory. A band parts two plans;
  the open ones stand under an `Open` row, postponed and closed plans fold under them. Each fold is a button (44px on a
  phone); each group and each item state has its icon. A postponed plan says what it starts on (`until`), or that no
  start condition is set.
- Critters (`#/patrol/critters`, a page inside Patrol opened from its Critters row, no nav section) is the page of every
  member and nothing else: a PageHead `Critters` with a gallery/list switch kept across visits (`critters:view`, list
  by default). The gallery draws every critter large and still in its usual view, one tile per member, with only its
  nick and role under it, each opening the member's page. A role of many coats shows a second, smaller critter of another
  coat behind the first, the tile's tip `Comes in several coats`; the coats are picked at random when the gallery opens
  and held until the next opening. The UI kit shows the critter's poses and sizes.
- Patrol's desk draws the same list or gallery without the PageHead: the counts and the switch (`g`) stand in the
  record's head.
- A role of many (planner, worker, chat, review, rollout) is one animal in its role's hat: planner a cat, chat a
  parrot, review a hound, rollout a dog in a hard hat; the coat varies by session key, never the species. A role of one
  has its own species.
- Critters list row (`#/patrol/critters`): a search `Name, role or topic` over nick, role and what, then groups by a member's
  first role (Leaders, Planner, Areas, Steps, Experts, Chats, Other for a row without roles) as headers, with no role
  tabs; each member appears once. A row is its critter (36px), nick and role, then what up to two lines, or for a working
  member a blue `working · KEY · KEY` line instead, several runs as a stack with `×N`; a last line of marks in words:
  `also area, step` for its other roles, `2 in inbox`, and a red `1 to look at` (failed jobs, stuck deliveries, disk
  past budget). No match reads `Nobody matches.`
- Member page (`#/patrol/critters/NAME`): a PageHead with the back link to Critters, the nick as the title and the role as a chip under it, then the shared `Hero`
  band with a scene: the critter at home, nick and state, its actions as icon buttons in the title line, one meta line
  (roles, model and effort, `writes` or read-only for an area, scope with its paths and topics in the tip, intervals),
  what it is and what it does now. The title line holds at most three buttons, the Stop of the one live run first, then
  Message (to the Banter tab), Chat and Sketch, each only where it applies: Chat for a member with
  `.claude/agents/NAME.md`, which opens a chat with the agent, Sketch for the designer; `⋯` lists them all, a Chat or
  Sketch past the third opening its launch popover from there. The hero has no Deep pass. While that chat is open Chat
  becomes Go to chat with a Close beside it (it asks to confirm: the chat hands in with /chat-done, closed anyway after
  30 seconds), and Sketch is inert with its reason as title. When that chat is the one live run, no Stop is drawn: Close
  stands first in the title line, then Message and Go to chat. Several live runs are listed under what the member is, each
  with its Stop; an area agent has one run, the rest queued. The features whose crew holds it (lead, expert, step
  agent, seat agent or planner) follow on their own `also in` line, lead ones first in the accent, each opening its page. The agent's failed commands show under the hero as
  `CMD failed: reason` alerts with patrol's reason. Only the hero stands above the tabs, in Bridge holding the
  PageHead in its band. Tabs, an empty one not drawn: Banter
  (Asks, the agent's open asks as in Your move, then the shared multi-line `Composer` on top writing to the member, messages and runs by time, newest first,
  a message showing its `Q<id>` and files, a `Q<id>` in a run's report or answer linking to it, a run showing its kind,
  result (or why it has none), report, answer, what patrol did and tokens and minutes, an open run reading `running`,
  and in its `Meta` line a `run N` `RecordLink` to the record route whose `Peek` shows the run's key fields and link counts),
  Queue (why it waits, then its waiting deliveries in the dispatcher's order, each linking its record;
  `#st-area-queue` opens it), History (the card's runs, newest first, each with kind, result, tokens, minutes and age,
  linking its run in Banter, ten shown and `Show more M` for the rest; `#st-area-history` opens it),
  Inbox (Listens to, its subscriptions, one on an issue with that issue's current state, then its open deliveries, whose Deliveries head links to that member's
  Deliveries page), Jobs (the latest result of each with a strip of its last 20 runs, a total `N/M ok` and a `Peek` of each run's time and exit, a bar opening the run's record; a failed one folds
  its output, each folding `History` with no count: its runs newest first, `Show more N` for the rest, each run one line whose `job_run N` `RecordLink` goes to the record route with a `Peek` of its status, exit, started, ended, took and error;
  the deep job's ended last run has Continue, while its conversation can be resumed, and Fresh, when it left a report), Memory (the agent folder's top-level `*.md` and
  `plans/*.md` files, the picked file's text read-only, the old text staying until the new one has loaded), Instructions (the live ones that reach it and its share of the limit), Prompt (its files: wide shows
  the chosen file's text, the panel lists them and opens one wide), then one tab per panel of its registry row: the
  docs/ui rules (`#rule-…` anchors) with the agent's text at the designer, Classes at the supervisor (its count the finding classes in work: a
  row per class, anchored `#class-KEY`, with its issues in 14 days, `was → now` after a recount, its state, issues and Fix, the issue closing it;
  what came back first, counted-only ones last without issues; `Closed` and `Under 3 issues` fold; a row opens its Fix, else its newest issue), the security checks link at the guard and Bug
  hunt at the mechanic (`HuntPanel`: the open or failed hunt, else when the next is due; Checked, each package with its
  files read, age, commit, run, tokens and issues or `clean`; Not checked, folded; both ten rows and `Show more N`).
  The disk classes are a block of the store feature page, not a keeper tab; so is Tables, every schema table with its owner,
  rows and size, listed 10 at a time with `Show more M`, each opening to its newest 10 rows as RecordLinks, `Show more N` adding the next 10; the expansion resets
  when the page is left; at wide a row, anchored `#row-TABLE-ID`, picks its record on the right (`ListDetail`). A member holding the `kit` panel ends its
  tabs with a `UI kit ↗` link to `#/patrol/feature/page/ui-kit`, which in cmux opens the kit as its own tab, its tip
  the groups and items it holds. Switching a tab or a Memory file keeps the scroll place: the tab body is at least a
  viewport tall.
