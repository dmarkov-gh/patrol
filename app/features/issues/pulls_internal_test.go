package issues

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"patrol/internal/journal"
	"patrol/internal/selfrelease"
	"patrol/internal/tracker"
)

func pullRows(ctx context.Context, t *testing.T, i *Issues) []PatrolPull {
	t.Helper()

	v, err := i.pullsBlock(ctx)
	if err != nil {
		t.Fatal(err)
	}

	rows, ok := v.([]PatrolPull)
	if !ok {
		t.Fatalf("block %T", v)
	}

	return rows
}

func addPull(t *testing.T, h *fakeHost) int64 {
	t.Helper()

	id, err := h.Tracker().TakePull(t.Context(), &tracker.Pull{Number: 1, Login: "ann", Title: "a", Head: "h1", Base: "b1",
		AuthorName: "Ann", AuthorEmail: "ann@example.com"})
	if err != nil {
		t.Fatal(err)
	}

	return id
}

func TestTakePullNeedsPush(t *testing.T) {
	t.Parallel()

	broken := errors.New("gh: HTTP 502")

	for _, c := range []struct {
		name, repo string
		err, want  error
		calls      []string
	}{
		{name: "no right", repo: `{"permissions":{"push":false}}`, want: selfrelease.ErrPull},
		{name: "failed read", err: broken, want: broken},
		{name: "right", repo: `{"permissions":{"push":true}}`, calls: []string{"TakePull 7"}},
	} {
		h, _ := newHost(t)
		i := New(h, Config{})

		var gh []string

		i.gh = func(_ context.Context, _ string, args ...string) ([]byte, error) {
			gh = append(gh, strings.Join(args, " "))

			return []byte(c.repo), c.err
		}

		if err := i.takePull(t.Context(), "7"); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}

		if !slices.Equal(gh, []string{"api repos/{owner}/{repo}"}) || !slices.Equal(h.calls, c.calls) {
			t.Errorf("%s: gh calls %q, host calls %q", c.name, gh, h.calls)
		}
	}
}

func TestCheckPulls(t *testing.T) {
	t.Parallel()

	h, _ := newHost(t)
	i := New(h, Config{})
	id := addPull(t, h)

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
		unseen int
		events int
		board  []int
		take   []int
		seen   []string
	}{
		{name: "none yet", list: `[]`},
		{name: "opened, one unseen", list: `[` + two + `,` + one + `]`, unseen: 2, events: 1, board: []int{2, 1}, take: []int{2},
			seen: []string{"PullSeen 2 h2", "PullSeen 1 h1"}},
		{name: "unchanged", list: `[` + two + `,` + one + `]`, events: 1, board: []int{2, 1}, take: []int{2},
			seen: []string{"PullSeen 2 h2", "PullSeen 1 h1"}},
		{name: "gh fails", err: broken, events: 1, board: []int{2, 1}, take: []int{2}},
		{name: "not on GitHub", err: selfrelease.ErrNotGitHub, events: 1, board: []int{2, 1}, take: []int{2}},
		{name: "push right gone", list: `[` + two + `,` + one + `]`, noPush: true, events: 2, board: []int{2, 1},
			seen: []string{"PullSeen 2 h2", "PullSeen 1 h1"}},
		{name: "one closed", list: `[` + one + `]`, events: 3, board: []int{1}, seen: []string{"PullSeen 1 h1"}},
		{name: "all closed", list: `[]`, events: 4},
	} {
		h.calls, h.unseen = nil, c.unseen
		i.gh = func(_ context.Context, _ string, args ...string) ([]byte, error) {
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

		if c.unseen != 0 {
			want = errBoom
		}

		if err := i.checkPulls(t.Context()); !errors.Is(err, want) {
			t.Fatalf("%s: %v", c.name, err)
		}

		events, err := journal.List(t.Context(), h.db, &journal.Query{Kinds: []string{kindPulls}})
		if err != nil {
			t.Fatal(err)
		}

		rows := pullRows(t.Context(), t, i)

		got := make([]int, 0, len(rows))
		for _, r := range rows {
			got = append(got, r.Number)

			want := PatrolPull{Number: r.Number, Title: r.Title, Author: r.Author, URL: r.URL, Check: r.Check,
				Take: slices.Contains(c.take, r.Number)}
			if r.Number == 1 {
				want.Issue, want.State = id, string(tracker.StateGroomed)
			}

			if r != want {
				t.Errorf("%s: row %+v, want %+v", c.name, r, want)
			}
		}

		if rows == nil || len(events) != c.events || !slices.Equal(got, c.board) || !slices.Equal(h.calls, c.seen) {
			t.Errorf("%s: %d events, board %v, calls %q", c.name, len(events), got, h.calls)
		}
	}
}

func TestPullRowStuck(t *testing.T) {
	t.Parallel()

	for action, stuck := range map[string]bool{tracker.ActApprove: false, tracker.ActLand: false, tracker.ActContinue: true} {
		h, _ := newHost(t)
		ctx, tr := t.Context(), h.Tracker()
		id := addPull(t, h)

		if err := tr.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}); err != nil {
			t.Fatal(err)
		}

		if _, err := tr.AskUser(ctx, &tracker.Ask{Item: id, Question: "q", Options: []tracker.Option{
			{Key: "A", Label: "a", Action: action}, {Key: "Refuse", Label: "refuse", Action: tracker.ActDrop}}}); err != nil {
			t.Fatal(err)
		}

		items, err := tr.PullItems(ctx)
		if err != nil {
			t.Fatal(err)
		}

		var row PatrolPull

		if err = takenPull(ctx, tr, &row, &items[0], "h1"); err != nil {
			t.Fatal(err)
		}

		if row.State != string(tracker.StateAsking) || row.Stuck != stuck {
			t.Errorf("open question with %s: %+v", action, row)
		}
	}
}

func TestPullsBlockKeepsRowsOnReadFailure(t *testing.T) {
	t.Parallel()

	h, _ := newHost(t)
	i := New(h, Config{})

	if _, err := journal.Record(t.Context(), h.db, &journal.Event{Kind: kindPulls, Actor: tracker.RolePatrol,
		Payload: journal.JSON([]selfrelease.Pull{{Number: 1}})}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if rows := pullRows(ctx, t, i); len(rows) != 1 || h.readErrs[keyPulls] != nil {
		t.Errorf("cancelled request: rows %+v, alert %v", rows, h.readErrs[keyPulls])
	}

	closed, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}

	if err = closed.Close(); err != nil {
		t.Fatal(err)
	}

	h.board = closed

	if rows := pullRows(t.Context(), t, i); len(rows) != 1 || h.readErrs[keyPulls] == nil {
		t.Errorf("failed items read: rows %+v, alert %v", rows, h.readErrs[keyPulls])
	}
}
