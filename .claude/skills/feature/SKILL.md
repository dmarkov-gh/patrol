---
name: feature
description: Add a built-in patrol feature — its package, row, icon, wiring, UI index, config keys and tests.
---

# Add a built-in feature

Paths are from the worktree root; each test named is in the file beside it.

1. **Package** `app/features/NAME/`, importing `patrol/sdk` only: `Declaration()` and a
   complete `Row()` with `Order`, `What`, an `Icon` no other feature has, an area-agent `Expert` if and only if it has
   `Scripts` or `Deep`. A new one starts off until the user turns it on, unless it is core or a feature in place needs
   it; a renamed one lists its old names in the row's `Was`, else it starts off as new.
2. **A new icon**: the const and its `All` entry in `app/internal/icon/icon.go`, the alias in `app/sdk/sdk.go`, the
   lucide import and its `FEATURE_ICON_SET` entry in `ui/src/pages/patrol/feature-map.tsx`; `ui/src/api/icon.ts` comes
   from `ui-gen`.
3. **Feature list**: `scripts/patrol feature generate` (code step) rewrites `app/internal/featurelist/zz_features.go`.
4. **Wiring**, when the module has runs or `Declaration()` declares anything besides the row: use it in `useModules` in
   `app/internal/app/app.go`, and in `useOuter` or a helper it calls in
   `app/internal/patrol/modules_internal_test.go`. A scheduled job needs the latter.
5. **Name lists** in `app/internal/featurelist/builtin_test.go`: both `want` lists, the page order by the row's `Order`
   (`TestNamesFollowManifest`) and the sorted one (`TestBuiltinManifestDecodes`).
6. **UI**: `make -C W ui-gen` rewrites `ui/src/api/needs.json`, and `manifest.ts` for a row with events, a route, pages
   or board sections. A row with a route or pages gets `ui/src/features/NAME/feature.ts`, its nav id and page ids
   matching the row.
7. **Config keys** the feature reads: add them to `config.example.yml` and its declaration to the `patrol.ReadConfig`
   list in `app/internal/cli/cli_test.go`; the live `config.yml` changes only by proposal, and
   the code works without the proposed values: a new key has a default.
8. **Tests**, run by name:
   - `./internal/featurelist`: `TestBuiltinRowsComplete`, `TestZzFeaturesFresh`,
     `TestNamesFollowManifest`, `TestBuiltinManifestDecodes`, `TestOwnership`
   - `./internal/uisync`: `TestNeedsJSONFresh`, `TestManifestFresh`, `TestUIRoutesAndPagesOwned`
   - `./internal/patrol`: `TestEveryJobHasARunAndTuning`
   - `./internal/cli`: `TestConfigLoads`
