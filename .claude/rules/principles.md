Owner: renovator; changed only by a proposal the user applies.

# Principles

1. Script before agent: what code can decide is a script, job or patrol command; an agent only decides or analyses;
   an agent doing the same mechanical steps twice is a finding.
2. Tokens are a budget: a brief holds what its role needs and facts patrol computed; answers typed by schema; a
   prompt change shows each reached role's first-prompt tokens before and after.
3. No waiting: events over polling, parallel by default, caches keyed by content, wall time measured.
4. One concept, one name, one implementation: git, a Claude launch, a worktree, a transaction, a forge HTTP call
   each have one chokepoint; a second copy is a defect.
5. Features stand on `patrol/sdk` alone; a feature owns its names, commands, grants, jobs, events, settings and page
   blocks; root features serve the rest; adding one never edits the core.
6. A fact lives in the database: memory is a cache, a message is stored in the transaction of its change, every step
   resumes after kill -9.
7. Contracts are typed and generated: Go is the source; TS types, schemas, the config example, command lists and
   each session's grants are generated from it and checked stale; prose never copies them.
8. Everything visible, failure loud: what patrol does is an event on the page; a list shows essentials, every record
   opens a full view, every reference is a link; a failure reaches its owner.
9. The user steers: every process has the user's start, stop or switch; a user row ends only by the user's answer or
   Read, never by a render or a sweep.
10. Code small and open: packages by domain, interfaces where used, no package state, no suppressed lint without a
    reason; a non-test Go file over 1000 lines fails unless on an allowlist that only shrinks.
11. Public and site-neutral: the repo works for any developer; the site lives in `local/` and `config.yml`.
12. Pages alike and playful: leader pages share one layout; critters, jokes and playful names stay.
13. Friction becomes work: a gap an agent meets becomes an issue or instruction, not a workaround.
