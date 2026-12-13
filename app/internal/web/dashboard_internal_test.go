package web

import (
	"reflect"
	"slices"
	"testing"

	"patrol/internal/features"
)

func TestManifestRowAccess(t *testing.T) {
	t.Parallel()

	man := newManifest()

	set := features.Set{
		"x": {
			Grants:   []features.Grant{{Verb: "issue show", To: []string{features.GrantSet("read")}}, {Verb: "issue", Group: true, To: []string{features.GrantKind("step")}}},
			Seats:    []features.Seat{{Agent: "coder"}},
			Controls: []features.Control{{Name: "b", Does: "b", Who: []string{"user"}}, {Name: "a", Does: "a", Who: []string{"user"}}},
		},
		"y": {},
	}

	want := FeatureRow{
		Grants:   []FeatureGrant{{Verb: "issue show", To: []string{"set:read"}}, {Verb: "issue", Group: true, To: []string{"kind:step"}}},
		Seats:    []FeatureSeat{{Agent: "coder", Verbs: testRoles.SeatVerbs("coder", "x")}},
		Controls: controlRows(set["x"].Controls),
	}

	row := ManifestRow(testRoles, man, "x", set)
	if !reflect.DeepEqual([]any{row.Grants, row.Seats, row.Controls}, []any{want.Grants, want.Seats, want.Controls}) || row.Controls[0].Name != "b" {
		t.Errorf("access = %+v, want %+v", row, want)
	}

	if row := ManifestRow(testRoles, man, "y", set); row.Grants != nil || row.Seats != nil || row.Controls != nil {
		t.Errorf("empty feature has access: %+v", row)
	}
}

func TestManifestRowNeedsAddedSkipsSubs(t *testing.T) {
	t.Parallel()

	man := newManifest()

	if err := man.SetSubs(features.Set{"claude/work": {Parent: "claude", Needs: []string{"claude"}}}); err != nil {
		t.Fatal(err)
	}

	set := man.Builtin()
	tasks := set["tasks"]
	tasks.Needs = append(tasks.Needs, "claude/work")
	set["tasks"] = tasks

	if row := ManifestRow(testRoles, man, "tasks", set); len(row.NeedsAdded) != 0 {
		t.Errorf("tasks NeedsAdded %v, want none for a sub-feature need", row.NeedsAdded)
	}
}

func TestManifestRowNeedsAdded(t *testing.T) {
	t.Parallel()

	man := newManifest()

	set := man.Builtin()
	if row := ManifestRow(testRoles, man, "jira", set); len(row.NeedsAdded) != 0 {
		t.Errorf("built-in jira NeedsAdded %v, want none", row.NeedsAdded)
	}

	jira := set["jira"]
	jira.Needs = []string{"os", "work-net"}
	set["jira"] = jira

	if row := ManifestRow(testRoles, man, "jira", set); !slices.Equal(row.NeedsAdded, []string{"work-net"}) {
		t.Errorf("jira NeedsAdded %v, want [work-net]", row.NeedsAdded)
	}
}

func TestManifestRowClass(t *testing.T) {
	t.Parallel()

	man := newManifest()

	if err := man.SetLocal(features.Set{"sample": {What: "x", Publishes: features.Kinds("sample.*")}}); err != nil {
		t.Fatal(err)
	}

	set := man.Builtin()
	set["sample"] = features.Feature{What: "x"}

	for _, c := range []struct{ name, class, role string }{
		{"app", "core", ""},
		{"jira", "provider", "tracker"},
		{"tasks", "", ""},
		{"sample", "custom", ""},
	} {
		if row := ManifestRow(testRoles, man, c.name, set); row.Class != c.class || row.Role != c.role {
			t.Errorf("%s: class %q role %q, want %q %q", c.name, row.Class, row.Role, c.class, c.role)
		}
	}

	set["tasks"] = features.Feature{What: "x"}

	for name, want := range map[string]string{"sample": "", "tasks": ""} {
		if got := ManifestRow(testRoles, man, name, set).Expert; got != want {
			t.Errorf("%s: expert %q, want %q", name, got, want)
		}
	}
}
