package tracker

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"patrol/internal/contract"
)

func groomed(t *testing.T, s *Store, files ...string) int64 {
	t.Helper()

	id := file(t, s, "x")
	noErr(t, s.PutGroom(t.Context(), id, RoleLead, groom(SizeS, files...)))

	return id
}

func move(t *testing.T, s *Store, id int64, states ...State) {
	t.Helper()

	for _, st := range states {
		noErr(t, s.SetState(t.Context(), id, RolePatrol, st, Waiting{}))
	}
}

func overlaps(t *testing.T, s *Store, id int64, files ...string) (matches []Overlap, common map[string]int) {
	t.Helper()

	matches, common, err := s.Overlaps(t.Context(), id, files)
	noErr(t, err)

	return matches, common
}

func TestOverlaps(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	self := groomed(t, s, "a.go")
	planned := groomed(t, s, "a.go")
	move(t, s, planned, StateWorking)

	plan := func(id int64, path string) {
		st := startedStep(t, s, id, StepPlan, RoleArchitect)
		_, err := s.EndStep(t.Context(), st.ID, &End{Result: ResPlan, Output: Output{Plan: &Plan{
			Files: []contract.File{{Path: path, Op: contract.OpChange, Change: "edit"}}}}})
		noErr(t, err)
	}

	plan(planned, "b.go")

	landed := groomed(t, s, "a.go")
	move(t, s, landed, StateWorking, StateLanded)

	settledID := groomed(t, s, "a.go")
	move(t, s, settledID, StateWontfix)
	file(t, s, "no files")

	dir := groomed(t, s, "old.go")
	move(t, s, dir, StateWorking)
	plan(dir, "dir/")

	under := groomed(t, s, "pkg/x.go")

	matches, common := overlaps(t, s, self, "a.go", "b.go", "dir/y.go", "pkg/")
	want := []Overlap{
		{ID: planned, State: StateWorking, Taken: true, Files: []string{"b.go"}},
		{ID: dir, State: StateWorking, Taken: true, Files: []string{"dir/y.go"}},
		{ID: under, State: StateGroomed, Files: []string{"pkg/x.go"}},
	}

	if !reflect.DeepEqual(matches, want) || len(common) != 0 {
		t.Errorf("matches %+v common %v, want %+v", matches, common, want)
	}

	if matches, _ = overlaps(t, s, self); len(matches) != 0 {
		t.Errorf("no files: %+v", matches)
	}
}

func TestOverlapsCommonFile(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	self := groomed(t, s, "c.go")
	first := groomed(t, s, "c.go", "own.go")

	for range overlapCommon - 2 {
		groomed(t, s, "c.go")
	}

	taken := groomed(t, s, "c.go")
	move(t, s, taken, StateWorking)

	matches, common := overlaps(t, s, self, "c.go", "own.go")
	if len(matches) != overlapCommon || len(common) != 0 || matches[0].ID != taken {
		t.Errorf("%d holders: %+v %v", overlapCommon, matches, common)
	}

	groomed(t, s, "c.go")

	matches, common = overlaps(t, s, self, "c.go", "own.go")
	want := []Overlap{
		{ID: taken, State: StateWorking, Taken: true, Files: []string{"c.go"}},
		{ID: first, State: StateGroomed, Files: []string{"own.go"}},
	}

	if !reflect.DeepEqual(matches, want) || common["c.go"] != overlapCommon+1 {
		t.Errorf("matches %+v common %v", matches, common)
	}

	text := fmt.Sprintf("- #%d (working, taken): c.go\n- #%d (groomed): own.go\n"+
		"- c.go: common to 6 issues, untaken ones not listed for it", taken, first)
	if got := OverlapText(matches, common); got != text {
		t.Errorf("text %q, want %q", got, text)
	}
}

func TestBriefOverlap(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	other := groomed(t, s, "a.go")
	withFiles := groomed(t, s, "a.go")
	bare := file(t, s, "bare")

	parts, err := s.FileParts(t.Context(), "K-1", "planner", []PartSpec{{Name: "api", Repo: "app", Branch: "K-1-api",
		Title: "Добавить lint", Items: []string{"a"}, DoneWhen: []string{"Работает"}, Size: SizeS}})
	noErr(t, err)

	brief := func(id int64, role string) string {
		out, berr := s.Brief(t.Context(), id, role)
		noErr(t, berr)

		return out
	}

	command := func(id int64) string { return fmt.Sprintf("`scripts/patrol issue overlap %d PATH…`", id) }
	line := fmt.Sprintf("open issues with the same files:\n- #%d (groomed): a.go", other)

	for _, role := range []string{RoleLead, RoleArchitect} {
		if out := brief(withFiles, role); !strings.Contains(out, command(withFiles)) || !strings.Contains(out, line) {
			t.Errorf("%s brief with files:\n%s", role, out)
		}

		if out := brief(bare, role); !strings.Contains(out, command(bare)) || strings.Contains(out, "same files") {
			t.Errorf("%s brief without files:\n%s", role, out)
		}

		if out := brief(parts[0], role); strings.Contains(out, "issue overlap") {
			t.Errorf("%s part brief:\n%s", role, out)
		}
	}

	for _, role := range []string{RoleSteward, RoleCoder, RoleReviewer, RoleTester, RoleEditor, RoleDesigner} {
		if out := brief(withFiles, role); strings.Contains(out, "issue overlap") {
			t.Errorf("%s brief:\n%s", role, out)
		}
	}
}
