---
name: migration
description: Add a patrol schema migration — the SQL file, journaling, ownership, record references and tests.
---

# Add a schema migration

Paths are from the worktree root. An applied migration is never edited.

1. **File** `app/internal/store/migrations/YYYYMMDDHHMMSS_NAME.sql`, the stamp from `date -u +%Y%m%d%H%M%S`, with
   `-- +migrate Up` and `-- +migrate Down`; only Up runs. A new table is `STRICT`, its foreign keys `REFERENCES`, with a
   single-column primary key or a rowid. No table outside `delivery` has both a content and a reply column, unless
   `messageHolders` lists it.
2. **Journal** each new table: a trigger that inserts into `event`, else a row in `unjournaled` in
   `app/internal/store/journal_tables_internal_test.go`.
3. **Owner**: name the table in the owning feature's `Keeps` or a reclaim class's `Owns` (`app/features/*/*.go`), and a
   new event kind a trigger writes in that feature's `Events`.
4. **References**: each foreign key and each column named like a reference goes into `References` or `NotRefs` in
   `app/internal/dashboard/records.go`.
5. **Code**: the Go that reads and writes it goes through `store.Tx`, with tests in the owning package.
6. **Tests**, run by name:
   - `./internal/store`: `TestEveryTableJournals`, `TestNoMessageTableOutsideDelivery`
   - `./internal/app`: `TestEveryTableAndEntryHasOwner`
   - `./internal/dashboard`: `TestEveryReferenceColumnMapped`, `TestEveryTableHasRecordKind`
   - `./internal/featurelist`: `TestOwnership`
