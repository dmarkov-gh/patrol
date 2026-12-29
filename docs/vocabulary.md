Owner: scribe; loads where a brief names it: every issue step and the area runs of scribe, designer and renovator.

# Vocabulary

One word per concept in prose, UI strings, help text and prompts; an id in backticks stays as it is.

- app: the whole program, binary, loop and page; patrol: the app's own member, which owns jobs, acts on MR events and
  subscribes to events.
- page: the app's UI; Board: a leader's page of its items in work as an expanded stepper; Dock: cmux's own word; panel: a block of a page for one subject.
- live page: an issue's own page, served by vite from its worktree over demo data until its land or close, and a
  Sketch's; preview: a page built from a worktree, which stops by itself. The app's running page is only "the page".
- Lookout: the page's narrow layout, below 1280px wide and on a paired phone at any width; Bridge: its full layout, from
  1280px.
- sidebar: the cmux sidebar (`cmux/patrol.js`) that starts the loop.
- team: the members the registry `app/internal/agents/agents.yml` lists; member: one of them, an agent, patrol, the user
  or a chat.
- agent: a member with a prompt file (`.claude/agents`, the planner's skill); session: a claude patrol launched.
- role: what an agent is for, set in the registry: step, expert, area, leader, planner or chat; one agent may hold
  several.
- run: one execution of an agent (a step, an expert call, a deep pass, a message) or of a job.
- deep: an agent's analysis pass over its whole zone, queued by its feature's deep job `FEATURE/deep` on its `Deep` interval, the
  user's ▶ or the renovator's `deep` block.
- bug hunt: the mechanic's weekly read of a few packages of patrol's code for bugs no failure has shown, a run apart from
  its deep pass.
- planner: the task's agent for research and design (session kind `planner`).
- instruction: a text for the readers of its target (`patrol instruction`).
- target: whom an instruction is for, declared by a feature with its readers, whether it takes repos and its
  lifecycle: standing (a rule while it is on) or request (work a task takes and finishes per repo); never a slot.
- offer: a task the foreman proposes to the user from free requests, answered Start or No (Not now, which keeps the guide, for guides only); a proposal is a file's or an
  instruction's. A request is free while no task, open offer or running chat holds it.
- task: Jira work, "Jira issue" only where Jira is meant; issue: an item of the steward (patrol's own work).
- epic: a Jira epic; one the user leads has an epic card, child tasks and a planner that splits it into tasks, and no
  parts or worktrees; its children stay tasks.
- item: an issue, a part or a review; part: one repo's change of a task; review: an item for someone else's MR only,
  the reviewer's check is "the review step"; a part's step `team-review` reads "team review".
- plan: an area agent's file `plans/<slug>.md` with a goal and numbered items, open, postponed or closed; plan item: one
  of them, filed as an issue or not filed yet; plan mark: the slug and item number on an issue's row and page.
- expectation: the gain an issue promises, a Health figure with its value now, the value it should reach and the days
  after land, which patrol reads at its due (`Expected gains`, `expected gain` on the page); outcome: met, not met,
  worse or too little data.
- Next item: a line of a task's Next checklist (`patrol task item`), never "item" alone.
- leader: the steward, foreman or inspector; intake: a leader's switch for
  taking new work and for the next step of its items in work; hold: a task kept from new parts; route: a part's steps.
- resting: a leader's state word with its intake off and nothing running or asked.
- nick: an agent's name on the page; critter: any actor of the app (agent, patrol, script, the user) with its look, kept
  in `app/internal/agents/agents.yml`; Critters: the page of the members.
- design: a task's parts, approved by the user; draft: the editor's texts of a part.
- workspace: the cmux container; tab: a thing in it; terminal: a plain shell tab only.
- chat: a conversation without a task, parked or resumed; research chat: a task's own interactive session, row `chat-KEY`.
- agent chat: the user's interactive session with one agent (`patrol agent chat NAME`), row `chat-agent-NAME`; it holds that agent's area runs while open.
- review chat: the user's interactive session with the reviewer on one review (the page's Chat), row `chat-review-ID`; it holds that review's steps and worktree while open.
- agent ask: an agent's request for an action only the user can take, with its text, command and directory, shown in Your
  move and answered done, refused or with text (`patrol area asks|answer`); "ask" alone also names the planner's question
  (`task ask`) and an expert call (`patrol ask`). Decision ask: an agent ask with 2 to 4 options and the agent's pick,
  answered with an option, with text or refused; it approves nothing.
- deputy: the script that has an ask's approvers judge it, answers it on their verdicts or by rule, within the level
  the user chose; it has a critter, a nick and a model but no role, and judges lands,
  mockups, capped rounds and stuck steps itself in its own run; off until a level is chosen.
- short list: the paths whose change only the user lands, with no agent's verdict.
- the deputy's rules (`Rules` on the page): the instructions of the target `issues.deputy`, which its approvers read
  with every ask; told item: the deputy's record of what it did or left to the user on one ask or step, with no
  name on the page; take: the user keeping an ask from the deputy with `I’ll answer`. Retired: deferred check, standing
  decision.
- summary: the deputy's report of what happened since the last one the user read, in patrol's facts and an `editor` run's
  words; `summarize` asks for one, `Read` marks it and the older ones read.
- recheck: guard's answer, for every 10 issues whose Land ask the deputy answered on a verdict, on whether each answer was
  right and whether the change widened agents' rights; never "check".
- finding class (`Classes` on the page): the findings of reviews, designs and checks with one rule, check or fault,
  counted by the issues that met it in 14 days; supervisor answers one that repeats with an issue or why none.
- approver: the steward or deputy a rule names for an ask; verdict: an approver's typed answer on one ask, the change
  or card version it judged with it, matched against the user's own answer.
- crew: the block of sessions on a hero and the wide page, and a feature page's block of its lead, expert, step agents,
  seat agents and planner, each with its duty; one member stays a session.
- banter: the block of an item's or agent's comments, messages and runs (`Conversation` in code).
- groom: the lead's analysis; attempt: a retry counter (JSON `attempt`).
- stage: a task's stepper (research, design, parts, release, done); step: an item's flow (JSON `step`); state: an
  item; status: external things (MR, review, rollout).
- check: a named entry of a feature's `checks:` in config that reads one outside condition on its own `every`, no job drives it; a
  part's `checks` step stays a step.
- feature: a named gate of the app (the Go row each feature package declares, collected by `app/internal/featurelist`), live and ready by the features it `needs` and the
  checks in its `live` and `ready`. It owns its checks, jobs, settings (tuning keys), event kinds and pages, and names
  a lead (the leader of its items) and an expert (the area agent that runs its scripts and deep pass, only where it has
  them); steward issues change every feature.
- event: a row of the journal (`event`): something that happened, with a kind, an item or task and a payload.
- subscription: a request, standing or one-shot, to hear of events of a kind, item or task, or at a time; the
  subscriber is an agent, the user or patrol.
- delivery: one message to one recipient (`delivery`), queued → delivered → read, or failed; a question, action,
  proposal or instruction also has a conversation, open → answered or closed; channel: how it reaches the recipient
  (`run` or `session`).
- stop ends a session, purge cleans up a finished task, delete erases a record.
- unread: notifications only; an agent state patrol cannot read shows "state unavailable" (`unknown`).
- slot: one of `issues.parallel`; in work, of an issue: taken and not yet landed or closed, with or without a slot; yield:
  give up the slot and stay in work.
- seat: an agent's hire by one feature, with that feature's grants, instructions and settings (`coder@issues`); never a slot.
- coder: the role that codes an issue or a part; "lane" stays out of prose (`-l LANE`).
- job: mechanical periodic work with an owner, patrol or an agent, whose runs are kept in `job_run`: a feature's timed
  pass with a row on the page (`patrol send refresh`, each feature's `jobs` block), a loop, which runs for the life of the
  process without a period or a page row, a feature's script under `scripts/jobs/<feature>/` with its own period and
  timeout, or a feature's deep job `FEATURE/deep`; refresh: running a job; "CI job" only where GitLab is meant.
- ship: squash and push, the page then says "Merged"; land: the steward only; release: a tag; deploy: a rollout in
  user text.
- devkube: a kind namespace a part's test step leases; the page says devkube.
- Power: the wide widget of what patrol starts and stops itself.
- setting: what a feature is set by, a switch or a key of config.yml, on the page's Settings, never "Config" there. Its
  signs: "set" or "by default", whether a value was chosen; "instantly" or "after reload", when a change acts;
  `config.yml`, `patrol.db`, a `.run/` file or "browser", where it is kept. "empty": it has no value; "waits for reload":
  the key is changed in the file and not yet in effect.
- switch: the user's on or off of any feature (`feature on|off`, "turned off"), never a failure; also any setting kept
  outside config.yml that the page changes (`Module.Switches`); power's auto switch is "auto".
- held: a feature that is not live, and its jobs; the page says held, never offline.
- tailnet entry, LAN entry: the two ways a phone opens the page, through `tailscale serve` and through patrol's own TLS
  port on the home network, which the user turns on in the LAN block.
- device: a phone paired to the tailnet or LAN entry or a desktop browser admitted by a key URL, kept in `remote_devices`;
  pairing: a device joining by the QR and the code the user types on the desktop page; transport: which entry a phone
  uses (`serve` the tailnet one, `lan` the LAN one), a paired phone and a pairing belonging to one; "paired" names only
  a device.
- passkey: the WebAuthn key a paired phone registers once, kept on its device row; one accepted confirmation opens a
  window of `remote.confirm_minutes` in which every action of the phone passes without another. "Pocket page" is retired:
  a phone gets the full page.
- LAN certificate: the certificate for this Mac's Bonjour name, kept in `.run/remote-lan/`; CA file: its CA, which the
  phone installs as a profile; phone check: the 10-minute test page on the home network that registers and asserts a
  throwaway passkey, never called pairing.
- card: the task and epic card only (JSON `card` of an issue).
- pull request: one on patrol's own GitHub repository only, everywhere else MR; never "PR" or "merge request" in text.
- Retired: HQ (planner), robot (job), wake and a subscription used as a wake (subscription), patrol page (page), dev env
  and test env (devkube for the namespace, test and tester for the step), area as a thing (an agent; area names only the role),
  wide mode and wide tab (Bridge; `?bridge` marks only the tab the switch opens), panel mode and the 430 panel (Lookout).
