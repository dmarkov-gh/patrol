---
name: find
description: Find where something lives across every repository under `REPOS` — a function, an endpoint, a config key, a metric, a Kafka topic, an error text, who calls what — and answer with the exact locations and one line of what each does. Use for `/find <what>`, or when asked where something is implemented, used, configured or logged across repos.
argument-hint: <what to find>
---

# Find

`$ARGUMENTS` is what to find. Answer with locations, not with the code.

1. **Where to look.** Pick the groups from `scripts/patrol repos list` by what is sought; everything when
   unsure. Then `scripts/patrol repos-sync` their checkouts not yet synced in this chat. A repo the map names but
   the dir lacks → `glab api "projects/<group>%2F<repo>/search?scope=blobs&search=<text>"`.
2. **Search** with `rg -n --glob '!vendor' --glob '!node_modules' --glob '!.claude' <pattern> <dirs>` by yourself
   when the pattern is literal and the group is one; else one Explore agent per group in parallel, each asked for
   `path:line — what it is` lines, no file dumps. Start with `rg -l`, then read only the hits that matter.
   A symbol → definition first, then callers; an endpoint → route, handler, client; a metric → where it is set,
   the board panel and the alert rule.
3. **Answer** in the user's language:
   ```
   <what> lives in <repo> (<path:line>): <one line>
   - <path:line> — <role: definition | caller | config | test | board>
   …
   Not found in: <groups searched>
   Next: <where to read, or what to grep for the next question>
   ```
