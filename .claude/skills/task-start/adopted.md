# Adopted parts

`task resume` and `task new` adopt the key's branches and MRs missing from the card as parts and print one `adopted`
line each.

- Read those MRs' diffs, leave `Scope` as written and tell the user which parts were added. From `task new` on a
  missing card, read the diffs before writing `Scope`.
- Right after `adopted` lines the stage `research` is stale until patrol's next MRs job moves the task to `parts`, and
  sends you to neither step 3 nor 5 by itself; `scripts/patrol task sync` recomputes it at once and
  `scripts/patrol task show KEY` lists the parts.
- When the user keeps every adopted MR as it is and no other part is needed, store no design (`task design` refuses
  `{"parts": []}`), run `scripts/patrol task set KEY jira-synced` if `Scope` changed (on a missing card: once `Scope`
  is written and `jira-synced` run), tell the user the MR waits for them on the page and end the turn.

`check` reporting `no card` after `task resume` means the card row was lost: run `scripts/patrol task new KEY`
(NOTASK: with the title only if the header is gone); it keeps the prose, adopts the branches and MRs as parts and holds
the task; tell the user the hold waits for them.
