# Prose rules

Comments, docs and prompts state what is, never the history of a change or the reasons behind it. Each of these is
a fault:

- a comment restating adjacent code or narrating steps, rationale prose, a banner or TODO/NOTE marker, a ceremonial
  Args/Returns block, a comment block over the repo's limit;
- a README, SUMMARY, CHANGELOG or notes file the plan did not ask for;
- a rule removed as a duplicate without a cite of where it still lives (file and line);
- where the repo's `CLAUDE.md` has a Vocabulary section or names a vocabulary doc (patrol's: `docs/vocabulary.md`): a
  word a person sees (UI string, help text, prompt, message) that the section retires, or a listed concept said with another word.
