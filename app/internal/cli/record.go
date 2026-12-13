package cli

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"patrol/internal/dashboard"
	"patrol/internal/web"
)

var errBadWhere = errors.New("--where wants COL=VALUE")

// RecordCmd is `patrol record`: read-only queries of patrol.db.
type RecordCmd struct {
	Tables RecordTables `cmd:"" help:"every table of patrol.db with its owner feature and row count"`
	Show   RecordShow   `cmd:"" help:"one row of TABLE by its ID: every field with name, type, value and the row it references, then the rows that reference it per column with totals"`
	Rows   RecordRows   `cmd:"" help:"the newest rows of TABLE with the rows their reference columns point at, or with the --columns values; --where filters them and the total, --before KEY pages to older ones"`
}

// RecordTables is `record tables`.
type RecordTables struct {
	JSON bool `help:"print JSON"`
}

// RecordShow is `record show`.
type RecordShow struct {
	JSON  bool   `help:"print JSON"`
	Table string `arg:"" help:"the table"`
	ID    string `arg:"" help:"the row's key"`
}

// RecordRows is `record rows`.
type RecordRows struct {
	JSON    bool     `help:"print JSON"`
	Before  string   `help:"list only rows with a key below this one"`
	Where   []string `sep:"none" placeholder:"COL=VALUE" help:"list only rows whose column equals the value; repeat to require all"`
	Columns []string `sep:"," placeholder:"A,B" help:"print these columns' values beside each key, in place of the references in text"`
	Table   string   `arg:"" help:"the table"`
}

// Run prints the tables.
func (c *RecordTables) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	return c.run(k.Context, os.Stdout, a.Patrol.Records())
}

func (c *RecordTables) run(ctx context.Context, w io.Writer, l dashboard.RecordLog) error {
	tables, err := l.Tables(ctx)
	if err != nil {
		return recordErr(err)
	}

	if c.JSON {
		return writeJSON(w, tables)
	}

	for _, t := range tables {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%d\n", t.Table, t.Owner, t.Rows)
	}

	return nil
}

// Run prints the row.
func (c *RecordShow) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	return c.run(k.Context, os.Stdout, a.Patrol.Records())
}

func (c *RecordShow) run(ctx context.Context, w io.Writer, l dashboard.RecordLog) error {
	rec, err := l.Record(ctx, c.Table, c.ID)
	if err != nil {
		return recordErr(err)
	}

	if c.JSON {
		return writeJSON(w, rec)
	}

	_, _ = fmt.Fprintf(w, "%s/%s\t%s\n", rec.Table, rec.ID, rec.Owner)

	for _, f := range rec.Fields {
		line := fmt.Sprintf("%s (%s) = %s", f.Name, f.Type, f.Value)
		if f.Ref != nil {
			line += fmt.Sprintf(" -> %s.%s %s", f.Ref.Table, f.Ref.Column, f.Ref.ID)
		}

		_, _ = fmt.Fprintln(w, line)
	}

	for _, in := range rec.In {
		ids := make([]string, len(in.Refs))
		for i, r := range in.Refs {
			ids[i] = r.ID
		}

		_, _ = fmt.Fprintf(w, "<- %s.%s: %d: %s\n", in.Table, in.Column, in.Total, strings.Join(ids, " "))
	}

	return nil
}

// Run prints a page of rows.
func (c *RecordRows) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	return c.run(k.Context, os.Stdout, a.Patrol.Records())
}

func (c *RecordRows) run(ctx context.Context, w io.Writer, l dashboard.RecordLog) error {
	q := dashboard.RowQuery{Before: c.Before, Columns: c.Columns}

	for _, cond := range c.Where {
		col, value, ok := strings.Cut(cond, "=")
		if !ok || col == "" {
			return exitError{fmt.Errorf("%w: %q", errBadWhere, cond), exitUsage}
		}

		q.Where = append(q.Where, dashboard.ColumnValue{Column: col, Value: value})
	}

	page, err := l.SelectRows(ctx, c.Table, q)
	if err != nil {
		return recordErr(err)
	}

	if c.JSON {
		return writeJSON(w, page)
	}

	for _, r := range page.Rows {
		line := refsText(r.Refs)

		if len(c.Columns) > 0 {
			if line, err = fieldsText(r.Fields); err != nil {
				return err
			}
		}

		_, _ = fmt.Fprintf(w, "%s\t%s\n", r.ID, line)
	}

	_, _ = fmt.Fprintf(w, "total %d\n", page.Total)

	return nil
}

func refsText(refs []web.RecordRef) string {
	out := make([]string, len(refs))
	for i, ref := range refs {
		out[i] = fmt.Sprintf("%s=%s.%s %s", ref.Column, ref.Table, ref.Column, ref.ID)
	}

	return strings.Join(out, " ")
}

// fieldsText is tab-separated name=value, each value compacted so that stored JSON stays on one line.
func fieldsText(fields []web.RecordField) (string, error) {
	out := make([]string, len(fields))

	for i, f := range fields {
		v := f.Value.Clone()
		if err := v.Compact(); err != nil {
			return "", fmt.Errorf("print %s: %w", f.Name, err)
		}

		out[i] = fmt.Sprintf("%s=%s", f.Name, v)
	}

	return strings.Join(out, "\t"), nil
}

// recordErr makes an unknown table or id a usage error.
func recordErr(err error) error {
	if errors.Is(err, web.ErrNoRecord) {
		return exitError{err, exitUsage}
	}

	return err
}

func writeJSON(w io.Writer, v any) error {
	if err := json.MarshalWrite(w, v); err != nil {
		return fmt.Errorf("print json: %w", err)
	}

	_, _ = fmt.Fprintln(w)

	return nil
}
