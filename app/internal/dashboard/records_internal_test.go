package dashboard

import (
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"patrol/internal/web"
)

func schemaTableNames(t *testing.T, db *sql.DB) []string {
	t.Helper()

	rows, err := db.QueryContext(t.Context(), `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT GLOB 'sqlite_*' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	var out []string

	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			t.Fatal(err)
		}

		out = append(out, name)
	}

	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}

	return out
}

func schemaTable(t *testing.T, db *sql.DB, name string) *recordTable {
	t.Helper()

	tab, err := readTable(t.Context(), db, name)
	if err != nil {
		t.Fatal(err)
	}

	return tab
}

func hasColumn(tab *recordTable, name string) bool {
	return slices.ContainsFunc(tab.cols, func(c recordColumn) bool { return c.name == name })
}

func TestEveryTableHasRecordKind(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)

	for _, name := range schemaTableNames(t, db) {
		if _, ok := schemaTable(t, db, name).key(); !ok {
			t.Errorf("table %s has no id column: give it a single-column primary key or a rowid", name)
		}
	}
}

// likeReference says the column's name, minus _id or _key, or its last _ segment, names a table, or reads as a reference.
func likeReference(col string, tables []string) bool {
	if col == "reply_to" || strings.HasPrefix(col, "cause_") || strings.HasSuffix(col, "_run") {
		return true
	}

	if slices.Contains(tables, strings.TrimSuffix(strings.TrimSuffix(col, "_id"), "_key")) {
		return true
	}

	i := strings.LastIndex(col, "_")

	return i >= 0 && slices.Contains(tables, col[i+1:])
}

func TestEveryReferenceColumnMapped(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	tables := schemaTableNames(t, db)

	for _, name := range tables {
		for _, c := range schemaTable(t, db, name).cols {
			key := name + "." + c.name
			if _, ok := References[key]; !ok && !slices.Contains(NotRefs, key) && likeReference(c.name, tables) {
				t.Errorf("%s reads as a reference: add it to References or NotRefs", key)
			}
		}

		checkForeignKeys(t, db, name)
	}

	checkMapColumns(t, db, tables)
}

// checkForeignKeys fails for a FOREIGN KEY of table that References lacks or maps elsewhere.
func checkForeignKeys(t *testing.T, db *sql.DB, table string) {
	t.Helper()

	rows, err := db.QueryContext(t.Context(), `SELECT "from", "table", coalesce("to", '') FROM pragma_foreign_key_list(?)`, table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	for rows.Next() {
		var from, target, to string
		if err = rows.Scan(&from, &target, &to); err != nil {
			t.Fatal(err)
		}

		if got := References[table+"."+from]; got != (RefTarget{target, to}) {
			t.Errorf("%s.%s has FOREIGN KEY %s(%s), References says %+v", table, from, target, to, got)
		}
	}

	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
}

// checkMapColumns fails for a References or NotRefs column, or a References target, the schema lacks.
func checkMapColumns(t *testing.T, db *sql.DB, tables []string) {
	t.Helper()

	for _, key := range append(slices.Collect(maps.Keys(References)), NotRefs...) {
		table, col, _ := strings.Cut(key, ".")
		if !slices.Contains(tables, table) || !hasColumn(schemaTable(t, db, table), col) {
			t.Errorf("%s names no schema column", key)
		}
	}

	for key, target := range References {
		if !slices.Contains(tables, target.Table) || !hasColumn(schemaTable(t, db, target.Table), target.Column) {
			t.Errorf("%s targets %+v, no schema column", key, target)
		}
	}
}

func insertID(t *testing.T, db *sql.DB, query string, args ...any) string {
	t.Helper()

	res, err := db.ExecContext(t.Context(), query, args...)
	if err != nil {
		t.Fatal(err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}

	return strconv.FormatInt(id, 10)
}

// wantField fails unless rec holds want's field as want has it.
func wantField(t *testing.T, rec *web.RecordView, want web.RecordField) {
	t.Helper()

	i := slices.IndexFunc(rec.Fields, func(f web.RecordField) bool { return f.Name == want.Name })
	if i < 0 {
		t.Fatalf("%s/%s has no field %s", rec.Table, rec.ID, want.Name)
	}

	if got := rec.Fields[i]; !reflect.DeepEqual(got, want) {
		t.Errorf("%s/%s field %+v (ref %+v), want %+v (ref %+v)", rec.Table, rec.ID, got, got.Ref, want, want.Ref)
	}
}

func readRecord(t *testing.T, l RecordLog, table, id string) *web.RecordView {
	t.Helper()

	rec, err := l.Record(t.Context(), table, id)
	if err != nil {
		t.Fatal(err)
	}

	return rec
}

// checkColumns fails unless rec holds every column of its table, in table order.
func checkColumns(t *testing.T, l RecordLog, rec *web.RecordView) {
	t.Helper()

	tab, err := readTable(t.Context(), l.DB, rec.Table)
	if err != nil {
		t.Fatal(err)
	}

	want := make([]string, 0, len(tab.cols))
	for _, c := range tab.cols {
		want = append(want, c.name)
	}

	got := make([]string, 0, len(rec.Fields))
	for _, f := range rec.Fields {
		got = append(got, f.Name)
	}

	if !slices.Equal(got, want) {
		t.Errorf("%s fields %v, want %v", rec.Table, got, want)
	}
}

func TestRecordDeliveryEventCall(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	l := RecordLog{DB: db, Owner: func(table string) string { return "owner-of-" + table }}

	seq := insertID(t, db, `INSERT INTO event (at, kind, actor, task, payload) VALUES (90, 'job.failed', 'patrol', 'DEMO-1', '{"job":"x"}')`)
	first := insertID(t, db, `INSERT INTO delivery (at, channel, recipient, sender, body, cause_event, task, payload)
		VALUES (100, 'run', 'steward', 'patrol', 'look', ?, 'DEMO-1', '{"n":1}')`, seq)
	reply := insertID(t, db, `INSERT INTO delivery (at, channel, recipient, sender, body, kind, reply_to)
		VALUES (110, 'run', 'patrol', 'steward', 'ok', 'reply', ?)`, first)
	call := insertID(t, db, `INSERT INTO call (at, session, command, verdict, reason) VALUES (120, 'item:3:coder:1', 'git status', 'allow', 'read-only')`)

	checkDeliveryRecord(t, l, first, seq, reply)
	checkEventRecord(t, l, seq, first)
	checkCallRecord(t, l, call)

	part := insertID(t, db, `INSERT INTO item (created, updated, kind, category, origin, repo, branch, task, title)
		VALUES (1, 1, 'part', '', 'user', 'r', 'b', 'DEMO-1', 't')`)
	call = insertID(t, db, `INSERT INTO call (at, session, command, verdict, reason) VALUES (130, ?, 'git status', 'allow', '')`,
		"item:"+part+":coder:1")
	checkCallLinks(t, l, call, part, "DEMO-1")
}

func inHas(groups []web.RecordIn, ref web.RecordRef) bool {
	return slices.ContainsFunc(groups, func(g web.RecordIn) bool { return slices.Contains(g.Refs, ref) })
}

// insertReplies adds n deliveries replying to first and returns their ids, oldest first.
func insertReplies(t *testing.T, db *sql.DB, first string, n int) []string {
	t.Helper()

	ids := make([]string, 0, n)

	for range n {
		ids = append(ids, insertID(t, db, `INSERT INTO delivery (at, channel, recipient, sender, body, kind, reply_to)
			VALUES (110, 'run', 'patrol', 'steward', 'ok', 'reply', ?)`, first))
	}

	return ids
}

func refIDs(refs []web.RecordRef) []string {
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		out = append(out, r.ID)
	}

	return out
}

func TestRecordInTotalAndPage(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	l := RecordLog{DB: db}
	first := insertID(t, db, `INSERT INTO delivery (at, channel, recipient, sender, body) VALUES (100, 'run', 'steward', 'patrol', 'look')`)
	replies := insertReplies(t, db, first, 60)
	slices.Reverse(replies)

	page, err := l.RecordIn(t.Context(), "delivery", first, "delivery", "reply_to", replies[web.DefaultLimits().Window-1])
	if err != nil {
		t.Fatal(err)
	}

	next := replies[web.DefaultLimits().Window : 2*web.DefaultLimits().Window]
	if got := refIDs(page.Refs); !slices.Equal(got, next) || page.Total != 60 {
		t.Errorf("next page %v total %d, want %v total 60", got, page.Total, next)
	}

	whole, err := l.RecordIn(t.Context(), "delivery", first, "delivery", "reply_to", "")
	if err != nil {
		t.Fatal(err)
	}

	if got := refIDs(whole.Refs); !slices.Equal(got, replies[:web.DefaultLimits().Window]) {
		t.Errorf("empty before %v, want the first page", got)
	}
}

func TestRecordInGroupHoldsFirstPage(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	first := insertID(t, db, `INSERT INTO delivery (at, channel, recipient, sender, body) VALUES (100, 'run', 'steward', 'patrol', 'look')`)
	replies := insertReplies(t, db, first, 60)
	slices.Reverse(replies)

	rec := readRecord(t, RecordLog{DB: db}, "delivery", first)

	if len(rec.In) != 1 || rec.In[0].Table != "delivery" || rec.In[0].Column != "reply_to" || rec.In[0].Total != 60 {
		t.Fatalf("in %+v, want one reply_to group of total 60", rec.In)
	}

	if got := refIDs(rec.In[0].Refs); !slices.Equal(got, replies[:web.DefaultLimits().Window]) {
		t.Errorf("first page %v, want %v", got, replies[:web.DefaultLimits().Window])
	}
}

func TestRecordInRefusesDeniedAndForeign(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	first := insertID(t, db, `INSERT INTO delivery (at, channel, recipient, sender, body) VALUES (100, 'run', 'steward', 'patrol', 'look')`)
	insertReplies(t, db, first, 1)

	for name, c := range map[string]struct {
		l                   RecordLog
		table, id, src, col string
	}{
		"denied":  {RecordLog{DB: db, Deny: map[string][]string{"delivery": {"reply_to"}}}, "delivery", first, "delivery", "reply_to"},
		"foreign": {RecordLog{DB: db}, "delivery", first, "delivery", "cause_event"},
		"unknown": {RecordLog{DB: db}, "delivery", first, "delivery", "body"},
		"missing": {RecordLog{DB: db}, "delivery", "99999", "delivery", "reply_to"},
		"nan":     {RecordLog{DB: db}, "delivery", "x", "delivery", "reply_to"},
	} {
		if _, err := c.l.RecordIn(t.Context(), c.table, c.id, c.src, c.col, ""); !errors.Is(err, web.ErrNoRecord) {
			t.Errorf("%s: err %v, want ErrNoRecord", name, err)
		}
	}
}

func checkDeliveryRecord(t *testing.T, l RecordLog, first, seq, reply string) {
	t.Helper()

	d := readRecord(t, l, "delivery", first)
	checkColumns(t, l, d)

	if d.Owner != "owner-of-delivery" {
		t.Errorf("owner %q", d.Owner)
	}

	wantField(t, d, web.RecordField{Name: "cause_event", Type: "INTEGER", Value: jsontext.Value(seq),
		Ref: &web.RecordRef{Table: "event", Column: "seq", ID: seq}})
	wantField(t, d, web.RecordField{Name: "task", Type: "TEXT", Value: jsontext.Value(`"DEMO-1"`),
		Ref: &web.RecordRef{Table: "task", Column: "key", ID: "DEMO-1"}})
	wantField(t, d, web.RecordField{Name: "reply_to", Type: "INTEGER", Value: jsontext.Value("0")})
	wantField(t, d, web.RecordField{Name: "payload", Type: typeJSON, Value: jsontext.Value(`{"n":1}`)})
	wantField(t, d, web.RecordField{Name: "taken_by_run", Type: "INTEGER", Value: jsontext.Value("null")})

	if !inHas(d.In, web.RecordRef{Table: "delivery", Column: "reply_to", ID: reply}) {
		t.Errorf("delivery in %+v, want the reply", d.In)
	}
}

func checkEventRecord(t *testing.T, l RecordLog, seq, first string) {
	t.Helper()

	e := readRecord(t, l, "event", seq)
	checkColumns(t, l, e)

	if !inHas(e.In, web.RecordRef{Table: "delivery", Column: "cause_event", ID: first}) {
		t.Errorf("event in %+v, want the delivery", e.In)
	}

	wantField(t, e, web.RecordField{Name: "payload", Type: typeJSON, Value: jsontext.Value(`{"job":"x"}`)})
}

func checkCallRecord(t *testing.T, l RecordLog, call string) {
	t.Helper()

	c := readRecord(t, l, "call", call)
	checkColumns(t, l, c)

	wantField(t, c, web.RecordField{Name: "session", Type: "TEXT", Value: jsontext.Value(`"item:3:coder:1"`),
		Ref: &web.RecordRef{Table: "session", Column: "name", ID: "item:3:coder:1"}})
	wantField(t, c, web.RecordField{Name: "command", Type: "TEXT", Value: jsontext.Value(`"git status"`)})
	wantField(t, c, web.RecordField{Name: "took_ms", Type: "INTEGER", Value: jsontext.Value("null")})

	if len(c.Links) != 0 {
		t.Errorf("a call of an unknown session links %+v", c.Links)
	}
}

// checkCallLinks fails unless the call links the item and the task of its step session.
func checkCallLinks(t *testing.T, l RecordLog, call, item, task string) {
	t.Helper()

	want := []web.RecordRef{{Table: "item", Column: "id", ID: item}, {Table: "task", Column: "key", ID: task}}
	if got := readRecord(t, l, "call", call).Links; !slices.Equal(got, want) {
		t.Errorf("call links %+v, want %+v", got, want)
	}
}

func TestRecordDenyNeverSerializes(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	id := insertID(t, db, `INSERT INTO call (at, session, command, verdict, reason) VALUES (1, 's', 'echo hidden-secret', 'allow', 'r')`)

	rec := readRecord(t, RecordLog{DB: db, Deny: map[string][]string{"call": {"command"}}}, "call", id)

	b, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}

	if slices.ContainsFunc(rec.Fields, func(f web.RecordField) bool { return f.Name == "command" }) ||
		strings.Contains(string(b), "hidden-secret") || strings.Contains(string(b), `"command"`) {
		t.Errorf("denied column served: %s", b)
	}
}

func TestTablesListEverySchemaTable(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	l := RecordLog{DB: db, Owner: func(table string) string { return "owner-of-" + table }}

	got, err := l.Tables(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	names := make([]string, 0, len(got))

	for _, info := range got {
		names = append(names, info.Table)

		if info.Owner != "owner-of-"+info.Table || info.Bytes <= 0 || info.Rows < 0 {
			t.Errorf("table %+v, want its owner and bytes above 0", info)
		}

		var bytes int64

		err = db.QueryRowContext(t.Context(), `SELECT coalesce(sum(pgsize), 0) FROM dbstat WHERE name = ?1
			OR name IN (SELECT name FROM sqlite_master WHERE type = 'index' AND tbl_name = ?1)`, info.Table).Scan(&bytes)
		if err != nil {
			t.Fatal(err)
		}

		if info.Bytes != bytes {
			t.Errorf("table %s: %d bytes, want %d", info.Table, info.Bytes, bytes)
		}
	}

	if want := schemaTableNames(t, db); !slices.Equal(names, want) {
		t.Errorf("tables %v, want %v", names, want)
	}
}

func tableRowIDs(p *web.TablePage) []string {
	out := make([]string, 0, len(p.Rows))
	for _, r := range p.Rows {
		out = append(out, r.ID)
	}

	return out
}

func TestTablesStrayTable(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	insertID(t, db, `CREATE TABLE stray_notes (body TEXT)`)
	insertID(t, db, `INSERT INTO stray_notes (body) VALUES ('a'), ('b'), ('c')`)

	l := RecordLog{DB: db, Owner: func(string) string { return "" }}

	list, err := l.Tables(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	want := web.TableInfo{Table: "stray_notes", Rows: 3}
	if i := slices.IndexFunc(list, func(info web.TableInfo) bool { return info.Table == want.Table }); i < 0 ||
		list[i].Owner != want.Owner || list[i].Rows != want.Rows || list[i].Bytes <= 0 {
		t.Fatalf("tables %+v, want %+v with bytes", list, want)
	}

	page, err := l.TableRows(t.Context(), "stray_notes", "")
	if err != nil {
		t.Fatal(err)
	}

	if got := tableRowIDs(page); !slices.Equal(got, []string{"3", "2", "1"}) || page.Total != 3 {
		t.Errorf("stray rows %v total %d, want 3 2 1 total 3", got, page.Total)
	}
}

func TestTableRowsPagesNewestFirst(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	ids := make([]string, 0, 25)

	for range 25 {
		ids = append(ids, insertID(t, db, `INSERT INTO delivery (at, channel, recipient, sender, body) VALUES (1, 'run', 'steward', 'patrol', 'x')`))
	}

	slices.Reverse(ids)

	l := RecordLog{DB: db}

	for _, c := range []struct{ before, want []string }{
		{nil, ids[:10]}, {ids[9:10], ids[10:20]}, {ids[19:20], ids[20:]},
	} {
		page, err := l.TableRows(t.Context(), "delivery", strings.Join(c.before, ""))
		if err != nil {
			t.Fatal(err)
		}

		if got := tableRowIDs(page); !slices.Equal(got, c.want) || page.Total != 25 {
			t.Errorf("page below %v: %v total %d, want %v total 25", c.before, got, page.Total, c.want)
		}
	}
}

// deliveryRefs is the refs of the one delivery that has a cause event and a task, and the event's seq.
func deliveryRefs(t *testing.T, deny map[string][]string) (refs []web.RecordRef, seq string) {
	t.Helper()

	db := deliveryDB(t)
	seq = insertID(t, db, `INSERT INTO event (at, kind, actor, task, payload) VALUES (90, 'job.failed', 'patrol', 'DEMO-1', '{"job":"x"}')`)
	insertID(t, db, `INSERT INTO delivery (at, channel, recipient, sender, body, cause_event, task) VALUES (100, 'run', 'steward', 'patrol', 'look', ?, 'DEMO-1')`, seq)

	page, err := RecordLog{DB: db, Deny: deny}.TableRows(t.Context(), "delivery", "")
	if err != nil || len(page.Rows) != 1 {
		t.Fatalf("rows %+v: %v, want one delivery", page, err)
	}

	return page.Rows[0].Refs, seq
}

func TestTableRowsRefs(t *testing.T) {
	t.Parallel()

	refs, seq := deliveryRefs(t, nil)
	want := []web.RecordRef{{Table: "event", Column: "seq", ID: seq}, {Table: "task", Column: "key", ID: "DEMO-1"}}

	if !slices.Equal(refs, want) {
		t.Errorf("refs %+v, want %+v and no empty reference", refs, want)
	}
}

func TestTableRowsDeny(t *testing.T) {
	t.Parallel()

	for name, deny := range map[string]map[string][]string{
		"column": {"delivery": {"cause_event"}},
		"target": {"event": {"seq"}},
	} {
		refs, _ := deliveryRefs(t, deny)

		if slices.ContainsFunc(refs, func(r web.RecordRef) bool { return r.Table == "event" }) {
			t.Errorf("%s denied: refs %+v hold the event", name, refs)
		}
	}
}

func TestTableRowsUnknownTable(t *testing.T) {
	t.Parallel()

	l := RecordLog{DB: deliveryDB(t)}

	for _, c := range [][2]string{{"nope", ""}, {"sqlite_sequence", ""}, {"delivery", "abc"}} {
		if _, err := l.TableRows(t.Context(), c[0], c[1]); !errors.Is(err, web.ErrNoRecord) {
			t.Errorf("%s before %q: %v, want ErrNoRecord", c[0], c[1], err)
		}
	}
}

func selectedValues(p *RowPage) []string {
	out := make([]string, 0, len(p.Rows))

	for _, r := range p.Rows {
		line := []string{r.ID}
		for _, f := range r.Fields {
			line = append(line, f.Name+"="+string(f.Value))
		}

		out = append(out, strings.Join(line, " "))
	}

	return out
}

func TestSelectRowsWhereAndColumns(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	insert := func(at int, recipient, body string) string {
		return insertID(t, db, `INSERT INTO delivery (at, channel, recipient, sender, body) VALUES (?, 'run', ?, 'patrol', ?)`,
			at, recipient, body)
	}

	ids := make([]string, 0, 12)
	for range 12 {
		ids = append(ids, insert(7, "steward", "a,b=c"))
	}

	insert(8, "steward", "a,b=c")
	insert(7, "lead", "a,b=c")
	insert(7, "steward", "a")

	l := RecordLog{DB: db}
	q := RowQuery{
		Where:   []ColumnValue{{"at", "7"}, {"recipient", "steward"}, {"body", "a,b=c"}},
		Columns: []string{"recipient", "at"},
	}

	for _, c := range []struct {
		before string
		newest int
		count  int
	}{{"", 11, 10}, {ids[2], 1, 2}} {
		q.Before = c.before

		page, err := l.SelectRows(t.Context(), "delivery", q)
		if err != nil {
			t.Fatal(err)
		}

		want := make([]string, 0, c.count)
		for i := range c.count {
			want = append(want, ids[c.newest-i]+` recipient="steward" at=7`)
		}

		if got := selectedValues(page); !slices.Equal(got, want) || page.Total != 12 {
			t.Errorf("below %q: %v total %d, want %v total 12", c.before, got, page.Total, want)
		}
	}
}

func TestSelectRowsRefusesHiddenColumns(t *testing.T) {
	t.Parallel()

	l := RecordLog{DB: deliveryDB(t), Deny: map[string][]string{"call": {"command"}}}

	for _, name := range []string{"command", "nosuchc"} {
		for kind, q := range map[string]RowQuery{
			"where":   {Where: []ColumnValue{{name, "x"}}},
			"columns": {Columns: []string{name}},
		} {
			_, err := l.SelectRows(t.Context(), "call", q)
			if want := web.ErrNoRecord.Error() + ": call." + name; !errors.Is(err, web.ErrNoRecord) || err.Error() != want {
				t.Errorf("%s %s: %v, want %q", kind, name, err, want)
			}
		}
	}
}

func TestRecordUnknown(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	l := RecordLog{DB: db}

	for _, c := range [][2]string{{"nope", "1"}, {"sqlite_sequence", "1"}, {"delivery", "999"}, {"delivery", "abc"}, {"task", "DEMO-404"}} {
		if _, err := l.Record(t.Context(), c[0], c[1]); !errors.Is(err, web.ErrNoRecord) {
			t.Errorf("%s/%s: %v, want ErrNoRecord", c[0], c[1], err)
		}
	}
}

func TestRecordStepListsItsDeliveries(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	l := RecordLog{DB: db, Owner: func(table string) string { return "owner-of-" + table }}

	putItem(t, db, 7)

	step := insertID(t, db, `INSERT INTO item_step (item, attempt, step, round, role, started) VALUES (7, 0, 'groom', 1, 'lead', 100)`)
	note := insertID(t, db, `INSERT INTO delivery (at, channel, recipient, sender, body, item, cause_step)
		VALUES (110, 'run', 'steward', 'patrol', 'a note', 7, ?)`, step)

	s := readRecord(t, l, "item_step", step)
	if !inHas(s.In, web.RecordRef{Table: "delivery", Column: "cause_step", ID: note}) {
		t.Errorf("the step's record lists %+v, want the delivery %s", s.In, note)
	}

	d := readRecord(t, l, "delivery", note)
	if !slices.ContainsFunc(d.Fields, func(f web.RecordField) bool {
		return f.Name == "cause_step" && f.Ref != nil && f.Ref.Table == "item_step" && f.Ref.ID == step
	}) {
		t.Errorf("the delivery's cause_step is no link to the step: %+v", d.Fields)
	}
}
