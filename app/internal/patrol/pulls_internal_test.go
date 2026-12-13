package patrol

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/journal"
	"patrol/internal/paths"
	"patrol/internal/selfrelease"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

func pullsPatrol(t *testing.T) *Patrol {
	t.Helper()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	return &Patrol{paths: pp, db: db, tracker: tracker.New(db)}
}

func TestTakePullNeedsPush(t *testing.T) {
	t.Parallel()

	p := pullsPatrol(t)
	broken := errors.New("gh: HTTP 502")

	for _, c := range []struct {
		name, repo string
		err, want  error
	}{
		{name: "no right", repo: `{"permissions":{"push":false}}`, want: selfrelease.ErrPull},
		{name: "failed read", err: broken, want: broken},
	} {
		var calls []string

		run := func(_ context.Context, _ string, args ...string) ([]byte, error) {
			calls = append(calls, strings.Join(args, " "))

			return []byte(c.repo), c.err
		}

		if err := p.takePull(t.Context(), run, "7"); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}

		if !slices.Equal(calls, []string{"api repos/{owner}/{repo}"}) {
			t.Errorf("%s: gh calls %q", c.name, calls)
		}
	}

	if items, err := p.tracker.PullItems(t.Context()); err != nil || len(items) != 0 {
		t.Errorf("filed %+v, %v", items, err)
	}
}

func TestCheckPulls(t *testing.T) {
	t.Parallel()

	p := pullsPatrol(t)

	id, err := p.tracker.TakePull(t.Context(), &tracker.Pull{Number: 1, Login: "ann", Title: "a", Head: "h1", Base: "b1",
		AuthorName: "Ann", AuthorEmail: "ann@example.com"})
	if err != nil {
		t.Fatal(err)
	}

	const (
		one = `{"number":1,"title":"a","url":"u1","headRefOid":"h1","author":{"login":"ann"}}`
		two = `{"number":2,"title":"b","url":"u2","headRefOid":"h2","author":{"login":"bob"}}`
	)

	broken := errors.New("gh: HTTP 502")

	for _, c := range []struct {
		name   string
		list   string
		noPush bool
		err    error
		events int
		board  []int
		take   []int
	}{
		{name: "none yet", list: `[]`},
		{name: "opened", list: `[` + two + `,` + one + `]`, events: 1, board: []int{2, 1}, take: []int{2}},
		{name: "unchanged", list: `[` + two + `,` + one + `]`, events: 1, board: []int{2, 1}, take: []int{2}},
		{name: "gh fails", err: broken, events: 1, board: []int{2, 1}, take: []int{2}},
		{name: "not on GitHub", err: selfrelease.ErrNotGitHub, events: 1, board: []int{2, 1}, take: []int{2}},
		{name: "push right gone", list: `[` + two + `,` + one + `]`, noPush: true, events: 2, board: []int{2, 1}},
		{name: "one closed", list: `[` + one + `]`, events: 3, board: []int{1}},
		{name: "all closed", list: `[]`, events: 4},
	} {
		run := func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if args[0] == "api" && !strings.Contains(args[1], "/check-runs") {
				return fmt.Appendf(nil, `{"permissions":{"push":%t}}`, !c.noPush), nil
			}

			if args[0] == "api" {
				return []byte(`{"check_runs":[]}`), nil
			}

			return []byte(c.list), c.err
		}

		want := c.err
		if errors.Is(want, selfrelease.ErrNotGitHub) {
			want = nil
		}

		if err = p.checkPulls(t.Context(), run); !errors.Is(err, want) {
			t.Fatalf("%s: %v", c.name, err)
		}

		events, err := journal.List(t.Context(), p.db, &journal.Query{Kinds: []string{selfrelease.KindPulls}})
		if err != nil {
			t.Fatal(err)
		}

		var d web.Dashboard

		p.pullsBoard(t.Context(), &d)

		got := make([]int, 0, len(d.PatrolPulls))
		for _, r := range d.PatrolPulls {
			got = append(got, r.Number)

			want := web.PatrolPull{Number: r.Number, Title: r.Title, Author: r.Author, URL: r.URL, Check: r.Check,
				Take: slices.Contains(c.take, r.Number)}
			if r.Number == 1 {
				want.Issue, want.State = id, string(tracker.StateGroomed)
			}

			if r != want {
				t.Errorf("%s: row %+v, want %+v", c.name, r, want)
			}
		}

		if len(events) != c.events || !slices.Equal(got, c.board) {
			t.Errorf("%s: %d events, board %v", c.name, len(events), got)
		}
	}
}

func TestPullRowStuck(t *testing.T) {
	t.Parallel()

	for action, stuck := range map[string]bool{tracker.ActApprove: false, tracker.ActLand: false, tracker.ActContinue: true} {
		p, ctx := pullsPatrol(t), t.Context()

		id, err := p.tracker.TakePull(ctx, &tracker.Pull{Number: 1, Login: "ann", Title: "a", Head: "h1", Base: "b1",
			AuthorName: "Ann", AuthorEmail: "ann@example.com"})
		noErrT(t, err)
		noErrT(t, p.tracker.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

		_, err = p.tracker.AskUser(ctx, &tracker.Ask{Item: id, Question: "q", Options: []tracker.Option{
			{Key: "A", Label: "a", Action: action}, {Key: "Refuse", Label: "refuse", Action: tracker.ActDrop}}})
		noErrT(t, err)

		items, err := p.tracker.PullItems(ctx)
		noErrT(t, err)

		var row web.PatrolPull

		noErrT(t, p.takenPull(ctx, &row, &items[0], "h1"))

		if row.State != string(tracker.StateAsking) || row.Stuck != stuck {
			t.Errorf("open question with %s: %+v", action, row)
		}
	}
}
