---
name: prompt
description: Change a patrol prompt — an agent file, a skill, the part brief or a Go brief, with its schema, grants and tests.
---

# Change a prompt

Paths are from the worktree root. The text follows `.claude/rules/prose.md` and `docs/vocabulary.md`. A prompt's
`skills:` bodies are appended by patrol for launches at its root.

1. **Where it is written**: a protected agent file or skill goes as a whole-file draft through
   `scripts/patrol propose` (code step); `.claude/worker/brief.md` is edited in W.
2. **Every reader**: the same rule goes into every prompt whose role answers it.
3. **A new answer field**: `app/internal/engine/schema.go`, the code that carries the field to its use,
   `make -C W ui-gen` for its UI type and a test.
4. **A named patrol command**: each step reading the prompt needs its grant; `checkedPrompts()` in
   `app/internal/gate/agentverbs.go` lists the readers (`TestStepAllowlistCoversTheAgents` in `./internal/gate`). A
   changed grant rewrites `app/internal/roles/testdata/resolved.golden.json` with `-update` (`TestResolvedGolden`).
5. **Frontmatter and `app/internal/agents/agents.yml` rows**: `TestAgentsJSONFrontmatter` (`./internal/session`),
   `TestAgentsMatchFiles` (`./internal/roles`), `TestRowsMatchAgentFiles` (`./internal/agents`). A change of agent rows
   also rewrites `app/internal/roster/testdata/team.golden.json` with `-update` (`TestTeamGolden` in
   `./internal/roster`).
6. **A changed Go brief**: rewrite the goldens under `app/internal/*/testdata/prompts` with that package's golden test
   and `-update`.
7. **A test that reads a protected file** sees the old one: run it as
   `scripts/withdrafts --draft PATH=DRAFT W ./internal/PKG TestA`.
8. **Size**: report each reached role's prompt size in bytes/4 before and after.
