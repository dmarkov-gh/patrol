package tracker

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"patrol/internal/contract"
)

func doneLines(texts ...string) []DoneLine {
	out := make([]DoneLine, len(texts))
	for k, text := range texts {
		out[k].Text = text
	}

	return out
}

func TestDoneLineReadsStoredStrings(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	const stored = `{"cause": "c", "size": "S", "fix": [{"path": "a.go", "change": "edit"}], "done_when": ["one", {"text": "two", "by": "code"}]}`

	_, err := s.db.ExecContext(ctx, `UPDATE item_doc SET body = ? WHERE item = ? AND kind = ?`, stored, id, DocGroom)
	noErr(t, err)

	var g Groom
	noErr(t, s.LatestInto(ctx, id, DocGroom, &g))

	if want := []DoneLine{{Text: "one"}, {Text: "two", By: ByCode}}; !slices.Equal(g.DoneWhen, want) {
		t.Fatalf("lines %+v, want %+v", g.DoneWhen, want)
	}

	if changed, aerr := s.Amend(ctx, id, RoleSteward, &g, nil); aerr != nil || changed {
		t.Fatalf("the same card again: changed %t, %v", changed, aerr)
	}

	g.Cause = "another"

	if changed, aerr := s.Amend(ctx, id, RoleSteward, &g, nil); aerr != nil || !changed {
		t.Fatalf("the old lines under a new cause: changed %t, %v", changed, aerr)
	}

	if err = json.Unmarshal([]byte(`[3]`), &g.DoneWhen); err == nil {
		t.Error("a number was read as a line")
	}
}

func TestBriefNamesPageLines(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	page := func(text string) DoneLine { return DoneLine{Text: text, By: ByPage, Route: "#/issues", See: "a row"} }
	g := groom(SizeS, "a.go")
	g.DoneWhen = []DoneLine{{Text: "works", By: ByCode}, page("shows"), {Text: "stays", By: ByCode}, page("opens")}

	const named = "page_checks n of the page lines: "

	id := file(t, s, "x")
	noErr(t, s.PutGroom(ctx, id, RoleLead, g))

	for _, role := range []string{RoleCoder, RoleDesigner} {
		b, err := s.Brief(ctx, id, role)
		noErr(t, err)

		if !strings.Contains(b+"\n", "\n"+named+"2, 4\n") {
			t.Errorf("%s brief does not name lines 2, 4:\n%s", role, b)
		}
	}

	_, err := g.CheckPages([]contract.PageCheck{{N: 2, Saw: "a row", Passed: true}, {N: 4, Saw: "a row", Passed: true}})
	noErr(t, err)

	plain := file(t, s, "y")
	noErr(t, s.PutGroom(ctx, plain, RoleLead, groom(SizeS, "a.go")))

	b, err := s.Brief(ctx, plain, RoleDesigner)
	noErr(t, err)

	if strings.Contains(b, named) {
		t.Errorf("a card without page lines names them:\n%s", b)
	}
}

func TestGroomCheckAnswered(t *testing.T) {
	t.Parallel()

	page := DoneLine{Text: "shows", By: ByPage, Route: "#/issues", State: "calm-2", Layout: LayoutBridge, Steps: "press j", See: "a row"}
	with := func(mod func(*DoneLine)) []DoneLine {
		l := page
		mod(&l)

		return []DoneLine{l}
	}
	code := []DoneLine{{Text: "works", By: ByCode}}

	for _, c := range []struct {
		name  string
		lines []DoneLine
		fix   string
		only  bool
		ok    bool
	}{
		{name: "no by", lines: doneLines("works"), fix: "a.go"},
		{name: "unknown by", lines: []DoneLine{{Text: "works", By: "eye"}}, fix: "a.go"},
		{name: "test without a name", lines: []DoneLine{{Text: "works", By: ByTest}}, fix: "a.go"},
		{name: "no route", lines: with(func(l *DoneLine) { l.Route = "" }), fix: "a.go"},
		{name: "route with a parenthesis", lines: with(func(l *DoneLine) { l.Route = "#/a)" }), fix: "a.go"},
		{name: "nothing seen", lines: with(func(l *DoneLine) { l.See = " " }), fix: "a.go"},
		{name: "bad state", lines: with(func(l *DoneLine) { l.State = "a&b" }), fix: "a.go"},
		{name: "bad layout", lines: with(func(l *DoneLine) { l.Layout = "phone" }), fix: "a.go"},
		{name: "one text twice", lines: []DoneLine{page, page}, fix: "a.go"},
		{name: "page change without a page line", lines: code, fix: "ui/src/a.tsx"},
		{name: "page change", lines: []DoneLine{page, code[0]}, fix: "ui/src/a.tsx", ok: true},
		{name: "mockup only", lines: code, only: true, ok: true},
		{name: "types", lines: code, fix: "ui/src/api/a.ts", ok: true},
		{name: "fixture", lines: code, fix: "ui/src/fixtures/a.ts", ok: true},
		{name: "page test", lines: []DoneLine{{Text: "works", By: ByTest, Test: "draws a row"}}, fix: "ui/src/a.test.tsx", ok: true},
	} {
		g := groom(SizeS)
		g.DoneWhen, g.MockupOnly = c.lines, c.only

		if c.fix != "" {
			g.Fix = []Fix{{Path: c.fix, Change: "edit"}}
		}

		if err := g.CheckAnswered(); (err == nil) != c.ok || err != nil && !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v, want accepted %t", c.name, err, c.ok)
		}
	}
}
