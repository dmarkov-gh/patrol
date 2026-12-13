package cli

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"strings"
	"testing"

	"patrol/internal/dashboard"
	"patrol/internal/web"
)

// recordLog is a read log over a migrated store holding two deliveries, the second replying to the first.
func recordLog(t *testing.T) dashboard.RecordLog {
	t.Helper()

	a := stewardApp(t, "")

	for _, q := range []string{
		`INSERT INTO delivery (at, channel, recipient, sender, body, blocks) VALUES (1, 'run', 'steward', 'user', 'one', '{"text":{"markdown":"one"}}')`,
		`INSERT INTO delivery (at, channel, recipient, sender, body, reply_to) VALUES (2, 'run', 'user', 'steward', 'two', 1)`,
	} {
		if _, err := a.DB.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}

	return dashboard.RecordLog{DB: a.DB, Owner: func(table string) string {
		if table == "delivery" {
			return "bus"
		}

		return ""
	}}
}

func TestRecordShowDelivery(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer

	if err := (&RecordShow{Table: "delivery", ID: "1"}).run(t.Context(), &out, recordLog(t)); err != nil {
		t.Fatal(err)
	}

	got := out.String()
	for _, want := range []string{"delivery/1\tbus", "blocks (json) = {\"text\":{\"markdown\":\"one\"}}", "<- delivery.reply_to: 1: 2"} {
		if !strings.Contains(got, want) {
			t.Errorf("show lacks %q:\n%s", want, got)
		}
	}

	for _, gone := range []string{"options (", "files ("} {
		if strings.Contains(got, gone) {
			t.Errorf("show has the dropped column %q:\n%s", gone, got)
		}
	}
}

func TestRecordRowsAndTables(t *testing.T) {
	t.Parallel()

	l := recordLog(t)

	var out bytes.Buffer

	if err := (&RecordTables{}).run(t.Context(), &out, l); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(out.String(), "delivery\tbus\t2\n") {
		t.Errorf("tables:\n%s", out.String())
	}

	out.Reset()

	if err := (&RecordRows{Table: "delivery", JSON: true}).run(t.Context(), &out, l); err != nil {
		t.Fatal(err)
	}

	var page web.TablePage
	if err := json.Unmarshal(out.Bytes(), &page); err != nil {
		t.Fatalf("rows json: %v\n%s", err, out.String())
	}

	if page.Total != 2 || len(page.Rows) != 2 {
		t.Errorf("rows page: %+v", page)
	}

	out.Reset()

	if err := (&RecordRows{Table: "delivery", Before: "2"}).run(t.Context(), &out, l); err != nil {
		t.Fatal(err)
	}

	if !strings.HasPrefix(out.String(), "1\t") {
		t.Errorf("rows before 2:\n%s", out.String())
	}
}

func TestRecordRowsFlags(t *testing.T) {
	t.Parallel()

	l := recordLog(t)

	_, err := l.DB.ExecContext(t.Context(), `INSERT INTO delivery (at, channel, recipient, sender, body, blocks)
		VALUES (3, 'run', 'lead', 'user', 'a' || char(10) || 'b', '{' || char(10) || '"n": 1}')`)
	if err != nil {
		t.Fatal(err)
	}

	cmd := RecordRows{Table: "delivery", Where: []string{"recipient=lead"}, Columns: []string{"body", "blocks"}}

	var out bytes.Buffer

	if err = cmd.run(t.Context(), &out, l); err != nil {
		t.Fatal(err)
	}

	if want := "3\tbody=\"a\\nb\"\tblocks={\"n\":1}\ntotal 1\n"; out.String() != want {
		t.Errorf("text %q, want %q", out.String(), want)
	}

	cmd.JSON = true

	checkRecordRowsJSON(t, l, &cmd)
	checkRecordRowsUsage(t, l)
}

func checkRecordRowsJSON(t *testing.T, l dashboard.RecordLog, cmd *RecordRows) {
	t.Helper()

	var out bytes.Buffer

	if err := cmd.run(t.Context(), &out, l); err != nil {
		t.Fatal(err)
	}

	var page dashboard.RowPage
	if err := json.Unmarshal(out.Bytes(), &page); err != nil {
		t.Fatalf("rows json: %v\n%s", err, out.String())
	}

	if page.Total != 1 || len(page.Rows) != 1 || page.Rows[0].ID != "3" || len(page.Rows[0].Fields) != 2 ||
		string(page.Rows[0].Fields[0].Value) != `"a\nb"` {
		t.Errorf("rows page: %s", out.String())
	}
}

func checkRecordRowsUsage(t *testing.T, l dashboard.RecordLog) {
	t.Helper()

	for name, bad := range map[string]RecordRows{
		"no =":           {Table: "delivery", Where: []string{"recipient"}},
		"empty column":   {Table: "delivery", Where: []string{"=lead"}},
		"unknown where":  {Table: "delivery", Where: []string{"nope=1"}},
		"unknown column": {Table: "delivery", Columns: []string{"nope"}},
	} {
		var ee exitError
		if err := bad.run(t.Context(), &bytes.Buffer{}, l); !errors.As(err, &ee) || ee.code != exitUsage {
			t.Errorf("%s: %v, want exit %d", name, err, exitUsage)
		}
	}
}

func TestRecordUnknown(t *testing.T) {
	t.Parallel()

	l := recordLog(t)

	for name, err := range map[string]error{
		"table": (&RecordShow{Table: "nope", ID: "1"}).run(t.Context(), &bytes.Buffer{}, l),
		"id":    (&RecordShow{Table: "delivery", ID: "99"}).run(t.Context(), &bytes.Buffer{}, l),
		"rows":  (&RecordRows{Table: "nope"}).run(t.Context(), &bytes.Buffer{}, l),
	} {
		var ee exitError
		if !errors.As(err, &ee) || ee.code != exitUsage {
			t.Errorf("%s: %v, want exit %d", name, err, exitUsage)
		}
	}
}
