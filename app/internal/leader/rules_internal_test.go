package leader

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"patrol/internal/paths"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
)

func TestRuleMostSpecific(t *testing.T) {
	t.Parallel()

	rules := []Rule{
		{ID: 1, Authors: []string{"ann"}, Level: tracker.LevelReview},
		{ID: 2, Repos: []string{"pictures"}, Level: tracker.LevelReview},
		{ID: 3, Authors: []string{"ann"}, Repos: []string{"pictures"}, Level: tracker.LevelApprove},
	}
	for k := range rules {
		Resolve(&rules[k], []string{"back/pictures", "back/lesson"})
	}

	for _, c := range []struct {
		author, repo string
		want         int64
	}{
		{"ann", "back/pictures", 3},
		{"ann", "back/lesson", 1},
		{"bob", "back/pictures", 2},
		{"bob", "back/lesson", 0},
	} {
		r, ok := Match(rules, c.author, c.repo)
		if ok != (c.want != 0) || r.ID != c.want {
			t.Errorf("%s in %s: rule %d %t, want %d", c.author, c.repo, r.ID, ok, c.want)
		}
	}
}

func TestRuleTieCautious(t *testing.T) {
	t.Parallel()

	rules := []Rule{
		{ID: 1, Authors: []string{"ann"}, Level: tracker.LevelApprove},
		{ID: 2, Repos: []string{"pictures"}, Level: tracker.LevelComment},
		{ID: 3, Repos: []string{"back/pictures"}, Level: tracker.LevelApprove},
	}
	Resolve(&rules[1], []string{"back/pictures"})

	if r, _ := Match(rules, "ann", "back/pictures"); r.ID != 2 {
		t.Errorf("tie took rule %d %s, want the comment rule", r.ID, r.Level)
	}
}

// A repo named by its last name matches only while one checkout has it.
func TestRuleShortRepoUnique(t *testing.T) {
	t.Parallel()

	r := Rule{ID: 1, Repos: []string{"pictures"}, Level: tracker.LevelApprove}
	Resolve(&r, []string{"back/pictures", "other/pictures"})

	for _, repo := range []string{"back/pictures", "other/pictures"} {
		if _, ok := Match([]Rule{r}, "ann", repo); ok {
			t.Errorf("an ambiguous name matched %s", repo)
		}
	}

	if !strings.Contains(r.String(), "matches none") {
		t.Errorf("the rule list does not say so: %s", r.String())
	}

	Resolve(&r, []string{"back/pictures", "other/lesson"})

	if _, ok := Match([]Rule{r}, "ann", "back/pictures"); !ok || len(r.Notes) != 0 {
		t.Errorf("a unique name did not match: %+v", r)
	}

	if _, ok := Match([]Rule{r}, "ann", "other/pictures"); ok {
		t.Error("the name matched a repo not under REPOS by its last name")
	}
}

func TestRuleStore(t *testing.T) {
	t.Parallel()

	ctx, root := t.Context(), t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: root, Work: filepath.Join(root, "_work"), DB: filepath.Join(root, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	rs := &Rules{DB: db}
	refusesBad(t, rs)

	id, err := rs.Add(ctx, []string{"ann", "ann"}, []string{"pictures"}, tracker.LevelComment)
	if err != nil {
		t.Fatal(err)
	}

	list, err := rs.List(ctx)
	if err != nil || len(list) != 1 || len(list[0].Authors) != 1 || list[0].Level != tracker.LevelComment {
		t.Fatalf("list %+v %v", list, err)
	}

	updates(t, rs, id, list[0].Created)

	if err = rs.Drop(ctx, id); err != nil || rs.Drop(ctx, id) == nil {
		t.Errorf("drop: %v, and a second drop must fail", err)
	}
}

// twinUpdates: an update into a copy of rule id is refused, one that keeps the rule's own values is not.
func twinUpdates(t *testing.T, rs *Rules, id, other int64) {
	t.Helper()

	err := rs.Update(t.Context(), other, []string{"ann", "bob"}, []string{"api", "core"}, tracker.LevelComment)
	if !errors.Is(err, ErrRule) || !strings.Contains(err.Error(), fmt.Sprintf("#%d", id)) {
		t.Fatalf("update into a twin: %v", err)
	}

	if err = rs.Update(t.Context(), id, []string{"ann", "bob"}, []string{"core", "api"}, tracker.LevelComment); err != nil {
		t.Fatalf("update with its own values: %v", err)
	}
}

func TestRuleDuplicateRefused(t *testing.T) {
	t.Parallel()

	ctx, root := t.Context(), t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: root, Work: filepath.Join(root, "_work"), DB: filepath.Join(root, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	rs := &Rules{DB: db}

	id, err := rs.Add(ctx, []string{"ann", "bob"}, []string{"core", "api"}, tracker.LevelComment)
	if err != nil {
		t.Fatal(err)
	}

	_, err = rs.Add(ctx, []string{"bob", "ann", "bob"}, []string{"api", "core"}, tracker.LevelComment)
	if !errors.Is(err, ErrRule) || !strings.Contains(err.Error(), fmt.Sprintf("#%d", id)) {
		t.Fatalf("duplicate: %v", err)
	}

	other, err := rs.Add(ctx, []string{"ann", "bob"}, []string{"core", "api"}, tracker.LevelReview)
	if err != nil {
		t.Fatalf("other level: %v", err)
	}

	twinUpdates(t, rs, id, other)

	if list, err := rs.List(ctx); err != nil || len(list) != 2 {
		t.Fatalf("list %+v %v", list, err)
	}
}

func TestRuleOverridden(t *testing.T) {
	t.Parallel()

	rule := func(id int64, level string, authors, repos []string) Rule {
		return Rule{ID: id, Level: level, Authors: authors, Repos: repos}
	}
	ann, core := []string{"ann"}, []string{"core"}
	none := []string{}

	for _, tc := range []struct {
		name  string
		rules []Rule
		want  map[int64]int64
	}{
		{"softer author rule", []Rule{rule(1, "approve", ann, none), rule(2, "review", ann, none)}, map[int64]int64{1: 2}},
		{"older cautious rule overrides newer softer", []Rule{rule(1, "review", ann, none), rule(2, "approve", ann, none)}, map[int64]int64{2: 1}},
		{"narrow cautious not overridden by wide softer", []Rule{rule(1, "review", ann, none), rule(2, "approve", []string{"ann", "bob"}, none)}, map[int64]int64{}},
		{"author+repo vs author", []Rule{rule(1, "approve", ann, core), rule(2, "review", ann, none)}, map[int64]int64{}},
		{"author vs author+repo", []Rule{rule(1, "approve", ann, none), rule(2, "review", ann, core)}, map[int64]int64{}},
		{"empty list covers", []Rule{rule(1, "comment", ann, core), rule(2, "review", none, core)}, map[int64]int64{}},
		{"superset covers", []Rule{rule(1, "comment", ann, none), rule(2, "review", []string{"ann", "bob"}, none)}, map[int64]int64{1: 2}},
		{"empty repos of both", []Rule{rule(1, "comment", ann, core), rule(2, "review", []string{"ann", "bob"}, none)}, map[int64]int64{}},
		{"narrow low id, wide high id, same level", []Rule{rule(1, "approve", ann, none), rule(2, "approve", []string{"ann", "bob"}, none)}, map[int64]int64{}},
		{"wide low id, narrow high id, same level", []Rule{rule(1, "approve", []string{"ann", "bob"}, none), rule(2, "approve", ann, none)}, map[int64]int64{2: 1}},
		{"twins: higher id overridden", []Rule{rule(1, "review", ann, none), rule(2, "review", ann, none)}, map[int64]int64{2: 1}},
	} {
		got := Overridden(tc.rules)
		if !maps.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

// updates changes rule id and keeps its id and creation time; a bad update is ErrRule.
func updates(t *testing.T, rs *Rules, id, created int64) {
	t.Helper()

	if err := rs.Update(t.Context(), id, nil, []string{"lesson"}, tracker.LevelApprove); err != nil {
		t.Fatal(err)
	}

	list, err := rs.List(t.Context())
	if err != nil || len(list) != 1 {
		t.Fatalf("after update %+v %v", list, err)
	}

	want := Rule{ID: id, Authors: []string{}, Repos: []string{"lesson"}, Level: tracker.LevelApprove, Created: created,
		Paths: list[0].Paths, Notes: list[0].Notes}
	if !reflect.DeepEqual(list[0], want) {
		t.Fatalf("after update %+v, want %+v", list[0], want)
	}

	for _, bad := range []struct {
		id      int64
		authors []string
		level   string
	}{{id + 1, []string{"ann"}, tracker.LevelReview}, {id, nil, tracker.LevelReview}, {id, []string{"ann"}, "merge"}} {
		if err = rs.Update(t.Context(), bad.id, bad.authors, nil, bad.level); !errors.Is(err, ErrRule) {
			t.Errorf("update %+v: %v, want ErrRule", bad, err)
		}
	}
}

func refusesBad(t *testing.T, rs *Rules) {
	t.Helper()

	for _, bad := range []*Rule{{Authors: []string{" "}, Level: tracker.LevelReview}, {Authors: []string{"ann"}, Level: "merge"}} {
		if _, err := rs.Add(t.Context(), bad.Authors, bad.Repos, bad.Level); err == nil {
			t.Errorf("stored %+v", *bad)
		}
	}
}
