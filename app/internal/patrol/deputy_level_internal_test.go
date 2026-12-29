package patrol

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	issuesfeature "patrol/features/issues"
	"patrol/internal/tracker"
)

func TestDeputyLevelOnlyFromThePage(t *testing.T) {
	t.Parallel()

	p := cleanPatrol(t)
	ctx := t.Context()

	level := func() tracker.DeputyLevel {
		t.Helper()

		l, err := p.tracker.DeputyLevel(ctx)
		noErrT(t, err)

		return l
	}

	if _, err := p.command(ctx, issuesfeature.CmdDeputy, "3"); err == nil {
		t.Error("deputy 3 ran without a page command")
	}

	file := filepath.Join(t.TempDir(), "1.cmd")
	noErrT(t, os.WriteFile(file, []byte("deputy 3\n"), 0o600))
	p.runInboxFile(ctx, file)

	if l := level(); l.Chosen {
		t.Fatalf("level %+v, want none chosen", l)
	}

	for k, c := range []struct {
		arg   string
		level int
		fails bool
	}{{"3", 3, false}, {"4", 3, true}, {"", 3, true}, {"on", 3, true}, {"1", 1, false}, {"off", 0, false}} {
		_, err := p.command(withCommandID(ctx, "b1-"+strconv.Itoa(k)), issuesfeature.CmdDeputy, c.arg)
		if (err != nil) != c.fails {
			t.Errorf("deputy %s: %v", c.arg, err)
		}

		if l := level(); !l.Chosen || l.Level != c.level {
			t.Errorf("deputy %s: level %+v, want %d", c.arg, l, c.level)
		}
	}

	var by string
	noErrT(t, p.db.QueryRowContext(ctx, `SELECT group_concat(DISTINCT actor) FROM event WHERE kind = ?`, tracker.EventDeputyLevel).Scan(&by))

	if by != tracker.AuthorUser {
		t.Errorf("the level was set by %q", by)
	}

	if err := p.AskDeputySummary(ctx); !errors.Is(err, errDeputyPage) {
		t.Errorf("a session asked for a summary: %v", err)
	}

	row := &tracker.DeputySummary{Since: 1, Until: 2, Cause: tracker.SummaryAsked}
	_, err := p.tracker.OpenSummary(ctx, row)
	noErrT(t, err)
	_, err = p.tracker.EndSummary(ctx, row.ID, &tracker.SummaryEnd{})
	noErrT(t, err)

	if err = p.ReadDeputySummary(ctx, row.ID); !errors.Is(err, errDeputyPage) {
		t.Errorf("a session read a summary: %v", err)
	}

	noErrT(t, p.ReadDeputySummary(withCommandID(ctx, "b3"), row.ID))

	ask, err := p.tracker.AskUser(ctx, &tracker.Ask{Item: fileBug(t, p, "typo"), Question: "land?", Options: []tracker.Option{
		{Key: "Land", Label: "land it", Action: tracker.ActLand}}})
	noErrT(t, err)

	onlyFromThePage(t, p, []pageWrite{{issuesfeature.CmdDeputyMine, strconv.FormatInt(ask, 10), "1"}},
		`SELECT count(*) FROM deputy_told`)
}

func TestDeputyKeeps(t *testing.T) {
	t.Parallel()

	p, _, _ := mainPatrol(t)
	logOnFail(t, p)

	ctx := t.Context()
	ask, err := p.tracker.AskUser(ctx, &tracker.Ask{Item: fileBug(t, p, "typo"), Question: "land?", Options: []tracker.Option{
		{Key: "Land", Label: "land it", Action: tracker.ActLand}}})
	noErrT(t, err)

	now := time.Now().Unix()
	want := func(when string, since int64, keeps bool) {
		t.Helper()

		if got := p.DeputyKeeps(ctx, ask, since); got != keeps {
			t.Errorf("%s: keeps %t, want %t", when, got, keeps)
		}
	}

	want("no level chosen", now, false)
	noErrT(t, p.tracker.SetDeputyLevel(ctx, 1))
	want("before the first pass", now, true)
	want("after the longest wait", now-int64(deputyKeepsFor.Seconds()), false)
	noErrT(t, p.tracker.SetDeputyLevel(ctx, 0))
	want("off", now, false)
	noErrT(t, p.tracker.SetDeputyLevel(ctx, 1))
	noErrT(t, p.tracker.TakeAsk(ctx, ask))
	want("taken by the user", now, false)

	item := fileBug(t, p, "held")
	ask, err = p.tracker.AskUser(ctx, &tracker.Ask{Item: item, Question: "land?", Options: []tracker.Option{
		{Key: "Land", Label: "land it", Action: tracker.ActLand}}})
	noErrT(t, err)
	_, err = p.tracker.AddComment(ctx, item, tracker.AuthorUser, "wait with it", 0)
	noErrT(t, err)
	noErrT(t, p.DeputyPass(ctx))
	want("left to the user by a pass", now, false)
}

// pageWrite is a command of the page and the count it leaves.
type pageWrite struct{ cmd, arg, after string }

// onlyFromThePage runs each write with no page command, from an inbox file and as the page, count reading what it left.
func onlyFromThePage(t *testing.T, p *Patrol, writes []pageWrite, count string) {
	t.Helper()

	ctx := t.Context()
	rows := func() (out string) {
		t.Helper()
		noErrT(t, p.db.QueryRowContext(ctx, count).Scan(&out))

		return out
	}

	for k, c := range writes {
		before := rows()

		if _, cerr := p.command(ctx, c.cmd, c.arg); cerr == nil {
			t.Errorf("%s ran without a page command", c.cmd)
		}

		file := filepath.Join(t.TempDir(), "1.cmd")
		noErrT(t, os.WriteFile(file, []byte(c.cmd+" "+c.arg+"\n"), 0o600))
		p.runInboxFile(ctx, file)

		if got := rows(); got != before {
			t.Errorf("%s from a session: rows %q, want %q kept", c.cmd, got, before)
		}

		_, cerr := p.command(withCommandID(ctx, "b2-"+strconv.Itoa(k)), c.cmd, c.arg)
		noErrT(t, cerr)

		if got := rows(); got != c.after {
			t.Errorf("%s from the page: rows %q, want %q", c.cmd, got, c.after)
		}
	}
}
