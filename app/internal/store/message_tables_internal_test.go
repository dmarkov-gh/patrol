package store

import (
	"database/sql"
	"slices"
	"testing"
)

// messageHolders is each table that holds a message: the bus, or derived from it.
var messageHolders = map[string]string{
	"delivery": "the bus",
}

var (
	contentColumns = []string{"body", "text", "question"}
	replyColumns   = []string{"answer", "answer_text", "answered", "reply_to", "recipient"}
)

// messageTables is the tables with a content column and a reply column.
func messageTables(t *testing.T, db *sql.DB) []string {
	t.Helper()

	var out []string

	for _, r := range queryPairs(t, db, `SELECT name, '' FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`) {
		var content, reply bool

		for _, c := range queryPairs(t, db, `SELECT name, '' FROM pragma_table_info('`+r[0]+`')`) {
			content = content || slices.Contains(contentColumns, c[0])
			reply = reply || slices.Contains(replyColumns, c[0])
		}

		if content && reply {
			out = append(out, r[0])
		}
	}

	return out
}

func TestNoMessageTableOutsideDelivery(t *testing.T) {
	t.Parallel()

	tables := messageTables(t, openTemp(t))

	for _, name := range tables {
		if _, listed := messageHolders[name]; !listed {
			t.Errorf("table %s holds a message outside delivery and is not in messageHolders", name)
		}
	}

	for name := range messageHolders {
		if !slices.Contains(tables, name) {
			t.Errorf("messageHolders names %s, which is no message table", name)
		}
	}
}

func TestMessageTablesCatchesSample(t *testing.T) {
	t.Parallel()

	db := openTemp(t)

	for _, s := range []string{
		`CREATE TABLE sample_msg (id INTEGER PRIMARY KEY, text TEXT, sender TEXT, answer TEXT)`,
		`CREATE TABLE sample_note (id INTEGER PRIMARY KEY, text TEXT, sender TEXT)`,
	} {
		if _, err := db.ExecContext(t.Context(), s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}

	tables := messageTables(t, db)

	if !slices.Contains(tables, "sample_msg") {
		t.Errorf("messageTables %q misses sample_msg", tables)
	}

	if slices.Contains(tables, "sample_note") {
		t.Errorf("messageTables %q holds sample_note, which has no reply column", tables)
	}
}
