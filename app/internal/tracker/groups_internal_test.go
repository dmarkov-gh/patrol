package tracker

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
)

func testLevels() GroupLevels {
	ranks := map[string]int{"breakage": 0, "high": 1, "": 2}

	return GroupLevels{Rank: func(l string) int { return ranks[l] }, Alone: func(l string) bool { return l == "breakage" }}
}

func groupIDs(t *testing.T, s *Store) [][]int64 {
	t.Helper()

	groups, err := s.Groups(t.Context(), testLevels())
	noErr(t, err)

	if len(groups) == 0 {
		return nil
	}

	out := make([][]int64, 0, len(groups))

	for _, g := range groups {
		ids := make([]int64, 0, len(g.Members))
		for _, m := range g.Members {
			ids = append(ids, m.ID)
		}

		out = append(out, ids)
	}

	return out
}

func groomedWith(t *testing.T, s *Store, g *Groom) int64 {
	t.Helper()

	id := file(t, s, "x")
	noErr(t, s.PutGroom(t.Context(), id, RoleLead, g))

	return id
}

func TestGroups(t *testing.T) {
	t.Parallel()

	sql := func(set string) func(*testing.T, *Store, int64) {
		return func(t *testing.T, s *Store, id int64) {
			t.Helper()

			_, err := s.db.ExecContext(t.Context(), `UPDATE item SET `+set+` WHERE id = ?`, id) //nolint:gosec // fixed texts
			noErr(t, err)
		}
	}
	card := func(edit func(*Groom)) func(*testing.T, *Store) int64 {
		return func(t *testing.T, s *Store) int64 {
			t.Helper()

			g := groom(SizeS, "pkg/a.go")
			edit(g)

			return groomedWith(t, s, g)
		}
	}
	plain := card(func(*Groom) {})

	cases := map[string]struct {
		other func(*testing.T, *Store) int64
		then  func(*testing.T, *Store, int64)
		links bool
	}{
		"a shared file": {other: plain, links: true},
		"one directory": {other: card(func(g *Groom) { g.Fix = []Fix{{Path: "pkg/b.go", Change: "edit"}} }), links: true},
		"two directories": {other: card(func(g *Groom) {
			g.Fix = []Fix{{Path: "pkg/b.go", Change: "edit"}, {Path: "lib/b.go", Change: "edit"}}
		})},
		"taken":    {other: plain, then: sql(`attempt = 1`)},
		"in code":  {other: plain, then: sql(`state = 'working', attempt = 1`)},
		"waiting":  {other: plain, then: sql(`state = 'waiting', waiting_reason = 'dep'`)},
		"size M":   {other: card(func(g *Groom) { g.Size = SizeM })},
		"approval": {other: plain, then: sql(`approvals = '[{"bind":"after:groom","by":"user"}]'`)},
		"step ask": {other: card(func(g *Groom) { g.StepAsks = []StepAsk{{Text: "Проверить журнал", Bind: BindAfterLand}} })},
		"ask":      {other: card(func(g *Groom) { g.Asks = []string{"which?"} })},
		"mockup":   {other: plain, then: sql(`shape = '{"design":"mockup"}'`)},
		"stopped":  {other: plain, then: sql(`run = 'stop'`)},
		"breakage": {other: plain, then: sql(`level = 'breakage'`)},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := newStore(t)
			first := plain(t, s)
			second := c.other(t, s)

			if c.then != nil {
				c.then(t, s, second)
			}

			var want [][]int64
			if c.links {
				want = [][]int64{{first, second}}
			}

			if got := groupIDs(t, s); !reflect.DeepEqual(got, want) {
				t.Errorf("groups %v, want %v", got, want)
			}

			err := s.CanGroup(t.Context(), second, first, testLevels())
			if c.links != (err == nil) || err != nil && !errors.Is(err, ErrState) {
				t.Errorf("can group: %v", err)
			}
		})
	}
}

func TestCanGroupKeepsUserPriority(t *testing.T) {
	t.Parallel()

	cases := map[string]func(*testing.T, *Store, int64){
		"a higher level": func(t *testing.T, s *Store, id int64) {
			t.Helper()
			noErr(t, s.SetLevel(t.Context(), id, RoleSteward, "high", ""))
		},
		"the user's level": func(t *testing.T, s *Store, id int64) {
			t.Helper()
			noErr(t, s.SetLevel(t.Context(), id, AuthorUser, "", ""))
		},
		"the user's Start": func(t *testing.T, s *Store, id int64) {
			t.Helper()
			noErr(t, s.SetRun(t.Context(), id, AuthorUser, RunStart))
		},
	}

	for name, pin := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := newStore(t)
			plain, pinned := groomed(t, s, "pkg/a.go"), groomed(t, s, "pkg/a.go")
			pin(t, s, pinned)

			if err := s.CanGroup(t.Context(), pinned, plain, testLevels()); !errors.Is(err, ErrState) {
				t.Errorf("as source: %v", err)
			}

			noErr(t, s.CanGroup(t.Context(), plain, pinned, testLevels()))

			if got := groupIDs(t, s); !reflect.DeepEqual(got, [][]int64{{pinned, plain}}) {
				t.Errorf("groups %v, want #%d the target", got, pinned)
			}

			second := groomed(t, s, "pkg/a.go")
			pin(t, s, second)

			// A steward's level pins nothing, so its two issues group together.
			want := [][]int64{{pinned, plain}}
			if name == "a higher level" {
				want = [][]int64{{pinned, second, plain}}
			}

			if got := groupIDs(t, s); !reflect.DeepEqual(got, want) {
				t.Errorf("a second one: %v, want %v", got, want)
			}
		})
	}
}

func TestGroupsCommonPath(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	first := groomed(t, s, "pkg/common.go")
	second := groomed(t, s, "pkg/common.go")

	for range overlapCommon - 1 {
		id := groomed(t, s, "pkg/common.go")
		move(t, s, id, StateWorking)
	}

	if got := groupIDs(t, s); !reflect.DeepEqual(got, [][]int64{{first, second}}) {
		t.Fatalf("6 holders: %v", got)
	}

	id := groomed(t, s, "pkg/common.go")
	move(t, s, id, StateWorking)

	if got := groupIDs(t, s); got != nil {
		t.Errorf("7 holders: %v", got)
	}
}

func TestGroupsCapOrderAndText(t *testing.T) {
	t.Parallel()

	s := newStore(t)

	groups, err := s.Groups(t.Context(), testLevels())
	noErr(t, err)

	if text := GroupsText(groups); text != "" {
		t.Errorf("no group: %q", text)
	}

	ids := make([]int64, 0, 5)
	for range 5 {
		ids = append(ids, groomed(t, s, "pkg/a.go"))
	}

	_, err = s.db.ExecContext(t.Context(), `UPDATE item SET level = 'high' WHERE id = ?`, ids[2])
	noErr(t, err)

	want := [][]int64{{ids[2], ids[0], ids[1], ids[3]}}
	if got := groupIDs(t, s); !reflect.DeepEqual(got, want) {
		t.Errorf("order and cap: %v, want %v", got, want)
	}

	// The target holds three with the merged ones, one of them nested.
	nested, held := groomed(t, s, "z.go"), groomed(t, s, "z.go")
	noErr(t, s.Merge(t.Context(), nested, held, RolePatrol))
	noErr(t, s.Merge(t.Context(), held, ids[2], RolePatrol))

	if got := groupIDs(t, s); !reflect.DeepEqual(got, [][]int64{{ids[2], ids[0]}, {ids[1], ids[3], ids[4]}}) {
		t.Errorf("merged ones count: %v", got)
	}

	noErr(t, s.CanGroup(t.Context(), ids[0], ids[2], testLevels()))

	noErr(t, s.Merge(t.Context(), ids[0], ids[2], RolePatrol))

	if cerr := s.CanGroup(t.Context(), ids[1], ids[2], testLevels()); !errors.Is(cerr, ErrState) {
		t.Errorf("a fifth: %v", cerr)
	}

	groups, err = s.Groups(t.Context(), testLevels())
	noErr(t, err)

	text := fmt.Sprintf("- #%d x\n  - #%d x: pkg/a.go\n  - #%d x: pkg/a.go", ids[1], ids[3], ids[4])
	if got := GroupsText(groups); got != text {
		t.Errorf("text %q, want %q", got, text)
	}
}
