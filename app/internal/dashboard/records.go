package dashboard

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"patrol/internal/store"
	"patrol/internal/web"
)

// RefTarget is the column a reference column points at.
type RefTarget struct{ Table, Column string }

// References maps each reference column, "table.column", to its target; 0 and the empty string are the schema's none.
var References = referencesTo(map[string][]string{ //nolint:gochecknoglobals // read-only schema map
	"area_run.id": {"area_cleared.run", "delivery.about_run", "delivery.taken_by_run", "hunt.run", "run_first_output.run"},
	"call.id":     {"db_query.call_id"},
	"delivery.id": {"delivery.cause_command", "delivery.cause_delivery", "delivery.reply_to", "deputy_told.ask", "deputy_verdict.ask",
		"deputy_recheck.ask", "deputy_recheck.batch", "deputy_recheck.message", "finding_class.message", "finding_hit.message",
		"hunt.message", "item_artifact.ask", "item_artifact.comment", "remote_push_row.delivery_id"},
	"event.seq":        {"delivery.cause_event", "subscription.seq"},
	"finding_class.id": {"finding_hit.class"},
	"hunt.id":          {"hunt_file.hunt"},
	"instruction.id":   {"instruction_repo.instruction_id"},
	"item_step.id": {"delivery.cause_step", "event.step", "finding_hit.step", "item_artifact.step", "item_finding.step",
		"step_cut.step", "step_retry.step", "step_sleep.step", "unsent.step", "mr_text.step", "make_pass.step"},
	"item.id": {"area_run.item", "board_finding.item", "delivery.item", "devkube_lease.part", "devkube_wait.part", "event.item",
		"item_artifact.item", "item_doc.item", "item_early.item", "item_finding.item", "item_land.item",
		"item_land_batch.item", "item_land_wait.item", "item_flight.item", "item_pull.item", "item_sweep.item",
		"deputy_told.item", "deputy_verdict.item", "deputy_recheck.item", "deputy_recheck.filed",
		"finding_class.filed", "finding_class.was", "finding_hit.item", "issue_expect.item",
		"item_failed_run.item", "item_failure.item",
		"main_filed.item", "step_cut.item", "item_slot_wait.item", "item_decision.item", "land_intent.item", "item_step.item",
		"item.caused_by", "item.merged_into", "item.parent", "machine_proc.item", "mr_text.item", "notice.item", "proposal.item",
		"subscription.item", "task_item_dep.part", "unsent.item"},
	"mr.url":            {"instruction_repo.mr_url", "item.mr", "rollout_mr.mr_url"},
	"remote_devices.id": {"remote_push.device_id"},
	"request_offer.id":  {"instruction_repo.offer"},
	"rollout.id":        {"rollout_check.rollout_id", "rollout_mr.rollout_id"},
	"session.name": {"area_run.session", "call.session", "db_query.session", "devkube_lease.session", "devkube_wait.session",
		"event.session", "item_step.session", "launch.session", "machine_proc.session", "request_offer.session"},
	"subscription.id": {"delivery.cause_subscription"},
	"task_item.id":    {"task_item_dep.item", "task_item_dep.on_item"},
	"task.key": {"db_query.task", "debrief.task_key", "delivery.task", "devkube_lease.task", "devkube_wait.task", "event.task",
		"instruction_repo.task_key", "item.task", "launch.task_key", "mr_event.task_key", "mr_text.task", "proposal.task", "rollout_mr.task_key",
		"session.task_key", "subscription.task", "task_item.task_key", "unsent.task"},
})

// referencesTo inverts target "table.column" -> its reference columns.
func referencesTo(by map[string][]string) map[string]RefTarget {
	out := map[string]RefTarget{}

	for target, cols := range by {
		table, column, _ := strings.Cut(target, ".")
		for _, c := range cols {
			out[c] = RefTarget{Table: table, Column: column}
		}
	}

	return out
}

// NotRefs are the columns named like a table that reference no row.
var NotRefs = []string{ //nolint:gochecknoglobals // read-only schema list
	"machine_sample.all_power", "machine_sample.cpu_power", "machine_sample.gpu_power", "machine_sample.ane_power",
	"machine_sample.ram_power", "machine_sample.sys_power", "machine_sample.low_power",
}

const (
	rowidColumn = "rowid"
	typeJSON    = "json"
)

var (
	withoutRowid = regexp.MustCompile(`(?i)\bWITHOUT\s+ROWID\b`)
	errNoKey     = errors.New("no id column")
)

// RecordLog reads one row of any schema table; Owner names a table's feature, Deny the columns never served.
type RecordLog struct {
	DB    store.Querier
	Owner func(table string) string
	Deny  map[string][]string
	// Window is the newest rows one answer holds; zero takes the page's default.
	Window int
}

// RowQuery narrows SelectRows: keys below Before, rows matching every Where, the Columns to read.
type RowQuery struct {
	Before  string
	Where   []ColumnValue
	Columns []string
}

// ColumnValue is a column that has to equal Value.
type ColumnValue struct{ Column, Value string }

// SelectedRow is a table row with the values of the asked columns.
type SelectedRow struct {
	web.TableRow

	Fields []web.RecordField `json:"fields,omitempty"`
}

// RowPage is a page of selected rows, newest first, and the count of all matching rows.
type RowPage struct {
	Rows  []SelectedRow `json:"rows"`
	Total int           `json:"total"`
}

type recordColumn struct {
	name, typ string
	pk        int
}

type recordTable struct {
	name, sql string
	cols      []recordColumn
}

// readTable is the schema table name with its columns in table order; ErrNoRecord when there is none.
func readTable(ctx context.Context, q store.Querier, name string) (*recordTable, error) {
	t := &recordTable{name: name}

	err := q.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'table' AND name = ? AND name NOT GLOB 'sqlite_*'`,
		name).Scan(&t.sql)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", web.ErrNoRecord, name)
	}

	if err != nil {
		return nil, fmt.Errorf("record %s: %w", name, err)
	}

	rows, err := q.QueryContext(ctx, `SELECT name, type, pk FROM pragma_table_info(?) ORDER BY cid`, name)
	if err != nil {
		return nil, fmt.Errorf("record %s: %w", name, err)
	}
	defer rows.Close()

	for rows.Next() {
		var c recordColumn
		if err = rows.Scan(&c.name, &c.typ, &c.pk); err != nil {
			return nil, fmt.Errorf("record %s: %w", name, err)
		}

		t.cols = append(t.cols, c)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("record %s: %w", name, err)
	}

	return t, nil
}

// key is the table's single-column primary key, else rowid; false for a WITHOUT ROWID table with a composite key.
func (t *recordTable) key() (recordColumn, bool) {
	var pks []recordColumn

	for _, c := range t.cols {
		if c.pk > 0 {
			pks = append(pks, c)
		}
	}

	if len(pks) == 1 {
		return pks[0], true
	}

	if withoutRowid.MatchString(t.sql) {
		return recordColumn{}, false
	}

	return recordColumn{name: rowidColumn, typ: "INTEGER"}, true
}

// fieldType is the column's declared type, or json when the table checks it with json_valid.
func (t *recordTable) fieldType(c recordColumn) string {
	if regexp.MustCompile(`json_valid\(\s*"?` + regexp.QuoteMeta(c.name) + `"?\s*\)`).MatchString(t.sql) {
		return typeJSON
	}

	return c.typ
}

func quoteName(name string) string {
	if name == rowidColumn {
		return name
	}

	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// keyArg is id as the key column compares it; false for a non-number id of an integer key.
func keyArg(key recordColumn, id string) (any, bool) {
	if !strings.EqualFold(key.typ, "INTEGER") {
		return id, true
	}

	n, err := strconv.ParseInt(id, 10, 64)

	return n, err == nil
}

// Record is the row of table whose id column is id, its references out and in.
func (l RecordLog) Record(ctx context.Context, table, id string) (*web.RecordView, error) {
	t, err := readTable(ctx, l.DB, table)
	if err != nil {
		return nil, err
	}

	key, ok := t.key()
	if !ok {
		return nil, fmt.Errorf("record %s: %w", table, errNoKey)
	}

	arg, ok := keyArg(key, id)
	if !ok {
		return nil, fmt.Errorf("%w: %s/%s", web.ErrNoRecord, table, id)
	}

	cols := slices.DeleteFunc(slices.Clone(t.cols), func(c recordColumn) bool { return slices.Contains(l.Deny[table], c.name) })

	values, err := l.row(ctx, t, key, cols, arg)
	if err != nil {
		return nil, err
	}

	rec := &web.RecordView{Table: table, ID: id, In: []web.RecordIn{}}
	if l.Owner != nil {
		rec.Owner = l.Owner(table)
	}

	if rec.Fields, err = fields(t, cols, values); err != nil {
		return nil, fmt.Errorf("record %s/%s: %w", table, id, err)
	}

	byName := make(map[string]any, len(cols))
	for i, c := range cols {
		byName[c.name] = values[i]
	}

	if rec.In, err = l.in(ctx, table, byName); err != nil {
		return nil, err
	}

	if session, ok := byName["session"].(string); ok && table == "call" {
		owners, oerr := callOwners(ctx, l.DB, []string{session})
		if oerr != nil {
			return nil, oerr
		}

		rec.Links = owners[session].links()
	}

	return rec, nil
}

// RecordIn is the page of src.col rows below key before and the column's total; ErrNoRecord when the column is denied
// or does not reference table, or the row is missing.
func (l RecordLog) RecordIn(ctx context.Context, table, id, src, col, before string) (*web.RecordPage, error) {
	target, ok := References[src+"."+col]
	if !ok || target.Table != table || slices.Contains(l.Deny[src], col) || slices.Contains(l.Deny[table], target.Column) {
		return nil, fmt.Errorf("%w: %s.%s in %s", web.ErrNoRecord, src, col, table)
	}

	v, err := l.targetValue(ctx, table, id, target.Column)
	if err != nil {
		return nil, err
	}

	page := &web.RecordPage{Refs: []web.RecordRef{}}
	if _, set := refID(v); !set {
		return page, nil
	}

	key, cursor, err := l.cursor(ctx, src, before)
	if err != nil {
		return nil, err
	}

	page.Refs, page.Total, err = l.page(ctx, src, col, key, v, cursor)

	return page, err
}

// Tables is every schema table by name with its owner, row count and bytes with its indexes.
func (l RecordLog) Tables(ctx context.Context) ([]web.TableInfo, error) {
	rows, err := l.DB.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT GLOB 'sqlite_*' ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("tables: %w", err)
	}
	defer rows.Close()

	var names []string

	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("tables: %w", err)
		}

		names = append(names, name)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("tables: %w", err)
	}

	sizes, err := l.tableBytes(ctx)
	if err != nil {
		return nil, fmt.Errorf("tables: %w", err)
	}

	out := make([]web.TableInfo, 0, len(names))

	for _, name := range names {
		info := web.TableInfo{Table: name, Bytes: sizes[name]}
		if l.Owner != nil {
			info.Owner = l.Owner(name)
		}

		if err = l.DB.QueryRowContext(ctx, `SELECT count(*) FROM `+quoteName(name)).Scan(&info.Rows); err != nil {
			return nil, fmt.Errorf("tables %s: %w", name, err)
		}

		out = append(out, info)
	}

	return out, nil
}

// TableRows is the newest window rows of table below before with their references; none for a composite key.
func (l RecordLog) TableRows(ctx context.Context, table, before string) (*web.TablePage, error) {
	selected, err := l.SelectRows(ctx, table, RowQuery{Before: before})
	if err != nil {
		return nil, err
	}

	page := &web.TablePage{Rows: make([]web.TableRow, len(selected.Rows)), Total: selected.Total}
	for i, r := range selected.Rows {
		page.Rows[i] = r.TableRow
	}

	return page, nil
}

// SelectRows is TableRows over the rows matching every q.Where, each with the values of q.Columns; Total counts all
// matches. A denied column answers as an unknown one.
func (l RecordLog) SelectRows(ctx context.Context, table string, q RowQuery) (*RowPage, error) {
	t, err := readTable(ctx, l.DB, table)
	if err != nil {
		return nil, err
	}

	conds, args, err := l.filters(t, q.Where)
	if err != nil {
		return nil, err
	}

	selected, err := l.columns(t, q.Columns)
	if err != nil {
		return nil, err
	}

	page := &RowPage{Rows: []SelectedRow{}}

	err = l.DB.QueryRowContext(ctx, `SELECT count(*) FROM `+quoteName(table)+whereClause(conds), args...).Scan(&page.Total)
	if err != nil {
		return nil, fmt.Errorf("table %s: %w", table, err)
	}

	key, ok := t.key()
	if !ok {
		return page, nil
	}

	if q.Before != "" {
		cursor, ok := keyArg(key, q.Before)
		if !ok {
			return nil, fmt.Errorf("%w: %s/%s", web.ErrNoRecord, table, q.Before)
		}

		conds = append(conds, quoteName(key.name)+` < ?`)
		args = append(args, cursor)
	}

	if page.Rows, err = l.tableRows(ctx, t, key, selected, whereClause(conds), args); err != nil {
		return nil, err
	}

	return page, nil
}

// tableBytes reads dbstat once: it cannot filter by a set of names without reading the whole database.
func (l RecordLog) tableBytes(ctx context.Context) (map[string]int64, error) {
	rows, err := l.DB.QueryContext(ctx, `SELECT m.tbl_name, sum(s.pgsize) FROM dbstat s
		JOIN sqlite_master m ON m.name = s.name GROUP BY m.tbl_name`)
	if err != nil {
		return nil, fmt.Errorf("dbstat: %w", err)
	}
	defer rows.Close()

	sizes := map[string]int64{}

	for rows.Next() {
		var (
			name  string
			bytes int64
		)

		err := rows.Scan(&name, &bytes)
		if err != nil {
			return nil, fmt.Errorf("dbstat: %w", err)
		}

		sizes[name] = bytes
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("dbstat: %w", err)
	}

	return sizes, nil
}

// filters are where as SQL conditions with their arguments.
func (l RecordLog) filters(t *recordTable, where []ColumnValue) (conds []string, args []any, err error) {
	for _, w := range where {
		c, err := l.column(t, w.Column)
		if err != nil {
			return nil, nil, err
		}

		conds = append(conds, quoteName(c.name)+` = ?`)
		args = append(args, w.Value)
	}

	return conds, args, nil
}

func (l RecordLog) columns(t *recordTable, names []string) ([]recordColumn, error) {
	out := make([]recordColumn, len(names))

	for i, name := range names {
		var err error
		if out[i], err = l.column(t, name); err != nil {
			return nil, err
		}
	}

	return out, nil
}

// column is the served column name of t; ErrNoRecord, worded alike, for a denied and an unknown one.
func (l RecordLog) column(t *recordTable, name string) (recordColumn, error) {
	i := slices.IndexFunc(t.cols, func(c recordColumn) bool { return c.name == name })
	if i < 0 || slices.Contains(l.Deny[t.name], name) {
		return recordColumn{}, fmt.Errorf("%w: %s.%s", web.ErrNoRecord, t.name, name)
	}

	return t.cols[i], nil
}

func whereClause(conds []string) string {
	if len(conds) == 0 {
		return ""
	}

	return ` WHERE ` + strings.Join(conds, " AND ")
}

// tableRows is the newest window keys of t matching where, each with its non-null reference columns and the
// selected values.
func (l RecordLog) tableRows(ctx context.Context, t *recordTable, key recordColumn, selected []recordColumn, where string,
	args []any,
) ([]SelectedRow, error) {
	refCols := l.refColumns(t)
	cols := slices.Concat(refCols, selected)

	names := make([]string, 0, len(cols)+1)
	names = append(names, quoteName(key.name))

	for _, c := range cols {
		names = append(names, quoteName(c.name))
	}

	query := `SELECT ` + strings.Join(names, ", ") + ` FROM ` + quoteName(t.name) + where

	rows, err := l.DB.QueryContext(ctx, query+` ORDER BY 1 DESC LIMIT `+strconv.Itoa(l.window()), args...)
	if err != nil {
		return nil, fmt.Errorf("table %s: %w", t.name, err)
	}
	defer rows.Close()

	out := []SelectedRow{}

	for rows.Next() {
		values := make([]any, len(names))
		dest := make([]any, len(names))

		for i := range values {
			dest[i] = &values[i]
		}

		if err = rows.Scan(dest...); err != nil {
			return nil, fmt.Errorf("table %s: %w", t.name, err)
		}

		row, rowErr := selectedRow(t, refCols, selected, values)
		if rowErr != nil {
			return nil, rowErr
		}

		out = append(out, row)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("table %s: %w", t.name, err)
	}

	return out, nil
}

// selectedRow reads values: the key, then refCols, then selected.
func selectedRow(t *recordTable, refCols, selected []recordColumn, values []any) (SelectedRow, error) {
	id, _ := refID(values[0])
	row := SelectedRow{ID: id, Refs: []web.RecordRef{}}

	for i, c := range refCols {
		if ref, set := refID(values[i+1]); set {
			target := References[t.name+"."+c.name]
			row.Refs = append(row.Refs, web.RecordRef{Table: target.Table, Column: target.Column, ID: ref})
		}
	}

	if len(selected) == 0 {
		return row, nil
	}

	var err error
	if row.Fields, err = fields(t, selected, values[1+len(refCols):]); err != nil {
		return row, fmt.Errorf("table %s/%s: %w", t.name, id, err)
	}

	return row, nil
}

// refColumns are the columns of t that reference a row, minus those whose column or target column is denied.
func (l RecordLog) refColumns(t *recordTable) []recordColumn {
	return slices.DeleteFunc(slices.Clone(t.cols), func(c recordColumn) bool {
		target, ok := References[t.name+"."+c.name]

		return !ok || slices.Contains(l.Deny[t.name], c.name) || slices.Contains(l.Deny[target.Table], target.Column)
	})
}

// fields are cols with their values, each reference column's target set.
func fields(t *recordTable, cols []recordColumn, values []any) ([]web.RecordField, error) {
	out := make([]web.RecordField, 0, len(cols))

	for i, c := range cols {
		f := web.RecordField{Name: c.name, Type: t.fieldType(c)}

		var err error
		if f.Value, err = recordValue(values[i], f.Type == typeJSON); err != nil {
			return nil, fmt.Errorf("%s: %w", c.name, err)
		}

		if target, ok := References[t.name+"."+c.name]; ok {
			if ref, set := refID(values[i]); set {
				f.Ref = &web.RecordRef{Table: target.Table, Column: target.Column, ID: ref}
			}
		}

		out = append(out, f)
	}

	return out, nil
}

// row is the values of cols in the row whose key is arg; ErrNoRecord when there is none.
func (l RecordLog) row(ctx context.Context, t *recordTable, key recordColumn, cols []recordColumn, arg any) ([]any, error) {
	names := make([]string, 0, len(cols)+1)
	names = append(names, quoteName(key.name))

	for _, c := range cols {
		names = append(names, quoteName(c.name))
	}

	values := make([]any, len(names))
	dest := make([]any, len(names))

	for i := range values {
		dest[i] = &values[i]
	}

	err := l.DB.QueryRowContext(ctx, `SELECT `+strings.Join(names, ", ")+` FROM `+quoteName(t.name)+` WHERE `+quoteName(key.name)+` = ?`,
		arg).Scan(dest...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s/%v", web.ErrNoRecord, t.name, arg)
	}

	if err != nil {
		return nil, fmt.Errorf("record %s: %w", t.name, err)
	}

	return values[1:], nil
}

// in is a group per reference column that points at this row, with its newest window rows.
func (l RecordLog) in(ctx context.Context, table string, byName map[string]any) ([]web.RecordIn, error) {
	out := []web.RecordIn{}

	for _, name := range slices.Sorted(maps.Keys(References)) {
		target := References[name]
		if target.Table != table {
			continue
		}

		v := byName[target.Column]
		if _, set := refID(v); !set {
			continue
		}

		src, col, _ := strings.Cut(name, ".")
		if slices.Contains(l.Deny[src], col) {
			continue
		}

		group, err := l.referrers(ctx, src, col, v)
		if err != nil {
			return nil, err
		}

		if group.Total > 0 {
			out = append(out, group)
		}
	}

	return out, nil
}

func (l RecordLog) referrers(ctx context.Context, src, col string, v any) (web.RecordIn, error) {
	group := web.RecordIn{Table: src, Column: col, Refs: []web.RecordRef{}}

	t, err := readTable(ctx, l.DB, src)
	if err != nil {
		return group, err
	}

	key, ok := t.key()
	if !ok {
		return group, fmt.Errorf("record %s: %w", src, errNoKey)
	}

	group.Refs, group.Total, err = l.page(ctx, src, col, key, v, nil)

	return group, err
}

// page is the newest window keys of src whose col is v, below cursor when set, and the count of all of them.
func (l RecordLog) page(ctx context.Context, src, col string, key recordColumn, v, cursor any) ([]web.RecordRef, int, error) {
	var total int
	if err := l.DB.QueryRowContext(ctx, `SELECT count(*) FROM `+quoteName(src)+` WHERE `+quoteName(col)+` = ?`, v).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("record %s.%s: %w", src, col, err)
	}

	query, args := `SELECT `+quoteName(key.name)+` FROM `+quoteName(src)+` WHERE `+quoteName(col)+` = ?`, []any{v}
	if cursor != nil {
		query += ` AND ` + quoteName(key.name) + ` < ?`

		args = append(args, cursor)
	}

	rows, err := l.DB.QueryContext(ctx, query+` ORDER BY 1 DESC LIMIT `+strconv.Itoa(l.window()), args...)
	if err != nil {
		return nil, 0, fmt.Errorf("record %s.%s: %w", src, col, err)
	}
	defer rows.Close()

	out := []web.RecordRef{}

	for rows.Next() {
		var id any
		if err = rows.Scan(&id); err != nil {
			return nil, 0, fmt.Errorf("record %s.%s: %w", src, col, err)
		}

		s, _ := refID(id)
		out = append(out, web.RecordRef{Table: src, Column: col, ID: s})
	}

	if err = rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("record %s.%s: %w", src, col, err)
	}

	return out, total, nil
}

// targetValue is the value of column in the row table/id.
func (l RecordLog) targetValue(ctx context.Context, table, id, column string) (any, error) {
	t, err := readTable(ctx, l.DB, table)
	if err != nil {
		return nil, err
	}

	key, ok := t.key()
	if !ok {
		return nil, fmt.Errorf("record %s: %w", table, errNoKey)
	}

	arg, ok := keyArg(key, id)
	if !ok {
		return nil, fmt.Errorf("%w: %s/%s", web.ErrNoRecord, table, id)
	}

	values, err := l.row(ctx, t, key, []recordColumn{{name: column}}, arg)
	if err != nil {
		return nil, err
	}

	return values[0], nil
}

// cursor is the key column of src and before as it compares; nil for an empty before.
func (l RecordLog) cursor(ctx context.Context, src, before string) (recordColumn, any, error) {
	t, err := readTable(ctx, l.DB, src)
	if err != nil {
		return recordColumn{}, nil, err
	}

	key, ok := t.key()
	if !ok {
		return key, nil, fmt.Errorf("record %s: %w", src, errNoKey)
	}

	if before == "" {
		return key, nil, nil
	}

	arg, ok := keyArg(key, before)
	if !ok {
		return key, nil, fmt.Errorf("%w: %s/%s", web.ErrNoRecord, src, before)
	}

	return key, arg, nil
}

// refID is v as an id; false for NULL, 0 and the empty string.
func refID(v any) (string, bool) {
	switch x := v.(type) {
	case int64:
		return strconv.FormatInt(x, 10), x != 0
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), x != 0
	case string:
		return x, x != ""
	case []byte:
		return string(x), len(x) > 0
	}

	return "", false
}

// recordValue is v as JSON: a valid JSON column raw, TEXT a string, a non-UTF-8 BLOB base64, NULL null.
func recordValue(v any, isJSON bool) (jsontext.Value, error) {
	switch x := v.(type) {
	case nil:
		return jsontext.Value("null"), nil
	case int64:
		return jsontext.Value(strconv.FormatInt(x, 10)), nil
	case string:
		if isJSON && jsontext.Value(x).IsValid() {
			return jsontext.Value(x), nil
		}
	case []byte:
		if utf8.Valid(x) {
			v = string(x)
		}
	}

	b, err := json.Marshal(v, jsontext.AllowInvalidUTF8(true))
	if err != nil {
		return nil, fmt.Errorf("encode value: %w", err)
	}

	return b, nil
}

// window is the rows one answer of l holds.
func (l RecordLog) window() int { return cmp.Or(l.Window, web.DefaultLimits().Window) }
