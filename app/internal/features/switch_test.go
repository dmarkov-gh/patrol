package features_test

import (
	"database/sql"
	"testing"
	"time"

	"patrol/internal/features"
)

func TestSwitchedByFollowsNeeds(t *testing.T) {
	t.Parallel()

	fs := features.Set{"a": {}, "b": {Needs: []string{"a"}}, "c": {Needs: []string{"b"}}, "d": {}}
	got := features.SwitchedBy(fs, map[string]time.Time{"b": {}})

	if len(got) != 2 || got["b"] != "b" || got["c"] != "b" {
		t.Errorf("switched by b: %v, want b and c by b", got)
	}
}

func TestSwitchableRefusesCoreAndTheirNeeds(t *testing.T) {
	t.Parallel()

	fs := features.Set{
		"core":  {Class: features.ClassCore, Needs: []string{"base"}},
		"base":  {},
		"extra": {Needs: []string{"core"}},
	}

	for name, want := range map[string]bool{"core": false, "base": false, "extra": true} {
		if got := features.Switchable(fs, name); got != want {
			t.Errorf("Switchable(%s) = %v, want %v", name, got, want)
		}
	}
}

func TestUserOffWithoutDatabase(t *testing.T) {
	t.Parallel()

	if got := features.UserOff(t.Context(), (*sql.DB)(nil)); got != nil {
		t.Errorf("no database: %v, want nil", got)
	}
}
