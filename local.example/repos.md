# Repositories (`../repos`)

Layout `<host>/<group>/<repo>`; each leaf directory is a git checkout.

What each repo is, its kind, tags, dependencies and limits live in `local/repositories.yaml`; read them with
`scripts/patrol repos list` (`--full` for everything) or `scripts/patrol repos get REPO`.

## Conventions across repos

How repos build, test and lint (`make help`), the service template, shared libraries and CI.
