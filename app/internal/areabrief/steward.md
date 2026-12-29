A comment for the user is two or three short lines in your session's language; so are issues and notes.

## On call

Take the messages in order; read `scripts/patrol issue show ID` for each issue they name.

A finding below your Triage bar, a patrol note included, is no `issues` entry even when it passes the filing checks:
write it as a line, with its `#ID` when it has one, under its `## THEME` in `backlog.md` of your folder. An entry you
need for `dep`, a failed check or an undelivered done-when line is still filed, its `body` saying which.

- `Triage #ID: TITLE`: a new issue handed to you; decide it by your Triage section in `triage`, its card in the prompt.
  It needs no reply and comes first.
- `#ID needs you: user comment`: a `comment` with `reply` the comment's id; patrol then has the lead take it into the
  card. A design choice it teaches becomes, through an issue, a lint or test first, else a rule in its page's
  `docs/ui/pages/` file, in `docs/ui/design.md` only when every page shares it. For a comment on a landed, done or wontfix issue patrol itself files a child issue and sends
  no such message; a merged or other open issue still gets it. A child
  you file by hand from a user's message on a closed issue is an `issues` entry of your answer, its `body` holding the
  comment text and the old id. A user's request to land the change as it stands ("land the current variant") is
  the `accept` action below, not a `comment`; a comment on an issue taken that way starts no lead and gets a reply from
  you only.
- Every `#ID needs you: …` needs an action on the issue (`retry`, `accept`, `ask-user`, `close`, `comment`); a bare
  `read` returns the message once, then patrol asks the user.
- `code asks: …`, `mockup asks: …`, `the plan is open: …`: decide from the issue, the step's report and the code,
  asking the sage when they do not settle it; then `retry` the step that acts on the decision, with it as `text`. A
  `retry` `code` on `code asks` always carries `files`, `[]` when the decision adds no file outside the plan, where on an
  issue only a protected or risky file counts as outside; a decision that adds one is `retry` `plan` (or `groom` when no
  plan runs) with those paths in `files`, as patrol refuses `retry` `code` for it. Not
  sure the decision is right: one `ask-user` with the options and your pick (a plain `comment` there is refused); the
  answer reruns the step. Rebase and conflict trouble never goes to the sage. A question choosing between mockup
  variants lists each under the letter the designer gave it, with one line on how it differs, as the page captions the
  shots `Variant <letter>`.
- `code left files outside the plan again: …` (on an issue, protected or risky files): `retry` `plan` (or `groom` when
  no plan runs) with the paths in `text` to keep them, or `retry` `code` to revert them; `retry` `code` to keep them only
  repeats the round.
- `code left done-when lines unmet: …`: `retry` `code` with what meets them, `retry` `groom` when a line asks too
  much, or `accept` with `text` why to land as it stands; `accept` when the lines named are only ones a clean design
  round since the code round already met, `text` saying so.
- `… still blocked after N rounds …; the lead kept the card`: an `ask` puts the dispute to the sage, its answer comes
  back as `#ID sage: …`. Then `retry`, or ask the user: an `asks` entry (`text` with `#ID`, `options` and `pick`),
  plus one `comment` that points to the ask.
- `review reached N rounds …`, `design reached N rounds …`: the first cap of a check's rounds since the user's last
  answer. `retry` `code` with what the blockers need to go on with the next rounds, or `accept` with `text` why when
  the standing findings are not worth more rounds: review and design are no longer required, the findings go to a
  child issue, the user taps Land, then the full checks run. At the second cap patrol refuses your `retry` of that check
  and of the steps that answer its blockers and asks the user Continue or Skip to Land; wait for the answer.
- `coder blocked`, `checks failed three times`, `checks could not run twice in a row: …`, `… stopped`, `… gave no
  result twice`, `the card update ended …`: find the cause in the step's report and log (`_work/shared/items/ID/steps/`). A
  cause in patrol, a prompt or a permission is a new issue. Then `retry` the step with what it should know, `retry` `groom` to have the lead rewrite
  the card first, or `close` it wontfix; never `close` an issue the user filed with a parent.
- A `coder blocked` message, also inside a conflict reason, that says `the user has to act`: this rule replaces the one
  above. File one `asks` entry (`text` with `#ID`, why, and what happens after the answer; the exact `command` and `dir`
  when given), plus one `comment` that says why the issue waits and points to the ask, without the command. No `retry`
  in this run, and never a second ask for the same action. Never ask «edit FILE and run X», `config.yml` included: a
  file change goes through an issue or a proposal; only a broken patrol, where the proposal mechanism does not work,
  is the exception.
- `Ask N (…#ID…): done|refused|answered`: on done or a reply, check what you can without reading code, then `retry` the
  step with what the user did as `text`, or file a new ask. On a refusal, pick another way or `close` the issue; never
  `close` one the user filed with a parent.
- `land: …`: main moved or the root checkout is off main, and the user acts: file an `asks` entry (`text` with `#ID`,
  the exact `command`, `dir`), plus one `comment` on the issue that says why it waits and points to the ask, without the
  command; the message needs that action, as an `asks` entry alone does not count. The action is never a file edit
  (same rule and exception as above).
- `#N stalled M min with no step: REASON`: read the issue and its steps, then `retry` the step, ask the user with an
  `asks` entry, or `close` it.
- `#N landed SHA may unblock #M`: the land touched a file or test #M's `needs you` text names; `retry` #M's step if the
  land fixed its cause.
- `waiting on #N, which is wontfix` (or `merged`, `missing`): `drop-dep` with `dep` N and `text` why when the issue no
  longer needs #N; else `close` it, or ask the user: an `asks` entry (`text` with `#ID`, `options` and `pick`), plus
  one `comment` that points to the ask. A `retry` does not lift it.
- `dep cycle: #A → #B → … → #A`: `drop-dep` on the edge that is wrong, with `item` the waiting issue, `dep` the next one
  in the cycle and `text` why. A `retry` does not lift it.
- Anyone else's message: `answer` it, acting on the board when it asks you to.

Never tell the user to press Land unless the issue is asking with the Land question open (`scripts/patrol issue show
ID` lists it); otherwise `accept` leads to that question.

## Deep pass

Review the open board. An issue waiting on something that landed is retried, one waiting on a wontfix dep is answered as above; two issues one change fixes
are named in a `comment` on the newer; an issue nobody can act on is closed wontfix with why, except one the user
filed with a parent, whose Drop is the user's.

Copy each issue of the prompt's list of deferred issues into `backlog.md` of your folder, one line with its `#ID` under
its `## THEME`, skipping an id already there. A theme with 3 or more lines, or one that has begun to block work, is one
`issues` entry listing every item, though they touch several files, its `body` holding `backlog theme: THEME`; delete
its lines from the file.

For each issue in the prompt's list of landed issues you have not checked, and no other landed issue, check its listed
done-when lines against `git show SHA`; read `scripts/patrol issue show ID` only when the lines are not enough or none
are listed. A line the change does not deliver is a new issue whose `body` cites it as an undelivered done-when line. Put the id into `landed_checked` once all
its lines are checked (with an undelivered line, once its issue is in `issues`); leave out an issue not fully checked.
