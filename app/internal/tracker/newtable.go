package tracker

import "context"

// placeRule is one place or rule an addition has to meet, paths repo-relative; File is empty without an edit, Test and
// TestFile when no test enforces it.
type placeRule struct{ File, Rule, TestFile, Test string }

const (
	featureRows   = "app/features/*/*.go"
	journalTest   = "app/internal/store/journal_tables_internal_test.go"
	recordsTest   = "app/internal/dashboard/records_internal_test.go"
	ownershipTest = "TestOwnership"
)

func newTableRules() []placeRule {
	return []placeRule{
		{
			File:     journalTest,
			Rule:     "add a trigger that inserts into `event`, else list the table in `unjournaled`",
			TestFile: journalTest,
			Test:     "TestEveryTableJournals",
		},
		{
			File:     featureRows,
			Rule:     "name the table in the owning feature's `Keeps` or a reclaim class's `Owns`",
			TestFile: "app/internal/app/owners_internal_test.go",
			Test:     "TestEveryTableAndEntryHasOwner",
		},
		{
			File:     "app/internal/dashboard/records.go",
			Rule:     "add each foreign key and each column named like a reference to `References` or `NotRefs`",
			TestFile: recordsTest,
			Test:     "TestEveryReferenceColumnMapped",
		},
		{
			File:     featureRows,
			Rule:     "list a new event kind a trigger writes in the owning feature's `Events`",
			TestFile: builtinTest,
			Test:     ownershipTest,
		},
		{
			Rule:     "give the table a single-column primary key or a rowid",
			TestFile: recordsTest,
			Test:     "TestEveryTableHasRecordKind",
		},
		{
			Rule: "no table outside `delivery` has both a content and a reply column, unless `messageHolders` in " +
				"the test file lists it",
			TestFile: "app/internal/store/message_tables_internal_test.go",
			Test:     "TestNoMessageTableOutsideDelivery",
		},
	}
}

// NewTableTestFiles is the test file of each new-table rule.
func NewTableTestFiles() []string {
	rules := newTableRules()
	files := make([]string, len(rules))

	for i, r := range rules {
		files[i] = r.TestFile
	}

	return files
}

// briefNewTable lists the rules for an issue only: they are patrol's own.
func briefNewTable(_ context.Context, b *brief) error {
	if b.item.Kind != KindIssue {
		return nil
	}

	b.places("when a migration creates a table", newTableRules())

	return nil
}

func (b *brief) places(title string, rules []placeRule) {
	b.linef("%s (each file to edit goes into `fix`):", title)

	for _, r := range rules {
		edit := ""
		if r.File != "" {
			edit = r.File + ": "
		}

		check := ""
		if r.Test != "" {
			check = " (" + r.Test + " in " + r.TestFile + ")"
		}

		b.linef("- %s%s%s", edit, r.Rule, check)
	}
}
