package tracker

import (
	"errors"
	"strconv"
	"testing"
)

func TestCheckCause(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newStore(t)

	exec := func(query string, args ...any) {
		t.Helper()

		_, err := s.db.ExecContext(ctx, query, args...)
		noErr(t, err)
	}

	bug, landed, open, pruned := file(t, s, "bug"), file(t, s, "landed"), file(t, s, "open"), int64(999)
	other := file(t, s, "other")

	exec(`UPDATE item SET sha = 'abc123def' WHERE id IN (?, ?)`, landed, bug)
	exec(`UPDATE item SET category = ?, caused_by = ? WHERE id = ?`, CategoryFriction, 0, other)

	n := func(id int64) string { return strconv.FormatInt(id, 10) }

	for _, c := range []struct {
		name, cause, missed string
		id                  int64
		want                string // the stored caused_by, "-" refused
	}{
		{"no cause", "", "", bug, "-"},
		{"no number", "soon", "", bug, "-"},
		{"no such issue", n(pruned), "tests", bug, "-"},
		{"not landed", n(open), "tests", bug, "-"},
		{"itself", n(bug), "tests", bug, "-"},
		{"no missed_by", n(landed), "", bug, "-"},
		{"unknown missed_by", n(landed), "luck", bug, "-"},
		{"old", "old", "", bug, "old"},
		{"unknown", "unknown", "", bug, "unknown"},
		{"a landed one", " #" + n(landed), "review", bug, n(landed)},
		{"no bug", n(pruned), "tests", other, ""},
	} {
		g := &Groom{CausedBy: c.cause, MissedBy: c.missed}

		err := s.CheckCause(ctx, c.id, g)
		if c.want == "-" {
			if !errors.Is(err, ErrInvalid) {
				t.Errorf("%s: %v, want refused", c.name, err)
			}

			continue
		}

		if err != nil || g.CausedBy != c.want || (c.want == "" && g.MissedBy != "") {
			t.Errorf("%s: %q %q, %v; want %q", c.name, g.CausedBy, g.MissedBy, err, c.want)
		}
	}

	noErr(t, s.PutGroom(ctx, bug, RoleLead, &Groom{Cause: "c", Size: SizeS, DoneWhen: []DoneLine{{Text: "works", By: ByCode}},
		Fix: []Fix{{Path: "a.go", Change: "edit"}}, CausedBy: n(landed), MissedBy: "design"}))

	i, err := s.Get(ctx, bug)
	noErr(t, err)

	if i.CausedBy != landed || i.MissedBy != "design" {
		t.Errorf("stored cause %d, %q; want %d, design", i.CausedBy, i.MissedBy, landed)
	}

	exec(`UPDATE item SET caused_by = ? WHERE id = ?`, pruned, bug)
	noErr(t, s.CheckCause(ctx, bug, &Groom{CausedBy: n(pruned), MissedBy: "tests"}))
}
