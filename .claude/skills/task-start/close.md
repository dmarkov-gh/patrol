# Close

- A user's close of a finished task → `scripts/patrol task release KEY`, then `scripts/patrol task purge KEY`; a
  refusal's reasons, the `hold:` lines of `scripts/patrol check KEY`, are named instead.
- patrol's message `Next items: …` says the task is done or dropped (its stage is done, or its Jira status is) with Next
  items still open: check how the task stands from `scripts/patrol task show KEY`, `mr KEY` and the card, close each
  item that names finished work with `task item done KEY ID -m WHY`, drop one that no longer applies with
  `task item drop KEY ID -m WHY`, keep one that is still open and say why in the reply. Never run `task release` or
  `task purge` on this message: the user's Release button does. patrol sends it once.
