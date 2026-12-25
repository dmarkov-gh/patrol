package patrol

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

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

	deputyListsOnlyFromThePage(t, p)
}

// deputyListsOnlyFromThePage runs each write of the deputy's lists with no page command, from an inbox file and as the page.
func deputyListsOnlyFromThePage(t *testing.T, p *Patrol) {
	t.Helper()

	ctx := t.Context()
	_, err := p.tracker.AddDeputyStanding(ctx, "kept")
	noErrT(t, err)

	rows := func() (out string) {
		t.Helper()
		noErrT(t, p.db.QueryRowContext(ctx, `SELECT count(*) FROM deputy_standing WHERE ended = 0`).Scan(&out))

		return out
	}

	for k, c := range []struct{ cmd, arg, after string }{
		{issuesfeature.CmdDeputyStandingAdd, "-- docs go", "2"},
		{issuesfeature.CmdDeputyStandingDrop, "1", "1"},
	} {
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
