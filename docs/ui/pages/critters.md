Owner: designer; loads when a step works on a page it names.

# Critters and member page

- Critters (`#/patrol/critters`, a page inside Patrol opened from its Critters row, no nav section) is the page of every
  member and nothing else: a PageHead `Critters` with a gallery/list switch kept across visits (`critters:view`, list
  by default). The gallery draws every critter large, one tile per member, a member of many swapping its variants in a
  box of fixed size (still under reduced motion), with only its nick and role under it, each opening the member's page.
  The UI kit shows the critter's poses and sizes.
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
  `CMD failed: reason` alerts with patrol's reason. Only the hero stands above the tabs; the wide tab draws no hero,
  only the PageHead and the failed-command alerts. Tabs, an empty one not drawn: Banter
  (Asks, the agent's open asks as in Your move, then the shared multi-line `Composer` on top writing to the member, messages and runs by time, newest first,
  a message showing its `Q<id>` and files, a `Q<id>` in a run's report or answer linking to it, a run showing its kind,
  result (or why it has none), report, answer, what patrol did and tokens and minutes, an open run reading `running`,
  and in its `Meta` line a `run N` `RecordLink` to the record route whose `Peek` shows the run's key fields and link counts),
  Queue (why it waits, then its waiting deliveries in the dispatcher's order, each linking its record;
  `#st-area-queue` opens it), History (the card's runs, newest first, each with kind, result, tokens, minutes and age,
  linking its run in Banter, ten shown and `Show more M` for the rest; `#st-area-history` opens it),
  Inbox (Listens to, its subscriptions, then its open deliveries, whose Deliveries head links to that member's
  Deliveries page), Jobs (the latest result of each with a strip of its last 20 runs, a total `N/M ok` and a `Peek` of each run's time and exit, a bar opening the run's record; a failed one folds
  its output, each folding `History` with no count: its runs newest first, `Show more N` for the rest, each run one line whose `job_run N` `RecordLink` goes to the record route with a `Peek` of its status, exit, started, ended, took and error), Memory (the agent folder's top-level `*.md` and
  `plans/*.md` files, the picked file's text read-only, the old text staying until the new one has loaded), Instructions (the live ones that reach it and its share of the limit), Prompt (its files: wide shows
  the chosen file's text, the panel lists them and opens one wide), then one tab per panel of its registry row: the
  docs/ui rules (`#rule-…` anchors) with the agent's text at the designer and the security checks link at the guard.
  The disk classes are a block of the store feature page, not a keeper tab; so is Tables, every schema table with its owner,
  rows and size, listed 10 at a time with `Show more M`, each opening to its newest 10 rows as RecordLinks, `Show more N` adding the next 10; the expansion resets
  when the page is left; at wide a row, anchored `#row-TABLE-ID`, picks its record on the right (`ListDetail`). A member holding the `kit` panel ends its
  tabs with a `UI kit ⤢` link to `#/patrol/feature/page/ui-kit`, which in cmux opens the kit as its own tab, its tip
  the groups and items it holds. Switching a tab or a Memory file keeps the scroll place: the tab body is at least a
  viewport tall.
