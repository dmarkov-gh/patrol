package bus

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/paths"
	"patrol/internal/store/storetest"
)

// planOf is the detail lines of EXPLAIN QUERY PLAN for query.
func planOf(t *testing.T, db *sql.DB, query string, args ...any) []string {
	t.Helper()

	rows, err := db.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()

	var details []string

	for rows.Next() {
		var (
			id, parent, unused int
			detail             string
		)

		if err = rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}

		details = append(details, detail)
	}

	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}

	return details
}

func TestOpenChecksQueryUsesIndex(t *testing.T) {
	t.Parallel()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		where, want string
		args        []any
	}{
		{where: "AND item = ? ORDER BY id", want: "SEARCH delivery USING INDEX delivery_action_open (item=?)", args: []any{1}},
		{want: "delivery_action_open"},
	} {
		plan := strings.Join(planOf(t, db, openChecksQuery(c.where), c.args...), "\n")

		if !strings.Contains(plan, c.want) {
			t.Errorf("%q: the plan lacks %q:\n%s", c.where, c.want, plan)
		}
	}
}

func TestAboutQueriesUseIndexes(t *testing.T) {
	t.Parallel()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	roots, args := aboutQuery(&Subject{Items: []int64{1, 2}})

	for _, c := range []struct {
		query, index string
		args         []any
	}{
		{query: roots, index: "delivery_item ", args: args},
		{query: repliesQuery(2), index: "delivery_reply_to ", args: []any{1, 2}},
	} {
		details := planOf(t, db, c.query, c.args...)
		plan := strings.Join(details, "\n")

		if !strings.Contains(plan, c.index) {
			t.Errorf("the plan does not search by %s:\n%s", c.index, plan)
		}

		for _, d := range details {
			if strings.HasPrefix(d, "SCAN d") {
				t.Errorf("the plan scans delivery:\n%s", plan)
			}
		}
	}
}

func TestDeliveriesQueryUsesIndexes(t *testing.T) {
	t.Parallel()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	for name, messages := range map[string][]int64{"seqs": nil, "seqs and messages": {3}} {
		query, args := deliveriesQuery([]int64{1, 2}, messages)
		details := planOf(t, db, query, args...)
		plan := strings.Join(details, "\n")

		if !strings.Contains(plan, "delivery_cause_event") {
			t.Errorf("%s: the plan does not use delivery_cause_event:\n%s", name, plan)
		}

		if len(messages) > 0 && !strings.Contains(plan, "INTEGER PRIMARY KEY") {
			t.Errorf("%s: the plan does not search by id:\n%s", name, plan)
		}

		for _, d := range details {
			if strings.HasSuffix(d, "SCAN delivery") {
				t.Errorf("%s: the plan scans delivery:\n%s", name, plan)
			}
		}
	}
}
